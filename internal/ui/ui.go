// Package ui draws the Cloud Sync tile's page. It is a small immediate-mode UI:
// each frame is drawn from the app's snapshot, buttons register hit areas, and touches from the page host arrive as
// down / drag / up events.
package ui

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"mpccloudsync.com/cloudsync/internal/app"
)

// Screen is one page of the UI.
type Screen interface {
	Title() string
	Draw(u *UI, c *Canvas, body image.Rectangle, s *app.Snapshot)
}

// backer screens handle the back button themselves (to step up inside a browser, say).
type backer interface{ Back(u *UI) bool }

type hit struct {
	r      image.Rectangle
	action func()
	list   *listState // a scrollable list's area: drags scroll it
	press  bool       // show a pressed state
}

type listState struct {
	offset  int
	content int
	view    int
}

func (l *listState) clamp() {
	maxOff := l.content - l.view
	if maxOff < 0 {
		maxOff = 0
	}
	if l.offset > maxOff {
		l.offset = maxOff
	}
	if l.offset < 0 {
		l.offset = 0
	}
}

// UI is the tile's page.
type UI struct {
	App     *app.App
	Version string

	mu      sync.Mutex
	w, h    int
	stack   []Screen
	hits    []hit
	modal   *modal
	toast   string
	toastAt time.Time

	downAt   image.Point
	downHit  int
	dragging *listState
	dragFrom int
	moved    bool
	pressed  image.Rectangle

	frame      []byte
	version    int64
	cond       *sync.Cond
	shown      bool
	canExit    bool      // shown full-screen by mpccloudsync-screen, which hands the screen back to MPC when asked
	hostAt     time.Time // when the page host last said it shows the page ("size" comes every 2 s)
	watchedAt  time.Time // when a frame was last waited for (the demo's web page)
	noted      bool      // the update notice has been shown since the service started
	toldUpdate bool      // "updated to ..." has been said
	lastOut    time.Time
	pageDir    string
	redraw     chan struct{}

	leaving bool // the screen goes back to MPC: a message until the page host has left
	paused  bool // MPC is paused behind the screens, not closed (the page host said "ask")
	asking  bool // the question about saving, before the first screen (pause.go)
	askedAt time.Time
	force   bool        // the page host just opened: write a picture even if nothing changed
	base    *image.RGBA // the last full-screen picture, without the light on the pressed control
	dirty   atomic.Bool // something other than the pressed control changed since base was drawn
}

type modal struct {
	title, text string
	yes, no     string
	danger      bool
	onYes, onNo func()
}

func New(a *app.App, version string) *UI {
	u := &UI{App: a, Version: version, w: 1280, h: 800, downHit: -1, redraw: make(chan struct{}, 1)}
	u.cond = sync.NewCond(&u.mu)
	u.stack = []Screen{&homeScreen{}}
	return u
}

// Push opens a screen.
func (u *UI) Push(s Screen) {
	u.stack = append(u.stack, s)
	u.Invalidate()
}

// Pop goes back one screen.
func (u *UI) Pop() {
	if len(u.stack) > 1 {
		u.stack = u.stack[:len(u.stack)-1]
	}
	u.Invalidate()
}

// Home goes back to the first screen.
func (u *UI) Home() {
	u.stack = u.stack[:1]
	u.Invalidate()
}

func (u *UI) top() Screen { return u.stack[len(u.stack)-1] }

// Toast shows a short message at the bottom for a few seconds.
func (u *UI) Toast(s string) {
	u.toast, u.toastAt = s, time.Now()
	u.Invalidate()
}

// Fail shows an error in a dialog that stays until it's closed: an error is read, not glanced at.
func (u *UI) Fail(err error) {
	u.toast = ""
	u.modal = &modal{title: "Couldn't complete the action", text: err.Error(), yes: "OK"}
	u.Invalidate()
}

// Confirm asks a question in a dialog.
func (u *UI) Confirm(title, text, yes string, danger bool, onYes func()) {
	u.modal = &modal{title: title, text: text, yes: yes, no: "Cancel", danger: danger, onYes: onYes}
	u.Invalidate()
}

// Invalidate asks for a new frame.
func (u *UI) Invalidate() {
	u.dirty.Store(true)
	u.wake()
}

// touchedOnly asks for a new frame that differs only in which control is lit: it needs no drawing.
func (u *UI) touchedOnly() { u.wake() }

func (u *UI) wake() {
	select {
	case u.redraw <- struct{}{}:
	default:
	}
}

