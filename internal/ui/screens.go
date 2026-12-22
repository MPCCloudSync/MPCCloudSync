package ui

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"path/filepath"
	"strings"
	"time"

	"mpccloudsync.com/cloudsync/internal/app"
	"mpccloudsync.com/cloudsync/internal/vault"
)

// ---------------------------------------------------------------- home

type homeScreen struct {
	folders  listState
	accounts listState
}

func (h *homeScreen) Title() string { return "Cloud Sync" }

func (h *homeScreen) Draw(u *UI, c *Canvas, body image.Rectangle, s *app.Snapshot) {
	if len(s.Accounts) == 0 {
		h.welcome(u, c, body, s)
		return
	}
	// accounts, left: their own list, which scrolls by itself when there are more than fit; Add account remains below it
	lx, lw := 28, 400
	y := body.Min.Y + 34
	sectionLabel(c, lx, y, "Accounts")
	y += 18
	const accH, accGap = 132, 14
	need := len(s.Accounts)*(accH+accGap) - accGap
	room := body.Max.Y - 24 - 72 - accGap - y
	aview := image.Rect(lx, y, lx+lw, y+min(need, room))
	u.list(c, aview, &h.accounts, len(s.Accounts), accH, accGap, func(cc *Canvas, i int, r image.Rectangle) {
		a := s.Accounts[i]
		cc.RoundRect(r, 16, cPanel)
		if !cc.brand(a.Provider, r.Min.X+44, r.Min.Y+46, 50) {
			cc.iconCloud(r.Min.X+44, r.Min.Y+46, 44, cAccent)
		}
		cc.TextIn(image.Rect(r.Min.X+84, r.Min.Y+14, r.Max.X-16, r.Min.Y+50), a.Label, 26, true, cText)
		cc.TextIn(image.Rect(r.Min.X+84, r.Min.Y+48, r.Max.X-16, r.Min.Y+76), a.Email, 20, false, cDim)
		st, col := accountState(a)
		cc.Circle(r.Min.X+92, r.Min.Y+98, 6, col)
		// the storage used sits right of the status; without the drive it isn't known, and the status has the whole line
		used, stRight := a.Total > 0 && a.State != "nodrive", r.Max.X-16
		if used {
			stRight = r.Max.X - 150
		}
		cc.TextIn(image.Rect(r.Min.X+106, r.Min.Y+84, stRight, r.Min.Y+112), st, 20, true, cDim)
		if used {
			bar := image.Rect(r.Max.X-140, r.Min.Y+94, r.Max.X-20, r.Min.Y+104)
			progressBar(cc, bar, float64(a.Used)/float64(a.Total), cDim)
			cc.TextRight(image.Rect(r.Max.X-200, r.Min.Y+104, r.Max.X-20, r.Min.Y+128), formatBytes(a.Used)+" of "+formatBytes(a.Total), 16, false, cFaint)
		}
		id := a.ID
		u.onTap(r, func() { u.Push(&accountScreen{id: id}) })
	})
	add := image.Rect(lx, aview.Max.Y+accGap, lx+lw, aview.Max.Y+accGap+72)
	c.RoundRect(add, 16, cPanel)
	c.iconPlus(add.Min.X+44, add.Min.Y+36, 26, cAccent)
	c.TextIn(image.Rect(add.Min.X+84, add.Min.Y, add.Max.X, add.Max.Y), "Add account", 26, true, cText)
	u.onTap(add, func() { u.Push(&providerScreen{}) })

	// folders, right: their own list, laid out like the accounts
	rx := lx + lw + 28
	rw := u.w - rx - 40
	y = body.Min.Y + 34
	sectionLabel(c, rx, y, "Synced folders")
	u.button(c, image.Rect(rx+rw-240, body.Min.Y+8, rx+rw, body.Min.Y+64), "+ Add folder", false, func() { u.startAdd(s) })
	view := image.Rect(rx, body.Min.Y+80, rx+rw, body.Max.Y-24)
	if len(s.Roots) == 0 {
		r := image.Rect(rx, view.Min.Y, rx+rw, view.Min.Y+300)
		c.RoundRect(r, 16, cPanel)
		yy := c.Paragraph(r.Min.X+32, r.Min.Y+56, rw-64, "Nothing synced yet.", 28, true, cText, 40)
		yy = c.Paragraph(r.Min.X+32, yy+8, rw-64, "Tap + Add folder to sync a folder on your MPC, such as Projects or Samples, with OneDrive or Google Drive.", 22, false, cDim, 32)
		c.Paragraph(r.Min.X+32, yy+12, rw-64, "You can also add a folder that's already in OneDrive, such as a sample library. Its files download the first time you open them.", 22, false, cDim, 32)
		return
	}
	provs := map[string]string{}
	for _, a := range s.Accounts {
		provs[a.ID] = a.Provider
	}
	u.list(c, view, &h.folders, len(s.Roots), accH, accGap, func(cc *Canvas, i int, r image.Rectangle) {
		rv := s.Roots[i]
		cc.RoundRect(r, 16, cPanel)
		kindIcon(cc, r.Min.X+48, r.Min.Y+46, rv.Kind)
		cc.TextIn(image.Rect(r.Min.X+92, r.Min.Y+14, r.Max.X-60, r.Min.Y+50), rv.Label, 26, true, cText)
		// the cloud and account, and what kind of folder
		x := r.Min.X + 92
		if cc.brand(provs[rv.Account], x+12, r.Min.Y+62, 22) {
			x += 32
		}
		cc.TextIn(image.Rect(x, r.Min.Y+48, r.Max.X-60, r.Min.Y+76), rv.AccountLabel+" · "+kindName(rv.Kind), 20, false, cDim)
		// the status, as on the accounts
		st, col := rootState(rv)
		cc.Circle(r.Min.X+100, r.Min.Y+98, 6, col)
		sw := min(TextWidth(st, 20, true), r.Dx()-114-370)
		cc.TextIn(image.Rect(r.Min.X+114, r.Min.Y+84, r.Min.X+114+sw+4, r.Min.Y+112), st, 20, true, cDim)
		open := statusOpens(rv)
		if open != "" {
			cc.iconChevron(r.Min.X+114+sw+16, r.Min.Y+98, 16, false, cDim)
		}
		// how much is where, as a bar with words
		frac, words := folderStats(rv)
		if words != "" {
			bar := image.Rect(r.Max.X-260, r.Min.Y+94, r.Max.X-60, r.Min.Y+104)
			progressBar(cc, bar, frac, cDim)
			cc.TextRight(image.Rect(r.Max.X-360, r.Min.Y+104, r.Max.X-60, r.Min.Y+128), words, 16, false, cFaint)
		}
		cc.iconChevron(r.Max.X-30, r.Min.Y+r.Dy()/2, 28, false, cDim)
		id, label := rv.ID, rv.Label
		u.onTap(r, func() { u.Push(&folderScreen{id: id}) })
		// the status opens what it's about: what's waiting, or the files that can't sync
		if open != "" {
			hr := image.Rect(r.Min.X+84, r.Min.Y+80, r.Min.X+114+sw+36, r.Max.Y)
			u.onTap(hr.Add(image.Pt(cc.DX, cc.DY)), func() {
				if open == "problems" {
					u.Push(&problemsScreen{id: id})
				} else {
					u.Push(&activityScreen{root: id, label: label, filter: open})
				}
			})
		}
	})
}

// folderStats is a folder card's bar and its words: how many files are on the MPC (Cloud Sync Folder) or backed up
// (Backup Folder). While the folder's drive is out nothing is known about its files, so there is no bar.
func folderStats(rv app.RootView) (float64, string) {
	st := rv.Status
	if st.State == "waiting" {
		return 0, ""
	}
	if st.Files == 0 {
		return 0, "No files yet"
	}
	of := func(n int, what string) (float64, string) {
		n = max(0, min(n, st.Files))
		switch {
		case n == st.Files && n == 1:
			return 1, "1 file " + what
		case n == st.Files:
			return 1, "All " + plural(st.Files, "file", "files") + " " + what
		}
		return float64(n) / float64(st.Files), commas(n) + " of " + plural(st.Files, "file", "files") + " " + what
	}
	if rv.Kind == string(vault.KindBackup) {
		return of(st.Files-st.Pending-st.Problems, "backed up")
	}
	return of(st.LocalFiles, "on the MPC")
}

// statusOpens: what tapping a folder's status shows. "waiting" (its waiting changes), "problems" (its files that
// can't sync), or "" (nothing of its own: the folder).
func statusOpens(rv app.RootView) string {
	switch {
	case rv.Status.State == "signin" || rv.Status.State == "error":
		return ""
	case rv.Status.Pending > 0:
		return "waiting"
	case rv.Status.Problems > 0:
		return "problems"
	}
	return ""
}

func (h *homeScreen) welcome(u *UI, c *Canvas, body image.Rectangle, s *app.Snapshot) {
	cx := u.w / 2
	c.logo(image.Rect(cx-100, body.Min.Y+44, cx+100, body.Min.Y+184), cAccent)
	c.TextCenter(image.Rect(0, body.Min.Y+200, u.w, body.Min.Y+260), "Your cloud storage on the MPC", 40, true, cText)
	y := body.Min.Y + 300
	for _, l := range Wrap("Sign in to OneDrive or Google Drive with a QR code. Back up your MPC folders, and add OneDrive folders to the Browser. Files download only when you open them.", 820, 24, false) {
		c.TextCenter(image.Rect(0, y-26, u.w, y+8), l, 24, false, cDim)
		y += 34
	}
	b := image.Rect(cx-220, y+30, cx+220, y+110)
	u.button(c, b, "Add an account", true, func() { u.Push(&providerScreen{}) })
	if !s.ClientIDSet {
		c.TextCenter(image.Rect(0, b.Max.Y+64, u.w, b.Max.Y+100), "No Microsoft app ID is set up. For instructions, see SETUP.md in the Cloud Sync folder.", 20, true, cWarn)
	}
}

