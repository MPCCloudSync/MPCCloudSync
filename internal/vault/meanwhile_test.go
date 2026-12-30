package vault

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"mpccloudsync.com/cloudsync/internal/cloud"
)

// These tests are about changes made on the MPC while large files upload or download for minutes. They mustn't wait for those.

// holdProv is a cloud whose large files don't finish until release is closed. The first fails small uploads fail, for a
// reason that goes away.
type holdProv struct {
	cloud.Provider
	release chan struct{}
	mu      sync.Mutex
	large   int // under way
	fails   int
}

func (h *holdProv) hold() {
	h.mu.Lock()
	h.large++
	h.mu.Unlock()
	<-h.release
}

func (h *holdProv) Upload(ctx context.Context, parentID, name string, r io.ReaderAt, size int64, modTime time.Time, existingID, ifMatch string, progress func(int64)) (cloud.Item, error) {
	if size > smallFile {
		h.hold()
	} else {
		h.mu.Lock()
		fail := h.fails > 0
		h.fails--
		h.mu.Unlock()
		if fail {
			return cloud.Item{}, &cloud.HTTPError{Status: 503}
		}
	}
	return h.Provider.Upload(ctx, parentID, name, r, size, modTime, existingID, ifMatch, progress)
}

func (h *holdProv) Download(ctx context.Context, id string, offset int64, w io.Writer) error {
	if it, err := h.Provider.Item(ctx, id); err == nil && it.Size > smallFile {
		h.hold()
	}
	return h.Provider.Download(ctx, id, offset, w)
}

// until waits for something that must happen while the large files are held.
func (h *holdProv) until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			close(h.release)
			t.Fatalf("%s didn't happen while the large files were under way", what)
		}
	}
}

func (h *holdProv) holds(n int) func() bool {
	return func() bool { h.mu.Lock(); defer h.mu.Unlock(); return h.large == n }
}

func holding(t *testing.T, g *rig, r *Root) *holdProv {
	was := smallFile
	smallFile = 1000
	t.Cleanup(func() { smallFile = was })
	h := &holdProv{Provider: g.prov, release: make(chan struct{})}
	r.env.Provider = func() (cloud.Provider, error) { return h, nil }
	r.env.Extra = NewExtra(10)
	return h
}

// changesMeanwhile makes every kind of change, and waits for each one to arrive in the cloud.
func changesMeanwhile(t *testing.T, g *rig, m onMPC, h *holdProv) {
	t.Helper()
	is := func(p, text string) func() bool {
		return func() bool { b, ok := g.fg.Get(confRemote + "/" + p); return ok && string(b) == text }
	}
	gone := func(p string) func() bool { return func() bool { return !g.fg.Exists(confRemote + "/" + p) } }
	m.write("Song.xpj", "saved")
	h.until(t, "a save", is("Song.xpj", "saved"))
	m.write("Song.xpj", "saved again")
	h.until(t, "a second save", is("Song.xpj", "saved again"))
	m.mkdir("Kit")
	m.write("Kit/Kick.wav", "kick")
	h.until(t, "a new folder with a file", is("Kit/Kick.wav", "kick"))
	m.rename("Old.wav", "Kit/Moved.wav")
	h.until(t, "a move", is("Kit/Moved.wav", "old"))
	m.remove("Gone.wav")
	h.until(t, "a delete", gone("Gone.wav"))
}

var meanwhileFiles = map[string]string{"Old.wav": "old", "Gone.wav": "gone"}

func meanwhileWant(more map[string]string) map[string]string {
	want := map[string]string{"Song.xpj": "saved again", "Kit/": "", "Kit/Kick.wav": "kick", "Kit/Moved.wav": "old"}
	for p, text := range more {
		want[p] = text
	}
	return want
}

func TestChangesDuringLargeUploads(t *testing.T) {
	ordered(t, meanwhileFiles, func(t *testing.T, g *rig, m onMPC) {
		h, large := holding(t, g, m.r), map[string]string{}
		for i := range PushWorkers {
			p := fmt.Sprintf("Long %d.wav", i)
			large[p] = strings.Repeat(fmt.Sprint(i), 5000)
			m.write(p, large[p])
		}
		time.Sleep(5 * time.Millisecond) // the quiet period
		pushed := make(chan error)
		go func() { pushed <- m.r.Push(context.Background()) }()
		h.until(t, "the large uploads", h.holds(PushWorkers))
		changesMeanwhile(t, g, m, h)
		close(h.release)
		if err := <-pushed; err != nil {
			t.Fatal(err)
		}
		g.sync(m.r)
		g.both(m.r, meanwhileWant(large))
		noConflicts(t, m.r)
		if x := m.r.env.Extra; x.used != 0 || len(x.held) != 0 {
			t.Errorf("%d extra jobs are in use afterward", x.used)
		}
	})
}

