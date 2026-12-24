package ui

import (
	"image"

	"mpccloudsync.com/cloudsync/internal/app"
)

// unsyncedScreen comes before an uninstall when changes haven't synced yet. The files are on the MPC and remain there, so
// nothing is lost either way: finish syncing first, or uninstall now. Uninstalling itself never syncs anything. It never
// uninstalls on its own when the syncing is done: that's always a tap.
type unsyncedScreen struct {
	download map[string]bool // the folders to download first, from the Uninstall screen
	bytes    int64           // what they take
	syncing  bool            // Finish syncing was tapped
	st       listState
}

func (us *unsyncedScreen) Title() string {
	return "Finish syncing first?"
}

func (us *unsyncedScreen) Draw(u *UI, c *Canvas, body image.Rectangle, s *app.Snapshot) {
	provs := map[string]string{}
	for _, a := range s.Accounts {
		provs[a.ID] = a.Provider
	}
	var rows []waitingRow
	stuck := "" // the first folder that can't sync now, and why
	for _, r := range s.Roots {
		for _, w := range r.Waiting {
			rows = append(rows, waitingRow{w: w, root: r.ID, label: r.Label, provider: provs[r.Account], dest: cloudPath(r.AccountLabel, r.RemotePath)})
		}
		if why := stuckWhy(r); stuck == "" && why != "" {
			stuck = Ellipsize(r.Label, 300, 20, true) + " can't sync now. " + why
		}
	}
	n := unsynced(s)
	by := body.Max.Y - 100
	now := image.Rect(u.w-28-300, by, u.w-28, by+72)
	if n == 0 {
		c.iconCheck(u.w/2, body.Min.Y+190, 48, cGood)
		c.TextCenter(image.Rect(0, body.Min.Y+230, u.w, body.Min.Y+270), "Everything has synced.", 26, true, cText)
		u.dangerButton(c, now, "Uninstall", func() { u.confirmUninstall(us.download, us.bytes, 0) })
		return
	}
	y := c.Paragraph(28, body.Min.Y+44, u.w-56, unsyncedText(n)+" Your files are saved on the MPC, and they remain there if you uninstall now. "+
		"To have these changes in the cloud too, finish syncing first.", 22, false, cDim, 32)
	u.waitingList(c, image.Rect(28, y+12, u.w-40, by-24), &us.st, rows)

	msg, col := "", cDim
	if us.syncing {
		msg = "Syncing. " + plural(n, "change", "changes") + " left."
		if stuck != "" {
			msg, col = stuck, cWarn
		}
	}
	c.ParagraphMax(28, by+10, u.w-28-2*300-24-56, msg, 20, true, col, 28, 2)
	u.dangerButton(c, now, "Uninstall now", func() { u.confirmUninstall(us.download, us.bytes, unsynced(s)) })
	finish := now.Sub(image.Pt(324, 0))
	if us.syncing {
		c.RoundRect(finish, 14, cPanel2)
		c.TextCenter(finish, "Finish syncing", 26, true, cFaint)
		return
	}
	var paused []string
	for _, r := range s.Roots {
		if r.Status.Pending > 0 && r.Status.State == "paused" {
			paused = append(paused, r.ID)
		}
	}
	u.button(c, finish, "Finish syncing", true, func() {
		us.syncing = true
		u.Do(func() error {
			for _, id := range paused { // they were asked to sync, so they aren't paused any more
				if err := u.App.SetRootPaused(id, false); err != nil {
					return err
				}
			}
			u.App.SyncNow("")
			return nil
		}, "")
	})
}

// stuckWhy is why a folder's waiting changes can't sync now, or "" when they can. A folder that's uploading isn't stuck,
// whatever its state says. The folder's own status text isn't used: it says other things first, such as conflicts.
func stuckWhy(r app.RootView) string {
	if r.Status.Pending == 0 || len(r.Status.Transfers) > 0 {
		return ""
	}
	switch r.Status.State {
	case "waiting":
		return "Its drive isn't connected."
	case "internal":
		return "It's on the internal drive."
	case "offline":
		return "The MPC is offline."
	case "signin":
		return "Sign in to its account again."
	case "paused":
		return "It's paused."
	case "error":
		return "To see why, tap the folder on the home screen."
	}
	return ""
}

// unsynced is how many changes haven't reached the cloud, in every folder.
func unsynced(s *app.Snapshot) (n int) {
	for _, r := range s.Roots {
		n += r.Status.Pending
	}
	return n
}

func unsyncedText(n int) string {
	if n == 1 {
		return "1 change hasn't synced yet."
	}
	return plural(n, "change", "changes") + " haven't synced yet."
}

func (u *UI) dangerButton(c *Canvas, r image.Rectangle, label string, do func()) {
	c.RoundRect(r, 14, cBad)
	c.TextCenter(r, label, 26, true, cWhite)
	u.onTap(r, do)
}

// confirmUninstall is the last question. n is how many changes haven't synced.
func (u *UI) confirmUninstall(download map[string]bool, bytes int64, n int) {
	text := "Every folder stops syncing. The files on the MPC remain where they are, and Cloud Sync is removed. Nothing is deleted from the cloud."
	if bytes > 0 {
		text = "First downloads " + formatBytes(bytes) + ". Then every folder stops syncing, and Cloud Sync is removed. Nothing is deleted from the cloud."
	}
	if n > 0 {
		text = unsyncedText(n) + " " + text
	}
	u.Confirm("Uninstall Cloud Sync?", text, "Uninstall", true, func() {
		u.Do(func() error { return u.App.Uninstall(download) }, "")
	})
}