func kindName(k string) string {
	switch k {
	case string(vault.KindCloud):
		return "Cloud Sync Folder"
	case string(vault.KindCloudBacked):
		return "Cloud Sync Folder"
	case string(vault.KindBackup):
		return "Backup Folder"
	}
	return k
}

// kindIcon is a synced folder's type: a blue folder with a badge in its corner. Cloud Sync Folder (from the MPC or
// from OneDrive): arrows both ways, as it syncs both ways. Backup Folder: an up arrow on green, as it copies one way to
// the cloud. Drawn on cPanel.
func kindIcon(c *Canvas, cx, cy int, k string) {
	c.iconFolder(cx-4, cy-2, 46, cAccent)
	bx, by := cx+14, cy+12
	c.Circle(bx, by, 17, cPanel) // a gap between the folder and the badge
	switch k {
	case string(vault.KindCloud), string(vault.KindCloudBacked):
		c.Circle(bx, by, 14, cWhite)
		c.iconSyncArrows(bx, by, 16, cAccent)
	default:
		c.Circle(bx, by, 14, cGood)
		c.iconArrowUp(bx, by, 16, cWhite)
	}
}

func accountState(a app.AccountView) (string, color.Color) {
	switch a.State {
	case "nodrive":
		return "Drive not connected", cWarn
	case "ok":
		return "Connected", cGood
	case "offline":
		return "Offline", cWarn
	case "signin":
		return "Sign in again", cBad
	case "error":
		return Ellipsize(a.Detail, 200, 20, true), cBad
	}
	return "Connecting", cFaint
}

func rootState(rv app.RootView) (string, color.Color) {
	st := rv.Status
	if st.State == "waiting" {
		return "Drive not connected", cWarn
	}
	if st.State == "internal" {
		return "Internal drive isn't supported", cWarn
	}
	if strings.HasPrefix(rv.Problem, "Couldn't start") {
		return "Couldn't start", cBad
	}
	if rv.Problem != "" {
		return "Not in the Browser", cBad
	}
	if st.State == "paused" {
		if len(st.Transfers) > 0 {
			return "Pausing…", cWarn // the uploads already running finish first
		}
		return "Paused", cWarn
	}
	// Many files waiting: say how many are left, not one small file's percentage (which flickers at 0%).
	ups := 0
	for _, t := range st.Transfers {
		if t.Up {
			ups++
		}
	}
	if ups > 0 && st.Pending > ups {
		return "Uploading, " + commas(st.Pending) + " left", cAccent
	}
	if ups > 0 && st.BatchTotal >= 1<<20 { // the batch, as the transfer bar shows it
		return fmt.Sprintf("Uploading %d%%", st.BatchDone*100/st.BatchTotal), cAccent
	}
	for _, t := range st.Transfers {
		if t.Total > 0 {
			dir := "Downloading"
			if t.Up {
				dir = "Uploading"
			}
			if t.Total < 1<<20 || len(st.Transfers) > 1 {
				return dir, cAccent // small files come and go too fast for a percentage (it sat at 0%)
			}
			return fmt.Sprintf("%s %d%%", dir, t.Done*100/t.Total), cAccent
		}
	}
	switch st.State {
	case "paused":
		return "Paused", cWarn
	case "offline":
		return "Offline", cWarn
	case "signin":
		return "Sign in again", cBad
	case "error":
		return "Problem", cBad
	case "listing":
		return "Reading the cloud", cAccent
	case "starting":
		return "Starting", cFaint
	}
	if st.Pending > 0 {
		return plural(st.Pending, "change waiting", "changes waiting"), cAccent
	}
	if st.Problems > 0 {
		return plural(st.Problems, "file can't sync", "files can't sync"), cWarn
	}
	return "Up to date", cGood
}

// startAddCloud continues + Add folder for a folder that's already in the cloud: the drive for cloud files first if
// there's none, then the account (straight to its folders when it's the only account and it's OneDrive).
func (u *UI) startAddCloud(s app.Snapshot) {
	if s.NeedsStorage {
		u.Push(&driveScreen{})
		return
	}
	if len(s.Accounts) == 1 && s.Accounts[0].Provider != "gdrive" {
		u.Push(&remoteBrowseScreen{acct: s.Accounts[0].ID, label: s.Accounts[0].Label, path: "/"})
		return
	}
	u.Push(&cloudAccountScreen{})
}

// ---------------------------------------------------------------- sign-in

type providerScreen struct{}

func (p *providerScreen) Title() string { return "Add an account" }

func (p *providerScreen) Draw(u *UI, c *Canvas, body image.Rectangle, s *app.Snapshot) {
	w := (u.w - 28*3) / 2
	r1 := image.Rect(28, body.Min.Y+40, 28+w, body.Min.Y+340)
	r2 := image.Rect(56+w, body.Min.Y+40, 56+2*w, body.Min.Y+340)
	c.RoundRect(r1, 20, cPanel)
	c.brand("onedrive", r1.Min.X+w/2, r1.Min.Y+96, 130)
	c.TextCenter(image.Rect(r1.Min.X, r1.Min.Y+170, r1.Max.X, r1.Min.Y+220), "OneDrive", 36, true, cText)
	c.TextCenter(image.Rect(r1.Min.X, r1.Min.Y+222, r1.Max.X, r1.Min.Y+260), "Personal, work or school", 22, false, cDim)
	c.TextCenter(image.Rect(r1.Min.X, r1.Min.Y+256, r1.Max.X, r1.Min.Y+290), "Folders on the MPC and in the cloud", 20, false, cFaint)
	u.onTap(r1, func() { u.Pop(); u.Push(&signInScreen{provider: "onedrive"}) })
	c.RoundRect(r2, 20, cPanel)
	c.brand("gdrive", r2.Min.X+w/2, r2.Min.Y+96, 110)
	c.TextCenter(image.Rect(r2.Min.X, r2.Min.Y+170, r2.Max.X, r2.Min.Y+220), "Google Drive", 36, true, cText)
	c.TextCenter(image.Rect(r2.Min.X, r2.Min.Y+222, r2.Max.X, r2.Min.Y+260), "Any Google account", 22, false, cDim)
	c.TextCenter(image.Rect(r2.Min.X, r2.Min.Y+256, r2.Max.X, r2.Min.Y+290), "Folders on the MPC only", 20, false, cFaint)
	u.onTap(r2, func() { u.Pop(); u.Push(&signInScreen{provider: "gdrive"}) })
}

func providerName(p string) string {
	if p == "gdrive" {
		return "Google Drive"
	}
	return "OneDrive"
}

type signInScreen struct {
	provider string // "onedrive" (default) or "gdrive"
	started  bool
}

func (si *signInScreen) Title() string { return "Sign in to " + providerName(si.provider) }

func (si *signInScreen) Back(u *UI) bool {
	u.App.CancelSignIn()
	return false
}

func (si *signInScreen) Draw(u *UI, c *Canvas, body image.Rectangle, s *app.Snapshot) {
	if !si.started {
		si.started = true
		go u.App.StartSignIn(si.provider)
	}
	v := s.SignIn
	if v == nil || v.State == "starting" {
		c.TextCenter(image.Rect(0, body.Min.Y+200, u.w, body.Min.Y+260), "Getting a code…", 32, true, cDim)
		return
	}
	switch v.State {
	case "error":
		c.TextCenter(image.Rect(0, body.Min.Y+160, u.w, body.Min.Y+220), "Couldn't sign in", 36, true, cBad)
		y := body.Min.Y + 270
		for _, l := range Wrap(v.Err, 900, 24, false) {
			c.TextCenter(image.Rect(0, y-26, u.w, y+8), l, 24, false, cDim)
			y += 34
		}
		u.button(c, image.Rect(u.w/2-160, y+30, u.w/2+160, y+104), "Try again", true, func() {
			si.started = false
			u.App.CancelSignIn()
		})
		return
	case "done":
		c.iconCheck(u.w/2, body.Min.Y+150, 120, cGood)
		c.TextCenter(image.Rect(0, body.Min.Y+220, u.w, body.Min.Y+280), "Signed in", 40, true, cText)
		c.TextCenter(image.Rect(0, body.Min.Y+280, u.w, body.Min.Y+320), v.Who, 26, false, cDim)
		u.button(c, image.Rect(u.w/2-330, body.Min.Y+380, u.w/2-10, body.Min.Y+456), "Done", false, func() {
			u.App.CancelSignIn()
			u.Home()
		})
		u.button(c, image.Rect(u.w/2+10, body.Min.Y+380, u.w/2+330, body.Min.Y+456), "Choose folders", true, func() {
			u.App.CancelSignIn()
			u.Home()
			snap := u.App.Snapshot()
			for _, a := range snap.Accounts {
				if a.Email == v.Who && a.Provider == v.Provider {
					if a.Provider == "gdrive" {
						u.Push(&localBrowseScreen{acct: a.ID})
						return
					}
					if snap.NeedsStorage {
						u.Push(&driveScreen{})
						return
					}
					u.Push(&remoteBrowseScreen{acct: a.ID, label: a.Label, path: "/"})
					return
				}
			}
		})
		return
	}
	// waiting: QR on the left, the code on the right
	qrSize := min(body.Dy()-100, 440)
	qx, qy := 60, body.Min.Y+(body.Dy()-qrSize)/2-10
	c.QR(qx, qy, qrSize, v.URL)
	c.TextCenter(image.Rect(qx, qy+qrSize+6, qx+qrSize, qy+qrSize+44), "Scan with your phone", 22, true, cDim)
	x := qx + qrSize + 70
	w := u.w - x - 50
	y := body.Min.Y + 70
	c.Text(x, y, "1", 30, true, cAccent)
	y = c.Paragraph(x+40, y, w-40, "Scan the code, or open "+strings.TrimPrefix(v.URL, "https://")+" on any phone or computer.", 26, false, cText, 36)
	y += 24
	c.Text(x, y, "2", 30, true, cAccent)
	c.Text(x+40, y, "Enter this code:", 26, false, cText)
	y += 24
	code := image.Rect(x+40, y, x+w, y+110)
	c.RoundRect(code, 18, cPanel2)
	txt, size := codeFit(v.Code, code.Dx()-40)
	c.TextCenter(code, txt, size, true, cWhite)
	y = code.Max.Y + 58
	c.Text(x, y, "3", 30, true, cAccent)
	step3 := "Sign in with your personal, work or school Microsoft account, and allow access to your files."
	if si.provider == "gdrive" {
		step3 = "Sign in with your Google account and allow access to the files MPC Cloud Sync creates."
	}
	y = c.Paragraph(x+40, y, w-40, step3, 26, false, cText, 36)
	left := v.ExpiresIn.Round(time.Second)
	c.Paragraph(x+40, y+30, w-40, fmt.Sprintf("This code expires in %d:%02d. This screen updates when you finish signing in.", int(left.Minutes()), int(left.Seconds())%60), 20, false, cFaint, 28)
}

