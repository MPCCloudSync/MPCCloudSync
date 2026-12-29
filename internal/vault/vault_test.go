package vault

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"mpccloudsync.com/cloudsync/internal/cloud"
	"mpccloudsync.com/cloudsync/internal/fakegraph"
	"mpccloudsync.com/cloudsync/internal/msauth"
	"mpccloudsync.com/cloudsync/internal/onedrive"
	"mpccloudsync.com/cloudsync/internal/qxhash"
)

type rig struct {
	t      *testing.T
	fg     *fakegraph.Server
	prov   *onedrive.Client
	cursor string
	evMu   sync.Mutex
	events []Event
}

func newRig(t *testing.T) *rig {
	fg := fakegraph.New()
	fg.Start()
	t.Cleanup(fg.Close)
	cfg := &msauth.Config{ClientID: "c", Authority: fg.URL()}
	dc, err := cfg.Start(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	dc.Interval = time.Millisecond
	tok, err := cfg.Wait(context.Background(), dc)
	if err != nil {
		t.Fatal(err)
	}
	c := onedrive.New(msauth.NewSource(cfg, tok, nil))
	c.Graph = fg.URL() + "/v1.0"
	c.SmallUpload = 64
	c.Chunk = 32
	c.Sleep = func(context.Context, time.Duration) error { return nil }
	return &rig{t: t, fg: fg, prov: c}
}

func (g *rig) root(kind Kind, remote, local string) *Root {
	g.t.Helper()
	store := g.t.TempDir()
	spec := Spec{ID: "r1", Kind: kind, Account: "a", Label: "Test", RemotePath: remote, StoreDir: store, LocalPath: local, FreeUpDays: 30}
	r, err := Open(spec, Env{
		Provider:    func() (cloud.Provider, error) { return g.prov, nil },
		Emit:        func(e Event) { g.evMu.Lock(); g.events = append(g.events, e); g.evMu.Unlock() },
		QuietPeriod: time.Millisecond,
	})
	if err != nil {
		g.t.Fatal(err)
	}
	if g.cursor == "" {
		g.cursor, err = g.prov.LatestCursor(context.Background())
		if err != nil {
			g.t.Fatal(err)
		}
	}
	return r
}

// sync pulls the change feed into r, then pushes r's changes (twice, so follow-ups run).
func (g *rig) sync(r *Root) {
	g.t.Helper()
	ctx := context.Background()
	for i := 0; i < 2; i++ {
		asked := time.Now()
		ch, err := g.prov.Delta(ctx, g.cursor)
		if err != nil {
			g.t.Fatal(err)
		}
		g.cursor = ch.Next
		r.ApplyChanges(ch.Items, asked)
		time.Sleep(5 * time.Millisecond)
		if err := r.Push(ctx); err != nil {
			g.t.Fatal(err)
		}
	}
}

func remoteList(fg *fakegraph.Server, under string) []string {
	var out []string
	for _, p := range fg.List() {
		if strings.HasPrefix(p, under+"/") && p != under+"/" {
			out = append(out, strings.TrimPrefix(p, under+"/"))
		}
	}
	sort.Strings(out)
	return out
}

func eq(t *testing.T, got, want []string) {
	t.Helper()
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("\ngot  %q\nwant %q", got, want)
	}
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func ridOf(r *Root, p string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if e := r.ix.get(p); e != nil {
		return e.RID
	}
	return ""
}

func needFUSE(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("FUSE tests need root")
	}
	if _, err := os.Stat("/dev/fuse"); err != nil {
		t.Skip("no /dev/fuse")
	}
}

func mount(t *testing.T, r *Root) string {
	t.Helper()
	dir := t.TempDir()
	srv, err := r.Mount(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Unmount() })
	return dir
}

// closed waits until Cloud Sync knows that every file is closed. On the mounted folder, Linux says so a moment after the
// program's close returns, and until then a file rightly waits.
func closed(t *testing.T, r *Root) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
		r.mu.Lock()
		n := len(r.writers)
		r.mu.Unlock()
		if n == 0 {
			return
		}
		if time.Now().After(end) {
			t.Fatalf("%d files are still open", n)
		}
	}
}

// A file changes in the cloud while a program on the MPC is still writing it. The MPC's version is kept as a conflict
// copy right away, nothing uploads until the program closes it, and what it writes meanwhile isn't lost.
func TestConflictWhileOpen(t *testing.T) {
	g := newRig(t)
	g.fg.Put("/Samples/kick.wav", []byte("KICK"))
	r := g.root(KindCloud, "/Samples", "")
	if err := r.Relist(context.Background()); err != nil {
		t.Fatal(err)
	}
	h, err := r.OpenFile(context.Background(), "kick.wav", os.O_WRONLY|os.O_TRUNC)
	if err != nil {
		t.Fatal(err)
	}
	write := func(s string) {
		t.Helper()
		if _, err := h.F.Write([]byte(s)); err != nil {
			t.Fatal(err)
		}
		h.Wrote()
	}
	write("KICK-")
	g.fg.Put("/Samples/kick.wav", []byte("KICK-CLOUD"))
	g.sync(r)
	eq(t, remoteList(g.fg, "/Samples"), []string{"kick.wav"})
	write("MPC")
	g.sync(r)
	eq(t, remoteList(g.fg, "/Samples"), []string{"kick.wav"})
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond) // the quiet period
	g.sync(r)
	list := remoteList(g.fg, "/Samples")
	if len(list) != 2 || !strings.Contains(list[0], "kick (MPC conflict ") {
		t.Fatalf("conflict copies: %q", list)
	}
	if b, _ := g.fg.Get("/Samples/" + list[0]); string(b) != "KICK-MPC" {
		t.Fatalf("MPC's version: %q", b)
	}
	if b, _ := g.fg.Get("/Samples/kick.wav"); string(b) != "KICK-CLOUD" {
		t.Fatalf("cloud's version: %q", b)
	}
}

