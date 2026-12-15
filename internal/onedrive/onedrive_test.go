package onedrive

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"mpccloudsync.com/cloudsync/internal/cloud"
	"mpccloudsync.com/cloudsync/internal/fakegraph"
	"mpccloudsync.com/cloudsync/internal/msauth"
)

func signIn(t *testing.T, fg *fakegraph.Server) (*Client, *msauth.Source) {
	t.Helper()
	cfg := &msauth.Config{ClientID: "test-client", Authority: fg.URL()}
	ctx := context.Background()
	dc, err := cfg.Start(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if dc.UserCode == "" || dc.VerificationURI == "" {
		t.Fatalf("device code: %+v", dc)
	}
	dc.Interval = 10 * time.Millisecond
	tok, err := cfg.Wait(ctx, dc)
	if err != nil {
		t.Fatal(err)
	}
	var saved []msauth.Token
	src := msauth.NewSource(cfg, tok, func(t msauth.Token) { saved = append(saved, t) })
	c := New(src)
	c.Graph = fg.URL() + "/v1.0"
	c.SmallUpload = 100
	c.Chunk = 64
	c.Sleep = func(context.Context, time.Duration) error { return nil }
	return c, src
}

func TestDeviceCodePendingThenApproved(t *testing.T) {
	fg := fakegraph.New()
	fg.PendingPolls = 3
	fg.Start()
	defer fg.Close()
	c, _ := signIn(t, fg)
	info, err := c.Info(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if info.DriveType != "personal" || info.Email != "demo@example.com" {
		t.Fatalf("info %+v", info)
	}
}

func TestDeclined(t *testing.T) {
	fg := fakegraph.New()
	fg.DeclineAll = true
	fg.Start()
	defer fg.Close()
	cfg := &msauth.Config{ClientID: "x", Authority: fg.URL()}
	dc, err := cfg.Start(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	dc.Interval = time.Millisecond
	if _, err := cfg.Wait(context.Background(), dc); !errors.Is(err, msauth.ErrDeclined) {
		t.Fatalf("got %v", err)
	}
}

func TestNoClientID(t *testing.T) {
	cfg := &msauth.Config{}
	if _, err := cfg.Start(context.Background()); !errors.Is(err, msauth.ErrNoClient) {
		t.Fatalf("got %v", err)
	}
}

func TestItemsUploadsDownloadsDelta(t *testing.T) {
	fg := fakegraph.New()
	fg.Start()
	defer fg.Close()
	c, src := signIn(t, fg)
	ctx := context.Background()

	fg.Put("/Samples/Kicks/kick 1.wav", []byte("kick-one"))
	root, err := c.RootItem(ctx)
	if err != nil || !root.Root {
		t.Fatalf("root %+v %v", root, err)
	}
	cursor, err := c.LatestCursor(ctx)
	if err != nil {
		t.Fatal(err)
	}
	kicks, err := c.ItemByPath(ctx, "/Samples/Kicks")
	if err != nil || !kicks.Folder {
		t.Fatalf("kicks %+v %v", kicks, err)
	}
	kids, err := c.Children(ctx, kicks.ID)
	if err != nil || len(kids) != 1 || kids[0].Name != "kick 1.wav" || kids[0].Hash == "" {
		t.Fatalf("children %+v %v", kids, err)
	}

	// small upload, new
	mt := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	small, err := c.Upload(ctx, kicks.ID, "kick 2.wav", bytes.NewReader([]byte("two")), 3, mt, "", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !small.ModTime.Equal(mt) {
		t.Fatalf("mtime not kept: %v", small.ModTime)
	}
	// same name again without replacing: conflict
	if _, err := c.Upload(ctx, kicks.ID, "kick 2.wav", bytes.NewReader([]byte("x")), 1, time.Time{}, "", "", nil); !errors.Is(err, cloud.ErrConflict) {
		t.Fatalf("want conflict, got %v", err)
	}
	// replace with a stale etag: precondition
	if _, err := c.Upload(ctx, "", "kick 2.wav", bytes.NewReader([]byte("x")), 1, time.Time{}, small.ID, "\"stale\"", nil); !errors.Is(err, cloud.ErrPrecondition) {
		t.Fatalf("want precondition, got %v", err)
	}
	// big upload through a session, new then replace
	big := bytes.Repeat([]byte("0123456789"), 50) // 500 bytes, 8 fragments of 64
	var last int64
	bi, err := c.Upload(ctx, kicks.ID, "loop.wav", bytes.NewReader(big), int64(len(big)), mt, "", "", func(n int64) { last = n })
	if err != nil {
		t.Fatal(err)
	}
	if last != int64(len(big)) || bi.Size != int64(len(big)) {
		t.Fatalf("progress %d size %d", last, bi.Size)
	}
	got, _ := fg.Get("/Samples/Kicks/loop.wav")
	if !bytes.Equal(got, big) {
		t.Fatal("session upload content differs")
	}
	big2 := append(big, []byte("more")...)
	if _, err := c.Upload(ctx, kicks.ID, "loop.wav", bytes.NewReader(big2), int64(len(big2)), mt, bi.ID, bi.ETag, nil); err != nil {
		t.Fatal(err)
	}
	// download with resume
	var buf bytes.Buffer
	if err := c.Download(ctx, bi.ID, 10, &buf); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(buf.Bytes(), big2[10:]) {
		t.Fatal("ranged download differs")
	}
	// mkdir, move, delete
	sub, err := c.Mkdir(ctx, kicks.ID, "Old")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Mkdir(ctx, kicks.ID, "Old"); !errors.Is(err, cloud.ErrConflict) {
		t.Fatalf("mkdir twice: %v", err)
	}
	if _, err := c.Move(ctx, small.ID, sub.ID, "kick 2 old.wav", ""); err != nil {
		t.Fatal(err)
	}
	if !fg.Exists("/Samples/Kicks/Old/kick 2 old.wav") {
		t.Fatal("move did not happen")
	}
	if err := c.Delete(ctx, sub.ID, ""); err != nil {
		t.Fatal(err)
	}
	// the change feed since the cursor sees all of it
	ch, err := c.Delta(ctx, cursor)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, it := range ch.Items {
		seen[it.ID] = true
	}
	if !seen[bi.ID] || !seen[sub.ID] || !seen[small.ID] || ch.Next == "" {
		t.Fatalf("delta missing items: %d items", len(ch.Items))
	}
	// a lost cursor asks for a reset
	ch2, err := c.Delta(ctx, fg.URL()+"/v1.0/me/drive/root/delta?token=gone")
	if err != nil || !ch2.Reset {
		t.Fatalf("reset: %+v %v", ch2, err)
	}
	// throttling is retried
	fg.FailNext["/v1.0/me/drive/root"] = 429
	if _, err := c.RootItem(ctx); err != nil {
		t.Fatalf("after 429: %v", err)
	}
	// an expired token is refreshed once
	fg.Expire()
	if _, err := c.RootItem(ctx); err != nil {
		t.Fatalf("after expiry: %v", err)
	}
	if src.NeedsSignIn() != nil {
		t.Fatal("should not need sign-in")
	}
	// bad names are refused before any request
	if _, err := c.Mkdir(ctx, kicks.ID, "a:b"); !errors.Is(err, cloud.ErrBadName) {
		t.Fatalf("bad name: %v", err)
	}
}

func TestChildrenPaging(t *testing.T) {
	fg := fakegraph.New()
	fg.Start()
	defer fg.Close()
	c, _ := signIn(t, fg)
	for i := 0; i < 120; i++ {
		fg.Put("/Many/f"+string(rune('a'+i%26))+string(rune('a'+i/26))+".wav", []byte{byte(i)})
	}
	m, _ := c.ItemByPath(context.Background(), "/Many")
	kids, err := c.Children(context.Background(), m.ID)
	if err != nil || len(kids) != 120 {
		t.Fatalf("%d %v", len(kids), err)
	}
}