// codeFit: the sign-in code as large as fits in w (Google's are 11 characters, Microsoft's 9), spaced out when there's
// room, never cut short.
func codeFit(code string, w int) (string, float64) {
	for _, s := range []string{spaced(code), code} {
		for size := 62.0; size >= 30; size -= 2 {
			if TextWidth(s, size, true) <= w {
				return s, size
			}
		}
	}
	for size := 30.0; size > 12; size -= 2 {
		if TextWidth(code, size, true) <= w {
			return code, size
		}
	}
	return code, 12
}

func spaced(code string) string {
	if len(code) == 9 && code[4] != ' ' {
		return code
	}
	return strings.Join(strings.Split(code, ""), " ")
}

// ---------------------------------------------------------------- accounts

// accountPickScreen lists every account to choose one; the list scrolls when there are more than fit.
type accountPickScreen struct {
	title string
	then  func(id, label string)
	st    listState
}

func (p *accountPickScreen) Title() string { return p.title }

func (p *accountPickScreen) Draw(u *UI, c *Canvas, body image.Rectangle, s *app.Snapshot) {
	view := image.Rect(28, body.Min.Y+30, u.w-40, body.Max.Y-24)
	u.list(c, view, &p.st, len(s.Accounts), 100, 14, func(cc *Canvas, i int, r image.Rectangle) {
		a := s.Accounts[i]
		cc.RoundRect(r, 14, cPanel)
		if !cc.brand(a.Provider, r.Min.X+48, r.Min.Y+50, 44) {
			cc.iconCloud(r.Min.X+48, r.Min.Y+50, 40, cDim)
		}
		cc.TextIn(image.Rect(r.Min.X+96, r.Min.Y+12, r.Max.X-60, r.Min.Y+50), a.Label, 26, true, cText)
		cc.TextIn(image.Rect(r.Min.X+96, r.Min.Y+48, r.Max.X-60, r.Max.Y-10), a.Email, 20, false, cDim)
		cc.iconChevron(r.Max.X-30, r.Min.Y+50, 28, false, cDim)
		u.onTap(r, func() { p.then(a.ID, a.Label) })
	})
}

type accountScreen struct{ id string }

func (a *accountScreen) Title() string { return "Account" }

func (a *accountScreen) Draw(u *UI, c *Canvas, body image.Rectangle, s *app.Snapshot) {
	var acc *app.AccountView
	for i := range s.Accounts {
		if s.Accounts[i].ID == a.id {
			acc = &s.Accounts[i]
		}
	}
	if acc == nil {
		u.Pop()
		return
	}
	r := image.Rect(28, body.Min.Y+28, u.w-28, body.Min.Y+200)
	c.RoundRect(r, 18, cPanel)
	if !c.brand(acc.Provider, r.Min.X+80, r.Min.Y+80, 100) {
		c.iconCloud(r.Min.X+80, r.Min.Y+80, 90, cAccent)
	}
	c.TextIn(image.Rect(r.Min.X+160, r.Min.Y+24, r.Max.X-30, r.Min.Y+70), acc.Label, 34, true, cText)
	who := acc.Email
	if acc.Name != "" && acc.Email != "" {
		who = acc.Name + " · " + acc.Email
	} else if acc.Name != "" {
		who = acc.Name
	}
	whoRight := r.Max.X - 30
	if acc.Total > 0 {
		whoRight = r.Max.X - 440 // the storage numbers sit at the right, just below
	}
	c.TextIn(image.Rect(r.Min.X+160, r.Min.Y+72, whoRight, r.Min.Y+106), who, 24, false, cDim)
	st, col := accountState(*acc)
	c.Circle(r.Min.X+170, r.Min.Y+138, 7, col)
	c.TextIn(image.Rect(r.Min.X+186, r.Min.Y+120, r.Min.X+600, r.Min.Y+156), st, 22, true, cDim)
	if acc.Total > 0 {
		progressBar(c, image.Rect(r.Max.X-420, r.Min.Y+132, r.Max.X-40, r.Min.Y+146), float64(acc.Used)/float64(acc.Total), cAccent)
		c.TextRight(image.Rect(r.Max.X-420, r.Min.Y+100, r.Max.X-40, r.Min.Y+126), formatBytes(acc.Used)+" of "+formatBytes(acc.Total)+" used", 20, false, cDim)
	}
	y := r.Max.Y + 44
	sectionLabel(c, 28, y, "Folders")
	y += 18
	n := 0
	for _, rv := range s.Roots {
		if rv.Account != a.id {
			continue
		}
		rv := rv
		st, col := rootState(rv)
		u.row(c, image.Rect(28, y, u.w-28, y+88), rv.Label, kindName(rv.Kind)+" · "+rv.RemotePath, st, col, func() { u.Push(&folderScreen{id: rv.ID}) })
		y += 100
		n++
		if y > body.Max.Y-200 {
			break
		}
	}
	if n == 0 {
		c.Text(28, y+30, "None yet.", 24, false, cDim)
		y += 60
	}
	bw := 300
	if acc.State == "signin" {
		u.button(c, image.Rect(28, body.Max.Y-100, 28+bw, body.Max.Y-28), "Sign in again", true, func() { u.Push(&signInScreen{provider: acc.Provider}) })
	}
	id := a.id
	hasBacked, hasAny := false, false
	for _, r := range s.Roots {
		hasAny = hasAny || r.Account == id
		hasBacked = hasBacked || r.Account == id && r.Kind != string(vault.KindBackup)
	}
	u.button(c, image.Rect(u.w-28-bw, body.Max.Y-100, u.w-28, body.Max.Y-28), "Sign out", false, func() {
		if hasBacked { // ask how its Cloud Sync Folders come back
			u.Push(&stopScreen{account: id, label: acc.Label})
			return
		}
		out := func() {
			u.Do(func() error { return u.App.RemoveAccount(id, false) }, "Signed out.")
			u.Home()
		}
		if !hasAny { // nothing stops, and signing in again brings it back
			out()
			return
		}
		u.Confirm("Sign out of "+acc.Label+"?", "Its Backup Folders are no longer copied. The files on the MPC and in "+providerName(acc.Provider)+" remain.", "Sign out", true, out)
	})
}

// ---------------------------------------------------------------- drive choice

type driveScreen struct {
	firstRun bool
}

func (d *driveScreen) Title() string { return "Choose a drive for cloud files" }

// Back: the first time, there's no home screen behind this one yet (it would ask for the drive again), so with the
// screens shown by the tile, the back arrow returns to MPC.
func (d *driveScreen) Back(u *UI) bool {
	if d.firstRun && u.canExit {
		u.exitToMPC("the back arrow")
		return true
	}
	return false
}

func (d *driveScreen) Draw(u *UI, c *Canvas, body image.Rectangle, s *app.Snapshot) {
	y := c.Paragraph(28, body.Min.Y+50, u.w-56, "Cloud Sync keeps files you open from the cloud on this drive, and a folder named Cloud appears on it in the Browser. Only SD cards and USB drives are supported, not the MPC's internal drive. You can change this later only if you have no folders that started in the cloud.", 24, false, cDim, 34)
	y += 20
	drives := u.App.Drives()
	if len(drives) == 0 {
		c.Text(28, y+30, "Connect an SD card or a USB drive.", 26, true, cWarn)
		return
	}
	for _, dr := range drives {
		dr := dr
		right := formatBytes(int64(dr.Free)) + " free"
		sub := dr.Path + " · " + dr.FS + " · " + formatBytes(int64(dr.Total))
		if s.Storage != nil && s.Storage.Path == dr.Path {
			right = "Chosen · " + right
		}
		u.row(c, image.Rect(28, y, u.w-28, y+96), dr.Label, sub, right, cGood, func() {
			if err := u.App.SetStorageDrive(dr.Path); err != nil {
				u.Fail(err)
				return
			}
			u.Pop()
			if d.firstRun {
				u.Toast("Cloud files are kept on " + dr.Label + ".")
			}
		})
		y += 108
		if y > body.Max.Y-100 {
			break
		}
	}
}

// ---------------------------------------------------------------- browsing the cloud

type remoteBrowseScreen struct {
	acct, label, path string
	loadedFor         string
	loading           bool
	folders           []app.RemoteFolder
	files             int
	err               string
	keepLocal         bool
	st                listState
}