func TestCloudRootThroughFUSE(t *testing.T) {
	needFUSE(t)
	g := newRig(t)
	g.fg.Put("/Samples/Drums/kick.wav", []byte("KICK"))
	g.fg.Put("/Samples/Drums/snare.wav", []byte("SNARE"))
	g.fg.Put("/Samples/Keys/rhodes.wav", bytes.Repeat([]byte("R"), 200))
	r := g.root(KindCloud, "/Samples", "")
	if err := r.Relist(context.Background()); err != nil {
		t.Fatal(err)
	}
	dir := mount(t, r)

	// listed but not downloaded
	ents, err := os.ReadDir(filepath.Join(dir, "Drums"))
	if err != nil || len(ents) != 2 {
		t.Fatalf("readdir: %v %v", ents, err)
	}
	fi, _ := os.Stat(filepath.Join(dir, "Keys", "rhodes.wav"))
	if fi == nil || fi.Size() != 200 {
		t.Fatalf("size from the index: %v", fi)
	}
	if st := r.Status(); st.LocalFiles != 0 || st.CloudOnly != 3 {
		t.Fatalf("before open: %+v", st)
	}
	// opening downloads
	if got := readFile(t, filepath.Join(dir, "Drums", "kick.wav")); got != "KICK" {
		t.Fatalf("content %q", got)
	}
	if st := r.Status(); st.LocalFiles != 1 {
		t.Fatalf("after open: %+v", st)
	}
	// big file through ranged download path
	if got := readFile(t, filepath.Join(dir, "Keys", "rhodes.wav")); len(got) != 200 {
		t.Fatalf("rhodes %d", len(got))
	}

	// a new file saved by MPC is uploaded
	if err := os.WriteFile(filepath.Join(dir, "Drums", "hat.wav"), []byte("HAT"), 0o644); err != nil {
		t.Fatal(err)
	}
	os.Mkdir(filepath.Join(dir, "Loops"), 0o755)
	os.WriteFile(filepath.Join(dir, "Loops", "loop1.wav"), bytes.Repeat([]byte("L"), 100), 0o644)
	closed(t, r)
	g.sync(r)
	if b, ok := g.fg.Get("/Samples/Drums/hat.wav"); !ok || string(b) != "HAT" {
		t.Fatalf("hat not uploaded: %q", b)
	}
	if b, _ := g.fg.Get("/Samples/Loops/loop1.wav"); len(b) != 100 {
		t.Fatal("loop not uploaded through a session")
	}

	// editing an existing file replaces it in place (same cloud item)
	kickID := ridOf(r, "Drums/kick.wav")
	os.WriteFile(filepath.Join(dir, "Drums", "kick.wav"), []byte("KICK2"), 0o644)
	closed(t, r)
	g.sync(r)
	if b, _ := g.fg.Get("/Samples/Drums/kick.wav"); string(b) != "KICK2" {
		t.Fatalf("edit not uploaded: %q", b)
	}
	if ridOf(r, "Drums/kick.wav") != kickID {
		t.Fatal("edit made a new cloud item")
	}

	// the save-to-temp-then-rename pattern keeps the identity
	tmp := filepath.Join(dir, "Drums", "snare.wav.tmp")
	os.WriteFile(tmp, []byte("SNARE2"), 0o644)
	snareID := ridOf(r, "Drums/snare.wav")
	if err := os.Rename(tmp, filepath.Join(dir, "Drums", "snare.wav")); err != nil {
		t.Fatal(err)
	}
	closed(t, r)
	g.sync(r)
	if b, _ := g.fg.Get("/Samples/Drums/snare.wav"); string(b) != "SNARE2" {
		t.Fatalf("atomic save not uploaded: %q", b)
	}
	if ridOf(r, "Drums/snare.wav") != snareID {
		t.Fatal("atomic save lost the cloud identity")
	}

	// rename and delete
	os.Rename(filepath.Join(dir, "Drums", "hat.wav"), filepath.Join(dir, "Loops", "hat moved.wav"))
	os.Remove(filepath.Join(dir, "Keys", "rhodes.wav"))
	closed(t, r)
	g.sync(r)
	eq(t, remoteList(g.fg, "/Samples"), []string{"Drums/", "Drums/kick.wav", "Drums/snare.wav", "Keys/", "Loops/", "Loops/hat moved.wav", "Loops/loop1.wav"})

	// changed in the cloud: the old local copy goes, the next open gets the new one
	g.fg.Put("/Samples/Drums/kick.wav", []byte("KICK-FROM-PHONE"))
	closed(t, r)
	g.sync(r)
	if got := readFile(t, filepath.Join(dir, "Drums", "kick.wav")); got != "KICK-FROM-PHONE" {
		t.Fatalf("remote change: %q", got)
	}
	// new in the cloud shows up
	g.fg.Put("/Samples/Keys/organ.wav", []byte("ORGAN"))
	closed(t, r)
	g.sync(r)
	time.Sleep(1100 * time.Millisecond) // the kernel's entry cache
	if got := readFile(t, filepath.Join(dir, "Keys", "organ.wav")); got != "ORGAN" {
		t.Fatalf("new remote file: %q", got)
	}

	// changed on both sides: both kept
	os.WriteFile(filepath.Join(dir, "Drums", "kick.wav"), []byte("KICK-MPC"), 0o644)
	g.fg.Put("/Samples/Drums/kick.wav", []byte("KICK-CLOUD"))
	closed(t, r)
	g.sync(r)
	list := remoteList(g.fg, "/Samples/Drums")
	if len(list) != 3 || !strings.Contains(list[0], "kick (MPC conflict ") {
		t.Fatalf("conflict copies: %q", list)
	}
	var conflict string
	for _, p := range list {
		if strings.Contains(p, "conflict") {
			conflict = p
		}
	}
	if b, _ := g.fg.Get("/Samples/Drums/" + conflict); string(b) != "KICK-MPC" {
		t.Fatalf("MPC's version: %q", b)
	}
	time.Sleep(1100 * time.Millisecond)
	if got := readFile(t, filepath.Join(dir, "Drums", "kick.wav")); got != "KICK-CLOUD" {
		t.Fatalf("cloud's version at the path: %q", got)
	}

	// free up: old files leave the MPC but stay listed; opening brings them back
	time.Sleep(200 * time.Millisecond) // FUSE releases arrive after close() returns
	r.mu.Lock()
	for p, e := range r.ix.Entries {
		e.Access = time.Now().Add(-40 * 24 * time.Hour)
		if e.Local && !e.Dir {
			os.Chtimes(r.local(p), e.Access, e.Access)
			r.noteLocalStat(p, e)
		}
	}
	r.mu.Unlock()
	freed := r.FreeUp(false)
	if freed == 0 {
		t.Fatal("nothing freed")
	}
	if st := r.Status(); st.LocalFiles != 0 {
		t.Fatalf("after free-up: %+v", st)
	}
	if got := readFile(t, filepath.Join(dir, "Loops", "loop1.wav")); len(got) != 100 {
		t.Fatal("freed file didn't come back")
	}
	// the index survives a restart
	if err := r.Save(); err != nil {
		t.Fatal(err)
	}
	ix, err := loadIndex(filepath.Join(r.Spec.StoreDir, "index.json"))
	if err != nil || ix.get("Loops/loop1.wav") == nil || ix.RootRID == "" {
		t.Fatalf("reload: %v", err)
	}
}

