package vault

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"mpccloudsync.com/cloudsync/internal/cloud"
)

// These tests use what Linux really reports about a Backup Folder, with files that another program has open.

const watchQuiet = 2 * time.Second

// watchRig is a Backup Folder that's watched and uploaded as in the app.
type watchRig struct {
	*rig
	r   *Root
	dir string

	mu      sync.Mutex
	uploads map[string]int
}

type countingProvider struct {
	cloud.Provider
	w *watchRig
}

func (c countingProvider) Upload(ctx context.Context, parentID, name string, f io.ReaderAt, size int64, mtime time.Time, id, etag string, progress func(int64)) (cloud.Item, error) {
	c.w.mu.Lock()
	c.w.uploads[name]++
	c.w.mu.Unlock()
	return c.Provider.Upload(ctx, parentID, name, f, size, mtime, id, etag, progress)
}

func newWatchRig(t *testing.T) *watchRig {
	w := &watchRig{rig: newRig(t), dir: t.TempDir(), uploads: map[string]int{}}
	w.r = w.root(KindBackup, "/P", w.dir)
	w.r.env.QuietPeriod = watchQuiet
	w.r.env.Provider = func() (cloud.Provider, error) { return countingProvider{w.prov, w}, nil }
	return w
}

// start begins to watch and upload.
func (w *watchRig) start() {
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); w.r.Watch(ctx, time.Hour) }()
	go func() { defer wg.Done(); w.r.Run(ctx) }()
	w.t.Cleanup(func() { cancel(); wg.Wait(); w.r.Save() })
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		w.r.mu.Lock()
		on := w.r.watching && !w.r.lastSync.IsZero()
		w.r.mu.Unlock()
		if on {
			return
		}
		if time.Now().After(end) {
			w.t.Fatal("the folder isn't watched")
		}
	}
}

// not checks that nothing was uploaded for the file, for a while.
func (w *watchRig) not(when, name string, d time.Duration) {
	w.t.Helper()
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		w.mu.Lock()
		n := w.uploads[name]
		w.mu.Unlock()
		if n != 0 {
			w.t.Fatalf("%s: uploaded", when)
		}
	}
}

// once waits until the cloud has text, and checks that it took one upload.
func (w *watchRig) once(name, remote, text string) {
	w.t.Helper()
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if b, _ := w.fg.Get("/P/" + remote); string(b) == text {
			break
		}
		if time.Now().After(end) {
			b, _ := w.fg.Get("/P/" + remote)
			w.t.Fatalf("%s: the cloud has %q, want %q", remote, b, text)
		}
	}
	time.Sleep(watchQuiet / 2)
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.uploads[name] != 1 {
		w.t.Fatalf("%s: %d uploads, want 1", remote, w.uploads[name])
	}
}

// program is another program that has a file open.
type program struct {
	t   *testing.T
	in  io.WriteCloser
	out *bufio.Reader
	cmd *exec.Cmd
}

func (w *watchRig) opens(name, how string) *program {
	return opens(w.t, filepath.Join(w.dir, name), how)
}

func opens(t *testing.T, file, how string) *program {
	t.Helper()
	p := &program{t: t}
	p.cmd = exec.Command("sh", "-c", `exec 3`+how+`"$1" || exit 1; echo open; while read -r x; do printf %s "$x" >&3; echo wrote; done`, "sh", file)
	p.in, _ = p.cmd.StdinPipe()
	out, _ := p.cmd.StdoutPipe()
	p.out = bufio.NewReader(out)
	if err := p.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.closes)
	p.answers("open\n")
	return p
}

func (p *program) answers(want string) {
	p.t.Helper()
	if s, err := p.out.ReadString('\n'); s != want {
		p.t.Fatalf("the program says %q (%v), want %q", s, err, want)
	}
}

func (p *program) writes(text string) {
	p.t.Helper()
	fmt.Fprintln(p.in, text)
	p.answers("wrote\n")
}

func (p *program) closes() {
	if p.cmd != nil {
		p.in.Close()
		p.cmd.Wait()
		p.cmd = nil
	}
}