func (r *remoteBrowseScreen) Title() string { return "Choose a OneDrive folder" }

func (r *remoteBrowseScreen) Back(u *UI) bool {
	if r.path == "/" || r.path == "" {
		return false
	}
	r.path = filepath.Dir(r.path)
	r.st.offset = 0
	return true
}

func (r *remoteBrowseScreen) load(u *UI) {
	path := r.path
	r.loadedFor, r.loading, r.err = path, true, ""
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		fs, files, err := u.App.ListRemoteFolders(ctx, r.acct, path)
		u.mu.Lock()
		if r.path == path {
			r.folders, r.files, r.loading = fs, files, false
			if err != nil {
				r.err = err.Error()
			}
		}
		u.mu.Unlock()
		u.Invalidate()
	}()
}

func (r *remoteBrowseScreen) Draw(u *UI, c *Canvas, body image.Rectangle, s *app.Snapshot) {
	if r.loadedFor != r.path {
		r.load(u)
	}
	crumb := r.label + strings.ReplaceAll(strings.TrimRight(r.path, "/"), "/", " › ")
	c.TextIn(image.Rect(28, body.Min.Y+10, u.w-200, body.Min.Y+60), crumb, 26, true, cDim)
	view := image.Rect(28, body.Min.Y+70, u.w-40, body.Max.Y-120)
	switch {
	case r.loading:
		c.Text(28, view.Min.Y+50, "Reading…", 26, false, cDim)
	case r.err != "":
		c.Paragraph(28, view.Min.Y+50, u.w-56, r.err, 24, false, cBad, 34)
	case len(r.folders) == 0:
		c.Text(28, view.Min.Y+50, "No folders in here.", 26, false, cDim)
	default:
		u.list(c, view, &r.st, len(r.folders), 84, 10, func(cc *Canvas, i int, rr image.Rectangle) {
			f := r.folders[i]
			cc.RoundRect(rr, 14, cPanel)
			cc.iconFolder(rr.Min.X+44, rr.Min.Y+42, 40, cAccent)
			cc.TextIn(image.Rect(rr.Min.X+84, rr.Min.Y, rr.Max.X-60, rr.Max.Y), f.Name, 26, true, cText)
			cc.iconChevron(rr.Max.X-30, rr.Min.Y+42, 28, false, cDim)
			path := f.Path
			u.onTap(rr, func() { r.path = path; r.st.offset = 0 })
		})
	}
	// bottom bar: what will be added
	bar := image.Rect(0, body.Max.Y-104, u.w, body.Max.Y)
	c.Fill(bar, cPanel)
	name := filepath.Base(r.path)
	if r.path == "/" {
		name = "all of " + r.label
	}
	info := plural(len(r.folders), "folder", "folders") + ", " + plural(r.files, "file", "files")
	if r.loading {
		info = ""
	}
	c.TextIn(image.Rect(28, bar.Min.Y+10, 520, bar.Min.Y+56), "Show "+name+" in the Browser", 24, true, cText)
	c.TextIn(image.Rect(28, bar.Min.Y+52, 520, bar.Max.Y-8), info, 20, false, cDim)
	tg := image.Rect(540, bar.Min.Y+16, 900, bar.Max.Y-16)
	c.RoundRect(tg, 12, cPanel2)
	c.TextIn(image.Rect(tg.Min.X+18, tg.Min.Y, tg.Max.X-90, tg.Max.Y), "Keep all on the MPC", 22, true, cText)
	sw := image.Rect(tg.Max.X-80, tg.Min.Y+16, tg.Max.X-16, tg.Max.Y-16)
	if r.keepLocal {
		c.RoundRect(sw, 20, cAccent)
		c.Circle(sw.Max.X-20, sw.Min.Y+sw.Dy()/2, 13, cWhite)
	} else {
		c.RoundRect(sw, 20, cLine)
		c.Circle(sw.Min.X+20, sw.Min.Y+sw.Dy()/2, 13, cDim)
	}
	u.onTap(tg, func() { r.keepLocal = !r.keepLocal })
	add := image.Rect(u.w-340, bar.Min.Y+16, u.w-28, bar.Max.Y-16)
	u.button(c, add, "Add to Browser", true, func() {
		acct, path, keep := r.acct, r.path, r.keepLocal
		u.Do(func() error {
			if err := u.App.AddCloudFolder(acct, path, keep); err != nil {
				return err
			}
			u.mu.Lock()
			u.Home()
			u.mu.Unlock()
			return nil
		}, "Added. It's in the Browser, in the Cloud folder.")
	})
}

// ---------------------------------------------------------------- browsing the MPC

type localBrowseScreen struct {
	acct      string // the account to use (just signed in, or picked first)
	label     string // its name, for the title
	path      string
	loadedFor string
	folders   []app.LocalFolder
	err       string
	st        listState
	loaded    bool
}

func (l *localBrowseScreen) Title() string {
	if l.label != "" {
		return "Choose an MPC folder for " + l.label
	}
	return "Choose an MPC folder"
}

func (l *localBrowseScreen) Back(u *UI) bool {
	if l.path == "" {
		return false
	}
	parent := filepath.Dir(l.path)
	for _, d := range u.App.Drives() {
		if l.path == d.Path {
			parent = ""
		}
	}
	l.path, l.loaded, l.st.offset = parent, false, 0
	return true
}

func (l *localBrowseScreen) Draw(u *UI, c *Canvas, body image.Rectangle, s *app.Snapshot) {
	if !l.loaded || l.loadedFor != l.path {
		l.folders, l.err = nil, ""
		fs, err := u.App.ListLocalFolders(l.path)
		if err != nil {
			l.err = err.Error()
		}
		l.folders, l.loaded, l.loadedFor = fs, true, l.path
	}
	crumb := "SD cards and USB drives"
	if l.path != "" {
		crumb = app.BrowserPath(l.path)
	}
	c.TextIn(image.Rect(28, body.Min.Y+10, u.w-200, body.Min.Y+60), crumb, 26, true, cDim)
	bottom := body.Max.Y - 24
	if l.path != "" {
		bottom = body.Max.Y - 120
	}
	view := image.Rect(28, body.Min.Y+70, u.w-40, bottom)
	switch {
	case l.err != "":
		c.Paragraph(28, view.Min.Y+50, u.w-56, l.err, 24, false, cBad, 34)
	case len(l.folders) == 0 && l.path == "":
		c.Paragraph(28, view.Min.Y+50, u.w-56, "Connect an SD card or a USB drive. Cloud Sync syncs folders on SD cards and USB drives only, not on the MPC's internal drive.", 24, false, cDim, 34)
	case len(l.folders) == 0:
		c.Text(28, view.Min.Y+50, "No folders in here.", 26, false, cDim)
	default:
		u.list(c, view, &l.st, len(l.folders), 84, 10, func(cc *Canvas, i int, rr image.Rectangle) {
			f := l.folders[i]
			cc.RoundRect(rr, 14, cPanel)
			if l.path == "" {
				cc.iconMPC(rr.Min.X+44, rr.Min.Y+42, 44, cDim, cPanel)
			} else {
				cc.iconFolder(rr.Min.X+44, rr.Min.Y+42, 40, cDim)
			}
			cc.TextIn(image.Rect(rr.Min.X+84, rr.Min.Y, rr.Max.X-260, rr.Max.Y), f.Name, 26, true, cText)
			if f.Synced {
				cc.TextRight(image.Rect(rr.Max.X-300, rr.Min.Y, rr.Max.X-60, rr.Max.Y), "Already synced", 20, true, cGood)
			}
			cc.iconChevron(rr.Max.X-30, rr.Min.Y+42, 28, false, cDim)
			p := f.Path
			u.onTap(rr, func() { l.path, l.loaded, l.st.offset = p, false, 0 })
		})
	}
	if l.path == "" {
		return
	}
	bar := image.Rect(0, body.Max.Y-104, u.w, body.Max.Y)
	c.Fill(bar, cPanel)
	name := filepath.Base(l.path)
	c.TextIn(image.Rect(28, bar.Min.Y, u.w-400, bar.Max.Y), "Sync "+name, 26, true, cText)
	path := l.path
	u.button(c, image.Rect(u.w-360, bar.Min.Y+16, u.w-28, bar.Max.Y-16), "Use this folder", true, func() {
		snap := u.App.Snapshot()
		if len(snap.Accounts) == 0 {
			u.Push(&providerScreen{})
			return
		}
		w := &workModeScreen{local: path}
		for _, a := range snap.Accounts { // only one account, or the one just signed in to: it's the destination
			if len(snap.Accounts) == 1 || a.ID == l.acct {
				w.acct, w.label = a.ID, a.Label
			}
		}
		u.Push(w)
	})
}

type workModeScreen struct {
	local, acct, label string
	mode               vault.Kind
}

// syncCardText explains a Cloud Sync Folder before it's made, with the free-up time it starts with (the default in
// Settings), since that's when files leave the MPC.
func syncCardText(days int) string {
	free := "By default, files you haven't opened for " + daysText(days) + " are removed from the MPC after they're safely in the cloud, and download when you open them."
	if days == 0 {
		free = "By default, files remain on the MPC and are never removed."
	}
	return "Syncs both ways. Changes on the MPC go to the cloud, and changes in the cloud come to the MPC. " + free +
		" You can change this on the folder's screen. The folder remains in the same place in the Browser."
}

func (w *workModeScreen) Title() string { return "How should " + filepath.Base(w.local) + " sync?" }

