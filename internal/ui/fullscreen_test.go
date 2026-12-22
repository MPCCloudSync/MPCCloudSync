package ui

import (
	"bytes"
	"image"
	"testing"

	"mpccloudsync.com/cloudsync/internal/app"
	"mpccloudsync.com/cloudsync/internal/testdir"
)

type tapScreen struct{ taps, draws int }

func (*tapScreen) Title() string { return "Test" }
func (s *tapScreen) Draw(u *UI, c *Canvas, body image.Rectangle, _ *app.Snapshot) {
	s.draws++
	u.button(c, image.Rect(100, 300, 400, 400), "Tap", false, func() { s.taps++ })
}

func fullscreenUI(tb testing.TB) (*UI, *tapScreen) {
	a, err := app.New(app.Options{Dir: tb.TempDir(), ClientID: "c", NoMount: true})
	if err != nil {
		tb.Fatal(err)
	}
	u, s := New(a, "1.3.0"), &tapScreen{}
	u.stack = []Screen{s}
	u.Touch("fullscreen", 0, 0)
	u.Touch("enter", 0, 0)
	return u, s
}

// Touching a control lights it without drawing the screen again, and never in place of a redraw that's still due.
func TestTouchLightsAtOnce(t *testing.T) {
	u, s := fullscreenUI(t)
	plain := u.fullFrame()
	n := s.draws
	u.Touch("down", 200, 350)
	lit := u.fullFrame()
	if s.draws != n {
		t.Fatal("a touch drew the whole screen")
	}
	if bytes.Equal(lit.Pix, plain.Pix) {
		t.Fatal("the control wasn't lit")
	}
	u.Touch("up", 200, 350) // the tap's redraw, and another touch before it's drawn
	u.Touch("down", 200, 350)
	u.fullFrame()
	if s.taps != 1 || s.draws != n+1 {
		t.Fatalf("%d taps, %d redraws after one tap", s.taps, s.draws-n)
	}
}

// A finger that slides within a control still taps it; one that leaves it doesn't.
func TestSlidingTap(t *testing.T) {
	u, s := fullscreenUI(t)
	u.fullFrame()
	u.Touch("down", 200, 350)
	u.Touch("drag", 240, 365)
	u.Touch("up", 240, 365)
	if s.taps != 1 {
		t.Fatal("a tap that slid within the button was dropped")
	}
	u.Touch("down", 200, 350)
	u.Touch("drag", 600, 600)
	if !u.pressed.Empty() {
		t.Fatal("still lit after the finger left")
	}
	u.Touch("up", 600, 600)
	if s.taps != 1 {
		t.Fatal("tapped though the finger had left")
	}
}

// Going back to MPC says so at once, takes no more taps, and is over when the screens open again.
func TestReturningMessage(t *testing.T) {
	u, s := fullscreenUI(t)
	u.pageDir = testdir.New(t)
	before := u.fullFrame()
	u.mu.Lock()
	u.exitToMPC("test")
	u.mu.Unlock()
	msg := u.fullFrame()
	if bytes.Equal(msg.Pix, before.Pix) || len(u.hits) != 0 {
		t.Fatal("no message while MPC starts")
	}
	u.Touch("fullscreen", 0, 0) // still comes every 2 s
	u.Touch("down", 200, 350)
	u.Touch("up", 200, 350)
	if s.taps != 0 {
		t.Fatal("a tap went through")
	}
	u.Touch("leave", 0, 0)
	u.Touch("fullscreen", 0, 0)
	u.Touch("enter", 0, 0)
	if !bytes.Equal(u.fullFrame().Pix, before.Pix) {
		t.Fatal("the message is still there when the screens open again")
	}
}

// go test -bench . ./internal/ui/: what a tap costs before the picture reaches the page host.
func benchmarkFrame(b *testing.B, png, touch bool) {
	u, _ := fullscreenUI(b)
	u.stack = []Screen{&homeScreen{}, &settingsScreen{}}
	dir := b.TempDir()
	u.fullFrame()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		switch {
		case png:
			writeFrame(dir, u.Render())
		case touch:
			u.pressed = image.Rect(28, 100, 760, 200)
			writeRaw(dir, u.fullFrame())
		default:
			u.Invalidate()
			writeRaw(dir, u.fullFrame())
		}
	}
}
func BenchmarkPNG(b *testing.B)   { benchmarkFrame(b, true, false) }
func BenchmarkRaw(b *testing.B)   { benchmarkFrame(b, false, false) }
func BenchmarkTouch(b *testing.B) { benchmarkFrame(b, false, true) }
