package ui

import (
	"fmt"
	"image"

	"mpccloudsync.com/cloudsync/internal/app"
	"mpccloudsync.com/cloudsync/internal/vault"
)

// uninstallScreen removes Cloud Sync from the MPC. It says, folder by folder, what remains on the MPC: every file
// that's on the MPC remains where it is (a Cloud Sync Folder becomes a plain folder in the same place), and files in
// the cloud only aren't downloaded unless the person turns Download on for that folder, which is offered only when
// they fit on the drive. Nothing is deleted from the cloud.
type uninstallScreen struct {
	plan     []app.UninstallFolder
	measured bool
	download map[string]bool
	list     listState
}

func (us *uninstallScreen) Title() string { return "Uninstall Cloud Sync" }

func (us *uninstallScreen) Draw(u *UI, c *Canvas, body image.Rectangle, s *app.Snapshot) {
	if !us.measured {
		us.measured, us.plan, us.download = true, u.App.UninstallPlan(), map[string]bool{}
	}
	y := c.Paragraph(28, body.Min.Y+44, u.w-56, "Every folder stops syncing, and Cloud Sync is removed from the MPC. The files "+
		"on the MPC remain where they are, and nothing is deleted from OneDrive or Google Drive. The MPC restarts.", 22, false, cDim, 32)

	// what each folder becomes
	view := image.Rect(28, y+12, u.w-40, body.Max.Y-124)
	if len(us.plan) == 0 {
		c.Paragraph(28, view.Min.Y+20, u.w-56, "No folders are syncing.", 24, true, cText, 34)
	}
	fitsAlone := func(f app.UninstallFolder) bool {
		return f.Free < 0 || f.CloudBytes+64<<20 <= f.Free
	}
	u.list(c, view, &us.list, len(us.plan), 112, 12, func(cc *Canvas, i int, r image.Rectangle) {
		f := us.plan[i]
		cc.RoundRect(r, 16, cPanel)
		kindIcon(cc, r.Min.X+48, r.Min.Y+50, f.Kind)
		right := r.Max.X - 24
		if f.CloudOnly > 0 {
			right = r.Max.X - 330
		}
		cc.TextIn(image.Rect(r.Min.X+92, r.Min.Y+12, right, r.Min.Y+50), f.Label, 26, true, cText)
		cc.ParagraphMax(r.Min.X+92, r.Min.Y+76, right-r.Min.X-92, uninstallLine(f, us.download[f.ID]), 19, false, cDim, 26, 2)
		if f.CloudOnly == 0 {
			return
		}
		// Download first: a switch, offered only when the folder's cloud-only files fit on its drive
		on, ok := us.download[f.ID], fitsAlone(f)
		sw := image.Rect(r.Max.X-108, r.Min.Y+30, r.Max.X-24, r.Min.Y+70)
		switch {
		case on:
			cc.RoundRect(sw, 20, cAccent)
			cc.Circle(sw.Max.X-20, sw.Min.Y+20, 15, cWhite)
		case ok:
			cc.RoundRect(sw, 20, cLine)
			cc.Circle(sw.Min.X+20, sw.Min.Y+20, 15, cDim)
		default:
			cc.RoundRect(sw, 20, cPanel2)
			cc.Circle(sw.Min.X+20, sw.Min.Y+20, 15, cLine)
		}
		label, col := "Download "+formatBytes(f.CloudBytes), cText
		if !ok {
			label, col = "Not enough space", cWarn
		}
		cc.TextRight(image.Rect(r.Max.X-320, r.Min.Y+26, r.Max.X-120, r.Min.Y+74), label, 20, true, col)
		if !ok {
			cc.TextRight(image.Rect(r.Max.X-320, r.Min.Y+74, r.Max.X-24, r.Min.Y+102), "Needs "+formatBytes(f.CloudBytes)+", "+formatBytes(f.Free)+" free", 17, false, cFaint)
			return
		}
		id := f.ID
		u.onTap(image.Rect(r.Max.X-320, r.Min.Y, r.Max.X, r.Max.Y), func() { us.download[id] = !us.download[id] })
	})

	// the bottom: what will download, Download all, and Uninstall
	fitting := 0
	var total int64
	for _, f := range us.plan {
		if f.CloudOnly > 0 && fitsAlone(f) {
			fitting++
		}
		if us.download[f.ID] {
			total += f.CloudBytes
		}
	}
	by := body.Max.Y - 100
	msg, mcol := "Nothing is downloaded.", cDim
	if total > 0 {
		msg = "Downloads " + formatBytes(total) + " first. This can take a while."
	}
	over := app.UninstallNeed(us.plan, us.download)
	if over != "" {
		msg, mcol = over, cWarn
	}
	x := 28
	if fitting > 1 { // turns every folder's download on at once, when each fits
		all := true
		for _, f := range us.plan {
			all = all && (f.CloudOnly == 0 || !fitsAlone(f) || us.download[f.ID])
		}
		label := "Download all"
		if all {
			label = "Download none"
		}
		u.button(c, image.Rect(x, by, x+260, by+72), label, false, func() {
			for _, f := range us.plan {
				if f.CloudOnly > 0 && fitsAlone(f) {
					us.download[f.ID] = !all
				}
			}
		})
		x += 284
	}
	c.ParagraphMax(x, by+10, u.w-28-340-x, msg, 20, true, mcol, 28, 2)
	ub := image.Rect(u.w-28-300, by, u.w-28, by+72)
	if over != "" { // what's chosen doesn't fit: nothing to do until it does
		c.RoundRect(ub, 14, cPanel2)
		c.TextCenter(ub, "Uninstall", 26, true, cFaint)
	} else {
		c.RoundRect(ub, 14, cBad)
		c.TextCenter(ub, "Uninstall", 26, true, cWhite)
	}
	u.onTap(ub, func() {
		if over != "" {
			return
		}
		dl := map[string]bool{}
		for k, v := range us.download {
			dl[k] = v
		}
		text := "Every folder stops syncing. The files on the MPC remain where they are, and Cloud Sync is removed. The MPC restarts. Nothing is deleted from the cloud."
		if total > 0 {
			text = "First downloads " + formatBytes(total) + ". Then every folder stops syncing, and Cloud Sync is removed. The MPC restarts. Nothing is deleted from the cloud."
		}
		u.Confirm("Uninstall Cloud Sync?", text, "Uninstall", true, func() {
			u.Do(func() error { return u.App.Uninstall(dl) }, "")
		})
	})
}

// uninstallLine says what a folder becomes when Cloud Sync is uninstalled.
func uninstallLine(f app.UninstallFolder, download bool) string {
	switch {
	case f.Kind == string(vault.KindBackup):
		return "Remains as it is, with all its files."
	case f.CloudOnly == 0:
		return fmt.Sprintf("Becomes a plain folder in the same place, with %s.", allFiles(f.LocalFiles))
	case download:
		return fmt.Sprintf("Downloads %s first. Then it becomes a plain folder in the same place, with every file.", plural(f.CloudOnly, "file", "files"))
	}
	return fmt.Sprintf("Becomes a plain folder with the %s on the MPC. %s in the cloud only remain there and are listed in a file in the folder.",
		plural(f.LocalFiles, "file", "files"), plural(f.CloudOnly, "file", "files"))
}

func allFiles(n int) string {
	switch n {
	case 0:
		return "no files"
	case 1:
		return "its 1 file"
	}
	return "all " + plural(n, "file", "files")
}