func (w *workModeScreen) Draw(u *UI, c *Canvas, body image.Rectangle, s *app.Snapshot) {
	// Sync to: every account, OneDrive and Google Drive. With more than one, none is picked until you tap one. Up to
	// three are cards side by side; more would be cut off, so then it's one row that opens the full, scrolling list.
	c.Text(28, body.Min.Y+46, "Sync to", 22, true, cFaint)
	if len(s.Accounts) > 3 {
		r := image.Rect(28, body.Min.Y+62, u.w-28, body.Min.Y+134)
		c.RoundRect(r, 14, cPanel)
		var cur *app.AccountView
		for i := range s.Accounts {
			if s.Accounts[i].ID == w.acct {
				cur = &s.Accounts[i]
			}
		}
		if cur == nil {
			c.iconPlus(r.Min.X+40, r.Min.Y+36, 24, cAccent)
			c.TextIn(image.Rect(r.Min.X+74, r.Min.Y, r.Max.X-60, r.Max.Y), "Choose an account", 22, true, cText)
		} else {
			if !c.brand(cur.Provider, r.Min.X+40, r.Min.Y+36, 36) {
				c.iconCloud(r.Min.X+40, r.Min.Y+36, 32, cDim)
			}
			c.TextIn(image.Rect(r.Min.X+74, r.Min.Y+6, r.Max.X-60, r.Min.Y+40), cur.Label, 22, true, cText)
			c.TextIn(image.Rect(r.Min.X+74, r.Min.Y+36, r.Max.X-60, r.Max.Y-6), cur.Email, 17, false, cDim)
		}
		c.iconChevron(r.Max.X-30, r.Min.Y+36, 24, false, cDim)
		u.onTap(r, func() {
			u.Push(&accountPickScreen{title: "Sync " + filepath.Base(w.local) + " to", then: func(id, label string) {
				w.acct, w.label = id, label
				u.Pop()
			}})
		})
	}
	n := max(len(s.Accounts), 1)
	aw := (u.w - 56 - 16*(n-1)) / n
	for i, a := range s.Accounts {
		if len(s.Accounts) > 3 {
			break
		}
		a := a
		r := image.Rect(28+i*(aw+16), body.Min.Y+62, 28+i*(aw+16)+aw, body.Min.Y+134)
		if w.acct == a.ID {
			c.RoundRect(r.Inset(-4), 18, cAccent)
		}
		c.RoundRect(r, 14, cPanel)
		if !c.brand(a.Provider, r.Min.X+40, r.Min.Y+36, 36) {
			c.iconCloud(r.Min.X+40, r.Min.Y+36, 32, cDim)
		}
		c.TextIn(image.Rect(r.Min.X+74, r.Min.Y+6, r.Max.X-16, r.Min.Y+40), a.Label, 22, true, cText)
		c.TextIn(image.Rect(r.Min.X+74, r.Min.Y+36, r.Max.X-16, r.Max.Y-6), a.Email, 17, false, cDim)
		u.onTap(r, func() { w.acct, w.label = a.ID, a.Label })
	}

	// the type
	c.Text(28, body.Min.Y+180, "Folder type", 22, true, cFaint)
	cw := (u.w - 28*3) / 2
	cards := []struct {
		kind  vault.Kind
		title string
		text  string
	}{
		{vault.KindCloudBacked, "Cloud Sync Folder", syncCardText(s.FreeUpDays)},
		{vault.KindBackup, "Backup Folder", "Copies one way. Each change on the MPC is copied to the cloud. Nothing is removed from the MPC, and changes made in the cloud don't come back to it."},
	}
	for i, cd := range cards {
		cd := cd
		r := image.Rect(28+i*(cw+28), body.Min.Y+196, 28+i*(cw+28)+cw, body.Min.Y+516)
		if w.mode == cd.kind {
			c.RoundRect(r.Inset(-4), 22, cAccent)
		}
		c.RoundRect(r, 18, cPanel)
		kindIcon(c, r.Min.X+56, r.Min.Y+52, string(cd.kind))
		c.Text(r.Min.X+104, r.Min.Y+64, cd.title, 28, true, cText)
		c.Paragraph(r.Min.X+28, r.Min.Y+118, cw-56, cd.text, 20, false, cDim, 28)
		u.onTap(r, func() { w.mode = cd.kind })
	}

	// where it goes, what to know, and Start
	y := body.Min.Y + 556
	tw := u.w - 28 - 380
	switch {
	case w.acct == "" && w.mode == "":
		c.ParagraphMax(28, y, tw, "Choose the account to sync "+filepath.Base(w.local)+" to, and the folder type.", 22, true, cWarn, 30, 2)
	case w.acct == "":
		c.ParagraphMax(28, y, tw, "Choose the account to sync "+filepath.Base(w.local)+" to.", 22, true, cWarn, 30, 2)
	case w.mode == "":
		c.ParagraphMax(28, y, tw, "Choose the folder type.", 22, true, cWarn, 30, 2)
	default:
		ny := c.ParagraphMax(28, y, tw, "In the cloud: "+w.label+" › MPCCloudSync › "+s.DeviceName+" › "+filepath.Base(w.local), 22, false, cDim, 30, 2)
		if w.mode == vault.KindCloudBacked {
			c.ParagraphMax(28, ny+8, tw, "Close any project from this folder first. Its files move to Cloud Sync's storage on the same drive, which takes only a moment.", 20, false, cWarn, 28, 3)
		}
	}
	local, acct, mode := w.local, w.acct, w.mode
	sb := image.Rect(u.w-360, body.Max.Y-100, u.w-28, body.Max.Y-28)
	if acct == "" || mode == "" {
		c.RoundRect(sb, 14, cPanel2)
		c.TextCenter(sb, "Start", 26, true, cFaint)
		return
	}
	u.button(c, sb, "Start", true, func() {
		u.Do(func() error {
			if err := u.App.AddWorkingFolder(acct, local, mode); err != nil {
				return err
			}
			u.mu.Lock()
			u.Home()
			u.mu.Unlock()
			return nil
		}, filepath.Base(local)+" is syncing.")
	})
}

// ---------------------------------------------------------------- one folder

type folderScreen struct {
	id     string
	syncAt time.Time // Sync now was tapped: the button says Syncing… until that pass is done
}

func (f *folderScreen) Title() string { return "Folder" }

