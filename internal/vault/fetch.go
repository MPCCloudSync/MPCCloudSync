package vault

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"mpccloudsync.com/cloudsync/internal/cloud"
	"mpccloudsync.com/cloudsync/internal/lowio"
)

type fetchOp struct {
	done  chan struct{}
	err   error
	hurry *cloud.Hurry // MPC is waiting for the file
}

// partialDir holds downloads in progress (resumable), beside the local copies so the final rename stays on one drive.
func (r *Root) partialDir() string { return filepath.Join(r.Spec.StoreDir, "partial") }

// Fetch makes sure the file at p is on the MPC, downloading it if needed.
func (r *Root) Fetch(ctx context.Context, p string) error { return r.fetch(ctx, p, false) }

// fetch is Fetch. hurry: MPC is opening the file and can't do anything else until it's here, so without internet, it
// fails in seconds.
func (r *Root) fetch(ctx context.Context, p string, hurry bool) error {
	r.mu.Lock()
	e := r.ix.get(p)
	if e == nil {
		r.mu.Unlock()
		return os.ErrNotExist
	}
	if e.Dir || (e.Local && !e.Stale) || r.Spec.Kind == KindBackup {
		r.mu.Unlock()
		return nil
	}
	if r.closed {
		r.mu.Unlock()
		return errClosed
	}
	if r.env.Connected != nil && !r.env.Connected() {
		r.mu.Unlock()
		return fmt.Errorf("%w: the MPC isn't on a network", cloud.ErrOffline)
	}
	if op := r.fetching[e]; op != nil {
		if hurry {
			op.hurry.Start()
		}
		r.mu.Unlock()
		select {
		case <-op.done:
			if errors.Is(op.err, errStopped) {
				return r.fetch(ctx, p, hurry) // only whoever began it no longer wants it
			}
			return op.err
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	op := &fetchOp{done: make(chan struct{}), hurry: cloud.NewHurry(hurry)}
	r.fetching[e] = op
	rid, size, hash, mtime := e.RID, e.Size, e.Hash, e.MTime
	r.mu.Unlock()

	op.err = r.download(cloud.WithHurry(ctx, op.hurry), p, e, rid, size, hash, mtime)
	if op.err != nil && context.Cause(ctx) == errStopped {
		op.err = errStopped
	}
	r.mu.Lock()
	delete(r.fetching, e)
	r.mu.Unlock()
	close(op.done)
	return op.err
}

func (r *Root) download(ctx context.Context, p string, e *Entry, rid string, size int64, hash string, mtime time.Time) error {
	if rid == "" {
		return fmt.Errorf("%s hasn't synced to the cloud yet.", p)
	}
	prov, err := r.provider()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(r.partialDir(), 0o755); err != nil {
		return err
	}
	part := filepath.Join(r.partialDir(), safeName(rid))
	tagFile := part + ".etag"
	r.mu.Lock()
	etag := e.ETag
	r.mu.Unlock()
	var off int64
	if b, err := os.ReadFile(tagFile); err == nil && string(b) == etag {
		if fi, err := os.Stat(part); err == nil && fi.Size() <= size {
			off = fi.Size()
		}
	} else {
		os.Remove(part)
	}
	os.WriteFile(tagFile, []byte(etag), 0o600)
	f, err := os.OpenFile(part, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	r.setTransfer(p, off, size, false)
	defer r.setTransfer(p, 0, -1, false)
	// The rest of a file that's deleted meanwhile, or that got a new version, isn't downloaded.
	sameLocked := func() bool { // a file that's renamed gets a new ETag, too
		return e.RID == rid && (e.ETag == etag || hash != "" && e.Hash == hash) && !e.Dirty
	}
	same := func() bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		_, there := r.pathLocked(p, e)
		return there && sameLocked()
	}
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	gentle := &gentleFile{f: f, hurry: cloud.HurryOf(ctx).C(), off: off}
	pw := &progressWriter{w: gentle, n: off, report: func(n int64) {
		r.setTransfer(p, n, size, false)
		if n < size && !same() {
			stop(errChanged)
		}
	}}
	for attempt := 0; ; attempt++ {
		before := pw.n
		err = prov.Download(ctx, rid, pw.n, pw)
		if err == nil || gentle.err != nil || ctx.Err() != nil || attempt >= 3 || !cloud.Temporary(err) {
			break
		}
		if cloud.HurryOf(ctx).Is() && pw.n == before || r.env.Connected != nil && !r.env.Connected() {
			break // the next open carries on from here
		}
		select {
		case <-ctx.Done():
		case <-time.After(time.Duration(attempt+1) * 2 * time.Second):
		}
	}
	if err == nil {
		err = gentle.finish() // on the drive, not only in memory: the MPC can be turned off at any time
	} else {
		gentle.keep()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		if !same() { // the cloud can also be the one that says so
			os.Remove(part)
			os.Remove(tagFile)
			return errChanged
		}
		return err
	}
	if pw.n != size {
		os.Remove(part)
		return fmt.Errorf("The download of %s stopped at %d of %d bytes.", p, pw.n, size)
	}
	if hash != "" {
		if got := r.hashFileLow(ctx, part); ctx.Err() != nil {
			return ctx.Err() // it's checked the next time
		} else if got != hash {
			os.Remove(part)
			os.Remove(tagFile)
			return fmt.Errorf("The download of %s failed its content check.", p)
		}
	}
	if !mtime.IsZero() {
		os.Chtimes(part, mtime, mtime)
	}

	// A file that the index takes to be in the cloud only may be on the MPC after all. It's looked at first (claim): with
	// other content than the cloud's, it gets a name of its own, and only then does the download take its place.
	if _, err := os.Lstat(r.local(p)); err == nil {
		r.mu.Lock()
		unseen := r.ix.get(p) == e && !e.Local
		r.mu.Unlock()
		if unseen {
			if err := r.setAside(ctx, p, e, hash); err != nil {
				os.Remove(part)
				os.Remove(tagFile)
				return fmt.Errorf("A file with this name is already on the MPC, and it couldn't be renamed. Nothing was overwritten. Details: %w", err)
			}
		}
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	cur := r.ix.get(p)
	if cur != e {
		// renamed while downloading: find it again
		for k, v := range r.ix.Entries {
			if v == e {
				p, cur = k, v
				break
			}
		}
	}
	if cur != e || !sameLocked() {
		os.Remove(part)
		os.Remove(tagFile)
		return errChanged
	}
	dst := r.local(p)
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if err := os.Rename(part, dst); err != nil {
		return err
	}
	os.Remove(tagFile)
	cur.Local, cur.Stale = true, false
	cur.Access = r.now()
	r.noteLocalStat(p, cur)
	r.markDirty()
	r.emit("download", p, "Downloaded", size)
	return nil
}

// cleanPartial removes what's left of downloads that nothing will carry on with, because the file is gone or on the MPC.
func (r *Root) cleanPartial() {
	left, err := os.ReadDir(r.partialDir())
	if err != nil {
		return
	}
	r.mu.Lock()
	keep := map[string]bool{}
	for _, e := range r.ix.Entries {
		if !e.Dir && e.RID != "" && (!e.Local || e.Stale) {
			keep[safeName(e.RID)] = true
		}
	}
	r.mu.Unlock()
	for _, f := range left {
		if !keep[strings.TrimSuffix(f.Name(), ".etag")] {
			os.Remove(filepath.Join(r.partialDir(), f.Name()))
		}
	}
}

func safeName(s string) string {
	b := []byte(s)
	for i, c := range b {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			b[i] = '_'
		}
	}
	return string(b)
}

// gentleFile writes a background download to the drive in small pieces at low priority, so MPC doesn't have to wait for it
// (lowio). The pieces end at multiples of their size. Otherwise, the card gets a part of a page twice, which SD cards are
// slow at.
type gentleFile struct {
	f     *os.File
	hurry <-chan struct{} // closed once MPC waits for the file
	off   int64           // how much is in f
	piece []byte          // what comes after it
	err   error           // f may lack a part, so nothing more goes in
}

var putPiece = lowio.Write // for the tests

func (g *gentleFile) Write(b []byte) (n int, err error) {
	for len(b) > 0 && g.err == nil {
		if g.piece == nil {
			g.piece = make([]byte, 0, lowio.WritePiece)
		}
		room := lowio.WritePiece - int(g.off%lowio.WritePiece) - len(g.piece)
		k := min(room, len(b))
		g.piece = append(g.piece, b[:k]...)
		if k == room {
			g.err = putPiece(g.f, g.piece, g.off, g.hurry)
			g.off += int64(len(g.piece))
			g.piece = g.piece[:0]
		}
		b, n = b[k:], n+k
	}
	return n, g.err
}

// keep puts what's in memory in the file when the download stops, so that the next one carries on after it.
func (g *gentleFile) keep() {
	if g.err == nil && len(g.piece) > 0 {
		putPiece(g.f, g.piece, g.off, g.hurry)
	}
}

func (g *gentleFile) finish() error {
	if g.err != nil {
		return g.err
	}
	return lowio.Finish(g.f, g.piece, g.hurry)
}

type progressWriter struct {
	w      io.Writer
	n      int64
	last   time.Time
	report func(int64)
}

func (p *progressWriter) Write(b []byte) (int, error) {
	n, err := p.w.Write(b)
	p.n += int64(n)
	if time.Since(p.last) > 200*time.Millisecond {
		p.last = time.Now()
		p.report(p.n)
	}
	return n, err
}

// FetchAll downloads files that nobody waits for, several at once. each is called after each one, with how many are done.
// If it returns false, no more are started.
func (r *Root) FetchAll(ctx context.Context, paths []string, each func(n int, p string, err error) bool) {
	r.fetchAll(ctx, downloads{list: func() []string { return paths }, each: each})
}

// downloads is what fetchAll does, and what it does about news. Only list and each are always there.
type downloads struct {
	list   func() []string                       // the files to download, in order
	each   func(n int, p string, err error) bool // called after each one; false: start no more
	wanted func(p string) (still, goOn bool)     // asked before each file starts: is it still wanted, and any at all
	drop   func(p string) bool                   // whether p doesn't have to be downloaded to the end
	send   func() error                          // sends the changes on the MPC
}

// download is a job of fetchAll: one file, or with no path, sending the changes on the MPC.
type download struct {
	p    string
	ctx  context.Context
	stop context.CancelCauseFunc
}

// fetchAll is FetchAll. With send, it also hears of news while files download: changes on the MPC go first, next to the
// downloads that already run, and no other download starts until they're sent. If they can't be sent, no more
// downloads start, and that's what it returns. A download that's no longer wanted stops, and what it has is kept. New
// files to download don't wait for the ones that run either, because a large one can take many minutes.
func (r *Root) fetchAll(ctx context.Context, d downloads) (failed error) {
	var small, large []string // in the order of the list
	at := map[string]int{}
	running := map[string]*download{}
	tried := map[string]bool{} // failed ones, which aren't tried twice
	sortOut := func() {
		small, large = nil, nil
		clear(at)
		paths := d.list()
		r.mu.Lock()
		defer r.mu.Unlock()
		for i, p := range paths {
			if running[p] != nil || tried[p] {
				continue
			}
			at[p] = i
			if e := r.ix.get(p); e != nil && e.Size > smallFile {
				large = append(large, p)
			} else {
				small = append(small, p)
			}
		}
	}
	sortOut()
	n, ended := 0, false
	look, busy, fresh := false, false, true // look for changes to send; sending them; the list has no news
	next := func(onlySmall bool) (*download, bool) {
		if busy {
			return nil, false
		}
		if look && !ended {
			if look, busy = false, r.hasJob(); busy {
				return &download{}, true
			}
		}
		for !ended && ctx.Err() == nil {
			from := &small
			if !onlySmall && len(large) > 0 && (len(small) == 0 || at[large[0]] < at[small[0]]) {
				from = &large
			}
			if len(*from) == 0 {
				if fresh {
					break
				}
				fresh = true
				sortOut()
				continue
			}
			p := (*from)[0]
			still := true
			if d.wanted != nil {
				var goOn bool
				if still, goOn = d.wanted(p); !goOn {
					ended = true
					break
				}
			}
			*from = (*from)[1:]
			if still {
				j := &download{p: p}
				j.ctx, j.stop = context.WithCancelCause(ctx)
				running[p] = j
				return j, true
			}
		}
		return nil, false
	}
	var changes *news
	if d.send != nil {
		changes = &news{listen: func() bool { return !busy }, came: func() { // send hears of the rest
			look, fresh = true, false
			for p, j := range running {
				if d.drop(p) {
					j.stop(errStopped)
				}
			}
		}}
	}
	inParallel(r, next, func(j *download) error {
		if j.p == "" {
			return d.send()
		}
		return r.fetchKept(j.ctx, j.p)
	}, func(j *download, err error) {
		if j.p == "" {
			busy, failed, ended = false, err, ended || err != nil
			return
		}
		j.stop(nil)
		delete(running, j.p)
		if errors.Is(err, errStopped) {
			return
		}
		tried[j.p] = err != nil
		n++
		if !d.each(n, j.p, err) {
			ended = true
		}
	}, changes)
	return failed
}

// errStopped is the end of a download that's no longer wanted. It carries on from there if it's wanted again.
var errStopped = errors.New("The download was stopped.")

// errChanged is the end of a download whose file was deleted or got a new version meanwhile.
var errChanged = errors.New("The file changed while it was downloading. Try again.")

// fetchKept is Fetch for one of many files. While the others download, a file can be deleted, which isn't a failure, or
// get a new name or a new version, which is downloaded instead.
func (r *Root) fetchKept(ctx context.Context, p string) error {
	r.mu.Lock()
	e := r.ix.get(p)
	r.mu.Unlock()
	for try := 0; ; try++ {
		if e == nil {
			return nil
		}
		err := r.Fetch(ctx, p)
		if !errors.Is(err, errChanged) && !errors.Is(err, os.ErrNotExist) || try == 3 {
			return err
		}
		r.mu.Lock()
		var ok bool
		if p, ok = r.pathLocked(p, e); !ok {
			e = nil
		}
		r.mu.Unlock()
	}
}

// prefetch downloads the cloud-only files of a root (or pinned files) that should be kept on the MPC. Changes on the MPC go
// first (fetchAll). If they can't be sent, it stops and returns true, so that Run finds out why.
func (r *Root) prefetch(ctx context.Context) (changes bool) {
	if r.Spec.Kind == KindBackup {
		return false
	}
	kept := func(p string, e *Entry) bool { return r.Spec.KeepLocal || e.Pin || r.pinnedDirLocked(p) }
	wanted := func(p string, e *Entry) bool {
		return e != nil && !e.Dir && e.RID != "" && (!e.Local || e.Stale) && r.open[e] == 0 && kept(p, e)
	}
	list := func() (want []string) {
		r.mu.Lock()
		defer r.mu.Unlock()
		for p, e := range r.ix.Entries {
			if wanted(p, e) && r.fetching[e] == nil {
				want = append(want, p)
			}
		}
		sort.Strings(want)
		return want
	}
	still := func(p string) (bool, bool) {
		r.mu.Lock()
		defer r.mu.Unlock()
		return wanted(p, r.ix.get(p)), !r.Spec.Paused
	}
	// One that MPC waits for goes on, and one whose file is gone or renamed finds that out itself (download).
	drop := func(p string) bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		e := r.ix.get(p)
		return e != nil && r.open[e] == 0 && (r.Spec.Paused || !kept(p, e))
	}
	return r.fetchAll(ctx, downloads{list: list, wanted: still, drop: drop, send: func() error { return r.Push(ctx) }, each: func(_ int, p string, err error) bool {
		if err == nil {
			return true
		}
		if cloud.Temporary(err) || errors.Is(err, cloud.ErrAuth) || ctx.Err() != nil {
			return false
		}
		r.emit("error", p, "Download failed. Open the file to try again. Details: "+err.Error(), 0)
		return true
	}}) != nil
}

// pinnedDirLocked: a folder above p is pinned.
func (r *Root) pinnedDirLocked(p string) bool {
	for d := parentOf(p); ; d = parentOf(d) {
		if e := r.ix.get(d); e != nil && e.Pin {
			return true
		}
		if d == "" {
			return false
		}
	}
}

// SetPin keeps p (a file or a whole folder) on the MPC, or lets it be freed up again.
func (r *Root) SetPin(p string, on bool) {
	r.mu.Lock()
	if e := r.ix.get(p); e != nil {
		e.Pin = on
		r.markDirty()
	}
	r.mu.Unlock()
	r.Wake()
}

// FreeUp removes local copies that are safely in the cloud and have not been opened for the root's number of days
// (or all of them, if now is true). Safely means confirmed: the cloud's checksum was the file's (confirm.go), and the
// file is still what it was then. Returns the bytes freed.
func (r *Root) FreeUp(all bool) int64 {
	if r.Spec.Kind == KindBackup || r.Spec.KeepLocal {
		return 0
	}
	days := r.Spec.FreeUpDays
	if days < 0 && r.env.FreeUpDays != nil {
		days = r.env.FreeUpDays()
	}
	if days <= 0 && !all {
		return 0
	}
	cutoff := r.now().Add(-time.Duration(days) * 24 * time.Hour)
	r.mu.Lock()
	defer r.mu.Unlock()
	var freed int64
	var n int
	for p, e := range r.ix.Entries {
		if e.Dir || !e.Local || e.Dirty || e.Moved || e.RID == "" || e.Hash == "" || e.Pin || r.open[e] > 0 || r.fetching[e] != nil {
			continue
		}
		if r.pinnedDirLocked(p) {
			continue
		}
		if !all && e.Access.After(cutoff) {
			continue
		}
		if !all && e.Access.IsZero() && e.LMTime.After(cutoff) {
			continue
		}
		if fi, err := os.Stat(r.local(p)); err == nil && (fi.Size() != e.LSize || !fi.ModTime().Equal(e.LMTime)) {
			// changed without Cloud Sync knowing: it's compared with the cloud's copy first, as any changed file is
			e.Dirty = true
			r.changedLocked(e, fi)
			r.markDirty()
			go r.Wake()
			continue
		}
		if err := os.Remove(r.local(p)); err != nil && !os.IsNotExist(err) {
			continue
		}
		e.Local = false
		freed += e.Size
		n++
	}
	if n > 0 {
		r.markDirty()
		r.emit("freed", "", fmt.Sprintf("Freed up %d files (in the cloud only now)", n), freed)
	}
	return freed
}

// CloudOnlyPaths lists the files that are in the cloud only (or stale on the MPC).
func (r *Root) CloudOnlyPaths() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for p, e := range r.ix.Entries {
		if !e.Dir && e.RID != "" && (!e.Local || e.Stale) {
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}

// CloudFile is a file whose current content is in the cloud only: freed up, or newer there than the MPC's copy.
type CloudFile struct {
	Path  string
	Size  int64
	Stale bool // the MPC has an older copy
}

// CloudOnlyFiles lists them, sorted by path.
func (r *Root) CloudOnlyFiles() []CloudFile {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []CloudFile
	for p, e := range r.ix.Entries {
		if !e.Dir && e.RID != "" && (!e.Local || e.Stale) {
			out = append(out, CloudFile{Path: p, Size: e.Size, Stale: e.Local && e.Stale})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

// NotUploaded lists the files on the MPC whose content isn't in the cloud yet, sorted.
func (r *Root) NotUploaded() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for p, e := range r.ix.Entries {
		if !e.Dir && e.Local && (e.Dirty || e.RID == "") {
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}

// ProblemFile is a file that can't sync, and why ("" for a left file changed since), with the cloud's own words.
type ProblemFile struct {
	Path, Why string
	Tech      string
	Dir       bool
	Left      bool // left on the MPC only, by choice
}

// ProblemFiles lists files that can't sync (at most most), sorted by path: the ones still warned about, or with left
// set, the ones left on the MPC only.
func (r *Root) ProblemFiles(most int, left bool) []ProblemFile {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []ProblemFile
	for p, e := range r.ix.Entries {
		if p == "" || e.Left != left || !left && e.Err == "" {
			continue
		}
		pf := ProblemFile{Path: p, Why: e.Err, Dir: e.Dir, Left: e.Left}
		if e.Err != "" && !IsNameProblem(e.Err) {
			pf.Tech = e.Tech
		}
		out = append(out, pf)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	if len(out) > most {
		out = out[:most]
	}
	return out
}

// WaitingChange is one change waiting to reach the cloud, and why it's waiting, in plain words.
type WaitingChange struct {
	Path        string
	Kind        string // "upload", "folder" (to create), "move" (rename in the cloud), "delete"
	Size        int64
	Why         string
	Now         bool  // it's being sent right now
	Held        bool  // the cloud holds the name; Why says when Cloud Sync tries again
	Done, Total int64 // while it's being sent
}

// WaitingChanges lists the changes counted in Status.Pending (at most most of them): the ones moving now first, then
// by path. n is how many there are in all.
func (r *Root) WaitingChanges(most int) (out []WaitingChange, n int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var outside []string
	for p, e := range r.ix.Entries {
		if e.Dir && (IsNameProblem(e.Err) || e.Left && e.RID == "") {
			outside = append(outside, p+"/")
		}
	}
	now := r.now()
	paused := r.Spec.Paused
	for p, e := range r.ix.Entries {
		if p == "" || e.Left || e.Err != "" || isAside(p) || len(outside) > 0 && underAny(p, outside) {
			continue
		}
		w := WaitingChange{Path: p, Size: e.Size}
		switch {
		case e.Dir && (e.RID == "" || e.Moved):
			w.Kind, w.Size = "folder", 0
			if e.RID != "" {
				w.Kind = "move"
			}
		case e.Dir:
			continue
		case e.Dirty:
			w.Kind = "upload"
		case e.Moved:
			w.Kind = "move"
		default:
			continue
		}
		parent := r.ix.get(parentOf(p))
		t := r.transfers[p]
		switch {
		case t != nil && t.Up:
			w.Now, w.Done, w.Total = true, t.Done, t.Total
			w.Why = "Uploading now."
		case paused:
			w.Why = "Syncing is paused for this folder."
		case now.Before(r.held[e]):
			w.Held = true
			w.Why = "OneDrive is still holding this name for an earlier upload that didn't finish. Cloud Sync tries again at " +
				r.held[e].Local().Format("3:04 PM") + "."
		case parent == nil || parent.RID == "":
			w.Why = "Waiting for its folder to be created in the cloud."
		case w.Kind == "upload" && r.openLocked(p, e):
			w.Why = "Waiting for the file to be closed. A program is still writing it."
		case w.Kind == "upload" && r.changingLocked(p, e):
			w.Why = "Waiting for the file to stop changing."
		case r.fails[e] > 0:
			w.Why = "The last try didn't work. Cloud Sync tries again soon."
		case w.Kind == "upload":
			w.Why = "Waiting to upload."
		case w.Kind == "folder":
			w.Why = "Waiting to create this folder in the cloud."
		default:
			w.Why = "Waiting to rename this in the cloud."
		}
		out = append(out, w)
	}
	for _, t := range r.ix.Tomb {
		out = append(out, WaitingChange{Path: t.Path, Kind: "delete", Why: "Deleted on the MPC. Waiting to delete it in the cloud."})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Now != out[j].Now {
			return out[i].Now
		}
		return out[i].Path < out[j].Path
	})
	n = len(out)
	if len(out) > most {
		out = out[:most]
	}
	return out, n
}

// setAside gives the file on the MPC at p a name of its own, as a new file to upload, unless its content is the cloud's
// (hash). e is the index's entry for the cloud's version, which is about to be put at p.
func (r *Root) setAside(ctx context.Context, p string, e *Entry, hash string) error {
	if h := r.hashFileLow(ctx, r.local(p)); h != "" && h == hash {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ix.get(p) != e || e.Local {
		return nil // renamed or taken in meanwhile
	}
	fi, err := os.Stat(r.local(p))
	if err != nil {
		return nil
	}
	q := r.conflictName(p)
	if err := r.renameLocalLocked(p, q); err != nil {
		return err
	}
	ne := &Entry{Local: true, Dirty: true, Size: fi.Size(), MTime: fi.ModTime(), LSize: fi.Size(), LMTime: fi.ModTime(), Access: r.now()}
	r.ix.put(q, ne)
	r.sawLocked(ne, fi)
	r.conflictN++
	r.markDirty()
	r.emit("conflict", q, "Changed on the MPC and in the cloud. Both versions were kept.", 0)
	return nil
}