// Do runs an action off the UI lock (app calls may take a while), then redraws. Errors show as a toast.
func (u *UI) Do(f func() error, okText string) {
	go func() {
		err := f()
		u.mu.Lock()
		if err != nil {
			u.Fail(err)
		} else if okText != "" {
			u.Toast(okText)
		}
		u.mu.Unlock()
	}()
}

// DoMsg is Do with a message decided by the action.
func (u *UI) DoMsg(f func() (string, error)) {
	go func() {
		msg, err := f()
		u.mu.Lock()
		if err != nil {
			u.Fail(err)
		} else if msg != "" {
			u.Toast(msg)
		}
		u.mu.Unlock()
	}()
}

// ---- touches ----

// Touch takes one event from the page host: "down", "drag", "up" (page pixels), "size", "enter", "leave",
// "ask" (MPC is paused: ask about saving first), "leaving" (MPC is starting: say so), and "fullscreen" (the host is mpccloudsync-screen, which leaves when the home screen's back arrow writes <page>/exit).
func (u *UI) Touch(kind string, x, y int) {
	u.mu.Lock()
	defer u.mu.Unlock()
	p := image.Pt(x, y)
	if kind != "leave" {
		u.hostAt = time.Now()
	}
	switch kind {
	case "size":
		if x >= 320 && y >= 240 && x <= 4096 && y <= 4096 && (x != u.w || y != u.h) {
			u.w, u.h = x, y
			u.Invalidate()
		}
		// "size" comes every 2 s while the page is shown: after a restart (an update) no "enter" comes, and without
		// this no new frame would be drawn, leaving the page stuck on its last picture
		if !u.shown {
			u.shown = true
			u.Invalidate()
		}
		u.askTimeout()
	case "ask": // comes before "enter", so no other screen shows first
		u.paused, u.asking, u.askedAt = true, true, time.Now()
		u.Invalidate()
	case "enter":
		u.shown, u.leaving, u.force = true, false, true
		u.Invalidate()
	case "leaving":
		u.leaving = true
		u.Invalidate()
	case "fullscreen":
		// comes with "size" every 2 s, so it's known again after the service restarts (an update)
		if !u.canExit || !u.shown {
			u.canExit, u.shown = true, true
			u.Invalidate()
		}
	case "leave":
		u.left()
	case "down":
		if !u.shown { // a touch means the page is shown, whatever came before
			u.shown = true
			u.Invalidate()
		}
		u.downAt, u.moved, u.dragging = p, false, nil
		u.downHit = -1
		for i := len(u.hits) - 1; i >= 0; i-- {
			if p.In(u.hits[i].r) {
				if u.hits[i].list != nil && u.dragging == nil {
					u.dragging, u.dragFrom = u.hits[i].list, u.hits[i].list.offset
					continue
				}
				if u.downHit < 0 && u.hits[i].action != nil {
					u.downHit = i
				}
			}
		}
		if u.downHit >= 0 && u.hits[u.downHit].press {
			u.pressed = u.hits[u.downHit].r
		}
		u.touchedOnly()
	case "drag":
		d := p.Sub(u.downAt)
		if u.dragging == nil {
			// not in a list: a finger may slide as long as it stays on the control
			if u.downHit >= 0 && u.downHit < len(u.hits) && !p.In(u.hits[u.downHit].r.Inset(-12)) && !u.pressed.Empty() {
				u.pressed = image.Rectangle{}
				u.touchedOnly()
			}
			return
		}
		if !u.moved && (d.Y*d.Y+d.X*d.X) > 24*24 { // about 3 mm: more than a finger wobbles in a tap
			u.moved = true
			u.pressed = image.Rectangle{}
		}
		if u.moved {
			u.dragging.offset = u.dragFrom - d.Y
			u.dragging.clamp()
			u.Invalidate()
		}
	case "up":
		hitIdx := u.downHit
		u.downHit, u.dragging = -1, nil
		u.pressed = image.Rectangle{}
		if hitIdx >= 0 && !u.moved && hitIdx < len(u.hits) && p.In(u.hits[hitIdx].r.Inset(-12)) {
			if a := u.hits[hitIdx].action; a != nil {
				a()
			}
		}
		u.Invalidate()
	}
}

// onTap registers a tappable area for this frame.
func (u *UI) onTap(r image.Rectangle, f func()) {
	u.hits = append(u.hits, hit{r: r, action: f, press: true})
}

// ---- frames ----

