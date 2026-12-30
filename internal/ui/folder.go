package ui

import (
	"image"
	"image/color"
	"strings"
	"time"

	"mpccloudsync.com/cloudsync/internal/app"
	"mpccloudsync.com/cloudsync/internal/vault"
)

// folderScreen is one synced folder, laid out in full-width bands so that names and paths have the whole screen: what
// it is and how it's doing, its counts as tiles, its settings side by side, and the actions along the bottom.
type folderScreen struct {
	id     string
	syncAt time.Time // Sync now was tapped: the button says Syncing… until that pass is done
}

func (f *folderScreen) Title() string { return "Folder" }

// fitLines is s at the largest of the sizes (largest first) that fits on one line, or in at most two lines at the
// smallest. Only something longer than that is shortened.
func fitLines(s string, width int, bold bool, sizes ...float64) ([]string, float64) {
	for _, z := range sizes {
		if TextWidth(s, z, bold) <= width {
			return []string{s}, z
		}
	}
	z := sizes[len(sizes)-1]
	ls := Wrap(s, width, z, bold)
	if len(ls) > 2 {
		ls = []string{ls[0], Ellipsize(strings.Join(ls[1:], " "), width, z, bold)}
	}
	return ls, z
}

// pathLines is fitLines for a path: two lines break between folders, not inside a name, when both parts fit.
func pathLines(s string, width int, sizes ...float64) ([]string, float64) {
	ls, z := fitLines(s, width, false, sizes...)
	if len(ls) < 2 {
		return ls, z
	}
	parts := strings.SplitAfter(s, " › ")
	for i := len(parts) - 1; i > 0; i-- {
		a, b := strings.TrimRight(strings.Join(parts[:i], ""), " "), strings.Join(parts[i:], "")
		if TextWidth(a, z, false) <= width && TextWidth(b, z, false) <= width {
			return []string{a, b}, z
		}
	}
	return ls, z
}

// tile is one count: its name, the number with a size beside it, and what it means in a few plain words.
type tile struct {
	label, value, sub string
	means             string
	tap               func()
}