func TestBackupRoot(t *testing.T) {
	g := newRig(t)
	local := t.TempDir()
	os.MkdirAll(filepath.Join(local, "Song A"), 0o755)
	os.WriteFile(filepath.Join(local, "Song A", "Song A.xpj"), []byte("project"), 0o644)
	os.WriteFile(filepath.Join(local, "Song A", "vox.wav"), bytes.Repeat([]byte("v"), 150), 0o644)
	os.WriteFile(filepath.Join(local, ".hidden"), []byte("x"), 0o644)
	r := g.root(KindBackup, "/MPCCloudSync/Live III/Projects", local)
	if err := r.Scan(); err != nil {
		t.Fatal(err)
	}
	g.sync(r)
	eq(t, remoteList(g.fg, "/MPCCloudSync/Live III/Projects"), []string{"Song A/", "Song A/Song A.xpj", "Song A/vox.wav"})

	// changed locally: uploaded again
	time.Sleep(10 * time.Millisecond)
	os.WriteFile(filepath.Join(local, "Song A", "Song A.xpj"), []byte("project v2"), 0o644)
	r.Scan()
	g.sync(r)
	if b, _ := g.fg.Get("/MPCCloudSync/Live III/Projects/Song A/Song A.xpj"); string(b) != "project v2" {
		t.Fatalf("v2: %q", b)
	}
	// deleted locally: kept in the cloud (mirror deletes off)
	os.Remove(filepath.Join(local, "Song A", "vox.wav"))
	r.Scan()
	g.sync(r)
	if !g.fg.Exists("/MPCCloudSync/Live III/Projects/Song A/vox.wav") {
		t.Fatal("backup deleted a cloud copy")
	}
	// deleted in the cloud: uploaded again from the MPC
	g.fg.Remove("/MPCCloudSync/Live III/Projects/Song A/Song A.xpj")
	g.sync(r)
	g.sync(r)
	if b, _ := g.fg.Get("/MPCCloudSync/Live III/Projects/Song A/Song A.xpj"); string(b) != "project v2" {
		t.Fatalf("not restored: %q", b)
	}
	// the local folder was never touched by the cloud side
	if got := readFile(t, filepath.Join(local, "Song A", "Song A.xpj")); got != "project v2" {
		t.Fatal(got)
	}
}

func TestCloudBackedAdoptAndFreeUp(t *testing.T) {
	g := newRig(t)
	r := g.root(KindCloudBacked, "/MPCCloudSync/Live III/Projects", "")
	// the working folder's files, moved into the store
	os.MkdirAll(filepath.Join(r.FilesDir(), "Beat"), 0o755)
	os.WriteFile(filepath.Join(r.FilesDir(), "Beat", "Beat.xpj"), []byte("beat"), 0o644)
	os.WriteFile(filepath.Join(r.FilesDir(), "Beat", "808.wav"), bytes.Repeat([]byte("8"), 90), 0o644)
	if err := r.Relist(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := r.Adopt(); err != nil {
		t.Fatal(err)
	}
	g.sync(r)
	eq(t, remoteList(g.fg, "/MPCCloudSync/Live III/Projects"), []string{"Beat/", "Beat/808.wav", "Beat/Beat.xpj"})
	if st := r.Status(); st.Pending != 0 || st.LocalFiles != 2 {
		t.Fatalf("%+v", st)
	}
	// nothing is freed while it is recent
	if r.FreeUp(false) != 0 {
		t.Fatal("freed recent files")
	}
	if r.FreeUp(true) == 0 {
		t.Fatal("free up now did nothing")
	}
	if _, err := os.Stat(filepath.Join(r.FilesDir(), "Beat", "808.wav")); !os.IsNotExist(err) {
		t.Fatal("local copy still there")
	}
	if err := r.Fetch(context.Background(), "Beat/808.wav"); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, filepath.Join(r.FilesDir(), "Beat", "808.wav")); len(got) != 90 {
		t.Fatal("fetch")
	}
	// a file the same in both places is adopted, not duplicated
	r2 := g.root(KindCloudBacked, "/MPCCloudSync/Live III/Projects", "")
	os.MkdirAll(filepath.Join(r2.FilesDir(), "Beat"), 0o755)
	os.WriteFile(filepath.Join(r2.FilesDir(), "Beat", "Beat.xpj"), []byte("beat"), 0o644)
	r2.Adopt()
	if err := r2.Relist(context.Background()); err != nil {
		t.Fatal(err)
	}
	if e := r2.ix.get("Beat/Beat.xpj"); e == nil || e.Dirty || e.RID == "" {
		t.Fatalf("not adopted: %+v", e)
	}
}

func TestPendingSurvivesOffline(t *testing.T) {
	g := newRig(t)
	r := g.root(KindCloud, "/X", "")
	if err := r.Relist(context.Background()); err != nil {
		t.Fatal(err)
	}
	h, err := r.Create("a.wav", os.O_WRONLY)
	if err != nil {
		t.Fatal(err)
	}
	h.F.Write([]byte("abc"))
	h.Wrote()
	h.Close()
	g.fg.FailNext["/v1.0/me/drive/items/"] = 503
	g.prov.Retries = 1
	time.Sleep(5 * time.Millisecond)
	err = r.Push(context.Background())
	if err == nil {
		// the retry inside the client may already have succeeded
		if !g.fg.Exists("/X/a.wav") {
			t.Fatal("neither error nor upload")
		}
		return
	}
	if !cloud.Temporary(err) {
		t.Fatalf("want temporary, got %v", err)
	}
	if err := r.Push(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !g.fg.Exists("/X/a.wav") {
		t.Fatal("not uploaded after recovery")
	}
}

// slowList holds Children calls until released, so a test can finish an upload in the middle of a listing.
type slowList struct {
	cloud.Provider
	hold    chan struct{}
	entered chan struct{}
}

func (s *slowList) Children(ctx context.Context, id string) ([]cloud.Item, error) {
	kids, err := s.Provider.Children(ctx, id)
	select {
	case s.entered <- struct{}{}:
	default:
	}
	<-s.hold
	return kids, err
}

// An upload that finishes while the folder is being listed must not look "deleted in the cloud" afterwards.
func TestUploadDuringRelistKeepsLocal(t *testing.T) {
	g := newRig(t)
	r := g.root(KindCloudBacked, "/P", "")
	if err := r.Relist(context.Background()); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(r.FilesDir(), "song.xpj"), []byte("song"), 0o644)
	r.Adopt()
	sl := &slowList{Provider: g.prov, hold: make(chan struct{}), entered: make(chan struct{}, 1)}
	r.env.Provider = func() (cloud.Provider, error) { return sl, nil }
	done := make(chan error)
	go func() { done <- r.Relist(context.Background()) }()
	<-sl.entered // the walk has read the (still empty) folder
	r.env.Provider = func() (cloud.Provider, error) { return g.prov, nil }
	time.Sleep(5 * time.Millisecond)
	if err := r.Push(context.Background()); err != nil {
		t.Fatal(err)
	}
	close(sl.hold)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	e := r.ix.get("song.xpj")
	r.mu.Unlock()
	if e == nil || !e.Local {
		t.Fatalf("the uploaded file lost its local copy: %+v", e)
	}
	if _, err := os.Stat(filepath.Join(r.FilesDir(), "song.xpj")); err != nil {
		t.Fatal("local file deleted")
	}
}

