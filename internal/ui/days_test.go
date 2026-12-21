package ui

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"mpccloudsync.com/cloudsync/internal/app"
	"mpccloudsync.com/cloudsync/internal/testdir"
)

func TestStepDays(t *testing.T) {
	for _, c := range []struct{ cur, dir, want int }{
		{30, 1, 60}, {30, -1, 14}, {365, 1, 730}, {730, 1, 0}, {0, 1, 0}, {0, -1, 730}, {7, -1, 7},
		{45, 1, 60}, {45, -1, 30}, // a typed number steps to its neighbours
	} {
		if got := stepDays(c.cur, c.dir, false); got != c.want {
			t.Errorf("stepDays(%d, %d) = %d, want %d", c.cur, c.dir, got, c.want)
		}
	}
	if got := stepDays(7, -1, true); got != -1 {
		t.Errorf("a folder steps down to Default: %d", got)
	}
}

// New installs free up after a year; typing 45 on the number pad sets 45 days, and Never is a key away.
func TestDaysPad(t *testing.T) {
	a, err := app.New(app.Options{Dir: testdir.New(t), ClientID: "t", NoMount: true, Logf: t.Logf, StatsURL: "-"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a.Start(ctx)
	if d := a.Snapshot().FreeUpDays; d != 365 {
		t.Fatalf("default %d days", d)
	}
	u := New(a, "1.0")
	u.mu.Lock()
	u.Push(&daysScreen{title: "Free up after (default)", cur: 365, set: a.SetFreeUpDays})
	u.mu.Unlock()
	key := func(i int) (int, int) { // the pad's keys, left to right, top to bottom
		return 628 + (i%3)*213 + 98, 108 + (i/3)*171 + 77
	}
	press := func(label string) {
		for i, k := range []string{"1", "2", "3", "4", "5", "6", "7", "8", "9", "Delete", "0", "Save"} {
			if k == label {
				x, y := key(i)
				tap(u, x, y)
				return
			}
		}
		t.Fatalf("no key %s", label)
	}
	press("4")
	press("9")
	press("Delete")
	press("5")
	if s := os.Getenv("SHOTS"); s != "" {
		os.MkdirAll(s, 0o755)
		os.WriteFile(filepath.Join(s, "18-days-pad.png"), u.Render(), 0o644)
	}
	press("Save")
	if d := a.Snapshot().FreeUpDays; d != 45 {
		t.Fatalf("typed 45, got %d", d)
	}
	if topName(u) == "days" {
		t.Fatal("still on the pad")
	}
}

// The stop choice draws both ways out, and won't offer bringing back what doesn't fit.
func TestStopScreen(t *testing.T) {
	a, err := app.New(app.Options{Dir: testdir.New(t), ClientID: "t", NoMount: true, Logf: t.Logf, StatsURL: "-"})
	if err != nil {
		t.Fatal(err)
	}
	u := New(a, "1.0")
	st := &stopScreen{rootID: "w-1", label: "Projects", measured: true, need: 4 << 30, free: 1 << 30}
	u.mu.Lock()
	u.Push(st)
	u.mu.Unlock()
	b := u.Render()
	if s := os.Getenv("SHOTS"); s != "" {
		os.WriteFile(filepath.Join(s, "19-stop-choice.png"), b, 0o644)
	}
	tap(u, 28+(1280-84)/2+28+300, 800-28-68) // Bring everything back: not enough space, so nothing happens
	if topName(u) == "home" {
		t.Fatal("bring back ran without room")
	}
}

// After Cloud Sync restarts (an update) while its page is open, no "enter" comes: the page host's "size" every 2 s
// says the page is shown, so frames are drawn again instead of the page staying stuck.
func TestShownAfterRestart(t *testing.T) {
	a, err := app.New(app.Options{Dir: testdir.New(t), ClientID: "t", NoMount: true, Logf: t.Logf, StatsURL: "-"})
	if err != nil {
		t.Fatal(err)
	}
	u := New(a, "1.0")
	u.Touch("size", 1280, 800)
	u.mu.Lock()
	shown := u.shown
	u.mu.Unlock()
	if !shown {
		t.Fatal("not drawing for a page that is shown")
	}
}