func (f *folderScreen) Draw(u *UI, c *Canvas, body image.Rectangle, s *app.Snapshot) {
	var rv *app.RootView
	for i := range s.Roots {
		if s.Roots[i].ID == f.id {
			rv = &s.Roots[i]
		}
	}
	if rv == nil {
		u.Pop()
		return
	}
	st := rv.Status
	// summary card, left
	r := image.Rect(28, body.Min.Y+24, 640, body.Max.Y-24)
	c.RoundRect(r, 18, cPanel)
	kindIcon(c, r.Min.X+60, r.Min.Y+64, rv.Kind)
	c.TextIn(image.Rect(r.Min.X+110, r.Min.Y+30, r.Max.X-24, r.Min.Y+80), rv.Label, 34, true, cText)
	c.TextIn(image.Rect(r.Min.X+110, r.Min.Y+80, r.Max.X-24, r.Min.Y+110), kindName(rv.Kind)+" · "+rv.AccountLabel, 22, false, cDim)
	state, col := rootState(*rv)
	c.Circle(r.Min.X+40, r.Min.Y+152, 9, col)
	c.TextIn(image.Rect(r.Min.X+60, r.Min.Y+132, r.Max.X-60, r.Min.Y+172), state, 28, true, cText)
	// the state itself is a button: it opens what explains it (files that can't sync, signing in, the history)
	pid, acctID, label := rv.ID, rv.Account, rv.Label
	var open func()
	switch {
	case st.State == "signin":
		prov := "onedrive"
		for _, a := range s.Accounts {
			if a.ID == acctID {
				prov = a.Provider
			}
		}
		open = func() { u.Push(&signInScreen{provider: prov}) }
	case st.Problems > 0 && st.State != "error":
		open = func() { u.Push(&problemsScreen{id: pid}) }
	case st.Pending > 0:
		open = func() { u.Push(&activityScreen{root: pid, label: label, filter: "waiting"}) }
	default:
		open = func() { u.Push(&activityScreen{root: pid, label: label}) }
	}
	tw := min(TextWidth(Ellipsize(state, r.Dx()-84, 28, true), 28, true), r.Dx()-84)
	c.iconChevron(r.Min.X+60+tw+22, r.Min.Y+152, 22, false, cDim)
	u.onTap(image.Rect(r.Min.X+16, r.Min.Y+124, r.Min.X+60+tw+48, r.Min.Y+180).Add(image.Pt(c.DX, c.DY)), open)
	// The card, top down: what's wrong (right under the status), then the details, which stop before the Sync history
	// bar at the bottom so nothing ever runs into it; the paths take at most two lines each.
	y := r.Min.Y + 196
	full := r.Dx() - 64
	if rv.Problem != "" {
		y = c.ParagraphMax(r.Min.X+32, y, full, rv.Problem, 20, true, cBad, 28, 2) + 4
	}
	if st.Detail != "" && st.State == "error" {
		y = c.ParagraphMax(r.Min.X+32, y, full, st.Detail, 20, true, cBad, 28, 3)
		if st.Tech != "" {
			y = c.ParagraphMax(r.Min.X+32, y, full, "Details: "+st.Tech, 18, false, cFaint, 24, 1)
		}
		y += 4
	}
	y += 14
	barTop := r.Max.Y - 24 - 104
	limit := barTop - 14
	vw := r.Max.X - 24 - (r.Min.X + 200)
	line := func(k, v string, most int) bool {
		if y > limit {
			return false
		}
		most = min(most, 1+(limit-y)/30)
		c.Text(r.Min.X+32, y, k, 20, true, cFaint)
		y = c.ParagraphMax(r.Min.X+200, y, vw, v, 22, false, cText, 30, most) + 10
		return true
	}
	if rv.Where != "" {
		line("In the Browser", rv.Where, 2)
	}
	line("In the cloud", strings.TrimPrefix(strings.ReplaceAll(rv.RemotePath, "/", " › "), " › "), 2) // the account is in the line above
	// with the drive out its counts aren't known
	if st.State == "waiting" {
		c.ParagraphMax(r.Min.X+32, y+10, full, "Syncing continues when you connect the drive.", 22, false, cDim, 30, 3)
		limit = 0 // line draws nothing from here on
	}
	line("Files", commas(st.Files)+" in "+formatBytes(st.AllBytes), 1)
	line("Waiting", commas(st.Pending), 1)
	if st.Left > 0 { // tap it for the list, to sync any of them again
		y0 := y
		if line("Not syncing", plural(st.Left, "item ›", "items ›"), 1) {
			u.onTap(image.Rect(r.Min.X+16, y0-26, r.Max.X-16, y-4).Add(image.Pt(c.DX, c.DY)), func() { u.Push(&problemsScreen{id: pid}) })
		}
	}
	if rv.Kind != string(vault.KindBackup) {
		line("On the MPC", commas(st.LocalFiles)+" ("+formatBytes(st.LocalBytes)+")", 1)
		line("Cloud only", commas(st.CloudOnly), 1)
	}
	line("Last checked", ago(st.LastSync), 1)
	// Sync history; while files move, the same place shows what is moving and how far it has got (tap for each file)
	openHistory := func() { u.Push(&activityScreen{root: pid, label: label}) }
	if len(st.Transfers) == 0 {
		u.button(c, image.Rect(r.Min.X+24, r.Max.Y-24-64, r.Max.X-24, r.Max.Y-24), "Sync history", false, openHistory)
	} else {
		box := image.Rect(r.Min.X+24, barTop, r.Max.X-24, r.Max.Y-24)
		c.RoundRect(box, 14, cPanel2)
		ups, downs := 0, 0
		var done, total int64
		for _, t := range st.Transfers {
			if t.Up {
				ups++
			} else {
				downs++
			}
			done, total = done+t.Done, total+t.Total
		}
		what := "Uploading and downloading"
		switch {
		case downs == 0:
			what = "Uploading, " + plural(max(st.Pending, ups), "file", "files") + " left"
			c.iconArrowUp(box.Min.X+30, box.Min.Y+30, 22, cGood)
		case ups == 0:
			what = "Downloading " + plural(downs, "file", "files")
			c.iconArrowDown(box.Min.X+30, box.Min.Y+30, 22, cAccent)
		default:
			c.iconArrowUp(box.Min.X+30, box.Min.Y+30, 22, cGood)
		}
		c.TextIn(image.Rect(box.Min.X+56, box.Min.Y+8, box.Max.X-200, box.Min.Y+52), what, 22, true, cText)
		c.TextRight(image.Rect(box.Max.X-200, box.Min.Y+8, box.Max.X-20, box.Min.Y+52), "Sync history ›", 20, true, cDim)
		// uploads: the whole batch, not the file in flight
		if ups > 0 && st.BatchTotal > 0 {
			done, total = st.BatchDone, st.BatchTotal
		}
		if total > 0 {
			c.TextIn(image.Rect(box.Min.X+56, box.Min.Y+46, box.Max.X-20, box.Min.Y+74),
				formatBytes(done)+" of "+formatBytes(total), 18, false, cDim)
		}
		frac := 0.0
		if total > 0 {
			frac = float64(done) / float64(total)
		}
		progressBar(c, image.Rect(box.Min.X+20, box.Max.Y-26, box.Max.X-20, box.Max.Y-18), frac, cAccent)
		u.onTap(box.Add(image.Pt(c.DX, c.DY)), openHistory)
	}

	// actions, right
	x0, x1 := 668, u.w-28
	ay := body.Min.Y + 24
	id := rv.ID
	syncLabel := "Sync now"
	// Sync now shows Syncing… until that pass is done (or the folder can't sync, which its status says). Nothing pops
	// up after: the status and Sync history say what happened.
	if !f.syncAt.IsZero() {
		done := !st.LastSync.Before(f.syncAt) && len(st.Transfers) == 0
		if done || st.State == "error" || st.State == "offline" || st.State == "signin" || time.Since(f.syncAt) > 2*time.Minute {
			f.syncAt = time.Time{}
		} else {
			syncLabel = "Syncing…"
		}
	}
	u.button(c, image.Rect(x0, ay, x0+(x1-x0)/2-8, ay+72), syncLabel, true, func() {
		if f.syncAt.IsZero() {
			f.syncAt = time.Now()
			u.App.SyncNow(id)
		}
	})
	pauseLabel := "Pause"
	if rv.Paused {
		pauseLabel = "Resume"
	}
	paused := rv.Paused
	u.button(c, image.Rect(x0+(x1-x0)/2+8, ay, x1, ay+72), pauseLabel, false, func() {
		u.Do(func() error { return u.App.SetRootPaused(id, !paused) }, "")
	})
	ay += 92
	if rv.Kind != string(vault.KindBackup) {
		keep := rv.KeepLocal
		u.toggle(c, image.Rect(x0, ay, x1, ay+96), "Keep all files on the MPC", "Downloads every file and never frees up space", keep, func(on bool) {
			u.Do(func() error { return u.App.SetKeepLocal(id, on) }, "")
		})
		u.infoAfter(c, image.Rect(x0, ay, x1, ay+96), "Keep all files on the MPC", "Downloads every file and never frees up space", "Keep all files on the MPC", helpKeepAll)
		ay += 108
		days := rv.FreeUpDays
		val := daysText(days)
		if days < 0 {
			val = "Default (" + daysText(s.FreeUpDays) + ")"
			if s.FreeUpDays == 0 {
				val = "Default (never)"
			}
		}
		u.stepper(c, image.Rect(x0, ay, x1, ay+96), "Free up after", "If not opened", val,
			func() { u.Do(func() error { return u.App.SetRootFreeUpDays(id, stepDays(days, -1, true)) }, "") },
			func() { u.Do(func() error { return u.App.SetRootFreeUpDays(id, stepDays(days, 1, true)) }, "") },
			func() {
				u.Push(&daysScreen{title: "Free up after: " + rv.Label, cur: days, allowDefault: true,
					set: func(d int) error { return u.App.SetRootFreeUpDays(id, d) }})
			})
		ay += 108
		u.button(c, image.Rect(x0, ay, x1, ay+72), "Free up space now", false, func() {
			u.DoMsg(func() (string, error) { return "Freed up " + formatBytes(u.App.FreeUpNow(id)) + ".", nil })
		})
		ay += 92
	} else {
		mirror := rv.MirrorDeletes
		u.toggle(c, image.Rect(x0, ay, x1, ay+96), "Delete from the cloud too", "Deleting a file on the MPC deletes it in the cloud", mirror, func(on bool) {
			u.Do(func() error { return u.App.SetMirrorDeletes(id, on) }, "")
		})
		u.infoAfter(c, image.Rect(x0, ay, x1, ay+96), "Delete from the cloud too", "x", "Delete from the cloud too", helpMirror)
		ay += 108
	}
	stop := "Stop syncing"
	text := "It's removed from the Browser. Nothing is deleted from the cloud."
	if rv.Kind == string(vault.KindBackup) {
		text = "Changes are no longer copied. The copy in the cloud remains."
	}
	u.button(c, image.Rect(x0, body.Max.Y-100, x1, body.Max.Y-28), stop, false, func() {
		if rv.Kind != string(vault.KindBackup) && rv.Problem == "" { // a Cloud Sync Folder: leave in the cloud, or bring back
			u.Push(&stopScreen{rootID: id, label: rv.Label})
			return
		}
		u.Confirm(stop+"?", text, stop, true, func() {
			u.Do(func() error { return u.App.RemoveRoot(id, false) }, "Stopped syncing the folder.")
			u.Home()
		})
	})
}

// ---------------------------------------------------------------- settings

type settingsScreen struct{}

func (st *settingsScreen) Title() string { return "Settings" }

