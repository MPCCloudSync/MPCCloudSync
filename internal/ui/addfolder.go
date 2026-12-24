package ui

import (
	"image"

	"mpccloudsync.com/cloudsync/internal/app"
)

// + Add folder: first the account, then where the files are now, then the folder. On the MPC, its type comes last. In
// the cloud, it becomes a Cloud Sync Folder. The account comes first, so every screen after it shows only what that
// account can do. With one account there's nothing to choose, and with none, signing in comes first.
func (u *UI) startAdd(s *app.Snapshot) {
	switch len(s.Accounts) {
	case 0:
		u.Push(&providerScreen{})
	case 1:
		u.Push(&addFolderScreen{acct: s.Accounts[0].ID})
	default:
		u.Push(&accountPickScreen{})
	}
}

// accountPickScreen chooses the account for a new folder. The list scrolls, and a new account can be added at its end.
type accountPickScreen struct{ st listState }

func (p *accountPickScreen) Title() string { return "Which account?" }

func (p *accountPickScreen) Draw(u *UI, c *Canvas, body image.Rectangle, s *app.Snapshot) {
	view := image.Rect(28, body.Min.Y+30, u.w-40, body.Max.Y-24)
	u.list(c, view, &p.st, len(s.Accounts)+1, 100, 14, func(cc *Canvas, i int, r image.Rectangle) {
		cc.RoundRect(r, 14, cPanel)
		if i == len(s.Accounts) {
			cc.iconPlus(r.Min.X+48, r.Min.Y+50, 28, cAccent)
			cc.TextIn(image.Rect(r.Min.X+96, r.Min.Y, r.Max.X-60, r.Max.Y), "Add another account", 26, true, cText)
			u.onTap(r, func() { u.Push(&providerScreen{}) })
			return
		}
		a := s.Accounts[i]
		accountIn(cc, r, a.Label, a, r.Max.X-60)
		cc.iconChevron(r.Max.X-30, r.Min.Y+50, 28, false, cDim)
		u.onTap(r, func() { u.Push(&addFolderScreen{acct: a.ID}) })
	})
}

// accountIn draws an account in a row about 100 pixels high: the cloud, a title and the address, up to right.
func accountIn(c *Canvas, r image.Rectangle, title string, a app.AccountView, right int) {
	mid := r.Min.Y + r.Dy()/2
	if !c.brand(a.Provider, r.Min.X+48, mid, 44) {
		c.iconCloud(r.Min.X+48, mid, 40, cDim)
	}
	c.TextIn(image.Rect(r.Min.X+96, mid-38, right, mid), title, 26, true, cText)
	c.TextIn(image.Rect(r.Min.X+96, mid-2, right, mid+38), a.Email, 20, false, cDim)
}

// addFolderScreen asks where the files are now, for one account. Google Drive can't show folders Cloud Sync didn't
// create, so with Google Drive, only a folder on the MPC is offered. It also comes right after signing in to a new
// account.
type addFolderScreen struct{ acct string }

func (a *addFolderScreen) Title() string { return "Add a folder" }

func (a *addFolderScreen) Draw(u *UI, c *Canvas, body image.Rectangle, s *app.Snapshot) {
	v := accountByID(s, a.acct)
	if v == nil { // signed out meanwhile
		u.Pop()
		return
	}
	// which account, and a way to add the next one without leaving
	r := image.Rect(28, body.Min.Y+24, u.w-28, body.Min.Y+112)
	c.RoundRect(r, 16, cPanel)
	title := v.Label
	if v.State == "ok" {
		title = "Signed in to " + v.Label
	}
	accountIn(c, r, title, *v, r.Max.X-370)
	u.button(c, image.Rect(r.Max.X-346, r.Min.Y+12, r.Max.X-12, r.Max.Y-12), "+ Add another account", false, func() { u.Push(&providerScreen{}) })

	n, top, bottom := 2, r.Max.Y+82, body.Max.Y-28
	inCloud := v.Provider != "gdrive"
	if inCloud {
		c.Text(28, r.Max.Y+48, "Where are the files now?", 28, true, cText)
	} else { // one choice: nothing to ask
		n, top = 1, r.Max.Y+16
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
	id, label := v.ID, v.Label
	card(0, "A folder on the MPC",
		"A folder on an SD card or USB drive, such as Projects or Samples. Next, you choose the folder, and whether it's a Cloud Sync Folder or a Backup Folder.",
		func(x, y int) { c.iconMPC(x, y, 60, cAccent, cPanel) },
		func() { u.Push(&localBrowseScreen{acct: id}) })
	if !inCloud {
		return
	}
	needsDrive := s.NeedsStorage
	card(1, "A folder in the cloud",
		"A folder that's already in OneDrive, such as a sample library you uploaded from your computer. It appears in the MPC's Browser as a Cloud Sync Folder, and its files download when you open them.",
		func(x, y int) { c.iconCloud(x, y-4, 60, cAccent) },
		func() {
			if needsDrive { // the drive for cloud files first
				u.Push(&driveScreen{})
				return
			}
			u.Push(&remoteBrowseScreen{acct: id, label: label, path: "/"})
		})
}

func accountByID(s *app.Snapshot, id string) *app.AccountView {
	for i := range s.Accounts {
		if s.Accounts[i].ID == id {
			return &s.Accounts[i]
		}
	}
	return nil
}

// hasOneDrive says whether any account can add a folder that's already in the cloud.
func hasOneDrive(s *app.Snapshot) bool {
	for _, a := range s.Accounts {
		if a.Provider != "gdrive" {
			return true
		}
	}
	return false
}