// A save that failed for a while is tried again while the large files upload, not only after them.
func TestFailedSaveDuringLargeUploads(t *testing.T) {
	ordered(t, nil, func(t *testing.T, g *rig, m onMPC) {
		h := holding(t, g, m.r)
		h.fails = 2
		m.write("Long.wav", strings.Repeat("x", 5000))
		time.Sleep(5 * time.Millisecond)
		pushed := make(chan error)
		go func() { pushed <- m.r.Push(context.Background()) }()
		h.until(t, "the large upload", h.holds(1))
		m.write("Song.xpj", "saved")
		h.until(t, "a save that failed twice", func() bool { b, _ := g.fg.Get(confRemote + "/Song.xpj"); return string(b) == "saved" })
		close(h.release)
		if err := <-pushed; err != nil {
			t.Fatal(err)
		}
		g.both(m.r, map[string]string{"Song.xpj": "saved", "Long.wav": strings.Repeat("x", 5000)})
	})
}

func TestChangesDuringLargeDownloads(t *testing.T) {
	g := newRig(t)
	r := adopted(t, g, KindCloudBacked, meanwhileFiles)
	h, cloudFiles := holding(t, g, r), map[string]string{}
	for i := range PushWorkers {
		p := fmt.Sprintf("Long %d.wav", i)
		cloudFiles[p] = strings.Repeat(fmt.Sprint(i), 5000)
		g.fg.Put(confRemote+"/"+p, []byte(cloudFiles[p]))
	}
	if err := r.Relist(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.UpdateSpec(func(s *Spec) { s.KeepLocal = true })
	done := make(chan bool)
	go func() { done <- r.prefetch(context.Background()) }()
	h.until(t, "the large downloads", h.holds(PushWorkers))
	changesMeanwhile(t, g, onMPC{t: t, r: r}, h)
	// files that are new in the cloud don't wait either
	cloudFiles["New.wav"] = "new"
	g.fg.Put(confRemote+"/New.wav", []byte("new"))
	if err := r.Relist(context.Background()); err != nil {
		t.Fatal(err)
	}
	h.until(t, "the download of a new file", func() bool { b, _ := os.ReadFile(r.local("New.wav")); return string(b) == "new" })
	close(h.release)
	if <-done {
		t.Error("the changes couldn't be sent")
	}
	if n := len(r.CloudOnlyPaths()); n != 0 {
		t.Errorf("%d files weren't downloaded", n)
	}
	g.sync(r)
	g.both(r, meanwhileWant(cloudFiles))
	noConflicts(t, r)
}

// Changes that can't be sent end the downloads, so that Run finds out why.
func TestDownloadsStopWithoutCloud(t *testing.T) {
	g := newRig(t)
	for i := range 200 {
		g.fg.Put(fmt.Sprintf("%s/Hit %03d.wav", confRemote, i), []byte("hit"))
	}
	r := adopted(t, g, KindCloudBacked, nil)
	h := holding(t, g, r)
	h.fails = 1 << 20
	s := &slowDown{Provider: h, takes: 100 * time.Millisecond}
	r.env.Provider = func() (cloud.Provider, error) { return s, nil }
	r.Spec.KeepLocal = true
	time.AfterFunc(200*time.Millisecond, func() { onMPC{t: t, r: r}.write("New.wav", "new") })
	if !r.prefetch(context.Background()) {
		t.Error("it went on")
	}
	if n := len(r.CloudOnlyPaths()); n < 50 {
		t.Errorf("it went on: only %d files are left", n)
	}
}

// slowLine is a cloud that sends 100 KB/s.
type slowLine struct {
	cloud.Provider
	sent atomic.Int64
}

func (s *slowLine) Download(ctx context.Context, id string, offset int64, w io.Writer) error {
	var all strings.Builder
	if err := s.Provider.Download(ctx, id, offset, &all); err != nil {
		return err
	}
	for left := all.String(); left != ""; {
		n := min(len(left), 1000)
		if _, err := io.WriteString(w, left[:n]); err != nil {
			return err
		}
		s.sent.Add(int64(n))
		left = left[n:]
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}
	return nil
}

// A background download ends early if nobody wants the file anymore. What's there is kept if the file still is, and the
// next download carries on from there. A file that a program has opened is downloaded to the end.
func TestDownloadEndsEarly(t *testing.T) {
	const size = 300_000 // 3 seconds
	text := strings.Repeat("0123456789", size/10)
	off := func(m onMPC) { m.r.UpdateSpec(func(s *Spec) { s.KeepLocal = false }) }
	for how, c := range map[string]struct {
		do    func(m onMPC)
		ends  bool
		parts int // files left in the folder for downloads
	}{
		"deleted on the MPC":  {func(m onMPC) { m.remove("Long.wav") }, true, 0},
		"not kept on the MPC": {off, true, 2},
		"paused":              {func(m onMPC) { m.r.UpdateSpec(func(s *Spec) { s.Paused = true }) }, true, 2},
		"renamed":             {func(m onMPC) { m.rename("Long.wav", "Longer.wav") }, false, 0},
		"opened": {func(m onMPC) {
			opened := make(chan error, 1)
			go func() {
				h, err := m.r.OpenFile(context.Background(), "Long.wav", os.O_RDONLY)
				if err == nil {
					h.Close()
				}
				opened <- err
			}()
			time.Sleep(100 * time.Millisecond)
			off(m)
			if err := <-opened; err != nil {
				m.t.Errorf("opening it: %v", err)
			}
		}, false, 0},
	} {
		t.Run(how, func(t *testing.T) {
			t.Parallel()
			g := newRig(t)
			g.fg.Put(confRemote+"/Long.wav", []byte(text))
			r := adopted(t, g, KindCloudBacked, nil)
			var problems atomic.Int32
			event := r.env.Emit
			r.env.Emit = func(e Event) {
				if e.Kind == "error" {
					problems.Add(1)
				}
				if event != nil {
					event(e)
				}
			}
			line := &slowLine{Provider: g.prov}
			r.env.Provider = func() (cloud.Provider, error) { return line, nil }
			r.UpdateSpec(func(s *Spec) { s.KeepLocal = true })
			done := make(chan struct{})
			go func() { defer close(done); r.prefetch(context.Background()) }()
			for line.sent.Load() < size/10 {
				time.Sleep(5 * time.Millisecond)
			}
			c.do(onMPC{t: t, r: r})
			<-done
			if sent := line.sent.Load(); (sent < size) != c.ends {
				t.Errorf("%d of %d bytes were sent", sent, size)
			}
			if left, _ := os.ReadDir(r.partialDir()); len(left) != c.parts {
				t.Errorf("%d files are left of the download", len(left))
			}
			if n := problems.Load(); n != 0 {
				t.Errorf("%d problems", n)
			}
			if c.parts == 0 {
				return
			}
			r.UpdateSpec(func(s *Spec) { s.KeepLocal, s.Paused = true, false })
			r.cleanPartial() // as after a restart
			r.prefetch(context.Background())
			if b, _ := os.ReadFile(r.local("Long.wav")); string(b) != text || line.sent.Load() != size {
				t.Errorf("%d of %d bytes are there, and %d were sent in all", len(b), size, line.sent.Load())
			}
		})
	}
}

// What's left of a download is removed when nothing will carry on with it.
func TestCleanPartial(t *testing.T) {
	g := newRig(t)
	g.fg.Put(confRemote+"/A.wav", []byte("a"))
	r := adopted(t, g, KindCloudBacked, nil)
	os.MkdirAll(r.partialDir(), 0o755)
	keep := safeName(r.ix.get("A.wav").RID)
	for _, n := range []string{keep, keep + ".etag", "gone", "gone.etag"} {
		os.WriteFile(r.partialDir()+"/"+n, []byte("x"), 0o644)
	}
	r.cleanPartial()
	left, _ := os.ReadDir(r.partialDir())
	if len(left) != 2 || left[0].Name() != keep || left[1].Name() != keep+".etag" {
		t.Fatalf("%v are left", left)
	}
}
