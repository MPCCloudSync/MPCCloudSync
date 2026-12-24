package ui

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"mpccloudsync.com/cloudsync/internal/app"
	"mpccloudsync.com/cloudsync/internal/testdir"
)

// startUI runs the drawing loop until the test ends, and waits for it: the fonts are shared, so a loop that's still
// drawing would race with the next test.
func startUI(t testing.TB, u *UI, page string) {
	stop, done := make(chan struct{}), make(chan struct{})
	go func() { defer close(done); u.Run(page, stop) }()
	t.Cleanup(func() { close(stop); <-done })
}

// Nothing is drawn while nobody sees the page (drawing took 14% of a core on an MPC One), and drawing starts again
// when the tile shows it or the demo's web page waits for a frame.
func TestIdleDrawsNothing(t *testing.T) {
	a, err := app.New(app.Options{Dir: testdir.New(t), ClientID: "c", NoMount: true})
	if err != nil {
		t.Fatal(err)
	}
	u := New(a, "1.3.0")
	page := testdir.New(t)
	startUI(t, u, page)
	version := func() int64 { _, v := u.Frame(); return v }
	waitUntil(t, "the first frame", func() bool { return version() > 0 })
	time.Sleep(300 * time.Millisecond) // let a pending redraw finish
	v := version()
	time.Sleep(2500 * time.Millisecond)
	if n := version() - v; n != 0 {
		t.Fatalf("%d frames drawn while nobody sees the page", n)
	}

	u.Touch("enter", 0, 0)
	u.Touch("fullscreen", 0, 0)
	waitUntil(t, "a picture once shown", func() bool {
		b, _ := os.ReadFile(filepath.Join(page, "frame.raw"))
		return len(b) == 16+1280*800*4 && string(b[:4]) == "MCSF"
	})

	// the host went away without "leave": counted as gone once its "size" stops coming
	u.mu.Lock()
	u.hostAt = time.Now().Add(-11 * time.Second)
	u.mu.Unlock()
	if u.watched() {
		t.Fatal("still drawing for a host that's gone")
	}

	// a host that's there is never counted as gone: its "size" comes every 2 s, long before the limit
	u.Touch("enter", 0, 0)
	u.Touch("fullscreen", 0, 0)
	for range 10 {
		u.mu.Lock()
		u.hostAt = u.hostAt.Add(-hostGone + 2*time.Second)
		u.mu.Unlock()
		if !u.watched() {
			t.Fatal("a host that still says \"size\" counts as gone")
		}
		u.Touch("size", 1280, 800)
	}

	// gone, too: one that never got as far as "fullscreen", or whose last touch came after its "leave"; and the next one is
	// drawn for right away
	for _, last := range []string{"size", "down", "up", "enter", "ask", "fullscreen"} {
		u.Touch("leave", 0, 0)
		u.Touch(last, 1280, 800)
		if shown := last != "up" && last != "ask"; u.watched() != shown {
			t.Fatalf("after %q: watched is %v", last, !shown)
		}
		u.mu.Lock()
		u.hostAt = time.Now().Add(-hostGone - time.Second)
		u.mu.Unlock()
		if u.watched() {
			t.Fatalf("still drawing for a host that's gone after %q", last)
		}
		if last != "size" && last != "down" {
			continue
		}
		time.Sleep(300 * time.Millisecond) // let a pending redraw finish
		v = version()
		time.Sleep(1500 * time.Millisecond)
		if n := version() - v; n != 0 {
			t.Fatalf("%d frames drawn for a host that's gone after %q", n, last)
		}
		start := time.Now()
		u.Touch("size", 1280, 800)
		waitUntil(t, "a frame for the next host", func() bool { return version() > v })
		t.Logf("the next host's first frame took %v", time.Since(start))
	}

	u.Touch("leave", 0, 0)
	v = version()
	if _, got := u.WaitFrame(v, 5*time.Second); got <= v {
		t.Fatal("no frame for the demo's web page")
	}
	u.mu.Lock()
	u.hostAt = time.Time{}
	u.mu.Unlock()
	if !u.watched() {
		t.Fatal("the demo's web page has no host, but it's being looked at")
	}
}
