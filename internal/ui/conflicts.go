package ui

import (
	"image"
	"image/color"
	"path/filepath"
	"strings"
	"time"

	"mpccloudsync.com/cloudsync/internal/app"
	"mpccloudsync.com/cloudsync/internal/vault"
)

// showsConflicts: the folder's status is its conflicts. What stops the folder from syncing at all comes first.
func showsConflicts(rv app.RootView) bool {
	if rv.Status.Conflicts == 0 || rv.Problem != "" {
		return false
	}
	switch rv.Status.State {
	case "waiting", "internal", "signin", "error", "paused":
		return false
	}
	return true
}

func conflictWords(n int) string { return plural(n, "conflict", "conflicts") + " to resolve" }

// conflictRow is a conflict with the folder it's in.
type conflictRow struct {
	vault.Conflict
	root, label, provider string
}

// conflictRows are the conflicts of one folder, or of all of them ("").
func conflictRows(s *app.Snapshot, root string) []conflictRow {
	var out []conflictRow
	for _, r := range s.Roots {
		if root != "" && r.ID != root {
			continue
		}
		prov := ""
		for _, a := range s.Accounts {
			if a.ID == r.Account {
				prov = a.Provider
			}
		}
		for _, cf := range r.Conflicts {
			out = append(out, conflictRow{cf, r.ID, r.Label, prov})
		}
	}
	return out
}

// drawConflicts is the history's Conflicts filter: each file with two versions, and a button to choose one.
func (a *activityScreen) drawConflicts(u *UI, c *Canvas, view image.Rectangle, s *app.Snapshot) {
	rows := conflictRows(s, a.root)
	if len(rows) == 0 {
		c.iconCheck(u.w/2, view.Min.Y+90, 48, cGood)
		c.TextCenter(image.Rect(0, view.Min.Y+130, u.w, view.Min.Y+170), "No conflicts to resolve.", 26, true, cText)
		return
	}
	u.list(c, view, &a.st, len(rows), rowH, 10, func(cc *Canvas, i int, r image.Rectangle) {
		cr := rows[i]
		cc.RoundRect(r, 14, cPanel)
		kindIcons(cc, r, cr.provider, func(x, y int) { cc.iconBang(x, y, 26, cWarn) })
		x0, x1 := r.Min.X+156, r.Max.X-250
		cc.TextIn(image.Rect(x0, r.Min.Y+10, x1, r.Min.Y+46), filepath.Base(cr.Path), 24, true, cText)
		cc.TextIn(image.Rect(x0, r.Min.Y+44, x1, r.Min.Y+72), "MPC: "+shortWhen(cr.MPCTime)+", "+formatBytes(cr.MPCSize)+"   ·   Cloud: "+
			shortWhen(cr.CloudTime)+", "+formatBytes(cr.CloudSize), 19, true, cWarn)
		cc.TextIn(image.Rect(x0, r.Min.Y+72, x1, r.Min.Y+100), fitPath(withDirs(cr.label, cr.Path), x1-x0, 18, false), 18, false, cFaint)
		open := func() { u.Push(&resolveScreen{root: cr.root, copy: cr.Copy}) }
		u.onTap(r, open)
		u.button(cc, image.Rect(r.Max.X-226, r.Min.Y+22, r.Max.X-24, r.Min.Y+86), "Resolve", false, open)
	})
}

// shortWhen is a version's date and time in a list; longWhen is the same with every word.
func shortWhen(t time.Time) string {
	t = t.Local()
	return dayLabel(t) + " " + t.Format("3:04 PM")
}

func longWhen(t time.Time) string {
	t = t.Local()
	switch d := dayLabel(t); d {
	case "Today", "Yesterday":
		return d + ", " + t.Format("January 2 at 3:04 PM")
	}
	return t.Format("January 2, 2006 at 3:04 PM")
}