// busyProv counts how many uploads run at once.
type busyProv struct {
	cloud.Provider
	mu        sync.Mutex
	now, most int
}

func (b *busyProv) Upload(ctx context.Context, parentID, name string, r io.ReaderAt, size int64, modTime time.Time, existingID, ifMatch string, progress func(done int64)) (cloud.Item, error) {
	b.mu.Lock()
	b.now++
	b.most = max(b.most, b.now)
	b.mu.Unlock()
	time.Sleep(20 * time.Millisecond) // the cloud's round trip
	it, err := b.Provider.Upload(ctx, parentID, name, r, size, modTime, existingID, ifMatch, progress)
	b.mu.Lock()
	b.now--
	b.mu.Unlock()
	return it, err
}

// A folder of many small files uploads several at a time, and every file arrives once, in its own folder.
func TestManySmallFilesUploadTogether(t *testing.T) {
	g := newRig(t)
	busy := &busyProv{Provider: g.prov}
	local := t.TempDir()
	var want []string
	for d := 0; d < 3; d++ {
		dir := fmt.Sprintf("Song %d", d)
		os.MkdirAll(filepath.Join(local, dir, "Samples"), 0o755)
		want = append(want, dir+"/", dir+"/Samples/")
		for i := 0; i < 10; i++ {
			name := fmt.Sprintf("%s/Samples/hit %02d.wav", dir, i)
			os.WriteFile(filepath.Join(local, name), []byte(name), 0o644)
			want = append(want, name)
		}
	}
	r := g.root(KindBackup, "/MPCCloudSync/One/Projects", local)
	r.env.Provider = func() (cloud.Provider, error) { return busy, nil }
	if err := r.Scan(); err != nil {
		t.Fatal(err)
	}
	g.sync(r)
	sort.Strings(want)
	eq(t, remoteList(g.fg, "/MPCCloudSync/One/Projects"), want)
	if busy.most < 2 || busy.most > PushWorkers {
		t.Fatalf("%d uploads at once (want 2..%d)", busy.most, PushWorkers)
	}
	puts := 0
	for _, q := range g.fg.Requests {
		if strings.HasPrefix(q, "PUT ") && strings.Contains(q, "hit") {
			puts++
		}
	}
	if puts != 30 {
		t.Fatalf("%d uploads for 30 files", puts)
	}
	if st := r.Status(); st.Pending != 0 || len(st.Transfers) != 0 {
		t.Fatalf("after: %+v", st)
	}
}

// reopen opens r's folder again, as after a restart.
func (g *rig) reopen(r *Root) *Root {
	g.t.Helper()
	r2, err := Open(r.Spec, Env{
		Provider:    func() (cloud.Provider, error) { return g.prov, nil },
		Emit:        func(e Event) { g.evMu.Lock(); g.events = append(g.events, e); g.evMu.Unlock() },
		QuietPeriod: time.Millisecond,
	})
	if err != nil {
		g.t.Fatal(err)
	}
	return r2
}

func puts(fg *fakegraph.Server) int {
	n := 0
	for _, q := range fg.Requests {
		if strings.HasPrefix(q, "PUT ") || strings.HasPrefix(q, "POST ") && strings.Contains(q, "createUploadSession") {
			n++
		}
	}
	return n
}

// A cut-off index (what two saves at once could leave) doesn't lose the folder: it is rebuilt from the files on the
// MPC and the cloud listing. Files already in the cloud are matched, not uploaded again; one that never made it is.
func TestDamagedIndexIsRebuilt(t *testing.T) {
	g := newRig(t)
	r := g.root(KindCloudBacked, "/MPCCloudSync/MPC One/Projects", "")
	os.MkdirAll(filepath.Join(r.FilesDir(), "Beat"), 0o755)
	os.WriteFile(filepath.Join(r.FilesDir(), "Beat", "Beat.xpj"), []byte("beat"), 0o644)
	os.WriteFile(filepath.Join(r.FilesDir(), "Beat", "808.wav"), bytes.Repeat([]byte("8"), 90), 0o644)
	r.Adopt()
	g.sync(r)
	if err := r.Save(); err != nil {
		t.Fatal(err)
	}
	// a file that arrived after the last save, then the index is lost
	os.WriteFile(filepath.Join(r.FilesDir(), "Beat", "new.wav"), []byte("new one"), 0o644)
	ixFile := filepath.Join(r.Spec.StoreDir, "index.json")
	os.WriteFile(ixFile, nil, 0o600)
	os.Remove(ixFile + ".bak")
	before := puts(g.fg)

	r2 := g.reopen(r)
	if !strings.Contains(r2.Recovered, "rebuilt") {
		t.Fatalf("recovered: %q", r2.Recovered)
	}
	if err := r2.Push(context.Background()); err != nil { // lists the cloud folder first, then pushes
		t.Fatal(err)
	}
	if n := puts(g.fg) - before; n != 1 {
		t.Fatalf("%d uploads after the rebuild (want 1: the new file)", n)
	}
	eq(t, remoteList(g.fg, "/MPCCloudSync/MPC One/Projects"), []string{"Beat/", "Beat/808.wav", "Beat/Beat.xpj", "Beat/new.wav"})
	if st := r2.Status(); st.Pending != 0 || st.LocalFiles != 3 {
		t.Fatalf("after: %+v", st)
	}
	if ents, ok := r2.List("Beat"); !ok || len(ents) != 3 {
		t.Fatalf("listing: %v", ents)
	}
	if m, _ := filepath.Glob(ixFile + ".damaged-*"); len(m) != 1 {
		t.Fatalf("damaged index kept aside: %v", m)
	}
	// and it saves cleanly again
	if err := r2.Save(); err != nil {
		t.Fatal(err)
	}
	if r3 := g.reopen(r2); r3.Recovered != "" {
		t.Fatalf("reopened: %q", r3.Recovered)
	}
}

