package ui

import (
	"fmt"
	"image"

	"mpccloudsync.com/cloudsync/internal/app"
)

// updateScreen is Update now: download and check the new version, ask, install.
type updateScreen struct{}

func (*updateScreen) Title() string { return "Update Cloud Sync" }

func (*updateScreen) Draw(u *UI, c *Canvas, body image.Rectangle, s *app.Snapshot) {
	up := s.Update
	if up == nil {
		up = &app.UpdateView{}
	}
	in := up.Install
	x, w := body.Min.X+80, body.Dx()-160
	y := body.Min.Y + 80
	head := func(t string) {
		c.Text(x, y, t, 34, true, cText)
		y += 54
	}
	para := func(t string, col interface{ RGBA() (r, g, b, a uint32) }) {
		y = c.Paragraph(x, y, w, t, 24, false, col, 34) + 18
	}
	btn := image.Rect(x, body.Max.Y-130, x+300, body.Max.Y-50)
	btn2 := btn.Add(image.Pt(330, 0))
	switch {
	case in != nil && in.State == "downloading":
		head("Getting Cloud Sync " + in.Version + "...")
		pct := ""
		if in.Total > 0 {
			pct = fmt.Sprintf(" %d%%", in.Done*100/in.Total)
		}
		para("Downloading and checking the update"+pct+". Nothing changes on the MPC until you install it.", cDim)
		bar := image.Rect(x, y, x+w, y+14)
		c.RoundRect(bar, 7, cPanel2)
		if in.Total > 0 {
			c.RoundRect(image.Rect(x, y, x+int(int64(w)*in.Done/in.Total), y+14), 7, cAccent)
		}
	case in != nil && in.State == "ready":
		head("Install Cloud Sync " + in.Version + "?")
		if up.Message != "" {
			para(up.Message, cText)
		}
		if in.RestartsMPC {
			para("This update also changes the Menu tile, so the MPC restarts. Save your project first. Syncing continues afterward.", cWarn)
		} else {
			para("Cloud Sync restarts in a few seconds. The MPC keeps running, and syncing continues afterward.", cDim)
		}
		u.button(c, btn, "Install", true, func() { u.Do(u.App.ApplyUpdate, "") })
		u.button(c, btn2, "Not now", false, func() { u.App.CancelUpdate(); u.Pop() })
	case in != nil && in.State == "installing":
		head("Installing Cloud Sync " + in.Version)
		if in.RestartsMPC {
			para("The MPC restarts in a moment. Afterward, press Menu and tap Cloud Sync.", cDim)
		} else {
			para("Cloud Sync restarts in a moment, and this screen returns with the new version.", cDim)
		}
	case in != nil && in.State == "error":
		head("Couldn't update")
		para(in.Err, cBad)
		para("Nothing was changed. You can also update by running the install command again. It's at mpccloudsync.com/setup.html.", cDim)
		u.button(c, btn, "Try again", true, func() { u.Do(u.App.PrepareUpdate, "") })
		u.button(c, btn2, "Close", false, func() { u.App.CancelUpdate(); u.Pop() })
	case up.Newer == "":
		head("Cloud Sync " + up.Current + " is up to date")
		u.button(c, btn, "Close", false, func() { u.Pop() })
	case !up.CanUpdate:
		head("Cloud Sync " + up.Newer + " is available")
		para("This version can't be installed from here. To install it, run the install command again. It's at mpccloudsync.com/setup.html.", cDim)
		u.button(c, btn, "Close", false, func() { u.Pop() })
	default:
		head("Cloud Sync " + up.Newer + " is available")
		para("This MPC has "+up.Current+".", cDim)
		if up.Message != "" {
			para(up.Message, cText)
		}
		para("Update now downloads and checks the update first. Cloud Sync asks before it installs anything.", cDim)
		u.button(c, btn, "Update now", true, func() { u.Do(u.App.PrepareUpdate, "") })
		u.button(c, btn2, "Not now", false, func() { u.Pop() })
	}
}
