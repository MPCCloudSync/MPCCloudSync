package ui

import (
	"fmt"
	"image"
	"image/color"
	"strconv"
	"strings"
	"time"
)

func itoa(n int) string { return strconv.Itoa(n) }

func formatBytes(n int64) string {
	switch {
	case n < 1000:
		return fmt.Sprintf("%d B", n)
	case n < 1000*1000:
		return fmt.Sprintf("%.0f KB", float64(n)/1e3)
	case n < 1000*1000*1000:
		return fmt.Sprintf("%.1f MB", float64(n)/1e6)
	case n < 1000*1000*1000*1000:
		return fmt.Sprintf("%.1f GB", float64(n)/1e9)
	}
	return fmt.Sprintf("%.1f TB", float64(n)/1e12)
}

func ago(t time.Time) string {
	if t.IsZero() {
		return "not yet"
	}
	d := time.Since(t)
	switch {
	case d < 10*time.Second:
		return "just now"
	case d < time.Minute:
		return fmt.Sprintf("%d s ago", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%d min ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%d h ago", int(d.Hours()))
	}
	return t.Format("Jan 2")
}

func daysText(d int) string {
	switch {
	case d < 0:
		return "Default"
	case d == 0:
		return "Never"
	case d == 1:
		return "1 day"
	}
	return commas(d) + " days"
}

// The - and + buttons step through these (Never last); tap the number to type any number of days.
var dayChoices = []int{7, 14, 30, 60, 90, 180, 365, 730, 0}

func stepDays(cur, dir int, allowDefault bool) int {
	choices := dayChoices
	if allowDefault {
		choices = append([]int{-1}, dayChoices...)
	}
	// where cur is in the list; a typed number (45) sits between its neighbours
	rank := func(v int) int {
		switch v {
		case -1:
			return -1
		case 0:
			return 1 << 30 // Never is after the longest
		}
		return v
	}
	if dir > 0 {
		for _, v := range choices {
			if rank(v) > rank(cur) {
				return v
			}
		}
		return cur
	}
	for i := len(choices) - 1; i >= 0; i-- {
		if rank(choices[i]) < rank(cur) {
			return choices[i]
		}
	}
	return cur
}

// sectionLabel draws a small capitals heading.
func sectionLabel(c *Canvas, x, y int, s string) {
	c.Text(x, y, strings.ToUpper(s), 18, true, cFaint)
}

// toggle draws a labelled switch row; tapping anywhere on the row flips it.
func (u *UI) toggle(c *Canvas, r image.Rectangle, label, sub string, on bool, f func(bool)) {
	c.RoundRect(r, 14, cPanel)
	ty := r.Min.Y + r.Dy()/2 + 9
	if sub != "" {
		ty = r.Min.Y + 40
		c.TextIn(image.Rect(r.Min.X+24, r.Min.Y+48, r.Max.X-130, r.Min.Y+80), sub, 20, false, cDim)
	}
	c.Text(r.Min.X+24, ty, Ellipsize(label, r.Dx()-160, 26, true), 26, true, cText)
	sw := image.Rect(r.Max.X-108, r.Min.Y+r.Dy()/2-20, r.Max.X-24, r.Min.Y+r.Dy()/2+20)
	if on {
		c.RoundRect(sw, 20, cAccent)
		c.Circle(sw.Max.X-20, sw.Min.Y+20, 15, cWhite)
	} else {
		c.RoundRect(sw, 20, cLine)
		c.Circle(sw.Min.X+20, sw.Min.Y+20, 15, cDim)
	}
	u.onTap(r.Add(image.Pt(c.DX, c.DY)), func() { f(!on) })
}

// stepper draws "label   [-] value [+]".
func (u *UI) stepper(c *Canvas, r image.Rectangle, label, sub, value string, minus, plus func(), onValue ...func()) {
	c.RoundRect(r, 14, cPanel)
	ty := r.Min.Y + r.Dy()/2 + 9
	if sub != "" {
		ty = r.Min.Y + 40
		c.TextIn(image.Rect(r.Min.X+24, r.Min.Y+48, r.Max.X-410, r.Min.Y+80), sub, 20, false, cDim)
	}
	c.Text(r.Min.X+24, ty, Ellipsize(label, r.Dx()-440, 26, true), 26, true, cText)
	mb := image.Rect(r.Max.X-388, r.Min.Y+r.Dy()/2-28, r.Max.X-324, r.Min.Y+r.Dy()/2+28)
	pb := image.Rect(r.Max.X-88, mb.Min.Y, r.Max.X-24, mb.Max.Y)
	c.RoundRect(mb, 12, cPanel2)
	c.Stroke([]image.Point{{mb.Min.X + 20, mb.Min.Y + 28}, {mb.Max.X - 20, mb.Min.Y + 28}}, 4, cText)
	c.RoundRect(pb, 12, cPanel2)
	c.iconPlus(pb.Min.X+32, pb.Min.Y+28, 24, cText)
	c.TextCenter(image.Rect(mb.Max.X+6, r.Min.Y, pb.Min.X-6, r.Max.Y), value, 24, true, cText)
	u.onTap(mb.Add(image.Pt(c.DX, c.DY)), minus)
	u.onTap(pb.Add(image.Pt(c.DX, c.DY)), plus)
	if len(onValue) > 0 && onValue[0] != nil { // the value itself opens a number pad
		vr := image.Rect(mb.Max.X+6, mb.Min.Y, pb.Min.X-6, mb.Max.Y)
		c.Stroke([]image.Point{{vr.Min.X + 16, vr.Max.Y + 2}, {vr.Max.X - 16, vr.Max.Y + 2}}, 2, cFaint)
		u.onTap(vr.Add(image.Pt(c.DX, c.DY)), onValue[0])
	}
}

// row draws a tappable list row with a chevron.
func (u *UI) row(c *Canvas, r image.Rectangle, title, sub, right string, rightCol color.Color, f func()) {
	c.RoundRect(r, 14, cPanel)
	if sub != "" {
		c.TextIn(image.Rect(r.Min.X+24, r.Min.Y+12, r.Max.X-260, r.Min.Y+50), title, 26, true, cText)
		c.TextIn(image.Rect(r.Min.X+24, r.Min.Y+48, r.Max.X-260, r.Max.Y-10), sub, 20, false, cDim)
	} else {
		c.TextIn(image.Rect(r.Min.X+24, r.Min.Y, r.Max.X-260, r.Max.Y), title, 26, true, cText)
	}
	if right != "" {
		c.TextRight(image.Rect(r.Max.X-300, r.Min.Y, r.Max.X-56, r.Max.Y), right, 22, true, rightCol)
	}
	if f != nil {
		c.iconChevron(r.Max.X-30, r.Min.Y+r.Dy()/2, 28, false, cDim)
		u.onTap(r.Add(image.Pt(c.DX, c.DY)), f)
	}
}

// list lays out rows of height rowH in view, scrolled by st; draw is called for each visible row.
func (u *UI) list(c *Canvas, view image.Rectangle, st *listState, n, rowH, gap int, draw func(c *Canvas, i int, r image.Rectangle)) {
	st.view = view.Dy()
	st.content = n*(rowH+gap) - gap
	st.clamp()
	u.hits = append(u.hits, hit{r: view, list: st})
	cc := c.clipped(view)
	first := st.offset / (rowH + gap)
	for i := first; i < n; i++ {
		y := view.Min.Y + i*(rowH+gap) - st.offset
		if y > view.Max.Y {
			break
		}
		r := image.Rect(view.Min.X, y, view.Max.X, y+rowH)
		before := len(u.hits)
		draw(cc, i, r)
		// taps only where the row is visible
		for k := before; k < len(u.hits); k++ {
			u.hits[k].r = u.hits[k].r.Intersect(view)
		}
	}
	if st.content > st.view {
		// a scroll bar, and arrows for the MPC's buttons-first users
		track := image.Rect(view.Max.X+6, view.Min.Y, view.Max.X+12, view.Max.Y)
		c.RoundRect(track, 3, cPanel)
		h := track.Dy() * st.view / st.content
		if h < 40 {
			h = 40
		}
		y := track.Min.Y + (track.Dy()-h)*st.offset/max(1, st.content-st.view)
		c.RoundRect(image.Rect(track.Min.X, y, track.Max.X, y+h), 3, cDim)
	}
}

// scrollButtons draws up/down buttons for a list (drags also work).
func (u *UI) scrollButtons(c *Canvas, x, y int, st *listState) {
	if st.content <= st.view {
		return
	}
	up := image.Rect(x, y, x+64, y+56)
	dn := image.Rect(x+76, y, x+140, y+56)
	c.RoundRect(up, 12, cPanel2)
	c.iconArrowUp(up.Min.X+32, up.Min.Y+28, 26, cText)
	c.RoundRect(dn, 12, cPanel2)
	c.iconArrowDown(dn.Min.X+32, dn.Min.Y+28, 26, cText)
	u.onTap(up, func() { st.offset -= st.view * 3 / 4; st.clamp() })
	u.onTap(dn, func() { st.offset += st.view * 3 / 4; st.clamp() })
}

func progressBar(c *Canvas, r image.Rectangle, frac float64, col color.Color) {
	c.RoundRect(r, float64(r.Dy())/2, cLine)
	if frac > 0 {
		w := int(float64(r.Dx()) * frac)
		if w < r.Dy() {
			w = r.Dy()
		}
		c.RoundRect(image.Rect(r.Min.X, r.Min.Y, r.Min.X+w, r.Max.Y), float64(r.Dy())/2, col)
	}
}

// commas writes 8700 as "8,700".
func commas(n int) string {
	s := itoa(n)
	for i := len(s) - 3; i > 0 && s[i-1] != '-'; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