// tiles draws counts side by side, sharing r's width.
func (u *UI) tiles(c *Canvas, r image.Rectangle, ts []tile) {
	const gap = 16
	w := (r.Dx() - gap*(len(ts)-1)) / len(ts)
	for i, t := range ts {
		b := image.Rect(r.Min.X+i*(w+gap), r.Min.Y, r.Min.X+i*(w+gap)+w, r.Max.Y)
		if i == len(ts)-1 {
			b.Max.X = r.Max.X
		}
		c.RoundRect(b, 14, cPanel)
		x, mid := b.Min.X+24, b.Min.Y+b.Dy()/2
		// the label, the number and the words; a tile too low for all three (very long names above) has no words
		ly, vy := mid-20, mid+32
		if b.Dy() >= 118 {
			ly, vy = mid-32, mid+12
			var z float64 = 18
			for z > 15 && TextWidth(t.means, z, false) > b.Dx()-48 {
				z--
			}
			c.Text(x, mid+44, Ellipsize(t.means, b.Dx()-48, z, false), z, false, cDim)
		}
		c.Text(x, ly, Ellipsize(t.label, b.Dx()-72, 20, true), 20, true, cText)
		// the number, with what's beside it on the same line, as large as both fit
		room := b.Dx() - 48
		subW := 0
		if t.sub != "" {
			subW = TextWidth(t.sub, 20, false) + 12
		}
		var z float64 = 34
		for z > 22 && TextWidth(t.value, z, true)+subW > room {
			z -= 2
		}
		c.Text(x, vy, t.value, z, true, cText)
		if t.sub != "" {
			c.Text(x+TextWidth(t.value, z, true)+12, vy, t.sub, 20, false, cDim)
		}
		if t.tap != nil {
			c.iconChevron(b.Max.X-26, ly-7, 18, false, cDim)
			u.onTap(b.Add(image.Pt(c.DX, c.DY)), t.tap)
		}
	}
}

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
	st, id, label := rv.Status, rv.ID, rv.Label
	backup := rv.Kind == string(vault.KindBackup)
	x0, x1 := 28, u.w-28

	openHistory := func() { u.Push(&activityScreen{root: id, label: label}) }
	openWaiting := func() { u.Push(&activityScreen{root: id, label: label, filter: "waiting"}) }
	openProblems := func() { u.Push(&problemsScreen{id: id}) }

	// ---- what it is: the name, its status and where it is, each with the width of the screen
	const pad = 32
	nameX, valueX := x0+112, x0+112+164
	name, nameSize := fitLines(label, x1-pad-nameX, true, 34, 30, 26)
	type path struct {
		key   string
		lines []string
		size  float64
	}
	var paths []path
	addPath := func(k, v string) {
		if v != "" {
			ls, z := pathLines(v, x1-pad-valueX, 22, 20)
			paths = append(paths, path{k, ls, z})
		}
	}
	addPath("In the Browser", rv.Where)
	addPath("In the cloud", strings.TrimPrefix(strings.ReplaceAll(rv.RemotePath, "/", " › "), " › "))
	top := body.Min.Y + 20
	h := 172 + 34*(len(name)-1)
	for _, p := range paths {
		h += 38 + 28*(len(p.lines)-1)
	}
	hero := image.Rect(x0, top, x1, top+h+26)
	c.RoundRect(hero, 18, cPanel)
	kindIcon(c, x0+62, top+62, rv.Kind)
	y := top + 58
	for i, l := range name {
		c.Text(nameX, y+i*34, l, nameSize, true, cText)
	}
	y += 34 * (len(name) - 1)
	c.TextIn(image.Rect(nameX, y+12, x1-pad, y+44), kindName(rv.Kind)+" · "+rv.AccountLabel, 22, false, cDim)

	// the status is a button: it opens what explains it (files that can't sync, signing in, the history)
	state, col := rootState(*rv)
	open := openHistory
	switch {
	case st.State == "signin":
		prov := "onedrive"
		for _, a := range s.Accounts {
			if a.ID == rv.Account {
				prov = a.Provider
			}
		}
		open = func() { u.Push(&signInScreen{provider: prov}) }
	case showsConflicts(*rv):
		open = func() { u.Push(&activityScreen{root: id, label: label, filter: "conflicts"}) }
	case st.Problems > 0 && st.State != "error":
		open = openProblems
	case st.Pending > 0:
		open = openWaiting
	}
	sy := y + 86 // the middle of the status line
	stateW := min(TextWidth(state, 28, true), 640)
	c.Circle(nameX+9, sy, 9, col)
	c.TextIn(image.Rect(nameX+32, sy-20, nameX+32+stateW+4, sy+20), state, 28, true, cText)
	c.iconChevron(nameX+32+stateW+24, sy, 22, false, cDim)
	u.onTap(image.Rect(nameX-16, sy-28, nameX+32+stateW+48, sy+28).Add(image.Pt(c.DX, c.DY)), open)
	// on its right, when it last checked; while files move, how far they've got
	if len(st.Transfers) > 0 {
		f.progress(u, c, image.Rect(x1-pad-400, sy-28, x1-pad, sy+28), st, openHistory)
	} else if st.State != "waiting" {
		c.TextRight(image.Rect(x1-pad-400, sy-20, x1-pad, sy+20), "Last checked "+ago(st.LastSync), 20, false, cDim)
	}
	py := sy + 64
	for _, p := range paths {
		c.Text(nameX, py, p.key, 20, true, cFaint)
		for i, l := range p.lines {
			c.Text(valueX, py+i*28, l, p.size, false, cText)
		}
		py += 38 + 28*(len(p.lines)-1)
	}

	// ---- from the bottom up: the actions, then the settings; the counts get what's left
	bar := image.Rect(x0, body.Max.Y-28-76, x1, body.Max.Y-28)
	f.actions(u, c, bar, rv, st, openHistory)

	const setH = 96
	gap := min(28, max(14, (bar.Min.Y-hero.Max.Y-setH-120)/3))
	set := image.Rect(x0, bar.Min.Y-gap-setH, x1, bar.Min.Y-gap)
	half := (set.Dx() - 16) / 2
	if backup {
		mirror := rv.MirrorDeletes
		u.toggle(c, set, "Delete from the cloud too", "Deleting a file on the MPC deletes it in the cloud", mirror, func(on bool) {
			u.Do(func() error { return u.App.SetMirrorDeletes(id, on) }, "")
		})
		u.infoAfter(c, set, "Delete from the cloud too", "x", "Delete from the cloud too", helpMirror)
	} else {
		l := image.Rect(set.Min.X, set.Min.Y, set.Min.X+half, set.Max.Y)
		keep := rv.KeepLocal
		u.toggle(c, l, "Keep all files on the MPC", "Downloads every file and never frees up space", keep, func(on bool) {
			u.Do(func() error { return u.App.SetKeepLocal(id, on) }, "")
		})
		u.infoAfter(c, l, "Keep all files on the MPC", "x", "Keep all files on the MPC", helpKeepAll)
		days := rv.FreeUpDays
		val := daysText(days)
		if days < 0 {
			val = "Default (" + daysText(s.FreeUpDays) + ")"
			if s.FreeUpDays == 0 {
				val = "Default (never)"
			}
		}
		u.stepper(c, image.Rect(set.Max.X-half, set.Min.Y, set.Max.X, set.Max.Y), "Free up after", "If not opened", val,
			func() { u.Do(func() error { return u.App.SetRootFreeUpDays(id, stepDays(days, -1, true)) }, "") },
			func() { u.Do(func() error { return u.App.SetRootFreeUpDays(id, stepDays(days, 1, true)) }, "") },
			func() {
				u.Push(&daysScreen{title: "Free up after: " + label, cur: days, allowDefault: true,
					set: func(d int) error { return u.App.SetRootFreeUpDays(id, d) }})
			})
	}

	// ---- the counts, or what's wrong in their place
	mid := image.Rect(x0, hero.Max.Y+gap, x1, set.Min.Y-gap)
	if rv.Problem != "" || st.State == "error" && st.Detail != "" || st.State == "waiting" {
		f.trouble(c, mid, rv, st)
		return
	}
	size := func(n int64) string { // nothing beside a 0
		if n == 0 {
			return ""
		}
		return formatBytes(n)
	}
	ts := []tile{{label: "All files", value: commas(st.Files), sub: size(st.AllBytes), means: "In this folder"}}
	if backup {
		ts = append(ts, tile{label: "Backed up", value: commas(max(0, st.Files-st.Pending-st.Problems)), means: "Copied to the cloud"})
	} else {
		ts = append(ts, tile{label: "On the MPC", value: commas(st.LocalFiles), sub: size(st.LocalBytes), means: "Open without internet"},
			tile{label: "In the cloud only", value: commas(st.CloudOnly), means: "Download when opened"})
	}
	w := tile{label: "Waiting to sync", value: commas(st.Pending), means: "No changes waiting"}
	if st.Pending > 0 {
		w.means, w.tap = "Changes not synced yet", openWaiting
	}
	ts = append(ts, w)
	if st.Left > 0 { // tap it for the list, to sync any of them again
		ts = append(ts, tile{label: "Not syncing", value: commas(st.Left), means: "On the MPC only", tap: openProblems})
	}
	u.tiles(c, mid, ts)
}

