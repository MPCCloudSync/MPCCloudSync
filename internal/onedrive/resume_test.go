package onedrive

import (
	"bytes"
	"context"
	"path/filepath"
	"testing"
	"time"

	"mpccloudsync.com/cloudsync/internal/cloud"
	"mpccloudsync.com/cloudsync/internal/fakegraph"
	"mpccloudsync.com/cloudsync/internal/testnet"
)

// An upload stops part way, and the MPC is still offline, or OneDrive still busy, the next times it's tried. Once
// OneDrive answers again, the upload carries on where it stopped. The same goes for a file that was replaced meanwhile:
// its old upload, which holds the name, is still known, so it's cancelled then.
func TestUploadsCarryOnAfterALongOutage(t *testing.T) {
	ctx := context.Background()
	data := bytes.Repeat([]byte("x"), 1000)
	mt := time.Now().Add(-time.Hour).Truncate(time.Second)
	outages := map[string]func(l *testnet.Line, on bool){
		"offline": func(l *testnet.Line, on bool) { l.Down.Store(on) },
		"busy": func(l *testnet.Line, on bool) {
			l.Status.Store(0)
			if on {
				l.Status.Store(503)
			}
		},
	}
	for name, outage := range outages {
		t.Run(name, func(t *testing.T) {
			fg := fakegraph.New()
			fg.Start()
			defer fg.Close()
			c, _ := signIn(t, fg)
			root, err := c.RootItem(ctx)
			if err != nil {
				t.Fatal(err)
			}
			line := &testnet.Line{}
			c.HTTP, c.Bulk = line.Client(), line.Client()
			file := filepath.Join(t.TempDir(), "uploads.json")
			c.Uploads = &cloud.Uploads{File: file}
			upload := func(name string, data []byte, mt time.Time, progress func(int64)) error {
				_, err := c.Upload(ctx, root.ID, name, bytes.NewReader(data), int64(len(data)), mt, "", "", progress)
				return err
			}
			// stops the upload part way, and tries it again three times, the last time after a restart
			stop := func(name string) int64 {
				t.Helper()
				before := fg.Received()
				err := upload(name, data, mt, func(n int64) { outage(line, n >= 300) })
				for try := 0; ; try++ {
					if !cloud.Temporary(err) {
						t.Fatalf("try %d during the outage: %v", try, err)
					}
					if fg.Sessions() != 1 || c.Uploads.Len() != 1 {
						t.Fatalf("try %d: %d unfinished uploads in OneDrive, %d kept", try, fg.Sessions(), c.Uploads.Len())
					}
					if try == 3 {
						break
					}
					if try == 2 {
						c.Uploads = &cloud.Uploads{File: file}
					}
					err = upload(name, data, mt, nil)
				}
				sent := fg.Received() - before
				if sent < 300 || sent >= 1000 {
					t.Fatalf("%d bytes arrived before the outage", sent)
				}
				return sent
			}

			before := fg.Received()
			sent := stop("take.wav")
			outage(line, false)
			first := int64(-1)
			if err := upload("take.wav", data, mt, func(n int64) {
				if first < 0 {
					first = n
				}
			}); err != nil {
				t.Fatalf("after the outage: %v", err)
			}
			if b, _ := fg.Get("/take.wav"); !bytes.Equal(b, data) {
				t.Fatal("the file in OneDrive isn't complete")
			}
			if n := fg.Received() - before; n != int64(len(data)) || first != sent {
				t.Fatalf("%d bytes sent for a %d-byte file; it carried on at %d, not at %d", n, len(data), first, sent)
			}
			if fg.Sessions() != 0 || c.Uploads.Len() != 0 {
				t.Fatalf("finished, but %d uploads are open and %d kept", fg.Sessions(), c.Uploads.Len())
			}

			// the file is replaced during the outage
			stop("song.wav")
			newer := bytes.Repeat([]byte("y"), 700)
			if err := upload("song.wav", newer, mt.Add(time.Minute), nil); !cloud.Temporary(err) {
				t.Fatalf("the newer version during the outage: %v", err)
			}
			outage(line, false)
			if err := upload("song.wav", newer, mt.Add(time.Minute), nil); err != nil {
				t.Fatalf("the newer version after the outage: %v", err)
			}
			if b, _ := fg.Get("/song.wav"); !bytes.Equal(b, newer) || fg.Sessions() != 0 || c.Uploads.Len() != 0 {
				t.Fatalf("the newer version isn't in OneDrive (%d uploads open, %d kept)", fg.Sessions(), c.Uploads.Len())
			}
		})
	}
}