// A damaged index falls back to the copy the save before kept; files that came since are added from the MPC.
func TestDamagedIndexFallsBackToCopy(t *testing.T) {
	g := newRig(t)
	r := g.root(KindCloudBacked, "/P", "")
	os.WriteFile(filepath.Join(r.FilesDir(), "a.wav"), []byte("a"), 0o644)
	r.Adopt()
	g.sync(r)
	r.Save()
	os.WriteFile(filepath.Join(r.FilesDir(), "b.wav"), []byte("b"), 0o644)
	r.Adopt()
	g.sync(r)
	r.Save() // index.json.bak now has a.wav only
	ixFile := filepath.Join(r.Spec.StoreDir, "index.json")
	os.WriteFile(ixFile, []byte(`{"entries":{`), 0o600)
	r2 := g.reopen(r)
	if !strings.Contains(r2.Recovered, "earlier copy") {
		t.Fatalf("recovered: %q", r2.Recovered)
	}
	before := puts(g.fg)
	r2.Push(context.Background())
	if n := puts(g.fg) - before; n != 0 {
		t.Fatalf("%d uploads", n)
	}
	if ents, ok := r2.List(""); !ok || len(ents) != 2 {
		t.Fatalf("listing: %v", ents)
	}
}

// Saves at the same moment (the timer, the minute tick, shutdown) never leave a damaged index.
func TestConcurrentSaves(t *testing.T) {
	g := newRig(t)
	r := g.root(KindCloudBacked, "/P", "")
	for i := 0; i < 2000; i++ {
		os.WriteFile(filepath.Join(r.FilesDir(), fmt.Sprintf("f%04d.wav", i)), []byte("x"), 0o644)
	}
	r.Adopt()
	var wg sync.WaitGroup
	for i := 0; i < 40; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r.mu.Lock()
			r.markDirty()
			r.mu.Unlock()
			r.Save()
		}()
	}
	wg.Wait()
	if _, _, err := openIndex(filepath.Join(r.Spec.StoreDir, "index.json")); err != nil {
		t.Fatal(err)
	}
	ix, err := loadIndex(filepath.Join(r.Spec.StoreDir, "index.json"))
	if err != nil || len(ix.Entries) < 2000 {
		t.Fatalf("index after concurrent saves: %v, %d entries", err, len(ix.Entries))
	}
}

// Matching a rebuilt folder's files with the cloud's reads every file; that happens without holding up the rest
// (Status is what the Cloud Sync screen draws from every frame).
func TestRelistHashesOutsideTheLock(t *testing.T) {
	g := newRig(t)
	r := g.root(KindCloudBacked, "/P", "")
	for i := 0; i < 8; i++ {
		os.WriteFile(filepath.Join(r.FilesDir(), fmt.Sprintf("s%d.wav", i)), []byte(fmt.Sprint("sound", i)), 0o644)
	}
	r.Adopt()
	g.sync(r)
	r.Save()
	os.WriteFile(filepath.Join(r.Spec.StoreDir, "index.json"), nil, 0o600)
	os.Remove(filepath.Join(r.Spec.StoreDir, "index.json.bak"))
	r2, err := Open(r.Spec, Env{
		Provider: func() (cloud.Provider, error) { return g.prov, nil },
		HashFile: func(f io.Reader) (string, error) { // a slow SD card
			time.Sleep(150 * time.Millisecond)
			h := qxhash.New()
			io.Copy(h, f)
			return qxhash.Base64(h), nil
		},
		QuietPeriod: time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error)
	go func() { done <- r2.Relist(context.Background()) }()
	time.Sleep(100 * time.Millisecond)
	worst := time.Duration(0)
	for {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
			if worst > 100*time.Millisecond {
				t.Fatalf("Status waited %v while files were hashed", worst)
			}
			if st := r2.Status(); st.Pending != 0 {
				t.Fatalf("not all matched: %+v", st)
			}
			return
		default:
		}
		t0 := time.Now()
		r2.Status()
		worst = max(worst, time.Since(t0))
		time.Sleep(10 * time.Millisecond)
	}
}

// Pause stops a big upload at once: the uploads running finish, no new ones start.
func TestPauseStopsUploading(t *testing.T) {
	g := newRig(t)
	busy := &busyProv{Provider: g.prov}
	r := g.root(KindBackup, "/P", t.TempDir())
	r.env.Provider = func() (cloud.Provider, error) { return busy, nil }
	for i := 0; i < 60; i++ {
		os.WriteFile(filepath.Join(r.Spec.LocalPath, fmt.Sprintf("s%02d.wav", i)), []byte(fmt.Sprint(i)), 0o644)
	}
	r.Scan()
	time.Sleep(5 * time.Millisecond)
	done := make(chan error)
	go func() { done <- r.Push(context.Background()) }()
	time.Sleep(60 * time.Millisecond) // a few uploads in
	r.UpdateSpec(func(s *Spec) { s.Paused = true })
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("still pushing after Pause")
	}
	st := r.Status()
	if st.State != "paused" || st.Pending == 0 || st.Pending >= 60 {
		t.Fatalf("after Pause: %+v", st)
	}
	r.UpdateSpec(func(s *Spec) { s.Paused = false })
	if err := r.Push(context.Background()); err != nil {
		t.Fatal(err)
	}
	if st := r.Status(); st.Pending != 0 {
		t.Fatalf("after Resume: %+v", st)
	}
}

// Making a folder cloud-backed (or rebuilding its file list) doesn't free up old files right away: their dates say
// when they were changed, not opened, so Free up after counts from now. Free up space now still frees them.
func TestAdoptedOldFilesStay(t *testing.T) {
	g := newRig(t)
	r := g.root(KindCloudBacked, "/P", "")
	f := filepath.Join(r.FilesDir(), "old song.xpj")
	os.WriteFile(f, []byte("from last year"), 0o644)
	old := time.Now().AddDate(-1, 0, 0)
	os.Chtimes(f, old, old)
	r.Adopt()
	g.sync(r)
	if n := r.FreeUp(false); n != 0 {
		t.Fatalf("freed %d bytes of a folder just made cloud-backed", n)
	}
	if r.FreeUp(true) == 0 {
		t.Fatal("Free up space now freed nothing")
	}
}