func TestOpenForWriting(t *testing.T) {
	t.Parallel()
	f := filepath.Join(t.TempDir(), "take.wav")
	is := func(when string, want bool) {
		t.Helper()
		fi, err := os.Stat(f)
		if err != nil {
			t.Fatal(err)
		}
		id, ok := fileID(fi)
		if got := openForWriting()[id]; !ok || got != want {
			t.Fatalf("%s: open for writing %v, want %v", when, got, want)
		}
	}
	p := opens(t, f, ">>")
	is("open for writing", true)
	p.closes()
	is("closed", false)
	p = opens(t, f, "<")
	is("open for reading", false)
	p.closes()
}

func TestWatchWaitsForClose(t *testing.T) {
	t.Parallel()
	w := newWatchRig(t)
	w.start()
	p := w.opens("take.wav", ">>")
	p.writes("a")
	w.not("open", "take.wav", 2*watchQuiet+2*time.Second)
	p.writes("b")
	w.not("written again", "take.wav", 2*watchQuiet)
	p.closes()
	w.not("just closed", "take.wav", watchQuiet/2)
	w.once("take.wav", "take.wav", "ab")
}

// Cloud Sync starts while a program is already writing.
func TestWatchOpenBefore(t *testing.T) {
	t.Parallel()
	w := newWatchRig(t)
	p := w.opens("take.wav", ">>")
	p.writes("a")
	w.start()
	w.not("open from before", "take.wav", 2*watchQuiet+time.Second)
	p.writes("b")
	p.closes()
	w.not("just closed", "take.wav", watchQuiet/2)
	w.once("take.wav", "take.wav", "ab")
}

func TestWatchReopened(t *testing.T) {
	t.Parallel()
	for _, writes := range []bool{false, true} {
		t.Run(fmt.Sprintf("writes=%v", writes), func(t *testing.T) {
			t.Parallel()
			w := newWatchRig(t)
			w.start()
			p, want := w.opens("take.wav", ">>"), "a"
			p.writes("a")
			p.closes()
			time.Sleep(watchQuiet / 2)
			p = w.opens("take.wav", ">>")
			if writes {
				p.writes("b")
				want = "ab"
			}
			w.not("open again", "take.wav", 2*watchQuiet+2*time.Second)
			p.closes()
			w.not("just closed", "take.wav", watchQuiet/2)
			w.once("take.wav", "take.wav", want)
		})
	}
}

// A program that only reads the file, such as MPC playing it, holds nothing up.
func TestWatchOpenToRead(t *testing.T) {
	t.Parallel()
	w := newWatchRig(t)
	w.start()
	p := w.opens("take.wav", ">>")
	p.writes("a")
	p.closes()
	p = w.opens("take.wav", "<")
	w.once("take.wav", "take.wav", "a")
	p.closes()
}

func TestWatchNewFolder(t *testing.T) {
	t.Parallel()
	w := newWatchRig(t)
	w.start()
	if err := os.MkdirAll(filepath.Join(w.dir, "Song", "Takes"), 0o755); err != nil {
		t.Fatal(err)
	}
	p := w.opens("Song/Takes/take.wav", ">>")
	p.writes("a")
	w.not("open", "take.wav", 2*watchQuiet+3*time.Second)
	p.closes()
	w.once("take.wav", "Song/Takes/take.wav", "a")
}

