package ui

import (
	"image"

	"mpccloudsync.com/cloudsync/internal/app"
)

// addFolderScreen is + Add folder: first, where the files are now. On the MPC: choose the folder, then where it
// syncs to and its type. In the cloud: choose a OneDrive account, then the folder, which becomes a Cloud Sync Folder.
// Google Drive can't show folders Cloud Sync didn't create, so with Google Drive, only a folder on the MPC is offered.
// This screen also comes right after signing in to a new account: then it says which one, and another account can be
// added from here.
type addFolderScreen struct {
	acct string // the account just signed in to: it's chosen already
}

func (a *addFolderScreen) Title() string { return "Add a folder" }

func (a *addFolderScreen) Draw(u *UI, c *Canvas, body image.Rectangle, s *app.Snapshot) {
	top := body.Min.Y
	inCloud := len(s.Accounts) == 0 || len(oneDrives(s)) > 0
	for _, v := range s.Accounts {
		if a.acct == "" || v.ID != a.acct {
			continue
		}
		inCloud = v.Provider != "gdrive"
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
	n, bottom, text := 2, body.Max.Y-28, "A folder on an SD card or USB drive, such as Projects or Samples. Next, you choose where it syncs to, OneDrive or Google Drive, and whether it's a Cloud Sync Folder or a Backup Folder."
	if inCloud {
		c.Text(28, top+56, "Where are the files now?", 28, true, cText)
		top += 90
	} else { // one choice: nothing to ask
		n, text = 1, "Sync a folder on an SD card or USB drive, such as Projects or Samples, with Google Drive. Next, you choose the folder, and whether it's a Cloud Sync Folder or a Backup Folder."
		top += 24
		bottom = top + 260
	}
	cw := (u.w - 28*(n+1)) / n
	card := func(i int, title, text string, icon func(x, y int), do func()) {
		r := image.Rect(28+i*(cw+28), top, 28+i*(cw+28)+cw, bottom)
		c.RoundRect(r, 18, cPanel)
		icon(r.Min.X+64, r.Min.Y+72)
		c.Text(r.Min.X+120, r.Min.Y+84, title, 30, true, cText)
		c.Paragraph(r.Min.X+32, r.Min.Y+160, cw-64, text, 22, false, cDim, 32)
		c.iconChevron(r.Max.X-36, r.Min.Y+72, 28, false, cDim)
		u.onTap(r, do)
	}
	card(0, "A folder on the MPC", text,
		func(x, y int) { c.iconMPC(x, y, 60, cAccent, cPanel) },
		func() { u.Push(&localBrowseScreen{acct: a.acct}) })
	if !inCloud {
		return
	}
	card(1, "A folder in the cloud",
		"A folder that's already in OneDrive, such as a sample library you uploaded from your computer. It appears in the MPC's Browser as a Cloud Sync Folder, and its files download when you open them.",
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

// cloudAccountScreen chooses the account for a folder that's already in the cloud. It lists only OneDrive accounts:
// Google Drive can't show folders Cloud Sync didn't create.
type cloudAccountScreen struct{ st listState }

func (p *cloudAccountScreen) Title() string { return "Which account is the folder in?" }

func (p *cloudAccountScreen) Draw(u *UI, c *Canvas, body image.Rectangle, s *app.Snapshot) {
	view := image.Rect(28, body.Min.Y+30, u.w-40, body.Max.Y-24)
	accts := oneDrives(s)
	u.list(c, view, &p.st, len(accts), 100, 14, func(c *Canvas, i int, r image.Rectangle) {
		a := accts[i]
		c.RoundRect(r, 14, cPanel)
		if !c.brand(a.Provider, r.Min.X+48, r.Min.Y+50, 44) {
			c.iconCloud(r.Min.X+48, r.Min.Y+50, 40, cDim)
		}
		c.TextIn(image.Rect(r.Min.X+96, r.Min.Y+12, r.Max.X-60, r.Min.Y+50), a.Label, 26, true, cText)
		c.TextIn(image.Rect(r.Min.X+96, r.Min.Y+48, r.Max.X-60, r.Max.Y-10), a.Email, 20, false, cDim)
		c.iconChevron(r.Max.X-30, r.Min.Y+50, 28, false, cDim)
		u.onTap(r, func() {
			u.Pop()
			u.Push(&remoteBrowseScreen{acct: a.ID, label: a.Label, path: "/"})
		})
	})
}

// oneDrives are the accounts a folder that's already in the cloud can come from.
func oneDrives(s *app.Snapshot) []app.AccountView {
	var out []app.AccountView
	for _, a := range s.Accounts {
		if a.Provider != "gdrive" {
			out = append(out, a)
		}
	}
	return out
}