// A failed upload is tried again before the file is set aside as can't sync (3 pushes in a row), Try again (and
// Sync now, and a restart) clears that, and an upload whose cloud folder has gone makes the folder again.
func TestUploadFailuresRetry(t *testing.T) {
	g := newRig(t)
	r := g.root(KindCloudBacked, "/P", "")
	r.Push(context.Background()) // the cloud folder
	write := func(p, data string) {
		os.MkdirAll(filepath.Dir(filepath.Join(r.FilesDir(), p)), 0o755)
		os.WriteFile(filepath.Join(r.FilesDir(), p), []byte(data), 0o644)
		r.Adopt()
	}
	push := func() { time.Sleep(5 * time.Millisecond); r.Push(context.Background()) }

	// one "not found" (an upload session that went away): tried again next time, not set aside
	write("a.wav", "a")
	g.fg.FailNext["/v1.0/me/drive/items/"] = 404
	push()
	if st := r.Status(); st.Problems != 0 || st.Pending != 1 {
		t.Fatalf("after one failure: %+v", st)
	}
	push()
	if _, ok := g.fg.Get("/P/a.wav"); !ok {
		t.Fatal("not uploaded on the next try")
	}

	// failing 3 pushes in a row: set aside, then Try again uploads it
	write("b.wav", "b")
	for i := 0; i < 3; i++ {
		g.fg.FailNext["/v1.0/me/drive/items/"] = 404
		push()
	}
	if pf := r.ProblemFiles(5, false); len(pf) != 1 || pf[0].Path != "b.wav" || pf[0].Why != "The folder for this file is missing in the cloud." {
		t.Fatalf("problems: %+v", pf)
	}
	if n := r.RetryProblems(); n != 1 {
		t.Fatalf("retried %d", n)
	}
	push()
	if _, ok := g.fg.Get("/P/b.wav"); !ok || r.Status().Problems != 0 {
		t.Fatalf("not uploaded after Try again: %+v", r.Status())
	}

	// the cloud folder a new file goes into was deleted elsewhere: it is made again, with its files
	write("Song/old.wav", "old")
	push()
	g.fg.Remove("/P/Song")
	write("Song/new.wav", "new")
	push()
	push()
	push()
	for _, f := range []string{"/P/Song/old.wav", "/P/Song/new.wav"} {
		if _, ok := g.fg.Get(f); !ok {
			t.Fatalf("%s not in the cloud: %v", f, remoteList(g.fg, "/P"))
		}
	}
}

// A name OneDrive refuses (the ones Windows can't have either) is never renamed: the file, or a folder and
// everything in it, stays on the MPC only, marked with why; nothing is left "waiting" forever.
func TestNamesTheCloudRefuses(t *testing.T) {
	g := newRig(t)
	local := t.TempDir()
	r := g.root(KindBackup, "/P", local)
	os.MkdirAll(filepath.Join(local, "Vocals."), 0o755)
	os.WriteFile(filepath.Join(local, "Vocals.", "take 1.wav"), []byte("v"), 0o644)
	os.WriteFile(filepath.Join(local, "CON.wav"), []byte("c"), 0o644)
	os.WriteFile(filepath.Join(local, "fine.wav"), []byte("f"), 0o644)
	r.Scan()
	g.sync(r)
	eq(t, remoteList(g.fg, "/P"), []string{"fine.wav"})
	pf := r.ProblemFiles(10, false)
	if len(pf) != 2 || pf[0].Path != "CON.wav" || !strings.HasSuffix(pf[0].Why, "CON is a name Windows reserves") ||
		pf[1].Path != "Vocals." || !pf[1].Dir || !strings.HasSuffix(pf[1].Why, "it ends with a period") {
		t.Fatalf("problems: %+v", pf)
	}
	if st := r.Status(); st.Pending != 0 || st.Problems != 2 {
		t.Fatalf("status: %+v", st)
	}
	if _, err := os.Stat(filepath.Join(local, "Vocals.", "take 1.wav")); err != nil {
		t.Fatal("renamed or moved on the MPC")
	}
	if r.RetryProblems() != 0 {
		t.Fatal("Try again cleared a name problem")
	}
}

// Leave on the MPC only: a file that can't sync stops being tried and warned about (the folder is up to date), is
// never freed up (it is only on the MPC), stays left after a restart, Try again doesn't touch it, and Sync it again
// uploads it. A name problem can be left too, and comes back as a problem when synced again.
func TestLeaveOnMPC(t *testing.T) {
	g := newRig(t)
	r := g.root(KindCloudBacked, "/P", "")
	r.Push(context.Background())
	f := filepath.Join(r.FilesDir(), "b.wav")
	os.WriteFile(f, []byte("b"), 0o644)
	r.Adopt()
	for i := 0; i < 3; i++ {
		g.fg.FailNext["/v1.0/me/drive/items/"] = 404
		time.Sleep(5 * time.Millisecond)
		r.Push(context.Background())
	}
	if st := r.Status(); st.Problems != 1 {
		t.Fatalf("not set aside: %+v", st)
	}
	if n := r.LeaveOnMPC("b.wav"); n != 1 {
		t.Fatalf("left %d", n)
	}
	if st := r.Status(); st.Problems != 0 || st.Left != 1 || st.Pending != 0 {
		t.Fatalf("after leaving: %+v", st)
	}
	if pf := r.ProblemFiles(5, false); len(pf) != 0 {
		t.Fatalf("still a problem: %+v", pf)
	}
	if lf := r.ProblemFiles(5, true); len(lf) != 1 || lf[0].Path != "b.wav" || !lf[0].Left {
		t.Fatalf("left list: %+v", lf)
	}
	if r.RetryProblems() != 0 {
		t.Fatal("Try again took back a left file")
	}
	r.Push(context.Background())
	if _, ok := g.fg.Get("/P/b.wav"); ok {
		t.Fatal("a left file was uploaded")
	}
	old := time.Now().AddDate(-2, 0, 0)
	os.Chtimes(f, old, old)
	r.FreeUp(true)
	if _, err := os.Stat(f); err != nil {
		t.Fatal("Free up space now removed a file that is only on the MPC")
	}
	// it stays left after a restart
	r.Save()
	r2 := g.reopen(r)
	if st := r2.Status(); st.Left != 1 || st.Problems != 0 {
		t.Fatalf("after a restart: %+v", st)
	}
	if n := r2.SyncAgain(); n != 1 {
		t.Fatalf("synced again %d", n)
	}
	r2.Push(context.Background()) // after a restart, a waiting file has its quiet period first
	time.Sleep(5 * time.Millisecond)
	r2.Push(context.Background())
	if _, ok := g.fg.Get("/P/b.wav"); !ok || r2.Status().Left != 0 {
		t.Fatalf("not uploaded after Sync it again: %+v", r2.Status())
	}

	// a name problem
	os.WriteFile(filepath.Join(r2.FilesDir(), "CON.wav"), []byte("c"), 0o644)
	r2.Adopt()
	time.Sleep(5 * time.Millisecond)
	r2.Push(context.Background())
	if r2.Status().Problems != 1 || r2.LeaveOnMPC() != 1 || r2.Status().Problems != 0 {
		t.Fatalf("leaving a name problem: %+v", r2.Status())
	}
	r2.SyncAgain("CON.wav")
	r2.Push(context.Background())
	if st := r2.Status(); st.Problems != 1 || st.Left != 0 {
		t.Fatalf("the name problem after Sync it again: %+v", st)
	}
}

