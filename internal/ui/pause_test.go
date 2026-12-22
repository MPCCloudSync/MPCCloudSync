package ui

import (
	"bytes"
	"image"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mpccloudsync.com/cloudsync/internal/testdir"
)

// With MPC paused, a tap on the tile always asks about saving before anything else. Continue opens Cloud Sync, Go
// back returns to MPC, and so does no answer. To see it: STRESS=/tmp/stress go test -run TestAskFirst ./internal/ui/
func TestAskFirst(t *testing.T) {
	u, s := fullscreenUI(t)
	u.pageDir = testdir.New(t)
	exit := filepath.Join(u.pageDir, "exit")
	left := func() bool { _, err := os.Stat(exit); return err == nil }
	first := u.fullFrame() // the screen behind the question
	open := func() {
		u.Touch("leave", 0, 0)
		os.Remove(exit)
		for _, k := range []string{"ask", "size", "fullscreen", "enter"} { // as mpccloudsync-screen sends them
			u.Touch(k, map[bool]int{true: 1280}[k == "size"], map[bool]int{true: 800}[k == "size"])
		}
	}
	tap := func(x, y int) { u.Touch("down", x, y); u.Touch("up", x, y) }

	open()
	n := s.draws
	ask := u.fullFrame()
	if s.draws != n || len(u.hits) != 2 {
		t.Fatalf("not just the question: %d other screens drawn, %d things to tap", s.draws-n, len(u.hits))
	}
	for _, h := range u.hits {
		if !h.r.In(image.Rect(0, 0, 1280, 800)) {
			t.Errorf("a button at %v is outside the screen", h.r)
		}
	}
	if out := os.Getenv("STRESS"); out != "" {
		u.Touch("leave", 0, 0)
		u.Touch("ask", 0, 0)
		os.WriteFile(filepath.Join(out, "ask.png"), u.Render(), 0o644)
		open()
		u.fullFrame()
	}
	goBack, carryOn := u.hits[0].r.Min.Add(image.Pt(50, 40)), u.hits[1].r.Min.Add(image.Pt(50, 40))
	tap(200, 350) // where the screen behind has its button
	if s.taps != 0 || !bytes.Equal(u.fullFrame().Pix, ask.Pix) {
		t.Fatal("a tap went through the question")
	}

	tap(carryOn.X, carryOn.Y)
	if left() || !bytes.Equal(u.fullFrame().Pix, first.Pix) {
		t.Fatal("Continue didn't open Cloud Sync")
	}

	open() // asked again on the next visit
	if !bytes.Equal(u.fullFrame().Pix, ask.Pix) {
		t.Fatal("not asked again")
	}
	tap(goBack.X, goBack.Y)
	if !left() {
		t.Fatal("Go back didn't go back to MPC")
	}
	if why, _ := os.ReadFile(exit); string(why) != "Go back" {
		t.Fatalf("the reason is %q", why)
	}

	open()
	u.fullFrame()
	u.Touch("size", 1280, 800)
	if left() {
		t.Fatal("went back at once")
	}
	u.askedAt = time.Now().Add(-askFor - time.Second)
	u.Touch("size", 1280, 800) // comes every 2 s
	if !left() {
		t.Fatal("still asking after 30 seconds")
	}

	// an MPC that can't be paused was closed: it's too late to ask
	u.Touch("leave", 0, 0)
	u.Touch("fullscreen", 0, 0)
	u.Touch("enter", 0, 0)
	if !bytes.Equal(u.fullFrame().Pix, first.Pix) {
		t.Fatal("asked without MPC being paused")
	}
}
