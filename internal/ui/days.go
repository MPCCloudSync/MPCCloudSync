package ui

import (
	"image"
	"strconv"

	"mpccloudsync.com/cloudsync/internal/app"
)

// daysScreen is a number pad for Free up after: type any number of days, or pick Never (or the default, for a
// folder).
type daysScreen struct {
	title        string
	cur          int // what it is now (-1 default, 0 never)
	allowDefault bool
	set          func(days int) error
	typed        string
}

func (d *daysScreen) Title() string { return d.title }

func (d *daysScreen) Draw(u *UI, c *Canvas, body image.Rectangle, s *app.Snapshot) {
	// left: the number, and the other choices
	left := image.Rect(28, body.Min.Y+24, 600, body.Max.Y-24)
	c.RoundRect(left, 18, cPanel)
	x := left.Min.X + 36
	c.Text(x, left.Min.Y+56, "Free up files not opened for", 22, false, cDim)
	shown, col := d.typed, cText
	if shown == "" {
		shown, col = daysText(d.cur), cFaint
		if d.cur < 0 {
			shown = "Default (" + daysText(s.FreeUpDays) + ")"
		}
	} else {
		n, _ := strconv.Atoi(d.typed)
		shown = daysText(n)
	}
	box := image.Rect(x, left.Min.Y+84, left.Max.X-36, left.Min.Y+184)
	c.RoundRect(box, 14, cPanel2)
	c.TextCenter(box, shown, 44, true, col)
	hint := "Enter 1 to " + commas(app.MaxFreeUpDays) + " days. Opening a file restarts its count."
	c.Paragraph(x, box.Max.Y+40, left.Dx()-72, hint, 20, false, cDim, 28)
	by := left.Max.Y - 96
	bw := (left.Dx() - 72 - 16) / 2
	u.button(c, image.Rect(x, by, x+bw, by+72), "Never", false, func() { d.save(u, 0) })
	if d.allowDefault {
		u.button(c, image.Rect(x+bw+16, by, x+2*bw+16, by+72), "Use default", false, func() { d.save(u, -1) })
	}

	// right: the pad
	pad := image.Rect(628, body.Min.Y+24, u.w-28, body.Max.Y-24)
	kw, kh, gap := (pad.Dx()-2*16)/3, (pad.Dy()-3*16)/4, 16
	keys := []string{"1", "2", "3", "4", "5", "6", "7", "8", "9", "Delete", "0", "Save"}
	for i, k := range keys {
		k := k
		col, row := i%3, i/3
		r := image.Rect(pad.Min.X+col*(kw+gap), pad.Min.Y+row*(kh+gap), pad.Min.X+col*(kw+gap)+kw, pad.Min.Y+row*(kh+gap)+kh)
		switch k {
		case "Save":
			n, err := strconv.Atoi(d.typed)
			ok := err == nil && n >= 1 && n <= app.MaxFreeUpDays
			u.button(c, r, "Save", ok, func() {
				if ok {
					d.save(u, n)
				}
			})
		case "Delete":
			u.button(c, r, "Delete", false, func() {
				if d.typed != "" {
					d.typed = d.typed[:len(d.typed)-1]
				}
			})
		default:
			u.button(c, r, k, false, func() {
				if len(d.typed) < 4 && !(d.typed == "" && k == "0") {
					d.typed += k
				}
			})
		}
	}
}

func (d *daysScreen) save(u *UI, days int) {
	if err := d.set(days); err != nil { // a config save: quick, and done here so the screen closes with it
		u.Fail(err)
		return
	}
	u.Pop()
}