// Render draws a frame now.
func (u *UI) Render() []byte {
	snap := u.App.Snapshot()
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.renderLocked(&snap)
}

func (u *UI) renderLocked(s *app.Snapshot) []byte {
	c := u.drawLocked(s)
	if !u.pressed.Empty() {
		u.overlay(c, u.pressed)
	}
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	enc.Encode(&buf, c.Img)
	u.frame = buf.Bytes()
	u.version++
	u.cond.Broadcast()
	return u.frame
}

// fullFrame is the picture for the full-screen page host. A touch that only lights a control reuses the last picture,
// so the light comes at once; what the tap does is drawn after it.
func (u *UI) fullFrame() *image.RGBA {
	light := func() *image.RGBA {
		if u.pressed.Empty() {
			return u.base
		}
		c := &Canvas{Img: &image.RGBA{Pix: bytes.Clone(u.base.Pix), Stride: u.base.Stride, Rect: u.base.Rect}}
		u.overlay(c, u.pressed)
		return c.Img
	}
	u.mu.Lock()
	if !u.dirty.Swap(false) && u.base != nil {
		defer u.mu.Unlock()
		return light()
	}
	u.mu.Unlock()
	snap := u.App.Snapshot()
	u.mu.Lock()
	defer u.mu.Unlock()
	u.base = u.drawLocked(&snap).Img
	return light()
}

// drawLocked draws the current screen, without the light on the pressed control.
func (u *UI) drawLocked(s *app.Snapshot) *Canvas {
	c := newCanvas(u.w, u.h)
	u.hits = u.hits[:0]
	c.Fill(c.Img.Rect, cBG)
	if u.leaving {
		m := u.h/2 - 40
		c.logo(image.Rect(u.w/2-70, m-150, u.w/2+70, m-30), cAccent)
		c.TextCenter(image.Rect(40, m, u.w-40, m+60), "Returning to the MPC...", 40, true, cText)
		text := "Syncing continues in the background."
		if !u.paused { // it was closed, and has to start again
			text = "This takes a few seconds. " + text
		}
		c.TextCenter(image.Rect(40, m+70, u.w-40, m+110), text, 24, false, cDim)
		return c
	}
	if u.asking {
		u.drawAsk(c)
		return c
	}

	// first run: choose a drive before anything else
	if s.NeedsStorage {
		if _, ok := u.top().(*driveScreen); !ok {
			if _, ok := u.top().(*homeScreen); ok {
				u.stack = append(u.stack, &driveScreen{firstRun: true})
			}
		}
	}
	if si, ok := u.top().(*signInScreen); ok && si.started && s.SignIn != nil && s.SignIn.State == "done" {
		u.signedIn(s)
	}
	scr := u.top()
	u.header(c, scr, s)
	body := image.Rect(0, 84, u.w, u.h)
	scr.Draw(u, c, body, s)
	u.updateNotice(s)
	if !u.toldUpdate && u.shown && s.UpdatedFrom != "" {
		u.toldUpdate = true
		u.Toast("Cloud Sync is updated to " + u.Version + ".")
	}
	if s.Busy != "" {
		u.busyBar(c, s)
	}
	if u.toast != "" && time.Since(u.toastAt) < 3*time.Second {
		u.drawToast(c)
	} else {
		u.toast = ""
	}
	if u.modal != nil {
		u.drawModal(c)
	}
	return c
}

func (u *UI) overlay(c *Canvas, r image.Rectangle) {
	// a light wash over the pressed control
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			if !image.Pt(x, y).In(c.Img.Rect) {
				continue
			}
			i := c.Img.PixOffset(x, y)
			for k := 0; k < 3; k++ {
				v := int(c.Img.Pix[i+k]) + 28
				if v > 255 {
					v = 255
				}
				c.Img.Pix[i+k] = uint8(v)
			}
		}
	}
}