// exactSize has the bytes too: two versions of a project often differ by only a few.
func exactSize(n int64) string {
	if n < 1000 || n >= 1e9 { // int has 32 bits on the first-generation MPCs
		return formatBytes(n)
	}
	return formatBytes(n) + " (" + commas(int(n)) + " bytes)"
}

// version is one of the two cards to choose from.
type version struct {
	title, tag, line, sub string
	icon                  func(x, y int)
	on                    bool
	choose                func()
}

func (u *UI) versionCard(c *Canvas, r image.Rectangle, v version) {
	if v.on {
		c.RoundRect(r.Inset(-4), 20, cAccent)
	}
	c.RoundRect(r, 16, cPanel)
	v.icon(r.Min.X+62, r.Min.Y+56)
	c.TextIn(image.Rect(r.Min.X+116, r.Min.Y+18, r.Max.X-72, r.Min.Y+56), v.title, 28, true, cText)
	if v.tag != "" {
		c.TextIn(image.Rect(r.Min.X+116, r.Min.Y+56, r.Max.X-72, r.Min.Y+86), v.tag, 19, true, cGood)
	}
	c.TextIn(image.Rect(r.Min.X+32, r.Min.Y+100, r.Max.X-24, r.Min.Y+136), v.line, 24, true, cText)
	c.TextIn(image.Rect(r.Min.X+32, r.Min.Y+136, r.Max.X-24, r.Min.Y+168), v.sub, 22, false, cDim)
	cx, cy := r.Max.X-40, r.Min.Y+40
	if v.on {
		c.Circle(cx, cy, 17, cAccent)
		c.iconCheck(cx, cy, 20, cWhite)
	} else {
		c.Circle(cx, cy, 17, cLine)
		c.Circle(cx, cy, 13, cPanel)
	}
	u.onTap(r, v.choose)
}

// becomes is a line of What happens: whose version it is, its new name, and a note. The end of the name says which
// version it is, so a long name is shortened in the middle. The new names start at x.
func becomes(c *Canvas, p image.Rectangle, x, y int, who, to, note string, main bool) {
	col := color.Color(cText)
	if !main {
		col = cDim
	}
	c.TextIn(image.Rect(p.Min.X+28, y, x-52, y+36), who, 23, true, col)
	c.iconChevron(x-34, y+18, 20, false, cDim)
	c.TextIn(image.Rect(x, y, p.Max.X-24, y+36), fitMiddle(to, p.Max.X-24-x, 23, true), 23, true, col)
	c.TextIn(image.Rect(x, y+34, p.Max.X-24, y+62), note, 18, false, cFaint)
}

// fitMiddle shortens s in the middle.
func fitMiddle(s string, width int, size float64, bold bool) string {
	rs := []rune(s)
	if TextWidth(s, size, bold) <= width {
		return s
	}
	for n := len(rs) - 1; n > 1; n-- {
		tail := min(n/2, 32) // " (Google Drive 2026-12-22 0046).xpj"
		if t := string(rs[:n-tail]) + "…" + string(rs[len(rs)-tail:]); TextWidth(t, size, bold) <= width {
			return t
		}
	}
	return Ellipsize(s, width, size, bold)
}

// resolveScreen is this or that: the MPC's version of a file or the cloud's. The MPC's is chosen to begin with,
// because it's the one being worked on.
type resolveScreen struct {
	root, copy string
	cloud      bool // the cloud's version is chosen
	busy       bool
}

func (rs *resolveScreen) Title() string { return "Which version do you want to use?" }

func (rs *resolveScreen) Help() []helpTopic { return []helpTopic{{"Conflicts", helpConflicts}} }