func (st *settingsScreen) Draw(u *UI, c *Canvas, body image.Rectangle, s *app.Snapshot) {
	x0, x1 := 28, 760
	y := body.Min.Y + 24
	drive := "Not chosen"
	if s.Storage != nil {
		drive = s.Storage.Label + " (" + s.Storage.Path + ")"
		if s.Storage.Total > 0 {
			drive += " · " + formatBytes(int64(s.Storage.Free)) + " free"
		}
	}
	u.row(c, image.Rect(x0, y, x1, y+96), "Drive for cloud files", drive, "", nil, func() { u.Push(&driveScreen{}) })
	u.infoAfter(c, image.Rect(x0, y, x1, y+96), "Drive for cloud files", "x", "Drive for cloud files", helpDrive)
	y += 108
	days := s.FreeUpDays
	u.stepper(c, image.Rect(x0, y, x1, y+96), "Free up after", "Default for all folders", daysText(days),
		func() { u.Do(func() error { return u.App.SetFreeUpDays(stepDays(days, -1, false)) }, "") },
		func() { u.Do(func() error { return u.App.SetFreeUpDays(stepDays(days, 1, false)) }, "") },
		func() {
			u.Push(&daysScreen{title: "Free up after (default)", cur: days, set: u.App.SetFreeUpDays})
		})
	u.infoAfter(c, image.Rect(x0, y, x1, y+96), "Free up after", "x", "Free up after", helpFreeUp+" This is the default. Each folder can have its own setting.")
	y += 108
	upd := s.Update
	if upd == nil {
		upd = &app.UpdateView{}
	}
	updSub := "Off"
	switch {
	case !upd.On:
	case upd.Newer != "":
		updSub = "Version " + upd.Newer + " is available"
	case !upd.CheckedAt.IsZero():
		updSub = "Up to date"
	default:
		updSub = "On"
	}
	u.toggle(c, image.Rect(x0, y, x1, y+96), "Check for updates", updSub, upd.On, func(on bool) {
		u.Do(func() error { return u.App.SetCheckUpdates(on) }, "")
	})
	u.infoAfter(c, image.Rect(x0, y, x1, y+96), "Check for updates", "x", "Check for updates", helpUpdates)
	y += 108
	u.row(c, image.Rect(x0, y, x1, y+96), "Recent activity", "Downloads, uploads, conflicts and problems", "", nil, func() { u.Push(&activityScreen{}) })
	y += 108
	u.row(c, image.Rect(x0, y, x1, y+96), "Uninstall Cloud Sync", "Your files on the MPC remain where they are", "", nil, func() { u.Push(&uninstallScreen{}) })
	y += 108

	// right column: about
	rx := x1 + 28
	r := image.Rect(rx, body.Min.Y+24, u.w-28, body.Max.Y-24)
	c.RoundRect(r, 18, cPanel)
	yy := r.Min.Y + 50
	c.Text(r.Min.X+28, yy, "Cloud Sync "+u.Version, 26, true, cText)
	yy += 38
	if upd.Newer != "" {
		c.Text(r.Min.X+28, yy, "Update available: "+upd.Newer, 22, true, cAccent)
		yy += 22
		u.button(c, image.Rect(r.Min.X+28, yy, r.Min.X+28+240, yy+64), "Update now", true, u.updateNow)
		yy += 64 + 40
	} else if upd.On {
		status := "Up to date"
		col := cDim
		switch {
		case upd.Checking:
			status = "Checking for updates…"
		case upd.CheckErr != "":
			status, col = upd.CheckErr, cWarn
		case upd.CheckedAt.IsZero():
			status = "Not checked yet"
		case time.Since(upd.CheckedAt) < 2*time.Minute:
			status = "Up to date. Checked just now."
		}
		yy = c.Paragraph(r.Min.X+28, yy-4, r.Dx()-56, status, 20, false, col, 28) + 4
		if !upd.Checking {
			u.button(c, image.Rect(r.Min.X+28, yy, r.Min.X+28+240, yy+64), "Check now", false, func() { u.App.CheckUpdatesNow() })
		}
		yy += 64 + 40
	}
	c.Text(r.Min.X+28, yy, "This MPC: "+s.DeviceName, 22, false, cDim)
	yy += 34
	appID := "App ID is set up"
	if !s.ClientIDSet {
		appID = "No app ID. See SETUP.md."
	}
	c.Text(r.Min.X+28, yy, appID, 22, false, cDim)
	yy += 34
	if s.FUSEProblem != "" {
		yy = c.Paragraph(r.Min.X+28, yy, r.Dx()-56, s.FUSEProblem, 20, true, cBad, 28)
	}
}

// ---------------------------------------------------------------- activity

// activityScreen is Recent activity (every folder), or one folder's sync history (root set). Chips along the top
// filter it: what's waiting to reach the cloud (and why), everything, uploads, downloads or problems. Each row shows
// where a file went with icons (the MPC, OneDrive, Google Drive), the file's name, its folder and when.
type activityScreen struct {
	st     listState
	root   string
	label  string
	filter string // "waiting", "up", "down", "problems", or "" for everything
}

func (a *activityScreen) Title() string {
	if a.root != "" {
		return "Sync history: " + a.label
	}
	return "Recent activity"
}

// waitingRow is a waiting change with the folder it's in.
type waitingRow struct {
	w        vault.WaitingChange
	root     string
	label    string
	provider string
	dest     string // the folder in the cloud, in full: account › folders
}

func (a *activityScreen) Draw(u *UI, c *Canvas, body image.Rectangle, s *app.Snapshot) {
	labels, provs, dests := map[string]string{}, map[string]string{}, map[string]string{}
	acctProv := map[string]string{}
	for _, ac := range s.Accounts {
		acctProv[ac.ID] = ac.Provider
	}
	var waiting []waitingRow
	pending, problems := 0, 0
	var problemRoots []app.RootView
	for _, r := range s.Roots {
		labels[r.ID], provs[r.ID] = r.Label, acctProv[r.Account]
		dests[r.ID] = cloudPath(r.AccountLabel, r.RemotePath)
		if a.root != "" && r.ID != a.root {
			continue
		}
		if a.root != "" {
			a.label = r.Label
		}
		pending += r.Status.Pending
		problems += r.Status.Problems
		if r.Status.Problems > 0 {
			problemRoots = append(problemRoots, r)
		}
		for _, w := range r.Waiting {
			waiting = append(waiting, waitingRow{w: w, root: r.ID, label: r.Label, provider: provs[r.ID], dest: dests[r.ID]})
		}
	}
	// filter chips
	type chip struct{ key, label string }
	chips := []chip{{"waiting", "Waiting"}, {"", "All"}, {"up", "Uploaded"}, {"down", "Downloaded"}, {"problems", "Problems"}}
	if pending > 0 {
		chips[0].label = "Waiting (" + commas(pending) + ")"
	}
	if problems > 0 {
		chips[4].label = "Problems (" + commas(problems) + ")"
	}
	x, cy := 28, body.Min.Y+44
	for _, ch := range chips {
		w := TextWidth(ch.label, 20, true) + 44
		r := image.Rect(x, cy-26, x+w, cy+26)
		bg, fg := cPanel, cDim
		if a.filter == ch.key {
			bg, fg = cAccent, cWhite
		}
		c.RoundRect(r, 26, bg)
		c.TextCenter(r, ch.label, 20, true, fg)
		key := ch.key
		u.onTap(r, func() { a.filter, a.st = key, listState{} })
		x += w + 12
	}
	top := body.Min.Y + 96
	view := image.Rect(28, top, u.w-40, body.Max.Y-20)

	if a.filter == "waiting" {
		if len(waiting) == 0 {
			c.iconCheck(u.w/2, top+90, 48, cGood)
			c.TextCenter(image.Rect(0, top+130, u.w, top+170), "Nothing is waiting. Everything is in the cloud.", 26, true, cText)
			return
		}
		n := len(waiting)
		u.list(c, view, &a.st, n, rowH, 10, func(cc *Canvas, i int, r image.Rectangle) {
			wr := waiting[i]
			w := wr.w
			cc.RoundRect(r, 14, cPanel)
			icol := cDim
			if w.Now {
				icol = cGood
			} else if w.Held {
				icol = cWarn
			}
			kindIcons(cc, r, wr.provider, func(x, y int) {
				switch w.Kind {
				case "folder":
					cc.iconFolder(x, y, 30, icol)
				case "delete":
					cc.iconCross(x, y, 22, icol)
				default:
					cc.iconArrowUp(x, y, 28, icol)
				}
			})
			why, wcol := w.Why, cDim
			if w.Now {
				wcol = cAccent
			} else if w.Held {
				wcol = cWarn
			}
			rowText(cc, r, filepath.Base(w.Path), why, wcol, "To "+withDirs(wr.dest, w.Path))
			// the stats, as for the history: the size, and while it uploads how much is done
			if w.Size > 0 {
				cc.TextRight(image.Rect(r.Max.X-230, r.Min.Y+12, r.Max.X-52, r.Min.Y+48), formatBytes(w.Size), 20, true, cDim)
			}
			if w.Now && w.Total > 0 {
				cc.TextRight(image.Rect(r.Max.X-230, r.Min.Y+48, r.Max.X-52, r.Min.Y+76),
					fmt.Sprintf("%d%% · %s", w.Done*100/w.Total, formatBytes(w.Done)), 18, false, cFaint)
				progressBar(cc, image.Rect(r.Max.X-200, r.Min.Y+84, r.Max.X-52, r.Min.Y+90), float64(w.Done)/float64(w.Total), cAccent)
			}
			cc.iconChevron(r.Max.X-28, r.Min.Y+r.Dy()/2, 22, false, cDim)
			e := vault.Event{Kind: "waiting", Root: wr.root, Path: w.Path, Text: w.Why, Bytes: w.Size}
			label, prov, dest := wr.label, wr.provider, wr.dest
			u.onTap(r, func() { u.Push(&eventScreen{e: e, label: label, provider: prov, dest: dest}) })
		})
		return
	}

	var ev []vault.Event
	for i := len(s.Activity) - 1; i >= 0; i-- { // newest first
		e := s.Activity[i]
		if a.root != "" && e.Root != a.root {
			continue
		}
		switch a.filter {
		case "up":
			if e.Kind != "upload" {
				continue
			}
		case "down":
			if e.Kind != "download" {
				continue
			}
		case "problems":
			if e.Kind != "error" && e.Kind != "conflict" {
				continue
			}
		}
		ev = append(ev, e)
	}
	// Problems: the folders with files that can't sync come first, each opening its list
	if a.filter == "problems" {
		for _, pr := range problemRoots {
			if view.Dy() < 200 {
				break
			}
			b := image.Rect(view.Min.X, view.Min.Y, view.Max.X, view.Min.Y+80)
			c.RoundRect(b, 14, cPanel2)
			c.Circle(b.Min.X+46, b.Min.Y+40, 12, cWarn)
			t := plural(pr.Status.Problems, "file can't sync", "files can't sync")
			if a.root == "" {
				t = pr.Label + ": " + t
			}
			c.TextIn(image.Rect(b.Min.X+92, b.Min.Y+8, b.Max.X-60, b.Min.Y+44), t, 22, true, cText)
			c.TextIn(image.Rect(b.Min.X+92, b.Min.Y+42, b.Max.X-60, b.Max.Y-8), "Tap to see why, and to stop syncing them or try again.", 18, false, cDim)
			c.iconChevron(b.Max.X-28, b.Min.Y+40, 22, false, cDim)
			id := pr.ID
			u.onTap(b, func() { u.Push(&problemsScreen{id: id}) })
			view.Min.Y += 92
		}
	}
	if len(ev) == 0 {
		msg := "Nothing yet."
		switch a.filter {
		case "up":
			msg = "No uploads yet."
		case "down":
			msg = "No downloads yet."
		case "problems":
			msg = "No problems."
		}
		c.TextCenter(image.Rect(0, view.Min.Y+40, u.w, view.Min.Y+80), msg, 24, false, cDim)
		return
	}
	u.list(c, view, &a.st, len(ev), rowH, 10, func(cc *Canvas, i int, r image.Rectangle) {
		e := ev[i]
		cc.RoundRect(r, 14, cPanel)
		mcol := cDim
		kindIcons(cc, r, provs[e.Root], func(x, y int) {
			switch e.Kind {
			case "download":
				cc.iconArrowDown(x, y, 28, cAccent)
			case "upload":
				cc.iconArrowUp(x, y, 28, cGood)
			case "conflict":
				cc.iconBang(x, y, 26, cWarn)
			case "error":
				cc.iconBang(x, y, 26, cBad)
			case "freed":
				cc.iconCloud(x, y, 30, cDim)
			case "same":
				cc.iconCheck(x, y, 26, cGood)
			default:
				cc.Circle(x, y, 6, cFaint)
			}
		})
		switch e.Kind {
		case "conflict":
			mcol = cWarn
		case "error":
			mcol = cBad
		}
		msg := strings.SplitN(e.Text, " Details: ", 2)[0]
		dest := dests[e.Root]
		where := ""
		switch {
		case dest == "":
		case e.Kind == "download":
			where = "From " + withDirs(dest, e.Path)
		case e.Kind == "upload":
			where = "To " + withDirs(dest, e.Path)
		default:
			where = withDirs(dest, e.Path)
		}
		if e.Path != "" {
			rowText(cc, r, filepath.Base(e.Path), msg, mcol, where)
		} else {
			rowText(cc, r, msg, "", cDim, where)
		}
		cc.TextRight(image.Rect(r.Max.X-230, r.Min.Y+12, r.Max.X-52, r.Min.Y+48), e.Time.Format("3:04 PM"), 20, true, cDim)
		when := dayLabel(e.Time)
		if e.Bytes > 0 {
			when += " · " + formatBytes(e.Bytes)
		}
		cc.TextRight(image.Rect(r.Max.X-230, r.Min.Y+48, r.Max.X-52, r.Min.Y+76), when, 18, false, cFaint)
		cc.iconChevron(r.Max.X-28, r.Min.Y+r.Dy()/2, 22, false, cDim)
		label, prov := labels[e.Root], provs[e.Root]
		u.onTap(r, func() { u.Push(&eventScreen{e: e, label: label, provider: prov, dest: dest}) })
	})
}

