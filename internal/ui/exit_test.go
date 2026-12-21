package ui

import (
	"os"
	"path/filepath"
	"testing"

	"mpccloudsync.com/cloudsync/internal/app"
	"mpccloudsync.com/cloudsync/internal/testdir"
)

// Shown full-screen by the tile, the home screen's back arrow asks mpccloudsync-screen to give the screen back to MPC
// (it writes <page>/exit). Elsewhere, such as the demo's web page, there's no back arrow on the home screen.
func TestBackToMPC(t *testing.T) {
	a, err := app.New(app.Options{Dir: testdir.New(t), ClientID: "c", NoMount: true})
	if err != nil {
		t.Fatal(err)
	}
	u := New(a, "1.3.0")
	u.pageDir = testdir.New(t)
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

// The first time, the drive question is all there is: its back arrow returns to MPC too, rather than to a home screen
// that would only ask again.
func TestFirstRunBackToMPC(t *testing.T) {
	a, err := app.New(app.Options{Dir: testdir.New(t), ClientID: "c", NoMount: true})
	if err != nil {
		t.Fatal(err)
	}
	u := New(a, "1.3.0")
	u.pageDir = testdir.New(t)
	exit := filepath.Join(u.pageDir, "exit")
	s := &app.Snapshot{NeedsStorage: true}
	tapBack := func() {
		u.mu.Lock()
		u.renderLocked(s)
		u.mu.Unlock()
		u.Touch("down", 40, 38)
		u.Touch("up", 40, 38)
	}
	u.Touch("enter", 0, 0)
	u.Touch("fullscreen", 0, 0)
	tapBack()
	if topName(u) != "drive" {
		t.Fatalf("on %s, not the drive question", topName(u))
	}
	if _, err := os.Stat(exit); err != nil {
		t.Fatal("no way back to MPC before a drive is chosen")
	}
}