// Many programs save to a new file and give it the old one's name.
func TestWatchReplaced(t *testing.T) {
	t.Parallel()
	w := newWatchRig(t)
	if err := os.WriteFile(filepath.Join(w.dir, "song.xpj"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	w.start()
	w.once("song.xpj", "song.xpj", "old")
	w.mu.Lock()
	w.uploads["song.xpj"] = 0
	w.mu.Unlock()
	p := w.opens("song.new", ">>")
	p.writes("newer")
	p.closes()
	if err := os.Rename(filepath.Join(w.dir, "song.new"), filepath.Join(w.dir, "song.xpj")); err != nil {
		t.Fatal(err)
	}
	renamed := time.Now()
	w.once("song.xpj", "song.xpj", "newer")
	if d := time.Since(renamed); d > 5*watchQuiet+2*time.Second { // the worker's own round is every 30 seconds
		t.Fatalf("uploaded %v after it was saved", d)
	}
	w.mu.Lock()
	w.uploads["song.xpj"] = 0
	w.mu.Unlock()
	p = w.opens("song.new", ">>")
	p.writes("new")
	if err := os.Rename(filepath.Join(w.dir, "song.new"), filepath.Join(w.dir, "song.xpj")); err != nil {
		t.Fatal(err)
	}
	w.not("renamed, but still open", "song.xpj", 2*watchQuiet+2*time.Second)
	p.closes()
	w.once("song.xpj", "song.xpj", "new")
	if _, ok := w.fg.Get("/P/song.new"); ok {
		t.Fatal("the temporary file was uploaded")
	}
}

// What's renamed or moved on the MPC is renamed or moved in the cloud, and isn't uploaded again.
func TestWatchMoved(t *testing.T) {
	t.Parallel()
	w := newWatchRig(t)
	at := func(p string) string { return filepath.Join(w.dir, filepath.FromSlash(p)) }
	must(t, os.MkdirAll(at("Kit/Sub"), 0o755))
	must(t, os.WriteFile(at("Kit/hat.wav"), []byte("hat"), 0o644))
	must(t, os.WriteFile(at("Kit/Sub/tom.wav"), []byte("tom"), 0o644))
	w.start()
	w.once("hat.wav", "Kit/hat.wav", "hat")
	w.once("tom.wav", "Kit/Sub/tom.wav", "tom")
	must(t, os.Rename(at("Kit"), at("Drums")))
	must(t, os.MkdirAll(at("New/Folder"), 0o755))
	time.Sleep(500 * time.Millisecond) // it's watched, but no scan has seen it yet
	must(t, os.Rename(at("Drums/Sub/tom.wav"), at("New/Folder/tom.wav")))
	w.once("hat.wav", "Drums/hat.wav", "hat")
	w.once("tom.wav", "New/Folder/tom.wav", "tom")
	time.Sleep(3 * time.Second) // the scan that follows
	w.once("hat.wav", "Drums/hat.wav", "hat")
	w.once("tom.wav", "New/Folder/tom.wav", "tom")
	for _, old := range []string{"Kit", "Drums/Sub/tom.wav"} {
		if w.fg.Exists("/P/" + old) {
			t.Errorf("%s is still in the cloud", old)
		}
	}
}

// So much happens at once that Linux drops events. One of those lost can be that a program opened and wrote a file.
func TestWatchLostEvents(t *testing.T) {
	t.Parallel()
	w := newWatchRig(t)
	w.start()
	a, _ := os.Create(filepath.Join(w.dir, "a.wav"))
	b, _ := os.Create(filepath.Join(w.dir, "b.wav"))
	w.r.mu.Lock() // the watcher can't go on, so the events pile up
	for i := 0; i < 30000; i++ {
		a.WriteAt([]byte{byte('0' + i%10)}, 0)
		b.WriteAt([]byte{byte('0' + i%10)}, 0)
	}
	p := w.opens("take.wav", ">>")
	p.writes("a")
	a.Close()
	b.Close()
	w.r.mu.Unlock()
	w.once("a.wav", "a.wav", "9")
	w.once("b.wav", "b.wav", "9")
	w.not("open", "take.wav", 2*watchQuiet+2*time.Second)
	p.closes()
	w.once("take.wav", "take.wav", "a")
}

func TestParseEvents(t *testing.T) {
	b := []byte{1, 0, 0, 0, 8, 0, 0, 0, 7, 0, 0, 0, 16, 0, 0, 0}
	b = append(b, append([]byte("take 1.wav"), 0, 0, 0, 0, 0, 0)...)
	b = append(b, 2, 0, 0, 0, 0, 0x80, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0)
	evs := parseEvents(b)
	if len(evs) != 2 || evs[0] != (watchEvent{1, 8, 7, "take 1.wav"}) || evs[1] != (watchEvent{2, 0x8000, 0, ""}) {
		t.Fatalf("%+v", evs)
	}
}