// A left file that is changed on the MPC stays left: the change isn't uploaded, and the folder doesn't warn.
func TestLeftFileChangedStaysLeft(t *testing.T) {
	g := newRig(t)
	local := t.TempDir()
	r := g.root(KindBackup, "/P", local)
	g.sync(r)
	f := filepath.Join(local, "b.wav")
	os.WriteFile(f, []byte("b"), 0o644)
	r.Scan()
	for i := 0; i < 3; i++ {
		g.fg.FailNext["/v1.0/me/drive/items/"] = 404
		time.Sleep(5 * time.Millisecond)
		r.Push(context.Background())
	}
	if r.LeaveOnMPC() != 1 {
		t.Fatalf("not left: %+v", r.Status())
	}
	later := time.Now().Add(time.Second)
	os.WriteFile(f, []byte("changed"), 0o644)
	os.Chtimes(f, later, later)
	r.Scan()
	time.Sleep(5 * time.Millisecond)
	r.Push(context.Background())
	if _, ok := g.fg.Get("/P/b.wav"); ok {
		t.Fatal("a left file was uploaded after it changed")
	}
	if st := r.Status(); st.Left != 1 || st.Problems != 0 || st.Pending != 0 {
		t.Fatalf("status: %+v", st)
	}
}

// The same for a cloud-backed folder, where saving a file through the MPC's browser clears its can't-sync mark.
func TestLeftFileSavedStaysLeft(t *testing.T) {
	g := newRig(t)
	r := g.root(KindCloudBacked, "/P", "")
	r.Push(context.Background())
	os.WriteFile(filepath.Join(r.FilesDir(), "b.wav"), []byte("b"), 0o644)
	r.Adopt()
	for i := 0; i < 3; i++ {
		g.fg.FailNext["/v1.0/me/drive/items/"] = 404
		time.Sleep(5 * time.Millisecond)
		r.Push(context.Background())
	}
	if r.LeaveOnMPC() != 1 {
		t.Fatalf("not left: %+v", r.Status())
	}
	h, err := r.OpenFile(context.Background(), "b.wav", os.O_WRONLY)
	if err != nil {
		t.Fatal(err)
	}
	h.F.Write([]byte("saved again"))
	h.Wrote()
	h.Close()
	time.Sleep(5 * time.Millisecond)
	r.Push(context.Background())
	if _, ok := g.fg.Get("/P/b.wav"); ok {
		t.Fatal("a left file was uploaded after it was saved")
	}
	if st := r.Status(); st.Left != 1 || st.Problems != 0 || st.Pending != 0 {
		t.Fatalf("status: %+v", st)
	}
	if lf := r.ProblemFiles(5, true); len(lf) != 1 || lf[0].Why != "" {
		t.Fatalf("left list: %+v", lf)
	}
}

// An upload cut off part way (Cloud Sync stopping for a restart or an update) is cancelled in OneDrive, so it doesn't
// hold the file's name. And a name OneDrive still holds for an unfinished upload (after a power cut, say) doesn't
// make the file "can't sync": it waits, is tried again later, and uploads once OneDrive lets the name go.
func TestUnfinishedUploadsDontHoldNames(t *testing.T) {
	g := newRig(t)
	r := g.root(KindCloudBacked, "/P", "")
	r.Push(context.Background())

	// stopping part way
	g.fg.SetThrottle(2 * time.Millisecond)
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(30*time.Millisecond, cancel)
	data := bytes.Repeat([]byte("x"), 4000)
	g.prov.Upload(ctx, r.ix.RootRID, "cut.wav", bytes.NewReader(data), int64(len(data)), time.Now(), "", "", nil)
	g.fg.SetThrottle(0)
	if n := g.fg.Sessions(); n != 0 {
		t.Fatalf("%d upload sessions left open after stopping", n)
	}

	// a name OneDrive still holds
	defer func(d time.Duration) { HeldRetry = d }(HeldRetry)
	HeldRetry = time.Hour
	g.fg.OpenUpload("/P", "big.wav")
	os.WriteFile(filepath.Join(r.FilesDir(), "big.wav"), data, 0o644)
	r.Adopt()
	for i := 0; i < 4; i++ {
		time.Sleep(5 * time.Millisecond)
		r.Push(context.Background())
	}
	if st := r.Status(); st.Problems != 0 || st.Pending != 1 {
		t.Fatalf("while the name is held: %+v", st)
	}
	if _, ok := g.fg.Get("/P/big.wav"); ok {
		t.Fatal("uploaded while the name was held")
	}
	held := false
	g.evMu.Lock()
	for _, e := range g.events {
		held = held || strings.Contains(e.Text, "holding this name")
	}
	g.evMu.Unlock()
	if !held {
		t.Fatal("no word in the history about the held name")
	}
	g.fg.ExpireUploads()
	r.RetryProblems() // Try again (or the wait running out)
	r.Push(context.Background())
	if b, ok := g.fg.Get("/P/big.wav"); !ok || len(b) != len(data) {
		t.Fatalf("not uploaded once the name was free: %v", r.Status())
	}
}

