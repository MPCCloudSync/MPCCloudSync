package ui

import (
	"os"
	"path/filepath"
	"testing"

	"mpccloudsync.com/cloudsync/internal/app"
)

// Shown full-screen by the tile, the home screen's back arrow asks mpccloudsync-screen to give the screen back to MPC
// (it writes <page>/exit). Elsewhere, such as the demo's web page, there's no back arrow on the home screen.
func TestBackToMPC(t *testing.T) {
	a, err := app.New(app.Options{Dir: t.TempDir(), ClientID: "c", NoMount: true})
	if err != nil {
		t.Fatal(err)
	}
	u := New(a, "1.3.0")
	u.pageDir = t.TempDir()
	exit := filepath.Join(u.pageDir, "exit")
	s := &app.Snapshot{}
	tapAt := func(x, y int) {
		u.mu.Lock()
		u.renderLocked(s)
		u.mu.Unlock()
		u.Touch("down", x, y)
		u.Touch("up", x, y)
	}

	tapAt(40, 38) // where the arrow would be
	if _, err := os.Stat(exit); err == nil {
		t.Fatal("no full-screen host, yet the home screen asked to leave")
	}

	u.Touch("enter", 0, 0)
	u.Touch("fullscreen", 0, 0)
	tapAt(40, 38)
	if _, err := os.Stat(exit); err != nil {
		t.Fatalf("the back arrow didn't ask to leave: %v", err)
	}

	// once the host has left, the arrow is gone until it shows the page again
	os.Remove(exit)
	u.Touch("leave", 0, 0)
	tapAt(40, 38)
	if _, err := os.Stat(exit); err == nil {
		t.Fatal("asked to leave after the host left")
	}
}