func (rs *resolveScreen) Draw(u *UI, c *Canvas, body image.Rectangle, s *app.Snapshot) {
	var cr *conflictRow
	for _, r := range conflictRows(s, rs.root) {
		if r.Copy == rs.copy {
			cr = &r
			break
		}
	}
	if cr == nil {
		c.iconCheck(u.w/2, body.Min.Y+180, 48, cGood)
		c.TextCenter(image.Rect(0, body.Min.Y+220, u.w, body.Min.Y+260), "This conflict is resolved.", 26, true, cText)
		return
	}
	name, cloud := filepath.Base(cr.Path), providerName(cr.provider)
	x0, x1 := 28, u.w-28
	c.TextIn(image.Rect(x0, body.Min.Y+14, x1, body.Min.Y+56), fitMiddle(name, x1-x0, 32, true), 32, true, cText)
	c.TextIn(image.Rect(x0, body.Min.Y+56, x1, body.Min.Y+88), fitPath(withDirs(cr.label, cr.Path), x1-x0, 20, false), 20, false, cDim)
	mpc := version{title: "On the MPC", line: longWhen(cr.MPCTime), sub: exactSize(cr.MPCSize), on: !rs.cloud,
		icon: func(x, y int) { c.iconMPC(x, y, 52, cText, cPanel) }, choose: func() { rs.cloud = false }}
	cld := version{title: "In " + cloud, line: longWhen(cr.CloudTime), sub: exactSize(cr.CloudSize), on: rs.cloud,
		icon: func(x, y int) { c.brand(cr.provider, x, y, 56) }, choose: func() { rs.cloud = true }}
	switch {
	case cr.MPCTime.After(cr.CloudTime):
		mpc.tag = "Newer"
	case cr.CloudTime.After(cr.MPCTime):
		cld.tag = "Newer"
	}
	root, cp, useMPC := rs.root, rs.copy, !rs.cloud
	other := cr.IfCloud
	if useMPC {
		other = cr.IfMPC
	}
	u.chooseVersion(c, body, mpc, cld, rs.busy, func(p image.Rectangle) {
		a, b := "The MPC's version", cloud+"'s version"
		if !useMPC {
			a, b = b, a
		}
		x := p.Min.X + 28 + max(TextWidth(a+" becomes", 23, true), TextWidth(b+" becomes", 23, true)) + 60
		becomes(c, p, x, p.Min.Y+62, a+" becomes", name, "Used on the MPC and in "+cloud+".", true)
		becomes(c, p, x, p.Min.Y+140, b+" becomes", filepath.Base(other), "Kept in the same folder, on the MPC and in "+cloud+".", false)
	}, useMPC, "Use the MPC's version", "Use "+cloud+"'s version", func() {
		rs.busy = true
		u.resolving(rs, func() { rs.busy = false }, func() (string, error) {
			return "Resolved. " + name + " is the version you chose.", u.App.ResolveConflict(root, cp, useMPC)
		})
	})
}

// chooseVersion draws the two cards, What happens (its text is drawn by what), and the buttons.
func (u *UI) chooseVersion(c *Canvas, body image.Rectangle, mpc, cld version, busy bool, what func(p image.Rectangle),
	useMPC bool, yesMPC, yesCloud string, act func()) {
	x0, x1 := 28, u.w-28
	half := (x1 - x0 - 24) / 2
	top := body.Min.Y + 108
	u.versionCard(c, image.Rect(x0, top, x0+half, top+182), mpc)
	u.versionCard(c, image.Rect(x1-half, top, x1, top+182), cld)

	by := body.Max.Y - 100
	p := image.Rect(x0, top+208, x1, by-28)
	c.RoundRect(p, 16, cPanel)
	sectionLabel(c, p.Min.X+28, p.Min.Y+38, "What happens")
	what(p)
	yes := yesMPC
	if !useMPC {
		yes = yesCloud
	}

	u.button(c, image.Rect(x0, by, x0+260, by+72), "Decide later", false, func() { u.Pop() })
	if busy {
		c.TextRight(image.Rect(x1-480, by, x1, by+72), "Resolving…", 26, true, cDim)
		return
	}
	u.button(c, image.Rect(x1-480, by, x1, by+72), yes, true, act)
}

// resolving runs f, then closes the screen it was started from.
func (u *UI) resolving(from Screen, done func(), f func() (string, error)) {
	go func() {
		msg, err := f()
		u.mu.Lock()
		defer u.mu.Unlock()
		done()
		if u.top() == from && err == nil {
			u.Pop()
		}
		if err != nil {
			u.Fail(err)
			return
		}
		u.Toast(msg)
	}()
}