// Upload progress is for the whole batch: everything waiting when it began, plus files that join part way, and it
// starts over once nothing is waiting.
func TestUploadBatchProgress(t *testing.T) {
	g := newRig(t)
	local := t.TempDir()
	r := g.root(KindBackup, "/P", local)
	g.sync(r)
	for name, n := range map[string]int{"a.wav": 100, "b.wav": 200, "c.wav": 300} {
		os.WriteFile(filepath.Join(local, name), bytes.Repeat([]byte("x"), n), 0o644)
	}
	r.Scan()
	if st := r.Status(); st.BatchTotal != 600 || st.BatchDone != 0 {
		t.Fatalf("at the start: %d of %d", st.BatchDone, st.BatchTotal)
	}
	r.mu.Lock()
	a := r.ix.get("a.wav") // a.wav is up
	a.Dirty = false
	r.noteLocalStat("a.wav", a)
	r.mu.Unlock()
	if st := r.Status(); st.BatchTotal != 600 || st.BatchDone != 100 {
		t.Fatalf("after one file: %d of %d", st.BatchDone, st.BatchTotal)
	}
	os.WriteFile(filepath.Join(local, "d.wav"), bytes.Repeat([]byte("x"), 50), 0o644)
	r.Scan()
	if st := r.Status(); st.BatchTotal != 650 || st.BatchDone != 100 {
		t.Fatalf("after a file joined: %d of %d", st.BatchDone, st.BatchTotal)
	}
	g.sync(r)
	if st := r.Status(); st.BatchTotal != 0 || st.BatchDone != 0 || st.Pending != 0 {
		t.Fatalf("when done: %+v", st)
	}
}

// The screens open while a file is partly up: its progress counts from the beginning of the file.
func TestUploadProgressAlreadyUnderWay(t *testing.T) {
	g := newRig(t)
	local := t.TempDir()
	r := g.root(KindBackup, "/P", local)
	g.sync(r)
	os.WriteFile(filepath.Join(local, "a.wav"), bytes.Repeat([]byte("x"), 1000), 0o644)
	r.Scan()
	r.mu.Lock()
	r.transfers["a.wav"] = &Progress{Path: "a.wav", Up: true, Done: 900, Total: 1000}
	r.mu.Unlock()
	if st := r.Status(); st.BatchTotal != 1000 || st.BatchDone != 900 {
		t.Fatalf("%d of %d", st.BatchDone, st.BatchTotal)
	}
}

// An upload cut off part way (Cloud Sync restarting, the connection dropping) carries on where it stopped, even
// after a restart, instead of starting over under a name the unfinished upload still holds. A cut-off upload of an
// older version of the file is cancelled, so it doesn't hold the name.
func TestCutOffUploadsCarryOn(t *testing.T) {
	g := newRig(t)
	r := g.root(KindCloudBacked, "/P", "")
	r.Push(context.Background())
	file := filepath.Join(t.TempDir(), "uploads.json")
	g.prov.Uploads = &cloud.Uploads{File: file}

	cut := func(name string, data []byte, mt time.Time) {
		t.Helper()
		g.fg.SetThrottle(2 * time.Millisecond)
		ctx, cancel := context.WithCancel(context.Background())
		before := g.fg.Received()
		go func() { // once some of it has arrived, however slow this computer is
			for end := time.Now().Add(10 * time.Second); g.fg.Received() < before+320 && time.Now().Before(end); {
				time.Sleep(time.Millisecond)
			}
			cancel()
		}()
		if _, err := g.prov.Upload(ctx, r.ix.RootRID, name, bytes.NewReader(data), int64(len(data)), mt, "", "", nil); err == nil {
			t.Fatal("the upload wasn't cut off")
		}
		time.Sleep(30 * time.Millisecond) // the fragment in flight lands or is dropped
		g.fg.SetThrottle(0)
	}
	data := bytes.Repeat([]byte("x"), 4000)
	mt := time.Now().Add(-time.Hour).Truncate(time.Second)
	cut("cut.wav", data, mt)
	sent := g.fg.Received()
	if g.fg.Sessions() != 1 || g.prov.Uploads.Len() != 1 || sent == 0 || sent >= 4000 {
		t.Fatalf("after the cut: %d sessions, %d kept, %d bytes sent", g.fg.Sessions(), g.prov.Uploads.Len(), sent)
	}

	// a restart: the kept uploads are read back from the file
	g.prov.Uploads = &cloud.Uploads{File: file}
	var first int64 = -1
	if _, err := g.prov.Upload(context.Background(), r.ix.RootRID, "cut.wav", bytes.NewReader(data), 4000, mt, "", "", func(n int64) {
		if first < 0 {
			first = n
		}
	}); err != nil {
		t.Fatalf("carrying on: %v", err)
	}
	if b, ok := g.fg.Get("/P/cut.wav"); !ok || !bytes.Equal(b, data) {
		t.Fatal("the file in the cloud isn't complete")
	}
	if got := g.fg.Received(); got != 4000 {
		t.Fatalf("%d bytes sent in all; part of the file was sent again", got)
	}
	if first != sent {
		t.Fatalf("progress started at %d, not where the upload stopped (%d)", first, sent)
	}
	if _, err := os.Stat(file); g.fg.Sessions() != 0 || g.prov.Uploads.Len() != 0 || !os.IsNotExist(err) {
		t.Fatal("the finished upload is still kept")
	}

	// the file changed while its upload was cut off
	cut("two.wav", data, mt)
	newer := bytes.Repeat([]byte("y"), 3000)
	if _, err := g.prov.Upload(context.Background(), r.ix.RootRID, "two.wav", bytes.NewReader(newer), 3000, mt.Add(time.Minute), "", "", nil); err != nil {
		t.Fatalf("uploading the newer version: %v", err)
	}
	if b, _ := g.fg.Get("/P/two.wav"); !bytes.Equal(b, newer) || g.fg.Sessions() != 0 {
		t.Fatalf("newer version not uploaded cleanly (%d sessions left)", g.fg.Sessions())
	}
}

// A folder whose files are already in the cloud (added again, say) uploads nothing, and the history says so in one
// entry instead of staying silent.
func TestAlreadyInTheCloudIsInTheHistory(t *testing.T) {
	g := newRig(t)
	local := t.TempDir()
	for _, n := range []string{"a.wav", "b.wav"} {
		os.WriteFile(filepath.Join(local, n), []byte("same "+n), 0o644)
		g.fg.Put("/P/"+n, []byte("same "+n))
	}
	r := g.root(KindBackup, "/P", local)
	r.Scan()
	g.sync(r)
	var same, ups int
	g.evMu.Lock()
	for _, e := range g.events {
		switch e.Kind {
		case "same":
			same++
			if !strings.HasPrefix(e.Text, "2 files were already in the cloud") {
				t.Errorf("summary: %q", e.Text)
			}
		case "upload":
			ups++
		}
	}
	g.evMu.Unlock()
	if same != 1 || ups != 0 {
		t.Fatalf("%d summaries and %d uploads; want 1 and 0", same, ups)
	}
}
