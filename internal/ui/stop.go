package ui

import (
	"fmt"
	"image"

	"mpccloudsync.com/cloudsync/internal/app"
	"mpccloudsync.com/cloudsync/internal/vault"
)

// stopScreen asks how Cloud Sync Folders stop syncing, on their own or when signing out: leave the files that
// are only in the cloud there (nothing downloaded), or bring everything back (only offered when it fits).
type stopScreen struct {
	rootID  string // one folder, or
	account string // every folder of an account, then sign out
	label   string

	measured   bool
	need, free int64 // to download; free on the drive (-1 unknown; the least free when there are several)
}

func (st *stopScreen) Title() string {
	if st.account != "" {
		return "Sign out of " + st.label
	}
	return "Stop syncing " + st.label
}

func (st *stopScreen) roots(s *app.Snapshot) []app.RootView {
	var out []app.RootView
	for _, r := range s.Roots {
		if r.Kind != string(vault.KindBackup) && (r.ID == st.rootID || st.account != "" && r.Account == st.account) {
			out = append(out, r)
		}
	}
	return out
}

func (st *stopScreen) Draw(u *UI, c *Canvas, body image.Rectangle, s *app.Snapshot) {
	rs := st.roots(s)
	if !st.measured {
		st.measured, st.free = true, -1
		for _, r := range rs {
			need, free := u.App.BringBackNeed(r.ID)
			st.need += need
			if free >= 0 && (st.free < 0 || free < st.free) {
				st.free = free
			}
		}
	}
	local, cloudOnly := 0, 0
	var localBytes int64
	for _, r := range rs {
		local += r.Status.LocalFiles
		localBytes += r.Status.LocalBytes
		cloudOnly += r.Status.CloudOnly
	}
	which := "The folder"
	if len(rs) > 1 || st.account != "" {
		which = "Each Cloud Sync Folder"
	}
	cw := (u.w - 28*3) / 2
	single := cloudOnly == 0 && local > 0 // every file is on the MPC: nothing to choose
	for _, r := range rs {
		if st := r.Status.State; st == "starting" || st == "listing" || st == "error" {
			single = false // what is in the cloud isn't known yet
		}
	}
	if single {
		cw = u.w - 28*2
	}
	card := func(i int, title, text, btn string, ok bool, why string, do func()) {
		r := image.Rect(28+i*(cw+28), body.Min.Y+28, 28+i*(cw+28)+cw, body.Max.Y-28)
		c.RoundRect(r, 18, cPanel)
		c.Text(r.Min.X+32, r.Min.Y+64, title, 30, true, cText)
		y := c.Paragraph(r.Min.X+32, r.Min.Y+116, cw-64, text, 22, false, cDim, 32)
		if why != "" {
			c.Paragraph(r.Min.X+32, y+12, cw-64, why, 22, true, cWarn, 32)
		}
		u.button(c, image.Rect(r.Min.X+32, r.Max.Y-104, r.Max.X-32, r.Max.Y-32), btn, ok, func() {
			if ok {
				do()
			}
		})
	}
	if single {
		card(0, "Every file is on the MPC", fmt.Sprintf("%s becomes a plain folder with %s, %s in all. Nothing is deleted "+
			"on the MPC or in the cloud.", which, plural(local, "file", "files"), formatBytes(localBytes)), st.verb(), true, "",
			func() { st.run(u, false) })
		return
	}
	leave := fmt.Sprintf("Nothing is downloaded, so this works without free space or internet. %s becomes a plain folder "+
		"with the %s already on the MPC, %s in all. The %s only in the cloud %s there and %s listed in \"%s\" in the folder.",
		which, plural(local, "file", "files"), formatBytes(localBytes), plural(cloudOnly, "file", "files"),
		verb(cloudOnly, "remains", "remain"), verb(cloudOnly, "is", "are"), app.NoteName)
	card(0, "Leave them in the cloud", leave, st.verb(), true, "", func() { st.run(u, false) })

	back := fmt.Sprintf("First downloads the %s only in the cloud, %s in all. Then %s becomes a plain folder with "+
		"every file. This can take a while.", plural(cloudOnly, "file", "files"), formatBytes(st.need), lower(which))
	ok, why := true, ""
	if st.free >= 0 && st.need+64<<20 > st.free {
		ok, why = false, "Not enough space. The drive has "+formatBytes(st.free)+" free."
	}
	card(1, "Bring everything back", back, "Download and "+lower(st.verb()), ok, why, func() { st.run(u, true) })
}

func (st *stopScreen) verb() string {
	if st.account != "" {
		return "Sign out"
	}
	return "Stop syncing"
}

func (st *stopScreen) run(u *UI, bringBack bool) {
	id, acct := st.rootID, st.account
	if acct != "" {
		u.Do(func() error { return u.App.RemoveAccount(acct, bringBack) }, "Signed out.")
	} else if bringBack {
		u.Do(func() error { return u.App.RemoveRoot(id, false) }, "Stopped syncing the folder.")
	} else {
		u.Do(func() error { return u.App.RemoveRootLeaveInCloud(id) }, "Stopped syncing the folder.")
	}
	u.Home()
}

func lower(s string) string {
	if s == "" {
		return s
	}
	b := []byte(s)
	if b[0] >= 'A' && b[0] <= 'Z' {
		b[0] += 'a' - 'A'
	}
	return string(b)
}