// progress is how far the files moving now have got: for uploads the whole batch, not the file in flight.
func (f *folderScreen) progress(u *UI, c *Canvas, r image.Rectangle, st vault.Status, open func()) {
	var done, total int64
	up := false
	for _, t := range st.Transfers {
		up = up || t.Up
		done, total = done+t.Done, total+t.Total
	}
	if up && st.BatchTotal > 0 {
		done, total = st.BatchDone, st.BatchTotal
	}
	if total > 0 {
		var col color.Color = cAccent
		c.TextRight(image.Rect(r.Min.X, r.Min.Y, r.Max.X, r.Min.Y+30), formatBytes(done)+" of "+formatBytes(total), 20, false, cDim)
		progressBar(c, image.Rect(r.Min.X, r.Max.Y-18, r.Max.X, r.Max.Y-8), float64(done)/float64(total), col)
	}
	u.onTap(r.Add(image.Pt(c.DX, c.DY)), open)
}

// trouble says what's wrong and what happens next, where the counts are otherwise.
func (f *folderScreen) trouble(c *Canvas, r image.Rectangle, rv *app.RootView, st vault.Status) {
	c.RoundRect(r, 14, cPanel)
	type line struct {
		s    string
		size float64
		bold bool
		col  color.Color
	}
	w := r.Dx() - 64
	var ls []line
	add := func(s string, size float64, bold bool, col color.Color, most int) {
		w := Wrap(s, w, size, bold)
		if len(w) > most {
			w = append(w[:most-1], Ellipsize(strings.Join(w[most-1:], " "), r.Dx()-64, size, bold))
		}
		for _, l := range w {
			ls = append(ls, line{l, size, bold, col})
		}
	}
	if st.State == "waiting" { // the drive is out, so the counts aren't known
		add(rv.Problem, 22, true, cWarn, 2)
		add("Syncing continues when you connect the drive.", 22, false, cDim, 1)
	} else {
		if rv.Problem != "" {
			add(rv.Problem, 20, true, cBad, 2)
			if rv.ProblemTech != "" {
				add("Details: "+rv.ProblemTech, 18, false, cFaint, 1)
			}
		}
		if st.State == "error" && st.Detail != "" {
			add(st.Detail, 20, true, cBad, 2)
			if st.Tech != "" {
				add("Details: "+st.Tech, 18, false, cFaint, 1)
			}
		}
	}
	const lineH = 28
	if most := (r.Dy() - 16) / lineH; len(ls) > most {
		ls = ls[:most]
	}
	y := r.Min.Y + (r.Dy()-lineH*len(ls))/2 + 21
	for _, l := range ls {
		c.Text(r.Min.X+32, y, l.s, l.size, l.bold, l.col)
		y += lineH
	}
}

