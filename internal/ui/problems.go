package ui

import (
	"image"
	"image/color"
	"strings"

	"mpccloudsync.com/cloudsync/internal/app"
	"mpccloudsync.com/cloudsync/internal/vault"
)

func providerWord(s *app.Snapshot, acct string) string {
	for _, a := range s.Accounts {
		if a.ID == acct && a.Provider == "gdrive" {
			return "Google Drive"
		}
	}
	return "OneDrive"
}

// problemsScreen lists a folder's files that can't sync, each with why, at a size you can read. Each can be left on
// the MPC only (it stops being tried and warned about); the ones left are listed under the others, to sync again.
type problemsScreen struct {
	id     string
	scroll int
}

func (p *problemsScreen) Title() string { return "Files that can't sync" }

// problemWhy is the sentence for why a file can't sync.
func problemWhy(s *app.Snapshot, rv *app.RootView, pf vault.ProblemFile) string {
	why := pf.Why
	if vault.IsNameProblem(why) {
		why = providerWord(s, rv.Account) + " doesn't allow this name because " +
			strings.TrimPrefix(strings.TrimPrefix(why, vault.NameNotAllowed), ": ") + "."
		if pf.Dir {
			why += " The folder and everything in it remain on the MPC only."
		}
	}
	return why
}

func (p *problemsScreen) Draw(u *UI, c *Canvas, body image.Rectangle, s *app.Snapshot) {
	var rv *app.RootView
	for i := range s.Roots {
		if s.Roots[i].ID == p.id {
			rv = &s.Roots[i]
		}
	}
	if rv == nil {
		u.Pop()
		return
	}
	x, w := 28, u.w-56
	y := body.Min.Y + 52
	id := rv.ID
	if len(rv.ProblemFiles) == 0 && len(rv.LeftFiles) == 0 {
		c.Text(x, y, "Every file in this folder syncs.", 26, true, cGood)
		u.button(c, image.Rect(x, body.Max.Y-100, x+300, body.Max.Y-28), "Close", false, func() { u.Pop() })
		return
	}
	bottom := body.Max.Y - 160 // the buttons' bar, with room for "…and more" above it
	if len(rv.ProblemFiles) == 0 {
		bottom = body.Max.Y - 20
	}
	badName := false
	// one card: the name, its folder, and a line under them; a button on the right
	card := func(pf vault.ProblemFile, line string, lineCol color.Color, btn string, act func()) bool {
		folder, name := "", pf.Path
		if i := strings.LastIndex(pf.Path, "/"); i >= 0 {
			folder, name = strings.ReplaceAll(pf.Path[:i], "/", " › "), pf.Path[i+1:]
		}
		tw := w - 48 - 330
		h := 36 + 32*len(Wrap(name, tw, 24, true)) + 4 + 28*len(Wrap(line, tw, 20, true)) + 10
		if folder != "" {
			h += 28 * len(Wrap("in "+folder, tw, 20, false))
		}
		if pf.Tech != "" {
			h += 24
		}
		h = max(h, 100)
		if y+h > bottom {
			c.Text(x, y+30, "…and more", 22, false, cDim)
			y = bottom
			return false
		}
		c.RoundRect(image.Rect(x, y, x+w, y+h), 14, cPanel)
		yy := c.Paragraph(x+24, y+36, tw, name, 24, true, cText, 32)
		if folder != "" {
			yy = c.Paragraph(x+24, yy, tw, "in "+folder, 20, false, cDim, 28)
		}
		yy = c.Paragraph(x+24, yy+4, tw, line, 20, true, lineCol, 28)
		if pf.Tech != "" {
			c.TextIn(image.Rect(x+24, yy-18, x+24+tw, yy+4), "Details: "+pf.Tech, 18, false, cFaint)
		}
		u.button(c, image.Rect(x+w-320, y+(h-64)/2, x+w-20, y+(h-64)/2+64), btn, false, act)
		y += h + 12
		return true
	}
	if n := len(rv.ProblemFiles); n > 0 {
		what := plural(rv.Status.Problems, "file", "files")
		for _, pf := range rv.ProblemFiles {
			if pf.Dir {
				what = plural(rv.Status.Problems, "item", "items")
			}
		}
		y = c.Paragraph(x, y, w, what+" in "+rv.Label+" can't sync. The rest of the folder syncs normally. To stop the "+
			"warning for a file, tap Stop syncing this file. The file remains on the MPC and isn't synced or freed up.", 22, false, cDim, 32) + 16
		for _, pf := range rv.ProblemFiles {
			badName = badName || vault.IsNameProblem(pf.Why)
			path := pf.Path
			if !card(pf, problemWhy(s, rv, pf), cWarn, "Stop syncing this file", func() {
				u.DoMsg(func() (string, error) {
					_, err := u.App.LeaveOnMPC(id, path)
					return "Stopped syncing the file.", err
				})
			}) {
				break
			}
		}
	}
	if len(rv.LeftFiles) > 0 && y < bottom-140 {
		y += 12
		sectionLabel(c, x, y+20, "Not syncing ("+itoa(rv.Status.Left)+")")
		y += 44
		for _, pf := range rv.LeftFiles {
			line := "Not synced or freed up. It remains on the MPC."
			switch {
			case vault.IsNameProblem(pf.Why):
				line = problemWhy(s, rv, pf)
			case pf.Why != "":
				line = pf.Why + " " + line
			}
			path := pf.Path
			if !card(pf, line, cDim, "Resume syncing", func() {
				u.DoMsg(func() (string, error) {
					_, err := u.App.SyncAgain(id, path)
					return "Syncing the file again.", err
				})
			}) {
				break
			}
		}
	}
	if len(rv.ProblemFiles) == 0 {
		return
	}
	u.button(c, image.Rect(x, body.Max.Y-100, x+260, body.Max.Y-28), "Try again", true, func() {
		u.DoMsg(func() (string, error) {
			u.App.SyncNow(id)
			return "Trying again.", nil
		})
	})
	u.button(c, image.Rect(x+280, body.Max.Y-100, x+620, body.Max.Y-28), "Stop syncing all", false, func() {
		u.DoMsg(func() (string, error) {
			n, err := u.App.LeaveOnMPC(id)
			return "Stopped syncing " + plural(n, "file", "files") + ".", err
		})
	})
	if badName {
		c.Paragraph(x+650, body.Max.Y-96, w-650, "These names can't be used on Windows either. Renaming one would "+
			"break projects that use it.", 18, false, cDim, 24)
	}
}

// cantSyncHint is under "1 file can't sync" and "3 files can't sync".
func cantSyncHint(n int) string {
	if n == 1 {
		return "Tap to see why, and to stop syncing it or try again."
	}
	return "Tap to see why, and to stop syncing them or try again."
}
