package ui

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"mpccloudsync.com/cloudsync/internal/app"
	"mpccloudsync.com/cloudsync/internal/testdir"
)

// Nothing is drawn while nobody sees the page (drawing took 14% of a core on an MPC One), and drawing starts again
// when the tile shows it or the demo's web page waits for a frame.
func TestIdleDrawsNothing(t *testing.T) {
	a, err := app.New(app.Options{Dir: testdir.New(t), ClientID: "c", NoMount: true})
	if err != nil {
		t.Fatal(err)
	}
	u := New(a, "1.3.0")
	stop := make(chan struct{})
	defer close(stop)
	page := testdir.New(t)
	go u.Run(page, stop)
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

	u.Touch("leave", 0, 0)
	v = version()
	if _, got := u.WaitFrame(v, 5*time.Second); got <= v {
		t.Fatal("no frame for the demo's web page")
	}
}
