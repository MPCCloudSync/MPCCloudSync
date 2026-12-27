package gdrive_test

import (
	"bytes"
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mpccloudsync.com/cloudsync/internal/cloud"
	"mpccloudsync.com/cloudsync/internal/testnet"
)

// An upload stops part way, and the MPC is still offline, or Drive still busy, the next times it's tried. Once Drive
// answers again, the upload carries on where it stopped. "just as it asks" is a connection that drops after Drive has
// said that the name is free, just as Cloud Sync asks how much of the upload it has.
func TestUploadsCarryOnAfterALongOutage(t *testing.T) {
	const part = 256 << 10
	ctx := context.Background()
	data := bytes.Repeat([]byte("x"), 4*part+100)
	size := int64(len(data))
	mt := time.Now().Add(-time.Hour).Truncate(time.Second)
	outages := map[string]func(l *testnet.Line, on bool){
		"offline": func(l *testnet.Line, on bool) { l.Down.Store(on) },
		"busy": func(l *testnet.Line, on bool) {
			l.Status.Store(0)
			if on {
				l.Status.Store(503)
			}
		},
		"just as it asks": func(l *testnet.Line, on bool) {
			l.Down.Store(on)
			l.Before = nil
			if on {
				l.Before = func(r *http.Request) { l.Down.Store(strings.HasPrefix(r.URL.Path, "/upload/")) }
			}
		},
	}
	for name, outage := range outages {
		t.Run(name, func(t *testing.T) {
			fg, c := signedIn(t)
			c.SmallUpload, c.Chunk = 1000, part
			root, err := c.RootItem(ctx)
			if err != nil {
				t.Fatal(err)
			}
			dir, err := c.Mkdir(ctx, root.ID, "MPCCloudSync")
			if err != nil {
				t.Fatal(err)
			}
			line := &testnet.Line{}
			c.HTTP, c.Bulk = line.Client(), line.Client()
			file := filepath.Join(t.TempDir(), "uploads.json")
			c.Uploads = &cloud.Uploads{File: file}
			upload := func(name string, data []byte, mt time.Time, progress func(int64)) error {
				_, err := c.Upload(ctx, dir.ID, name, bytes.NewReader(data), int64(len(data)), mt, "", "", progress)
				return err
			}
			// stops the upload part way, and tries it again three times, the last time after a restart
			stop := func(name string) {
				t.Helper()
				before := fg.Received()
				err := upload(name, data, mt, func(n int64) { outage(line, n >= 2*part) })
				for try := 0; ; try++ {
					if !cloud.Temporary(err) {
						t.Fatalf("try %d during the outage: %v", try, err)
					}
					if fg.Sessions() != 1 || c.Uploads.Len() != 1 {
						t.Fatalf("try %d: %d unfinished uploads in Drive, %d kept", try, fg.Sessions(), c.Uploads.Len())
					}
					if try == 3 {
						break
					}
					if try == 2 {
						c.Uploads = &cloud.Uploads{File: file}
					}
					err = upload(name, data, mt, nil)
				}
				if sent := fg.Received() - before; sent != 2*part {
					t.Fatalf("%d bytes arrived before the outage", sent)
				}
			}

			before := fg.Received()
			stop("take.wav")
			outage(line, false)
			first := int64(-1)
			if err := upload("take.wav", data, mt, func(n int64) {
				if first < 0 {
					first = n
				}
			}); err != nil {
				t.Fatalf("after the outage: %v", err)
			}
			if b, _ := fg.Get("/MPCCloudSync/take.wav"); !bytes.Equal(b, data) {
				t.Fatal("the file in Drive isn't complete")
			}
			if n := fg.Received() - before; n != size || first != 2*part {
				t.Fatalf("%d bytes sent for a %d-byte file; it carried on at %d, not at %d", n, size, first, 2*part)
			}
			if fg.Sessions() != 0 || c.Uploads.Len() != 0 {
				t.Fatalf("finished, but %d uploads are open and %d kept", fg.Sessions(), c.Uploads.Len())
			}

			// the file is replaced during the outage: its old upload is cancelled once Drive answers
			stop("song.wav")
			newer := bytes.Repeat([]byte("y"), 3*part)
			if err := upload("song.wav", newer, mt.Add(time.Minute), nil); !cloud.Temporary(err) {
				t.Fatalf("the newer version during the outage: %v", err)
			}
			outage(line, false)
			if err := upload("song.wav", newer, mt.Add(time.Minute), nil); err != nil {
				t.Fatalf("the newer version after the outage: %v", err)
			}
			if b, _ := fg.Get("/MPCCloudSync/song.wav"); !bytes.Equal(b, newer) || fg.Sessions() != 0 || c.Uploads.Len() != 0 {
				t.Fatalf("the newer version isn't in Drive (%d uploads open, %d kept)", fg.Sessions(), c.Uploads.Len())
			}
		})
	}
}

// An upload that Drive says is gone starts over.
func TestUploadThatIsGoneStartsOver(t *testing.T) {
	fg, c := signedIn(t)
	c.SmallUpload, c.Chunk = 1000, 256<<10
	ctx := context.Background()
	root, err := c.RootItem(ctx)
	if err != nil {
		t.Fatal(err)
	}
	c.Uploads = &cloud.Uploads{File: filepath.Join(t.TempDir(), "uploads.json")}
	data := bytes.Repeat([]byte("x"), 300<<10)
	mt := time.Now().Add(-time.Hour).Truncate(time.Second)
	c.Uploads.Put(cloud.UploadKey(root.ID, "take.wav", ""), cloud.SavedUpload{URL: fg.URL() + "/upload/session/gone", Size: int64(len(data)), MTime: mt.UnixNano()})
	if _, err := c.Upload(ctx, root.ID, "take.wav", bytes.NewReader(data), int64(len(data)), mt, "", "", nil); err != nil {
		t.Fatal(err)
	}
	if b, _ := fg.Get("/take.wav"); !bytes.Equal(b, data) || c.Uploads.Len() != 0 {
		t.Fatalf("not uploaded in full, or still kept (%d)", c.Uploads.Len())
	}
}