// An upload that OneDrive says is gone starts over.
func TestUploadThatIsGoneStartsOver(t *testing.T) {
	fg := fakegraph.New()
	fg.Start()
	defer fg.Close()
	c, _ := signIn(t, fg)
	ctx := context.Background()
	root, err := c.RootItem(ctx)
	if err != nil {
		t.Fatal(err)
	}
	c.Uploads = &cloud.Uploads{File: filepath.Join(t.TempDir(), "uploads.json")}
	data := bytes.Repeat([]byte("x"), 1000)
	mt := time.Now().Add(-time.Hour).Truncate(time.Second)
	c.Uploads.Put(cloud.UploadKey(root.ID, "take.wav", ""), cloud.SavedUpload{URL: fg.URL() + "/upload/gone", Size: 1000, MTime: mt.UnixNano()})
	if _, err := c.Upload(ctx, root.ID, "take.wav", bytes.NewReader(data), 1000, mt, "", "", nil); err != nil {
		t.Fatal(err)
	}
	if b, _ := fg.Get("/take.wav"); !bytes.Equal(b, data) || c.Uploads.Len() != 0 {
		t.Fatalf("not uploaded in full, or still kept (%d)", c.Uploads.Len())
	}
}

// OneDrive says that an upload expires in 15 minutes, and makes that later with each part that arrives. An upload that
// began longer ago than that still carries on after a restart. Forgetting it would start it over, and the forgotten one
// would hold the name.
func TestLongUploadCarriesOnAfterARestart(t *testing.T) {
	fg := fakegraph.New()
	fg.SessionLife = 20 * time.Millisecond // what OneDrive says; the upload itself is still there
	fg.Start()
	defer fg.Close()
	c, _ := signIn(t, fg)
	ctx := context.Background()
	root, err := c.RootItem(ctx)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "uploads.json")
	c.Uploads = &cloud.Uploads{File: file}
	data := bytes.Repeat([]byte("x"), 1000)
	mt := time.Now().Add(-time.Hour).Truncate(time.Second)
	before := fg.Received()
	stop, cancel := context.WithCancel(ctx)
	defer cancel()
	if _, err := c.Upload(stop, root.ID, "take.wav", bytes.NewReader(data), 1000, mt, "", "", func(n int64) {
		if n >= 300 {
			cancel()
		}
	}); err == nil {
		t.Fatal("the upload didn't stop")
	}
	time.Sleep(50 * time.Millisecond)
	for name, u := range map[string]*cloud.Uploads{"while it runs": c.Uploads, "after a restart": {File: file}} {
		if u.Len() != 1 {
			t.Fatalf("%s: the unfinished upload was forgotten", name)
		}
	}
	c.Uploads = &cloud.Uploads{File: file}
	if _, err := c.Upload(ctx, root.ID, "take.wav", bytes.NewReader(data), 1000, mt, "", "", nil); err != nil {
		t.Fatal(err)
	}
	if b, _ := fg.Get("/take.wav"); !bytes.Equal(b, data) || fg.Received()-before != 1000 || fg.Sessions() != 0 || c.Uploads.Len() != 0 {
		t.Fatalf("%d bytes sent for a 1000-byte file, %d uploads open, %d kept", fg.Received()-before, fg.Sessions(), c.Uploads.Len())
	}
}