// stopText says what Stop syncing does to a Backup Folder, or to a Cloud Sync Folder that has a problem. For any other
// Cloud Sync Folder, stopScreen asks what to do with the files that are only in the cloud.
func stopText(rv *app.RootView) string {
	switch {
	case rv.Kind == string(vault.KindBackup):
		return "Changes are no longer copied. The copy in the cloud remains."
	case rv.Problem == app.CouldntStart: // RemoveRoot only puts back what's on the MPC
		return "Nothing is downloaded. The files on the MPC go back to the folder. Files that are only in the cloud remain there. Nothing is deleted from the cloud."
	case rv.Status.State == "waiting" || rv.Status.State == "internal":
		return "The folder is no longer synced. Nothing is downloaded, and nothing is deleted from the cloud."
	}
	return "Downloads the files that are only in the cloud. Then the folder becomes a plain folder with every file. This can take a while. Nothing is deleted from the cloud."
}

// actions are the buttons along the bottom, each as wide as its words need.
func (f *folderScreen) actions(u *UI, c *Canvas, r image.Rectangle, rv *app.RootView, st vault.Status, openHistory func()) {
	id := rv.ID
	backup := rv.Kind == string(vault.KindBackup)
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
	type action struct {
		label   string
		width   int // of its widest label, so the buttons don't move when a label changes
		primary bool
		do      func()
	}
	wide := func(ls ...string) int {
		w := 0
		for _, l := range ls {
			w = max(w, TextWidth(l, 26, true))
		}
		return w
	}
	paused := rv.Paused
	pauseLabel := "Pause"
	if paused {
		pauseLabel = "Resume"
	}
	as := []action{
		{syncLabel, wide("Sync now", "Syncing…"), true, func() {
			if f.syncAt.IsZero() {
				f.syncAt = time.Now()
				u.App.SyncNow(id)
			}
		}},
		{pauseLabel, wide("Pause", "Resume"), false, func() {
			u.Do(func() error { return u.App.SetRootPaused(id, !paused) }, "")
		}},
		{"Sync history", wide("Sync history"), false, openHistory},
	}
	if !backup {
		as = append(as, action{"Free up space now", wide("Free up space now"), false, func() {
			u.DoMsg(func() (string, error) { return "Freed up " + formatBytes(u.App.FreeUpNow(id)) + ".", nil })
		}})
	}
	stop, text := "Stop syncing", stopText(rv)
	as = append(as, action{stop, wide(stop), false, func() {
		if !backup && rv.Problem == "" { // a Cloud Sync Folder: leave in the cloud, or bring back
			u.Push(&stopScreen{rootID: id, label: rv.Label})
			return
		}
		u.Confirm(stop+"?", text, stop, true, func() {
			u.Do(func() error { return u.App.RemoveRoot(id, false) }, "Stopped syncing the folder.")
			u.Home()
		})
	}})
	const gap = 16
	room := r.Dx() - gap*(len(as)-1)
	for _, a := range as {
		room -= a.width
	}
	x := r.Min.X
	for i, a := range as {
		w := a.width + room/len(as)
		if i == len(as)-1 {
			w = r.Max.X - x
		}
		u.button(c, image.Rect(x, r.Min.Y, x+w, r.Max.Y), a.label, a.primary, a.do)
		x += w + gap
	}
}
