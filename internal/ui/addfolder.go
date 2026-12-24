package ui

import (
	"image"
	"image/color"

	"mpccloudsync.com/cloudsync/internal/app"
)

// addFolderScreen is + Add folder: first, where the files are now. On the MPC: choose the folder, then where it
// syncs to and its type. In the cloud: choose a OneDrive account (Google Drive can't show folders it didn't create),
// then the folder, which becomes a Cloud Sync Folder. It also comes right after signing in to a new account:
// then it says which one, and another account can be added from here.
type addFolderScreen struct {
	acct string // the account just signed in to: it's chosen already
}

func (a *addFolderScreen) Title() string { return "Add a folder" }

func (a *addFolderScreen) Draw(u *UI, c *Canvas, body image.Rectangle, s *app.Snapshot) {
	top := body.Min.Y
	for _, v := range s.Accounts {
		if a.acct == "" || v.ID != a.acct {
			continue
		}
		// just signed in: which account, and a way to add the next one without leaving
		r := image.Rect(28, top+24, u.w-28, top+112)
		c.RoundRect(r, 16, cPanel)
		if !c.brand(v.Provider, r.Min.X+56, r.Min.Y+44, 48) {
			c.iconCloud(r.Min.X+56, r.Min.Y+44, 40, cDim)
		}
		c.TextIn(image.Rect(r.Min.X+104, r.Min.Y+10, r.Max.X-370, r.Min.Y+48), "Signed in to "+v.Label, 26, true, cText)
		c.TextIn(image.Rect(r.Min.X+104, r.Min.Y+46, r.Max.X-370, r.Max.Y-10), v.Email, 20, false, cDim)
		u.button(c, image.Rect(r.Max.X-346, r.Min.Y+12, r.Max.X-12, r.Max.Y-12), "+ Add another account", false, func() { u.Push(&providerScreen{}) })
		top += 104
	}
	c.Text(28, top+56, "Where are the files now?", 28, true, cText)
	cw := (u.w - 28*3) / 2
	card := func(i int, title string, col color.RGBA, text, link string, icon func(x, y int), do func()) {
		r := image.Rect(28+i*(cw+28), top+90, 28+i*(cw+28)+cw, body.Max.Y-28)
		c.RoundRect(r, 18, cPanel)
		icon(r.Min.X+64, r.Min.Y+72)
		c.Text(r.Min.X+120, r.Min.Y+84, title, 30, true, col)
		y := c.Paragraph(r.Min.X+32, r.Min.Y+160, cw-64, text, 22, false, cDim, 32)
		if link != "" {
			c.TextIn(image.Rect(r.Min.X+32, y, r.Max.X-32, y+40), link, 24, true, cAccent)
		}
		c.iconChevron(r.Max.X-36, r.Min.Y+72, 28, false, cDim)
		u.onTap(r, do)
	}
	card(0, "A folder on the MPC", cText,
		"A folder on an SD card or USB drive, such as Projects or Samples. Next, you choose where it syncs to, OneDrive or Google Drive, and whether it's a Cloud Sync Folder or a Backup Folder.", "",
		func(x, y int) { c.iconMPC(x, y, 60, cAccent, cPanel) },
		func() { u.Push(&localBrowseScreen{acct: a.acct}) })
	if len(s.Accounts) > 0 && !hasOneDrive(s) { // only Google Drive: say why it can't, and give the way forward
		card(1, "A folder in the cloud", cDim,
			"This works only with OneDrive. Google Drive lets Cloud Sync see only the files it creates, so a folder that's already there can't be added.", "Add a OneDrive account",
			func(x, y int) { c.iconCloud(x, y-4, 60, cDim) },
			func() { u.Push(&signInScreen{provider: "onedrive"}) })
		return
	}
	card(1, "A folder in the cloud", cText,
		"A folder that's already in OneDrive, such as a sample library you uploaded from your computer. It appears in the MPC's Browser as a Cloud Sync Folder, and its files download when you open them.", "",
		func(x, y int) { c.iconCloud(x, y-4, 60, cAccent) },
		func() { u.startAddCloud(u.App.Snapshot(), a.acct) })
}

// startAdd begins + Add folder; with no account yet, it signs in first.
func (u *UI) startAdd(s *app.Snapshot) {
	if len(s.Accounts) == 0 {
		u.Push(&providerScreen{})
		return
	}
	u.Push(&addFolderScreen{})
}

// cloudAccountScreen chooses the account for a folder that's already in the cloud. OneDrive accounts can be chosen;
// Google Drive accounts are shown grayed out with the reason, so it's clear why they can't.
type cloudAccountScreen struct{ st listState }

func (p *cloudAccountScreen) Title() string { return "Which account is the folder in?" }

func (p *cloudAccountScreen) Draw(u *UI, c *Canvas, body image.Rectangle, s *app.Snapshot) {
	view := image.Rect(28, body.Min.Y+30, u.w-40, body.Max.Y-24)
	u.list(c, view, &p.st, len(s.Accounts), 100, 14, func(c *Canvas, i int, r image.Rectangle) {
		a := s.Accounts[i]
		c.RoundRect(r, 14, cPanel)
		if !c.brand(a.Provider, r.Min.X+48, r.Min.Y+50, 44) {
			c.iconCloud(r.Min.X+48, r.Min.Y+50, 40, cDim)
		}
		if a.Provider == "gdrive" {
			c.TextIn(image.Rect(r.Min.X+96, r.Min.Y+12, r.Max.X-300, r.Min.Y+50), a.Label, 26, true, cFaint)
			c.TextIn(image.Rect(r.Min.X+96, r.Min.Y+48, r.Max.X-300, r.Max.Y-10), "Google Drive lets Cloud Sync see only the files it creates.", 20, false, cFaint)
			c.TextRight(image.Rect(r.Max.X-300, r.Min.Y, r.Max.X-28, r.Max.Y), "Not supported", 22, true, cFaint)
		} else {
			c.TextIn(image.Rect(r.Min.X+96, r.Min.Y+12, r.Max.X-300, r.Min.Y+50), a.Label, 26, true, cText)
			c.TextIn(image.Rect(r.Min.X+96, r.Min.Y+48, r.Max.X-300, r.Max.Y-10), a.Email, 20, false, cDim)
			c.iconChevron(r.Max.X-30, r.Min.Y+50, 28, false, cDim)
			u.onTap(r, func() {
				u.Pop()
				u.Push(&remoteBrowseScreen{acct: a.ID, label: a.Label, path: "/"})
			})
		}
	})
}

func hasOneDrive(s *app.Snapshot) bool {
	for _, a := range s.Accounts {
		if a.Provider != "gdrive" {
			return true
		}
	}
	return false
}