// resolveAllScreen is the same choice for every conflict in a folder, or in all of them.
type resolveAllScreen struct {
	root  string
	cloud bool
	busy  bool
}

func (rs *resolveAllScreen) Title() string { return "Which versions do you want to use?" }

func (rs *resolveAllScreen) Help() []helpTopic { return []helpTopic{{"Conflicts", helpConflicts}} }

func (rs *resolveAllScreen) Draw(u *UI, c *Canvas, body image.Rectangle, s *app.Snapshot) {
	rows := conflictRows(s, rs.root)
	if len(rows) == 0 {
		c.iconCheck(u.w/2, body.Min.Y+180, 48, cGood)
		c.TextCenter(image.Rect(0, body.Min.Y+220, u.w, body.Min.Y+260), "No conflicts to resolve.", 26, true, cText)
		return
	}
	newerMPC, newerCloud := 0, 0
	folders, provs := map[string]bool{}, map[string]bool{}
	for _, r := range rows {
		folders[r.root], provs[r.provider] = true, true
		if r.MPCTime.After(r.CloudTime) {
			newerMPC++
		} else if r.CloudTime.After(r.MPCTime) {
			newerCloud++
		}
	}
	cloud, prov := "the cloud", ""
	if len(provs) == 1 {
		prov = rows[0].provider
		cloud = providerName(prov)
	}
	x0, x1 := 28, u.w-28
	where := "In " + rows[0].label
	if len(folders) > 1 {
		where = "In " + plural(len(folders), "folder", "folders")
	}
	c.TextIn(image.Rect(x0, body.Min.Y+14, x1, body.Min.Y+56), "All "+plural(len(rows), "conflict", "conflicts"), 32, true, cText)
	c.TextIn(image.Rect(x0, body.Min.Y+56, x1, body.Min.Y+88), where, 20, false, cDim)
	newer := func(n int) string { return "Newer for " + commas(n) + " of " + plural(len(rows), "file", "files") }
	mpc := version{title: "On the MPC", line: "The MPC's version of every file", sub: newer(newerMPC), on: !rs.cloud,
		icon: func(x, y int) { c.iconMPC(x, y, 52, cText, cPanel) }, choose: func() { rs.cloud = false }}
	cld := version{title: "In " + cloud, line: "The cloud's version of every file", sub: newer(newerCloud), on: rs.cloud,
		icon: func(x, y int) {
			if prov == "" || !c.brand(prov, x, y, 56) {
				c.iconCloud(x, y, 52, cDim)
			}
		}, choose: func() { rs.cloud = true }}
	root, useMPC := rs.root, !rs.cloud
	example := rows[0].IfCloud
	if useMPC {
		example = rows[0].IfMPC
	}
	// what's added to a name, from a real one: "(OneDrive 2026-12-21 2019)"
	added := strings.TrimSuffix(filepath.Base(example), filepath.Ext(example))
	added = added[max(0, strings.LastIndex(added, " (")+1):]
	u.chooseVersion(c, body, mpc, cld, rs.busy, func(p image.Rectangle) {
		y := c.Paragraph(p.Min.X+28, p.Min.Y+88, p.Dx()-56, "Both versions are kept, on the MPC and in "+cloud+".", 26, true, cText, 36)
		c.Paragraph(p.Min.X+28, y+12, p.Dx()-56, "The one you don't choose gets something like "+added+" added to its name.", 24, false, cDim, 34)
	}, useMPC, "Use the MPC's versions", "Use "+cloud+"'s versions", func() {
		rs.busy = true
		u.resolving(rs, func() { rs.busy = false }, func() (string, error) {
			n, err := u.App.ResolveAllConflicts(root, useMPC)
			return "Resolved " + plural(n, "conflict", "conflicts") + ".", err
		})
	})
}