func (u *UI) header(c *Canvas, scr Screen, s *app.Snapshot) {
	c.Fill(image.Rect(0, 0, u.w, 76), cPanel)
	c.Fill(image.Rect(0, 76, u.w, 78), cLine)
	x := 28
	if len(u.stack) > 1 {
		back := image.Rect(0, 0, 96, 76)
		c.iconChevron(40, 38, 34, true, cText)
		u.onTap(back, func() {
			if b, ok := u.top().(backer); ok && b.Back(u) {
				return
			}
			u.Pop()
		})
		x = 76
	} else if u.canExit {
		// the home screen, shown full-screen: its back arrow returns to MPC (syncing carries on)
		c.iconChevron(40, 38, 34, true, cText)
		c.logo(image.Rect(66, 16, 124, 58), cAccent)
		u.onTap(image.Rect(0, 0, 132, 76), func() { u.exitToMPC("the back arrow") })
		x = 134
	} else {
		c.logo(image.Rect(24, 16, 82, 58), cAccent)
		x = 92
	}
	right := u.w - 28 // where the header's own buttons start
	if hs, ok := scr.(helper); ok {
		right = u.w - 104
		if _, home := scr.(*homeScreen); home {
			right = u.w - 304
		}
		hb := image.Rect(right, 6, right+92, 70)
		helpDot(c, hb.Min.X+46, 38, 19)
		title := scr.Title()
		u.onTap(hb, func() { u.Push(&helpScreen{of: title, topics: hs.Help()}) })
	}
	titleEnd := right - 16
	if _, ok := scr.(*homeScreen); ok {
		// status pill, activity and settings
		label, col := overallStatus(s)
		pw := TextWidth(label, 22, true) + 48
		pill := image.Rect(right-8-pw, 18, right-8, 58)
		titleEnd = pill.Min.X - 16
		c.RoundRect(pill, 20, cPanel2)
		c.Circle(pill.Min.X+20, 38, 7, col)
		c.TextIn(image.Rect(pill.Min.X+36, 18, pill.Max.X-8, 58), label, 22, true, cText)
		// the pill opens what it's about: the conflicts, what's waiting, or the problems
		filter := ""
		pending, problems, conflicts := 0, 0, 0
		for _, r := range s.Roots {
			pending += r.Status.Pending
			problems += r.Status.Problems
			if showsConflicts(r) {
				conflicts += r.Status.Conflicts
			}
		}
		switch {
		case conflicts > 0:
			filter = "conflicts"
		case pending > 0:
			filter = "waiting"
		case problems > 0:
			filter = "problems"
		}
		u.onTap(image.Rect(pill.Min.X, 6, pill.Max.X, 70), func() { u.Push(&activityScreen{filter: filter}) })
		act := image.Rect(u.w-212, 6, u.w-120, 70)
		c.iconList(act.Min.X+46, 38, 34, cText)
		u.onTap(act, func() { u.Push(&activityScreen{}) })
		set := image.Rect(u.w-104, 6, u.w-12, 70)
		c.iconGear(set.Min.X+46, 38, 34, cText, cPanel)
		u.onTap(set, func() { u.Push(&settingsScreen{}) })
	}
	c.TextIn(image.Rect(x, 0, titleEnd, 76), scr.Title(), 34, true, cText)
}

func overallStatus(s *app.Snapshot) (string, color.Color) {
	if len(s.Accounts) == 0 {
		return "Not signed in", cFaint
	}
	pending, offline, signin, problems, transfers, ups, downs := 0, false, false, 0, 0, 0, 0
	nodrive, conflicts := false, 0
	for _, a := range s.Accounts {
		switch a.State {
		case "nodrive":
			nodrive = true
		case "offline":
			offline = true
		case "signin":
			signin = true
		}
	}
	for _, r := range s.Roots {
		pending += r.Status.Pending
		problems += r.Status.Problems
		if showsConflicts(r) {
			conflicts += r.Status.Conflicts
		}
		transfers += len(r.Status.Transfers)
		for _, t := range r.Status.Transfers {
			if t.Up {
				ups++
			} else {
				downs++
			}
		}
		if r.Problem != "" {
			problems++
		}
	}
	switch {
	case s.Paused:
		return "Paused", cWarn
	case signin:
		return "Sign in again", cBad
	case nodrive:
		return "Drive not connected", cWarn
	case conflicts > 0:
		return conflictWords(conflicts), cWarn
	case offline:
		return "Offline", cWarn
	case transfers > 0 && pending > transfers:
		return "Syncing, " + commas(pending) + " left", cAccent
	case downs > 0 && ups == 0:
		return "Downloading", cAccent
	case ups > 0 && downs == 0:
		return "Uploading", cAccent
	case transfers > 0:
		return "Syncing", cAccent
	case pending > 0:
		return plural(pending, "change waiting", "changes waiting"), cAccent
	case problems > 0:
		return plural(problems, "problem", "problems"), cWarn
	}
	return "Up to date", cGood
}