// rowH is a history row's height: three lines (the name, what happened, where in the cloud).
const rowH = 108

// kindIcons draws a row's two icons on the left: the cloud's (OneDrive or Google Drive), then what happened (an
// arrow up or down, a warning) in a circle, drawn by what.
func kindIcons(c *Canvas, r image.Rectangle, provider string, what func(x, y int)) {
	mid := r.Min.Y + r.Dy()/2
	if provider != "" && !c.brand(provider, r.Min.X+38, mid, 36) {
		c.iconCloud(r.Min.X+38, mid, 32, cDim)
	}
	c.Circle(r.Min.X+104, mid, 28, cPanel2)
	what(r.Min.X+104, mid)
}

// rowText: the name, where in the cloud, and what happened (in its colour), on three lines between the icons and the
// time.
func rowText(c *Canvas, r image.Rectangle, name, msg string, mcol color.Color, where string) {
	x0, x1 := r.Min.X+156, r.Max.X-240
	c.TextIn(image.Rect(x0, r.Min.Y+10, x1, r.Min.Y+46), name, 24, true, cText)
	y := r.Min.Y + 46
	if where != "" {
		c.TextIn(image.Rect(x0, y, x1, y+28), fitPath(where, x1-x0, 18, false), 18, false, cFaint)
		y += 28
	}
	if msg != "" {
		c.TextIn(image.Rect(x0, y, x1, y+30), msg, 19, false, mcol)
	}
}

// cloudPath is a synced folder's place in the cloud, in full: "OneDrive - Contoso › Documents › … › Splice".
func cloudPath(account, remote string) string {
	parts := []string{}
	if account != "" {
		parts = append(parts, account)
	}
	for _, p := range strings.Split(remote, "/") {
		if p != "" {
			parts = append(parts, p)
		}
	}
	return strings.Join(parts, " › ")
}

// withDirs adds a file's folders (not its name) to its synced folder's place in the cloud.
func withDirs(dest, p string) string {
	if dest == "" {
		return ""
	}
	if d := filepath.Dir(p); p != "" && d != "." {
		return dest + " › " + strings.ReplaceAll(d, "/", " › ")
	}
	return dest
}

// fitPath shortens a "›" path to width by leaving out folders after the first part (the account), so the end, which
// says the most, stays: "To OneDrive - Contoso › … › Splice › Loops".
func fitPath(s string, width int, size float64, bold bool) string {
	if TextWidth(s, size, bold) <= width {
		return s
	}
	parts := strings.Split(s, " › ")
	for drop := 1; drop < len(parts)-1; drop++ {
		t := strings.Join(append([]string{parts[0], "…"}, parts[1+drop:]...), " › ")
		if TextWidth(t, size, bold) <= width {
			return t
		}
	}
	return Ellipsize(s, width, size, bold)
}

// dayLabel: Today, Yesterday, or the date.
func dayLabel(t time.Time) string {
	now := time.Now()
	y1, m1, d1 := t.Date()
	y2, m2, d2 := now.Date()
	switch {
	case y1 == y2 && m1 == m2 && d1 == d2:
		return "Today"
	case t.After(time.Date(y2, m2, d2, 0, 0, 0, 0, now.Location()).AddDate(0, 0, -1)):
		return "Yesterday"
	case y1 == y2:
		return t.Format("Mon, Jan 2")
	}
	return t.Format("Jan 2, 2006")
}

// eventScreen shows one Sync history or Recent activity entry in full: the rows cut long text off to fit.
type eventScreen struct {
	e        vault.Event
	label    string
	provider string
	dest     string // the synced folder's place in the cloud, in full
}

func (es *eventScreen) Title() string { return "Details" }

func (es *eventScreen) Draw(u *UI, c *Canvas, body image.Rectangle, s *app.Snapshot) {
	e := es.e
	r := image.Rect(28, body.Min.Y+24, u.w-28, body.Max.Y-24)
	c.RoundRect(r, 18, cPanel)
	what, col := "Information", cText
	switch e.Kind {
	case "download":
		what = "Downloaded"
		c.iconArrowDown(r.Min.X+48, r.Min.Y+52, 32, cAccent)
	case "upload":
		what = "Uploaded"
		c.iconArrowUp(r.Min.X+48, r.Min.Y+52, 32, cGood)
	case "conflict":
		what, col = "Conflict", cWarn
		c.Circle(r.Min.X+48, r.Min.Y+52, 12, cWarn)
	case "error":
		what, col = "Problem", cBad
		c.Circle(r.Min.X+48, r.Min.Y+52, 12, cBad)
	case "freed":
		what = "Freed up"
		c.Circle(r.Min.X+48, r.Min.Y+52, 9, cFaint)
	case "same":
		what = "Already in the cloud"
		c.iconCheck(r.Min.X+48, r.Min.Y+52, 28, cGood)
	case "waiting":
		what = "Waiting to sync"
		c.iconArrowUp(r.Min.X+48, r.Min.Y+52, 32, cDim)
	default:
		c.Circle(r.Min.X+48, r.Min.Y+52, 9, cFaint)
	}
	c.TextIn(image.Rect(r.Min.X+84, r.Min.Y+28, r.Max.X-220, r.Min.Y+76), what, 30, true, cText)
	if es.provider != "" {
		c.brand(es.provider, r.Max.X-60, r.Min.Y+52, 40)
	}
	x, w := r.Min.X+32, r.Dx()-64
	msg, tech, _ := strings.Cut(e.Text, " Details: ")
	y := c.ParagraphMax(x, r.Min.Y+124, w, msg, 24, true, col, 34, 4)
	if tech != "" {
		y = c.ParagraphMax(x, y+4, w, "Details: "+tech, 20, false, cFaint, 28, 3)
	}
	y += 24
	vx := r.Min.X + 200
	vw := r.Max.X - 32 - vx
	line := func(k, v string, most int) {
		if v == "" || y > r.Max.Y-40 {
			return
		}
		c.Text(x, y, k, 20, true, cFaint)
		y = c.ParagraphMax(vx, y, vw, v, 22, false, cText, 30, most) + 12
	}
	if e.Path != "" {
		line("File", filepath.Base(e.Path), 2)
		if d := filepath.Dir(e.Path); d != "." {
			line("In", es.label+" › "+strings.ReplaceAll(d, "/", " › "), 3)
		} else {
			line("In", es.label, 1)
		}
	} else {
		line("Folder", es.label, 1)
	}
	if !e.Time.IsZero() {
		line("When", e.Time.Format("Mon, Jan 2, 2006, 3:04:05 PM")+" ("+ago(e.Time)+")", 1)
	}
	if es.dest != "" {
		k := "In the cloud"
		switch e.Kind {
		case "upload", "waiting":
			k = "To"
		case "download":
			k = "From"
		}
		line(k, withDirs(es.dest, e.Path), 3)
	}
	if e.Bytes > 0 {
		line("Size", formatBytes(e.Bytes), 1)
	}
}
