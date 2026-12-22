package ui

import (
	"image"
	"image/color"
	"time"
)

// askFor is how long the question about saving waits. Then the screen goes back to MPC, so an accidental tap on the
// tile doesn't leave MPC paused.
const askFor = 30 * time.Second

// drawAsk is what a tap on the tile shows first: MPC is paused, and this is the moment to go back and save.
// mpccloudsync-screen asks for it only when it has paused MPC, so an MPC that has to be closed instead never says this.
func (u *UI) drawAsk(c *Canvas) {
	p := image.Rect((u.w-1000)/2, (u.h-620)/2, (u.w+1000)/2, (u.h+620)/2)
	mid := u.w / 2
	line := func(y int, s string, size float64, bold bool, col color.Color) {
		c.TextCenter(image.Rect(p.Min.X+30, p.Min.Y+y, p.Max.X-30, p.Min.Y+y+44), s, size, bold, col)
	}
	c.RoundRect(p, 24, cPanel)
	c.logo(image.Rect(mid-75, p.Min.Y+36, mid+75, p.Min.Y+141), cAccent)
	line(172, "Save your project first?", 46, true, cText)
	line(250, "MPC pauses while Cloud Sync is open. It doesn't close, and your project remains open.", 24, false, cText)
	line(290, "When you go back, MPC carries on where it was.", 24, false, cText)
	line(346, "Save first to be safe, in case the MPC is turned off or can't carry on.", 22, false, cDim)
	line(382, "Don't play the pads or a keyboard until you're back.", 22, false, cDim)
	y := p.Max.Y - 150
	u.button(c, image.Rect(mid-390, y, mid-20, y+90), "Go back", false, func() { u.exitToMPC("Go back") })
	u.button(c, image.Rect(mid+20, y, mid+390, y+90), "Continue", true, func() {
		u.asking = false
		u.Invalidate()
	})
}

// askTimeout goes back to MPC when the question isn't answered (u.mu is held; it's called every 2 s).
func (u *UI) askTimeout() {
	if u.asking && !u.leaving && time.Since(u.askedAt) > askFor {
		u.exitToMPC("no answer to the question about saving")
	}
}

// left forgets everything about the full-screen page host once it has gone (u.mu is held).
func (u *UI) left() {
	u.shown, u.canExit, u.leaving, u.base = false, false, false, nil
	u.paused, u.asking = false, false
}