func (u *UI) busyBar(c *Canvas, s *app.Snapshot) {
	r := image.Rect(0, u.h-64, u.w, u.h)
	c.Fill(r, cAccentD)
	c.TextIn(image.Rect(28, r.Min.Y, u.w-300, r.Max.Y), s.Busy, 24, true, cWhite)
	if s.BusyDone > 0 {
		bar := image.Rect(u.w-280, r.Min.Y+26, u.w-28, r.Min.Y+38)
		c.RoundRect(bar, 6, cPanel)
		w := int(float64(bar.Dx()) * s.BusyDone)
		c.RoundRect(image.Rect(bar.Min.X, bar.Min.Y, bar.Min.X+w, bar.Max.Y), 6, cWhite)
	}
}

// drawToast shows a short confirmation as a small card in the middle of the screen, with a check mark, for a few
// seconds; tapping it closes it. It covers no title or button for long, and errors use a dialog instead (Fail).
func (u *UI) drawToast(c *Canvas) {
	maxText := 520
	lines := Wrap(u.toast, maxText, 24, true)
	tw := 0
	for _, l := range lines {
		tw = max(tw, TextWidth(l, 24, true))
	}
	w := 32 + 40 + 16 + tw + 36
	h := max(84, 28+34*len(lines)+16)
	r := image.Rect((u.w-w)/2, (u.h-h)/2, (u.w+w)/2, (u.h+h)/2)
	c.RoundRect(r.Add(image.Pt(0, 6)).Inset(-6), 22, rgb(0x08, 0x09, 0x0b)) // shadow
	c.RoundRect(r.Inset(-2), 20, cLine)
	c.RoundRect(r, 18, cPanel2)
	c.Circle(r.Min.X+32+20, r.Min.Y+h/2, 20, cGood)
	c.iconCheck(r.Min.X+32+20, r.Min.Y+h/2, 22, cWhite)
	y := r.Min.Y + (h-34*len(lines))/2 + 25
	for _, l := range lines {
		c.Text(r.Min.X+32+40+16, y, l, 24, true, cText)
		y += 34
	}
	u.onTap(r, func() { u.toast = "" })
}

func (u *UI) drawModal(c *Canvas) {
	m := u.modal
	// dim the page and swallow taps outside the dialog
	for i := 3; i < len(c.Img.Pix); i += 4 {
		c.Img.Pix[i-3] /= 3
		c.Img.Pix[i-2] /= 3
		c.Img.Pix[i-1] /= 3
	}
	u.hits = u.hits[:0]
	u.onTap(c.Img.Rect, func() {})
	u.hits[0].press = false
	lines := Wrap(m.text, 640, 24, false)
	h := 200 + 34*len(lines)
	r := image.Rect((u.w-720)/2, (u.h-h)/2, (u.w+720)/2, (u.h+h)/2)
	c.RoundRect(r, 20, cPanel)
	c.Text(r.Min.X+40, r.Min.Y+60, m.title, 32, true, cText)
	y := r.Min.Y + 104
	for _, l := range lines {
		c.Text(r.Min.X+40, y, l, 24, false, cDim)
		y += 34
	}
	no := image.Rect(r.Max.X-440, r.Max.Y-88, r.Max.X-250, r.Max.Y-24)
	yes := image.Rect(r.Max.X-230, r.Max.Y-88, r.Max.X-40, r.Max.Y-24)
	if m.no != "" {
		u.button(c, no, m.no, false, func() {
			u.modal = nil
			if m.onNo != nil {
				m.onNo()
			}
		})
	} else {
		// an information dialog: a tap anywhere closes it
		u.hits[0].action = func() { u.modal = nil }
	}
	col := cAccent
	if m.danger {
		col = cBad
	}
	c.RoundRect(yes, 14, col)
	c.TextCenter(yes, m.yes, 26, true, cWhite)
	u.onTap(yes, func() {
		u.modal = nil
		if m.onYes != nil {
			m.onYes()
		}
	})
}

// button draws a button; primary ones are filled with the accent colour.
func (u *UI) button(c *Canvas, r image.Rectangle, label string, primary bool, f func()) {
	if primary {
		c.RoundRect(r, 14, cAccent)
		c.TextCenter(r, label, 26, true, cWhite)
	} else {
		c.RoundRect(r, 14, cPanel2)
		c.TextCenter(r, label, 26, true, cText)
	}
	if f != nil {
		u.onTap(r.Add(image.Pt(c.DX, c.DY)), f)
	}
}

// Frame returns the latest frame and its version.
func (u *UI) Frame() ([]byte, int64) {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.frame, u.version
}

