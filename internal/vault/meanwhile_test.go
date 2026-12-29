package vault

import (
	"context"
	"fmt"
	"io"
	"strings"
	"sync"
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
