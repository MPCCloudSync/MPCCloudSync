package gdrive_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mpccloudsync.com/cloudsync/internal/cloud"
	"mpccloudsync.com/cloudsync/internal/fakegdrive"
	"mpccloudsync.com/cloudsync/internal/gdrive"
	"mpccloudsync.com/cloudsync/internal/msauth"
)

func signedIn(t *testing.T) (*fakegdrive.Server, *gdrive.Client) {
	t.Helper()
	fg := fakegdrive.New()
	fg.PendingPolls = 1
	fg.Start()
	t.Cleanup(fg.Close)
	cfg := msauth.Google("client", "secret", msauth.GoogleScopes)
	cfg.DeviceURL, cfg.TokenURL = fg.URL()+"/device/code", fg.URL()+"/token"
	ctx := context.Background()
	dc, err := cfg.Start(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if dc.VerificationURI != "https://www.google.com/device" || dc.UserCode == "" {
		t.Fatalf("device code: %+v", dc)
	}
	tok, err := cfg.Wait(ctx, dc)
	if err != nil {
		t.Fatal(err)
	}
	c := gdrive.New(msauth.NewSource(cfg, tok, nil))
	c.Base = fg.URL()
	c.Sleep = func(context.Context, time.Duration) error { return nil }
	return fg, c
}

func TestDrive(t *testing.T) {
	fg, c := signedIn(t)
	ctx := context.Background()

	info, err := c.Info(ctx)
	if err != nil || info.Email != "musician@gmail.com" || info.UserID == "" || info.Total == 0 {
		t.Fatalf("info: %+v %v", info, err)
	}
	root, err := c.RootItem(ctx)
	if err != nil || !root.Root || !root.Folder {
		t.Fatalf("root: %+v %v", root, err)
	}
	cursor, err := c.LatestCursor(ctx)
	if err != nil {
		t.Fatal(err)
	}

	app, err := c.Mkdir(ctx, root.ID, "MPCCloudSync")
	if err != nil || !app.Folder || app.ParentID == "" { // Drive names My Drive's real ID as the parent, not "root"
		t.Fatalf("mkdir: %+v %v", app, err)
	}
	// My Drive can be listed though not read (drive.file), and asking for it by Item costs no request
	if top, err := c.Children(ctx, root.ID); err != nil || len(top) != 1 || top[0].ID != app.ID {
		t.Fatalf("My Drive's children: %+v %v", top, err)
	}
	if again, err := c.Item(ctx, root.ID); err != nil || !again.Root {
		t.Fatalf("item root: %+v %v", again, err)
	}
	if _, err := c.Mkdir(ctx, root.ID, "MPCCloudSync"); !errors.Is(err, cloud.ErrConflict) {
		t.Fatalf("second mkdir: %v", err)
	}
	// more children than one list page holds
	for _, n := range []string{"a", "b", "c", "it's"} {
		if _, err := c.Mkdir(ctx, app.ID, n); err != nil {
			t.Fatal(err)
		}
	}
	kids, err := c.Children(ctx, app.ID)
	if err != nil || len(kids) != 4 {
		t.Fatalf("children: %d %v", len(kids), err)
	}
	byPath, err := c.ItemByPath(ctx, "/MPCCloudSync/it's")
	if err != nil || byPath.Name != "it's" {
		t.Fatalf("by path: %+v %v", byPath, err)
	}
	if _, err := c.ItemByPath(ctx, "/MPCCloudSync/nope"); !errors.Is(err, cloud.ErrNotFound) {
		t.Fatalf("missing path: %v", err)
	}

	// small upload, keeping the file's time, with the content hash Drive reports
	small := []byte("kick drum")
	mt := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	it, err := c.Upload(ctx, app.ID, "kick.wav", bytes.NewReader(small), int64(len(small)), mt, "", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := c.HashFile(bytes.NewReader(small))
	if it.Hash != want || it.Size != int64(len(small)) || !it.ModTime.Equal(mt) || it.ParentID != app.ID {
		t.Fatalf("upload: %+v (hash want %s)", it, want)
	}
	if _, err := c.Upload(ctx, app.ID, "kick.wav", bytes.NewReader(small), int64(len(small)), mt, "", "", nil); !errors.Is(err, cloud.ErrConflict) {
		t.Fatalf("upload over an existing name: %v", err)
	}

	// big upload in chunks, then replace it
	c.SmallUpload, c.Chunk = 1000, 256<<10
	big := make([]byte, 700<<10)
	rand.Read(big)
	var last int64
	bi, err := c.Upload(ctx, app.ID, "pad.wav", bytes.NewReader(big), int64(len(big)), time.Time{}, "", "", func(d int64) { last = d })
	if err != nil || last != int64(len(big)) {
		t.Fatalf("big upload: %v (progress %d)", err, last)
	}
	if got, _ := fg.Get("/MPCCloudSync/pad.wav"); !bytes.Equal(got, big) {
		t.Fatal("big upload content differs")
	}
	big[0] ^= 0xff
	if _, err := c.Upload(ctx, app.ID, "pad.wav", bytes.NewReader(big), int64(len(big)), time.Time{}, bi.ID, "stale-version", nil); !errors.Is(err, cloud.ErrPrecondition) {
		t.Fatalf("replace with a stale version: %v", err)
	}
	bi2, err := c.Upload(ctx, app.ID, "pad.wav", bytes.NewReader(big), int64(len(big)), time.Time{}, bi.ID, bi.ETag, nil)
	if err != nil || bi2.ID != bi.ID || bi2.ETag == bi.ETag {
		t.Fatalf("replace: %+v %v", bi2, err)
	}

	// a file with other content than expected isn't deleted
	if err := c.Delete(ctx, bi.ID, bi.ETag); !errors.Is(err, cloud.ErrPrecondition) {
		t.Fatalf("delete of a changed file: %v", err)
	}

	// download from an offset
	var buf bytes.Buffer
	if err := c.Download(ctx, bi.ID, 1000, &buf); err != nil || !bytes.Equal(buf.Bytes(), big[1000:]) {
		t.Fatalf("download: %v (%d bytes)", err, buf.Len())
	}

	// move and rename; a name that's taken is a conflict
	a, _ := c.ItemByPath(ctx, "/MPCCloudSync/a")
	mv, err := c.Move(ctx, it.ID, a.ID, "kick 2.wav", it.ETag)
	if err != nil || mv.ParentID != a.ID || mv.Name != "kick 2.wav" {
		t.Fatalf("move: %+v %v", mv, err)
	}
	if _, err := c.Move(ctx, bi.ID, a.ID, "kick 2.wav", ""); !errors.Is(err, cloud.ErrConflict) {
		t.Fatalf("move onto a taken name: %v", err)
	}

	// changes made elsewhere show up, deletes as Deleted
	fg.Put("/MPCCloudSync/b/snare.wav", []byte("snare"))
	if err := c.Delete(ctx, mv.ID, ""); err != nil {
		t.Fatal(err)
	}
	if fg.Exists("/MPCCloudSync/a/kick 2.wav") {
		t.Fatal("deleted file still there")
	}
	ch, err := c.Delta(ctx, cursor)
	if err != nil || ch.Next == "" || ch.Reset {
		t.Fatalf("delta: %+v %v", ch, err)
	}
	var sawSnare, sawDelete bool
	for _, x := range ch.Items {
		sawSnare = sawSnare || (x.Name == "snare.wav" && !x.Deleted)
		sawDelete = sawDelete || (x.ID == mv.ID && x.Deleted)
	}
	if !sawSnare || !sawDelete {
		t.Fatalf("delta items: snare %v delete %v", sawSnare, sawDelete)
	}
	if ch2, err := c.Delta(ctx, ch.Next); err != nil || len(ch2.Items) != 0 {
		t.Fatalf("no new changes: %+v %v", ch2, err)
	}
	if ch3, err := c.Delta(ctx, "99999"); err != nil || !ch3.Reset {
		t.Fatalf("bad cursor should reset: %+v %v", ch3, err)
	}

	// an expired access token is refreshed (Google keeps the refresh token)
	fg.Expire()
	if _, err := c.Info(ctx); err != nil {
		t.Fatalf("after expiry: %v", err)
	}
	fg.RevokeAll()
	if _, err := c.Info(ctx); !errors.Is(err, cloud.ErrAuth) {
		t.Fatalf("after revoke: %v", err)
	}
}

// Someone added a file to a folder in Google Drive. Cloud Sync can't see it, and the folder isn't deleted with it.
func TestDeleteFolderInUse(t *testing.T) {
	fg, c := signedIn(t)
	ctx := context.Background()
	root, err := c.RootItem(ctx)
	if err != nil {
		t.Fatal(err)
	}
	kit, err := c.Mkdir(ctx, root.ID, "Kit")
	if err != nil {
		t.Fatal(err)
	}
	fg.PutUnseen("/Kit/Mine.wav", []byte("mine"))
	if err := c.Delete(ctx, kit.ID, ""); !errors.Is(err, cloud.ErrPrecondition) {
		t.Fatalf("delete of a folder with someone's file in it: %v", err)
	}
	if !fg.Exists("/Kit/Mine.wav") {
		t.Fatal("someone's file is gone")
	}
}

func TestDeclined(t *testing.T) {
	fg := fakegdrive.New()
	fg.Declined = true
	fg.Start()
	defer fg.Close()
	cfg := msauth.Google("client", "secret", msauth.GoogleScopes)
	cfg.DeviceURL, cfg.TokenURL = fg.URL()+"/device/code", fg.URL()+"/token"
	dc, err := cfg.Start(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cfg.Wait(context.Background(), dc); !errors.Is(err, msauth.ErrDeclined) {
		t.Fatalf("declined: %v", err)
	}
}

// A Drive upload cut off part way carries on where it stopped, even after a restart, instead of starting over. One
// for an older version of the file is cancelled, and the newer version uploads in full.
func TestCutOffUploadsCarryOn(t *testing.T) {
	fg, c := signedIn(t)
	c.SmallUpload, c.Chunk = 1000, 256<<10
	ctx := context.Background()
	root, err := c.RootItem(ctx)
	if err != nil {
		t.Fatal(err)
	}
	dir, err := c.Mkdir(ctx, root.ID, "MPCCloudSync")
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "uploads.json")
	c.Uploads = &cloud.Uploads{File: file}
	data := bytes.Repeat([]byte("x"), 4*256<<10+100)
	mt := time.Now().Add(-time.Hour).Truncate(time.Second)

	cut := func(name string) {
		t.Helper()
		cctx, cancel := context.WithCancel(ctx)
		defer cancel()
		if _, err := c.Upload(cctx, dir.ID, name, bytes.NewReader(data), int64(len(data)), mt, "", "", func(n int64) {
			if n >= 2*256<<10 {
				cancel()
			}
		}); err == nil {
			t.Fatal("the upload wasn't cut off")
		}
	}
	cut("cut.wav")
	sent := fg.Received()
	if fg.Sessions() != 1 || c.Uploads.Len() != 1 || sent != 2*256<<10 {
		t.Fatalf("after the cut: %d uploads open, %d kept, %d bytes sent", fg.Sessions(), c.Uploads.Len(), sent)
	}

	// a restart: the kept uploads are read back from the file
	c.Uploads = &cloud.Uploads{File: file}
	var first int64 = -1
	if _, err := c.Upload(ctx, dir.ID, "cut.wav", bytes.NewReader(data), int64(len(data)), mt, "", "", func(n int64) {
		if first < 0 {
			first = n
		}
	}); err != nil {
		t.Fatalf("carrying on: %v", err)
	}
	if b, ok := fg.Get("/MPCCloudSync/cut.wav"); !ok || !bytes.Equal(b, data) {
		t.Fatal("the file in Drive isn't complete")
	}
	if got := fg.Received(); got != int64(len(data)) {
		t.Fatalf("%d bytes sent in all for a %d-byte file; part of it was sent again", got, len(data))
	}
	if first != sent {
		t.Fatalf("progress started at %d, not where the upload stopped (%d)", first, sent)
	}
	if _, err := os.Stat(file); fg.Sessions() != 0 || c.Uploads.Len() != 0 || !os.IsNotExist(err) {
		t.Fatal("the finished upload is still kept")
	}

	// the file changed while its upload was cut off
	cut("two.wav")
	newer := bytes.Repeat([]byte("y"), 3*256<<10)
	if _, err := c.Upload(ctx, dir.ID, "two.wav", bytes.NewReader(newer), int64(len(newer)), mt.Add(time.Minute), "", "", nil); err != nil {
		t.Fatalf("uploading the newer version: %v", err)
	}
	if b, _ := fg.Get("/MPCCloudSync/two.wav"); !bytes.Equal(b, newer) || fg.Sessions() != 0 {
		t.Fatalf("newer version not uploaded cleanly (%d uploads left open)", fg.Sessions())
	}

	// the file was deleted while it uploaded: nothing is kept
	sent = fg.Received()
	cctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	if _, err := c.Upload(cctx, dir.ID, "three.wav", bytes.NewReader(data), int64(len(data)), mt, "", "", func(int64) {
		cancel(cloud.ErrUnwanted)
	}); err == nil {
		t.Fatal("the upload wasn't stopped")
	}
	if n := fg.Received() - sent; fg.Sessions() != 0 || c.Uploads.Len() != 0 || n != 256<<10 {
		t.Fatalf("after a delete: %d uploads open, %d kept, %d bytes sent", fg.Sessions(), c.Uploads.Len(), n)
	}
}