// WaitFrame blocks until a frame newer than v exists (or timeout).
func (u *UI) WaitFrame(v int64, timeout time.Duration) ([]byte, int64) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.watchedAt = time.Now()
	deadline := time.Now().Add(timeout)
	t := time.AfterFunc(timeout, func() { u.mu.Lock(); u.cond.Broadcast(); u.mu.Unlock() })
	defer t.Stop()
	for u.version <= v && time.Now().Before(deadline) {
		u.cond.Wait()
	}
	return u.frame, u.version
}

// hostGone is how long the page host can be silent. It sends "size" every 2 s while the page is shown.
const hostGone = 10 * time.Second

// watched says whether anyone sees the page: the page host shows it, or the demo's web page waits for frames. A host that
// ended without saying "leave" (a crash) counts as gone after 10 s without a word, whatever it said before: a lone
// "size" or touch, with no "fullscreen" after it, once had a frame drawn every second until the service restarted.
func (u *UI) watched() bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	if time.Since(u.hostAt) > hostGone {
		u.left()
	}
	return u.shown || time.Since(u.watchedAt) < 30*time.Second
}

// Run draws frames whenever something changes and writes them for the page host while the tile is shown. While nobody
// sees the page, nothing is drawn after the first frame: drawing one every second took 14% of a core on an MPC One.
func (u *UI) Run(pageDir string, stop <-chan struct{}) {
	u.pageDir = pageDir
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	var last, lastFull []byte
	for {
		select {
		case <-stop:
			return
		case <-u.redraw:
		case <-u.App.Changed():
			u.dirty.Store(true)
		case <-tick.C:
			u.dirty.Store(true)
		}
		if last != nil && !u.watched() {
			continue
		}
		u.mu.Lock()
		full, force := u.canExit, u.force
		u.force = false
		u.mu.Unlock()
		if full && pageDir != "" {
			// the tile's page host takes the pixels as they are: a PNG took longer to pack and unpack than to draw
			if img := u.fullFrame(); force || !bytes.Equal(img.Pix, lastFull) {
				writeRaw(pageDir, img)
				lastFull = img.Pix
			}
			continue
		}
		lastFull = nil
		frame := u.Render()
		u.mu.Lock()
		shown := u.shown
		u.mu.Unlock()
		// the page host wants a frame at least every 2-3 s while shown; unchanged ones are skipped otherwise
		if pageDir != "" && (shown || last == nil) && (!bytes.Equal(frame, last) || time.Since(u.lastOut) > 2*time.Second) {
			writeFrame(pageDir, frame)
			last = frame
			u.lastOut = time.Now()
		}
	}
}

// exitToMPC asks mpccloudsync-screen to give the screen back to MPC (u.mu is held, as for every tap).
// It logs why.
func (u *UI) exitToMPC(why string) {
	if u.pageDir == "" {
		return
	}
	tmp := filepath.Join(u.pageDir, ".exit.new") // renamed, so it's never read half written
	err := os.WriteFile(tmp, []byte(why), 0o644)
	if err == nil {
		err = os.Rename(tmp, filepath.Join(u.pageDir, "exit"))
	}
	if err != nil {
		u.Toast("Couldn't return to the MPC. Details: " + err.Error())
		return
	}
	u.leaving, u.pressed = true, image.Rectangle{}
	u.Invalidate()
}

// writeRaw writes frame.raw for mpccloudsync-screen: "MCSF", width, height and 0 (little-endian), then RGBA pixels.
func writeRaw(dir string, img *image.RGBA) {
	head := make([]byte, 16)
	copy(head, "MCSF")
	binary.LittleEndian.PutUint32(head[4:], uint32(img.Rect.Dx()))
	binary.LittleEndian.PutUint32(head[8:], uint32(img.Rect.Dy()))
	tmp := filepath.Join(dir, ".frame.raw.new")
	os.Remove(tmp)
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	_, err1 := f.Write(head)
	_, err2 := f.Write(img.Pix)
	if f.Close() == nil && err1 == nil && err2 == nil {
		os.Rename(tmp, filepath.Join(dir, "frame.raw"))
	}
}

func writeFrame(dir string, b []byte) {
	tmp := filepath.Join(dir, ".frame.png.new")
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return
	}
	os.Rename(tmp, filepath.Join(dir, "frame.png"))
}

// verb gives the word that goes with n things.
func verb(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return commas(n) + " " + many
}
