// Package vault keeps one synced folder ("root"): an index of what is in the cloud and on the MPC, the local copies,
// and the work that brings them together. Three kinds:
//
//   - cloud: a cloud folder shown in the MPC's browser through FUSE. Files are listed from the index and downloaded
//     the first time they are opened; anything saved there is uploaded; unused files are freed up after N days.
//   - cloudbacked: a working folder of the MPC's (Projects, say) converted to the same thing. Its files move to a
//     store on the same drive and the folder is served through FUSE at the same place, so nothing changes for MPC,
//     but files not opened for N days are freed up once they are safely in the cloud.
//   - backup: a plain folder that stays as it is and is copied up as it changes (one way).
//
// Conflicts keep both: when a file changed on the MPC and in the cloud since they last matched, the MPC's version is
// kept as "name (MPC conflict <date>).ext" next to the cloud's.
package vault

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"mpccloudsync.com/cloudsync/internal/cloud"
	"mpccloudsync.com/cloudsync/internal/qxhash"
)

type Kind string

const (
	KindCloud       Kind = "cloud"
	KindCloudBacked Kind = "cloudbacked"
	KindBackup      Kind = "backup"
)

// Spec is a root's saved settings.
type Spec struct {
	ID            string `json:"id"`
	Kind          Kind   `json:"kind"`
	Account       string `json:"account"`
	Label         string `json:"label"`
	RemotePath    string `json:"remote_path"`
	MountPath     string `json:"mount_path,omitempty"` // cloud, cloudbacked: where MPC sees it
	LocalPath     string `json:"local_path,omitempty"` // backup: the folder; cloudbacked: the original folder (= MountPath)
	StoreDir      string `json:"store_dir"`            // index and (cloud, cloudbacked) the local copies
	Drive         string `json:"drive,omitempty"`      // the drive (mount point) all of the above is on: started only while it is there
	KeepLocal     bool   `json:"keep_local,omitempty"` // never free up
	FreeUpDays    int    `json:"free_up_days"`         // 0 = never, -1 = the global default
	MirrorDeletes bool   `json:"mirror_deletes,omitempty"`
	Paused        bool   `json:"paused,omitempty"`
}

// Event is something worth showing in the activity list.
type Event struct {
	Time  time.Time
	Root  string
	Kind  string // "download", "upload", "same" (already in the cloud), "conflict", "error", "freed", "info"
	Path  string
	Text  string
	Bytes int64
}

// Progress is a transfer in flight.
type Progress struct {
	Path        string
	Done, Total int64
	Up          bool
}

// Status is a root's state for the UI.
type Status struct {
	State                 string // "ok", "listing", "syncing", "offline", "signin", "paused", "error", "starting"
	Detail                string // what to tell the person, in plain words
	Tech                  string // the technical detail behind an error, for a Details line
	Files, Folders        int
	LocalFiles, CloudOnly int
	LocalBytes, AllBytes  int64
	Pending               int // uploads and other changes waiting
	Problems              int // files that can't be uploaded (names)
	Left                  int // files and folders left on the MPC only, by choice
	Conflicts             int // files with two versions to choose between (Conflicts)
	// The uploads under way as one batch: everything waiting when it began, plus what joined since. BatchDone of
	// BatchTotal bytes are in the cloud; both are 0 when nothing is waiting.
	BatchDone, BatchTotal int64
	Transfers             []Progress
	LastSync              time.Time
}

// Env is what a root needs from the app.
type Env struct {
	Provider    func() (cloud.Provider, error)
	Emit        func(Event)
	FreeUpDays  func() int // the global default
	Now         func() time.Time
	QuietPeriod time.Duration // how long a file must be closed and unchanged before it's uploaded; default: QuietPeriod
	// OpenForWriting returns the files that other programs have open for writing. Default: ask Linux.
	OpenForWriting func() map[FileID]bool
	// HashFile is the provider's content hash (cloud.Item.Hash's form); default OneDrive's QuickXorHash.
	HashFile func(io.Reader) (string, error)
	// HashLow is HashFile at low priority, in another program (internal/background). It reads all of f and can fail. Default:
	// none, so HashFile does all of it.
	HashLow func(ctx context.Context, f *os.File) (string, error)
	// Extra is what this folder shares with the others for uploading more small files at once. Default: none.
	Extra *Extra
	// Connected reports whether the MPC is on a network at all; without it, nothing is downloaded. Default: always.
	Connected func() bool
}

// Root is one synced folder at run time.
type Root struct {
	Spec Spec
	env  Env

	mu                    sync.Mutex
	relistMu              sync.Mutex
	saveMu                sync.Mutex           // one index save at a time: two at once could leave a cut-off index
	hashed                map[string]hashMemo  // hashes worked out before taking r.mu (prehash), by local path
	fails                 map[*Entry]int       // failures in a row, before a file is set aside as can't sync
	changedThere          map[string]string    // a backup's files changed in the cloud: their id, and the version the history has
	held                  map[*Entry]time.Time // the cloud holds the name for an unfinished upload: don't try before then
	batchTotal, batchLeft int64                // Status.BatchTotal, and what was left last time it was worked out
	Recovered             string               // set when the saved index couldn't be read and was rebuilt (why)
	ix                    *index
	files                 string // where local copies live (backup: the folder itself)
	open                  map[*Entry]int
	writers               map[*Entry]int
	looks                 map[*Entry]look // when each waiting file last changed (quiet.go)
	lookN                 uint64          // the last look.n given out
	writing               map[string]bool // files a program has open for writing, by path (watch.go)
	check                 map[string]bool // files to look up just before their upload: a program may have them open for writing
	closes                uint64          // how many times a file was closed after writing (foundOpenLocked)
	watching              bool            // Linux reports on the whole folder
	fetching              map[*Entry]*fetchOp
	transfers             map[string]*Progress
	claimed               map[string]bool // jobs running now, or that failed in this push (Push)
	running               map[string]job  // jobs running now, by key (order.go)
	state                 string
	detail                string
	tech                  string // Status.Tech
	lastSync              time.Time
	dirtyIx               bool
	ready                 bool
	wake                  chan struct{}
	saveTimer             *time.Timer
	closed                bool // the folder no longer syncs: nothing goes to StoreDir anymore (Close)
	conflictN             int
	unclaimed             []string              // files on the MPC to look at again (claim): they couldn't be renamed just now
	matched               int                   // files found already in the cloud with the same content since the last summary
	matchedBytes          int64                 // and their size
	deleted               map[string]time.Time  // what Cloud Sync deleted in the cloud lately, by remote id (goneLocked)
	moved                 map[string][]sentMove // and what it moved there (goneLocked)
}

func (r *Root) now() time.Time {
	if r.env.Now != nil {
		return r.env.Now()
	}
	return time.Now()
}

func (r *Root) emit(kind, p, text string, n int64) {
	if r.env.Emit != nil {
		r.env.Emit(Event{Time: r.now(), Root: r.Spec.ID, Kind: kind, Path: p, Text: text, Bytes: n})
	}
}

// Open loads a root's index.
func Open(spec Spec, env Env) (*Root, error) {
	if env.QuietPeriod == 0 {
		env.QuietPeriod = QuietPeriod
	}
	ix, recovered, err := openIndex(filepath.Join(spec.StoreDir, "index.json"))
	if err != nil {
		return nil, fmt.Errorf("index of %s: %w", spec.Label, err)
	}
	files := filepath.Join(spec.StoreDir, "files")
	if spec.Kind == KindBackup {
		files = spec.LocalPath
	}
	r := &Root{Spec: spec, env: env, ix: ix, files: files, open: map[*Entry]int{}, writers: map[*Entry]int{},
		looks: map[*Entry]look{}, writing: map[string]bool{}, check: map[string]bool{},
		fetching: map[*Entry]*fetchOp{}, transfers: map[string]*Progress{},
		state: "starting", wake: make(chan struct{}, 1)}
	if spec.Kind != KindBackup {
		if err := os.MkdirAll(files, 0o755); err != nil {
			return nil, err
		}
	}
	for _, e := range r.ix.Entries { // files set aside as can't sync get another go at each start (unless left)
		if e.Err != "" && !IsNameProblem(e.Err) && !e.Left {
			e.Err = ""
		}
	}
	if recovered == "" && r.ix.splitTwins(spec.Kind == KindBackup) {
		r.markDirty()
	}
	if recovered != "" {
		// The file list was lost: start again from what is here. Every file on the MPC goes in as not uploaded yet;
		// the first listing of the cloud folder (before anything is pushed) matches the ones already there by their
		// hash, so only files that never made it are uploaded.
		r.Recovered = recovered
		r.ix.RootRID = "" // so the first push lists the cloud folder before uploading anything
		if err := r.Adopt(); err != nil {
			return nil, err
		}
		r.markDirty()
	}
	return r, nil
}

// FilesDir is where the local copies are.
func (r *Root) FilesDir() string { return r.files }

func (r *Root) local(p string) string { return filepath.Join(r.files, filepath.FromSlash(p)) }

// Wake asks the worker to look for work now.
func (r *Root) Wake() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// markDirty schedules an index save (r.mu held).
func (r *Root) markDirty() {
	r.dirtyIx = true
	if r.saveTimer == nil {
		r.saveTimer = time.AfterFunc(2*time.Second, func() { r.save(true) })
	}
}

// Save writes the index now.
func (r *Root) Save() error { return r.save(false) }

// save writes the index, gently if nobody waits for it. It's written every 2 seconds while files upload, and can be several
// megabytes. In one piece, MPC would wait that long for the card each time.
func (r *Root) save(gently bool) error {
	r.saveMu.Lock()
	defer r.saveMu.Unlock()
	r.mu.Lock()
	r.saveTimer = nil
	if !r.dirtyIx || r.closed {
		r.mu.Unlock()
		return nil
	}
	r.dirtyIx = false
	b, err := marshalIndex(r.ix)
	r.mu.Unlock()
	if err == nil {
		err = saveIndexFile(filepath.Join(r.Spec.StoreDir, "index.json"), b, gently)
	}
	if err != nil {
		r.mu.Lock()
		r.dirtyIx = true // try again next time
		r.mu.Unlock()
	}
	return err
}

var errClosed = errors.New("The folder no longer syncs.")

// Close saves the index for the last time. After it, nothing is written to StoreDir, so the caller can delete that. An upload
// or a download can still be ending then, and it would make the folder again, with a list in it that nothing removes.
func (r *Root) Close() error {
	err := r.Save()
	r.saveMu.Lock() // not while a save is under way
	r.mu.Lock()
	r.closed = true
	var ending []*fetchOp
	for _, op := range r.fetching {
		ending = append(ending, op)
	}
	r.mu.Unlock()
	r.saveMu.Unlock()
	late := time.After(10 * time.Second)
	for _, op := range ending {
		select {
		case <-op.done:
		case <-late:
			return err
		}
	}
	return err
}

func (r *Root) setState(state, detail string) {
	r.mu.Lock()
	r.state, r.detail, r.tech = state, detail, ""
	r.mu.Unlock()
}

// setError shows an error in plain words, with the technical text kept for a Details line.
func (r *Root) setError(err error) {
	msg, tech := Explain(err)
	r.mu.Lock()
	r.state, r.detail, r.tech = "error", msg, tech
	r.mu.Unlock()
}

// Explain turns a sync error into what to tell the person (what happened, what to do) and the technical text.
func Explain(err error) (msg, tech string) {
	tech = err.Error()
	var he *cloud.HTTPError
	switch {
	case errors.Is(err, cloud.ErrNotFound):
		msg = "Can't find this folder in the cloud. Nothing was uploaded. Cloud Sync tries again in a minute, or tap Sync now."
	case errors.Is(err, cloud.ErrPrecondition):
		msg = "A file changed in the cloud while it was syncing. Cloud Sync tries again in a minute."
	case errors.As(err, &he) && (he.Status == 401 || he.Status == 403):
		msg = "The cloud refused access to this folder. Cloud Sync tries again in a minute. If this continues, sign out and sign in again."
	case errors.As(err, &he) && he.Status >= 500:
		msg = "The cloud service isn't responding. Cloud Sync tries again in a minute."
	default:
		msg = "Can't sync this folder right now. Cloud Sync tries again in a minute, or tap Sync now."
	}
	return msg, tech
}

// RetryProblems clears every file's can't-sync mark so the next push tries them again (Sync now, Try again, start).
func (r *Root) RetryProblems() int {
	r.mu.Lock()
	n := 0
	for _, e := range r.ix.Entries {
		if e.Err != "" && !IsNameProblem(e.Err) && !e.Left {
			e.Err = ""
			n++
		}
	}
	r.fails = nil
	if len(r.held) > 0 {
		r.held = nil
		n++
	}
	if n > 0 {
		r.markDirty()
	}
	r.mu.Unlock()
	if n > 0 {
		r.Wake()
	}
	return n
}

// LeaveOnMPC marks files that can't sync (these paths, or all of them with none given) as left on the MPC only:
// they stop being tried and warned about, and stay on the MPC. It returns how many it marked.
func (r *Root) LeaveOnMPC(paths ...string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	mark := func(e *Entry) {
		if e != nil && e.Err != "" && !e.Left {
			e.Left = true
			n++
		}
	}
	if len(paths) == 0 {
		for p, e := range r.ix.Entries {
			if p != "" {
				mark(e)
			}
		}
	}
	for _, p := range paths {
		mark(r.ix.get(p))
	}
	if n > 0 {
		r.markDirty()
	}
	return n
}

// SyncAgain undoes LeaveOnMPC for these paths (all left ones with none given): they are tried again now.
func (r *Root) SyncAgain(paths ...string) int {
	r.mu.Lock()
	n := 0
	undo := func(e *Entry) {
		if e != nil && e.Left {
			e.Left = false
			if !IsNameProblem(e.Err) {
				e.Err = ""
			}
			delete(r.fails, e)
			n++
		}
	}
	if len(paths) == 0 {
		for _, e := range r.ix.Entries {
			undo(e)
		}
	}
	for _, p := range paths {
		undo(r.ix.get(p))
	}
	if n > 0 {
		r.markDirty()
	}
	r.mu.Unlock()
	if n > 0 {
		r.Wake()
	}
	return n
}

// UpdateSpec changes the folder's settings (Pause, Keep local, Free up after, mirror deletes) while it runs.
func (r *Root) UpdateSpec(f func(*Spec)) {
	r.mu.Lock()
	f(&r.Spec)
	r.mu.Unlock()
	r.Wake()
}

// SpecCopy is the folder's settings as they are now.
func (r *Root) SpecCopy() Spec {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.Spec
}

// Paused reports whether syncing is paused.
func (r *Root) Paused() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.Spec.Paused
}

// Status summarises the root.
func (r *Root) Status() Status {
	r.mu.Lock()
	defer r.mu.Unlock()
	st := Status{State: r.state, Detail: r.detail, Tech: r.tech, LastSync: r.lastSync}
	if r.Spec.Paused {
		st.State = "paused"
	}
	// folders whose name the cloud refuses (or left on the MPC before they reached the cloud): what's inside them
	// isn't waiting, it stays on the MPC with them. Neither is what MPC has set aside while it saves.
	var outside []string
	for p, e := range r.ix.Entries {
		if e.Dir && (IsNameProblem(e.Err) || e.Left && e.RID == "") {
			outside = append(outside, p+"/")
		}
	}
	for p, e := range r.ix.Entries {
		if p == "" {
			continue
		}
		if isAside(p) || len(outside) > 0 && underAny(p, outside) {
			if e.Dir {
				st.Folders++
			} else {
				st.Files++
				st.AllBytes += e.Size
				st.LocalFiles++
				st.LocalBytes += e.Size
			}
			continue
		}
		if e.Dir {
			st.Folders++
			if e.Left {
				st.Left++
			} else if e.Err != "" {
				st.Problems++
			} else if e.RID == "" || e.Moved {
				st.Pending++
			}
			continue
		}
		st.Files++
		st.AllBytes += e.Size
		if r.conflictOfLocked(p) != "" {
			st.Conflicts++
		}
		if e.Local {
			st.LocalFiles++
			st.LocalBytes += e.Size
		} else {
			st.CloudOnly++
		}
		if e.Left {
			st.Left++
		} else if e.Err != "" {
			st.Problems++
		} else if e.Dirty || e.Moved {
			st.Pending++
		}
	}
	st.Pending += len(r.ix.Tomb)
	// the batch: bytes still to upload now, against the most there was since nothing was waiting
	var left, sent int64
	for p, e := range r.ix.Entries {
		if p != "" && !e.Dir && e.Dirty && e.Local && e.Err == "" && !e.Left && !isAside(p) && !(len(outside) > 0 && underAny(p, outside)) {
			left += e.Size
		}
	}
	for _, t := range r.transfers {
		st.Transfers = append(st.Transfers, *t)
		if t.Up {
			sent += min(t.Done, t.Total)
		}
	}
	left = max(left-sent, 0)
	switch {
	case left == 0:
		r.batchTotal = 0
	case r.batchTotal == 0:
		r.batchTotal = left + sent // nobody looks while the screens are closed, so a file can be partly up already
	case left > r.batchLeft:
		r.batchTotal += left - r.batchLeft // files joined the batch
	}
	r.batchLeft = left
	st.BatchTotal, st.BatchDone = r.batchTotal, r.batchTotal-left
	sort.Slice(st.Transfers, func(i, j int) bool { return st.Transfers[i].Path < st.Transfers[j].Path })
	if st.State == "ok" && st.Pending > 0 {
		st.State = "syncing"
	}
	return st
}

// ---- remote side ----

func (r *Root) provider() (cloud.Provider, error) {
	if r.env.Provider == nil {
		return nil, cloud.ErrAuth
	}
	return r.env.Provider()
}

// ensureRemoteRoot finds or creates the root's cloud folder.
func (r *Root) ensureRemoteRoot(ctx context.Context, p cloud.Provider) (string, error) {
	r.mu.Lock()
	rid := r.ix.RootRID
	r.mu.Unlock()
	if rid != "" {
		if it, err := p.Item(ctx, rid); err == nil && it.Folder && !it.Deleted {
			return rid, nil
		} else if err != nil && !errors.Is(err, cloud.ErrNotFound) {
			return "", err
		}
	}
	cur, err := p.RootItem(ctx)
	if err != nil {
		return "", err
	}
	for _, seg := range strings.Split(strings.Trim(r.Spec.RemotePath, "/"), "/") {
		if seg == "" {
			continue
		}
		kids, err := p.Children(ctx, cur.ID)
		if err != nil {
			return "", err
		}
		var found *cloud.Item
		for i := range kids {
			if strings.EqualFold(kids[i].Name, seg) && kids[i].Folder {
				found = &kids[i]
				break
			}
		}
		if found == nil {
			it, err := p.Mkdir(ctx, cur.ID, seg)
			if errors.Is(err, cloud.ErrConflict) { // made by someone else just now
				it, err = findChild(ctx, p, cur.ID, seg)
			}
			if err != nil {
				return "", err
			}
			if !it.Folder {
				return "", fmt.Errorf("%q in the cloud is a file, not a folder.", seg)
			}
			found = &it
		}
		cur = *found
	}
	r.mu.Lock()
	if r.ix.RootRID != cur.ID {
		r.ix.setRID("", cur.ID)
		r.markDirty()
	}
	r.mu.Unlock()
	return cur.ID, nil
}

// Relist walks the cloud folder and merges it with the index: at start (when the index is new) and when the change
// feed was reset.
func (r *Root) Relist(ctx context.Context) error {
	r.relistMu.Lock() // the worker and the account's feed may both ask; one walk at a time
	defer r.relistMu.Unlock()
	p, err := r.provider()
	if err != nil {
		return err
	}
	r.setState("listing", "Reading the cloud folder")
	rid, err := r.ensureRemoteRoot(ctx, p)
	if err != nil {
		return err
	}
	// Only what the index knew from the cloud before the walk can be called gone after it: an upload that finishes
	// while the walk runs makes an item the walk may not have seen.
	r.mu.Lock()
	before := map[string]bool{}
	for _, e := range r.ix.Entries {
		if e.RID != "" {
			before[e.RID] = true
		}
	}
	r.mu.Unlock()
	seen := map[string]bool{rid: true}
	if err := r.walk(ctx, p, rid, seen); err != nil {
		return err
	}
	// Whatever the index has a remote id for and the walk didn't see is gone from the cloud.
	r.mu.Lock()
	var gone []string
	for p, e := range r.ix.Entries {
		if p != "" && e.RID != "" && !seen[e.RID] && before[e.RID] {
			gone = append(gone, p)
		}
	}
	sort.Strings(gone)
	for _, p := range gone {
		if e := r.ix.get(p); e != nil {
			r.remoteGoneLocked(p)
		}
	}
	r.ready = true
	r.lastSync = r.now()
	r.state, r.detail = "ok", ""
	r.markDirty()
	r.mu.Unlock()
	r.Wake()
	return nil
}

// walk reads the cloud folder rid and all folders in it, several at once, and applies what's there. It adds the remote ids
// to seen.
func (r *Root) walk(ctx context.Context, p cloud.Provider, rid string, seen map[string]bool) error {
	type listing struct {
		dir   string // remote id
		asked time.Time
		kids  []cloud.Item
	}
	dirs, failed := []string{rid}, error(nil)
	next := func(bool) (*listing, bool) {
		if len(dirs) == 0 || failed != nil {
			return nil, false
		}
		l := &listing{dir: dirs[0]}
		dirs = dirs[1:]
		return l, true
	}
	inParallel(r, next, func(l *listing) (err error) {
		l.asked = time.Now()
		l.kids, err = p.Children(ctx, l.dir)
		return err
	}, func(l *listing, err error) {
		if failed != nil {
			return
		}
		if failed = err; err != nil {
			return
		}
		for i := range l.kids {
			l.kids[i].ParentID = l.dir
		}
		r.prehash(ctx, l.kids)
		r.mu.Lock()
		for _, it := range l.kids {
			seen[it.ID] = true
			if !r.goneLocked(it, l.asked) {
				r.applyLocked(it, true)
			}
			if it.Folder {
				dirs = append(dirs, it.ID) // after its own folder, so that its place is known
			}
		}
		r.hashed = nil
		r.mu.Unlock()
	}, nil)
	return failed
}

// Ready reports whether the root has been listed at least once.
func (r *Root) Ready() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.ready || len(r.ix.Entries) > 1 && r.ix.RootRID != ""
}

// MarkReady is used when a saved index exists: the change feed keeps it current from here on.
func (r *Root) MarkReady() {
	r.mu.Lock()
	r.ready = true
	if r.state == "starting" {
		r.state = "ok"
	}
	r.mu.Unlock()
}

// RemoteRootID is the cloud folder's id ("" until known).
func (r *Root) RemoteRootID() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.ix.RootRID
}

// Owns reports whether a changed item may concern this root: its id or its parent's is known here.
func (r *Root) Owns(it cloud.Item) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ix.RootRID == "" {
		return false
	}
	if _, ok := r.ix.pathOfRID(it.ID); ok {
		return true
	}
	if pp, ok := r.ix.pathOfRID(it.ParentID); ok {
		e := r.ix.get(pp)
		return e != nil && e.Dir
	}
	return false
}

// ApplyChanges takes items from the account's change feed, in feed order. asked is when the feed was asked for them.
func (r *Root) ApplyChanges(items []cloud.Item, asked time.Time) {
	r.prehash(context.Background(), items)
	r.mu.Lock()
	for _, it := range items {
		if !r.goneLocked(it, asked) {
			r.applyLocked(it, false)
		}
	}
	r.hashed = nil
	r.lastSync = r.now()
	r.markDirty()
	r.mu.Unlock()
	r.Wake()
}

// applyLocked merges one cloud item into the index.
func (r *Root) applyLocked(it cloud.Item, listing bool) {
	if it.ID == r.ix.RootRID {
		if it.Deleted {
			r.state, r.detail, r.tech = "error", "This folder was deleted in the cloud. Nothing on the MPC was changed.", ""
		}
		return
	}
	oldPath, known := r.ix.pathOfRID(it.ID)
	if !known && r.buriedLocked(it.ID) {
		// Deleted on the MPC, and not in the cloud yet. It must not be taken for a file that was written under the same name
		// since, because that file would be deleted with it. If this is a change in the cloud, the delete finds out (runJob).
		if it.Deleted && !r.claimed[job{kind: "delete", tomb: Tombstone{RID: it.ID}}.key()] {
			r.dropTombLocked(it.ID)
		}
		return
	}
	parentPath, parentKnown := r.ix.pathOfRID(it.ParentID)
	if known && !parentKnown && !it.Deleted {
		// In a folder that was deleted on the MPC. Its files were moved out of it first, so this isn't someone moving the
		// item out of this root. It must keep its place on the MPC, and get out of that folder before the delete is sent.
		if _, done := r.deleted[it.ParentID]; done {
			return // the folder is gone from the cloud too, so this is from before the item was moved
		}
		if r.buriedLocked(it.ParentID) {
			e := r.ix.get(oldPath)
			e.Moved, e.From, e.Was = true, it.ParentID, it.Name
			if r.Spec.Kind != KindBackup {
				r.takeLocked(it, e)
			}
			return
		}
		if e := r.ix.get(oldPath); r.Spec.Kind == KindBackup && e.Moved && e.From == it.ParentID {
			return // a folder that was deleted on the MPC only
		}
	}
	if it.Deleted || (known && !parentKnown && it.ParentID != "") {
		// deleted, or moved out of this root
		if known {
			r.remoteGoneLocked(oldPath)
		}
		return
	}
	if !parentKnown {
		return
	}
	if pe := r.ix.get(parentPath); pe == nil || !pe.Dir {
		return
	}
	newPath := join(parentPath, it.Name)
	if r.Spec.Kind == KindBackup {
		r.applyBackupLocked(it, known, oldPath, newPath)
		return
	}
	if !known {
		if e := r.ix.get(newPath); e != nil {
			r.meetLocked(newPath, e, it)
			return
		}
		r.ix.put(newPath, r.entryFor(it))
		if it.Folder {
			r.emit("info", newPath, "New folder in the cloud", 0)
		} else if !listing {
			r.emit("info", newPath, "New in the cloud", it.Size)
		}
		return
	}
	e := r.ix.get(oldPath)
	if e.Moved {
		e.From, e.Was = it.ParentID, it.Name
	}
	if oldPath != newPath && !e.Moved {
		if other := r.ix.get(newPath); other != nil {
			// something local is where the cloud moved this to: keep the local one under a conflict name
			r.conflictMoveLocked(newPath, other)
		}
		if r.renameLocalLocked(oldPath, newPath) != nil {
			return // the next listing has it again
		}
		r.ix.move(oldPath, newPath)
		e = r.ix.get(newPath)
	}
	r.takeLocked(it, e)
}

// takeLocked takes the cloud's version of an item that the index has as e. Its place is right already.
func (r *Root) takeLocked(it cloud.Item, e *Entry) {
	if e.Dir {
		e.ETag = it.ETag
		return
	}
	if sameContent(e, it) {
		e.ETag, e.MTime = it.ETag, it.ModTime
		if !e.Dirty {
			e.Size = it.Size
		}
		return
	}
	if e.Dirty {
		p := r.ix.pathOfRIDMust(it.ID)
		if r.oursLocked(p, e, it) {
			e.ETag, e.Hash, e.MTime = it.ETag, it.Hash, it.ModTime // upload finds out if there's more to send
			return
		}
		// changed on both sides: keep the MPC's version under a conflict name, take the cloud's at the path
		r.splitConflictLocked(p, e)
		e = r.ix.get(p)
	}
	e.ETag, e.Hash, e.Size, e.MTime = it.ETag, it.Hash, it.Size, it.ModTime
	if e.Local {
		if r.open[e] > 0 {
			e.Stale = true
		} else {
			os.Remove(r.local(r.ix.pathOfRIDMust(it.ID)))
			e.Local = false
		}
	}
	r.emit("info", r.ix.pathOfRIDMust(it.ID), "Changed in the cloud", it.Size)
}

func (ix *index) pathOfRIDMust(rid string) string {
	p, _ := ix.pathOfRID(rid)
	return p
}

func sameContent(e *Entry, it cloud.Item) bool {
	if it.Folder {
		return true
	}
	if e.Hash != "" && it.Hash != "" {
		return e.Hash == it.Hash
	}
	return e.ETag == it.ETag || (e.Size == it.Size && e.MTime.Equal(it.ModTime))
}

// oursLocked: the version of e in the cloud, it, isn't someone else's change to a file that has one on the MPC, too. It's
// either one that this MPC uploaded, or the same as the file on the MPC. When the connection drops at the end of an upload,
// the cloud has the file, but its answer is lost, so Cloud Sync hears of it like of any other change.
func (r *Root) oursLocked(p string, e *Entry, it cloud.Item) bool {
	if it.Hash == "" || it.Deleted || it.Folder || e.Dir {
		return false
	}
	if slices.Contains(e.Sent, it.Hash) {
		return true
	}
	fi, err := os.Stat(r.local(p))
	if err != nil || fi.Size() != it.Size {
		return false
	}
	if m, ok := r.hashed[r.local(p)]; !ok || m.size != fi.Size() || !m.mtime.Equal(fi.ModTime()) {
		if fi.Size() >= lowSize {
			return false // r.mu is held, and it would take too long
		}
	}
	return r.localHash(p) == it.Hash
}

func (r *Root) entryFor(it cloud.Item) *Entry {
	return &Entry{Dir: it.Folder, RID: it.ID, ETag: it.ETag, Hash: it.Hash, Size: it.Size, MTime: it.ModTime}
}

// meetLocked: a cloud item arrived at a path the index already has without that id (a file made on the MPC too).
func (r *Root) meetLocked(p string, e *Entry, it cloud.Item) {
	if e.RID != "" {
		// the index has another cloud item here: the cloud replaced it (its delete may come later)
		if e.Dirty && r.oursLocked(p, e, it) {
			r.ix.setRID(p, it.ID)
			e.ETag, e.Hash, e.MTime = it.ETag, it.Hash, it.ModTime
			return
		}
		if e.Dirty && !e.Dir {
			r.splitConflictLocked(p, e)
			r.ix.put(p, r.entryFor(it))
			return
		}
		if e.Local && !e.Dir {
			os.Remove(r.local(p))
		}
		if e.Dir && it.Folder {
			r.ix.setRID(p, it.ID)
			e.ETag = it.ETag
			return
		}
		if e.Dir != it.Folder {
			r.ix.del(p)
			r.ix.put(p, r.entryFor(it))
			return
		}
		r.ix.setRID(p, it.ID)
		e.ETag, e.Hash, e.Size, e.MTime, e.Local, e.Stale = it.ETag, it.Hash, it.Size, it.ModTime, false, false
		return
	}
	if e.Dir && it.Folder {
		r.ix.setRID(p, it.ID)
		e.ETag = it.ETag
		return
	}
	if !e.Dir && !it.Folder && e.Local && it.Hash != "" && r.localHash(p) == it.Hash {
		r.ix.setRID(p, it.ID)
		e.ETag, e.Hash, e.Size, e.MTime, e.Dirty = it.ETag, it.Hash, it.Size, it.ModTime, false
		r.noteLocalStat(p, e)
		r.matched, r.matchedBytes = r.matched+1, r.matchedBytes+e.Size
		return
	}
	if e.Dirty && slices.Contains(e.Sent, it.Hash) { // the version before the one on the MPC
		r.ix.setRID(p, it.ID)
		e.ETag, e.Hash, e.MTime = it.ETag, it.Hash, it.ModTime
		return
	}
	// different things with the same name: the MPC's goes to a conflict name, the cloud's takes the path
	if e.Dir {
		r.conflictMoveLocked(p, e)
	} else {
		r.splitConflictLocked(p, e)
	}
	r.ix.put(p, r.entryFor(it))
}

// remoteGoneLocked: the cloud item at p was deleted (or moved out of the root).
func (r *Root) remoteGoneLocked(p string) {
	e := r.ix.get(p)
	if e == nil {
		return
	}
	if r.Spec.Kind == KindBackup {
		// the MPC's copy is the original: upload it again
		r.forgetRemoteLocked(p)
		return
	}
	if e.Dir {
		for _, name := range r.ix.children(p) {
			q := join(p, name)
			if c := r.ix.get(q); c.Moved {
				if from, ok := r.ix.pathOfRID(c.From); !ok || from != p && !strings.HasPrefix(from, p+"/") {
					continue // moved here on the MPC only: in the cloud, it's still in another folder
				}
			}
			r.remoteGoneLocked(q)
		}
		if len(r.ix.children(p)) == 0 {
			os.Remove(r.local(p))
			r.ix.del(p)
		} else {
			r.ix.setRID(p, "") // something under it is still the MPC's: the folder is made again
			e.Moved = false
		}
		return
	}
	if e.Dirty {
		r.ix.setRID(p, "")
		e.ETag, e.Hash, e.Moved = "", "", false
		r.emit("conflict", p, "Deleted in the cloud but changed on the MPC. The MPC's version was uploaded again.", 0)
		return
	}
	if !e.Local {
		if fi, err := os.Lstat(r.local(p)); err == nil && fi.Mode().IsRegular() {
			// a file on the MPC that wasn't known: it isn't what was deleted, so it's kept, as a new file
			r.ix.setRID(p, "")
			e.ETag, e.Hash, e.Moved, e.Local, e.Dirty = "", "", false, true, true
			e.Size, e.MTime, e.LSize, e.LMTime, e.Access = fi.Size(), fi.ModTime(), fi.Size(), fi.ModTime(), r.now()
			return
		}
	}
	if r.open[e] > 0 {
		e.Stale = true
	}
	os.Remove(r.local(p))
	r.ix.del(p)
	r.emit("info", p, "Deleted in the cloud", 0)
}

// forgetRemoteLocked clears the remote ids under p so everything is uploaded again (backup roots).
func (r *Root) forgetRemoteLocked(p string) {
	for k, e := range r.ix.Entries {
		if k == p || strings.HasPrefix(k, p+"/") {
			r.ix.setRID(k, "")
			e.ETag, e.Hash, e.Moved, e.As = "", "", false, ""
			if !e.Dir {
				e.Dirty = true
			}
		}
	}
}

// applyBackupLocked: a backup root only takes ids and versions from the cloud; the MPC's folder stays as it is.
func (r *Root) applyBackupLocked(it cloud.Item, known bool, oldPath, newPath string) {
	if !known {
		e := r.ix.get(newPath)
		if e == nil {
			return // something else in the backup folder in the cloud: left alone
		}
		if e.RID == "" && (e.Dir == it.Folder) {
			if it.Folder || (it.Hash != "" && it.Hash == e.Hash) {
				r.ix.setRID(newPath, it.ID)
				e.ETag = it.ETag
				if !it.Folder {
					r.matched, r.matchedBytes = r.matched+1, r.matchedBytes+e.Size
				}
			}
		}
		return
	}
	e := r.ix.get(oldPath)
	if e.Moved { // on the MPC, and not in the cloud yet: this is where it is there
		e.From, e.Was = it.ParentID, it.Name
		newPath = oldPath
	} else if e.As != "" && newPath == oldPath {
		e.As = "" // the MPC's version got the file's own name in the cloud: nothing is beside it anymore
	}
	if as := e.As; as != "" && newPath == join(parentOf(oldPath), as) {
		newPath = oldPath // it's where beside put it
	}
	if oldPath != newPath {
		// renamed in the cloud: the MPC's copy is uploaded again under its own name
		r.forgetRemoteLocked(oldPath)
		return
	}
	if !it.Folder && !sameContent(e, it) {
		if e.Dirty && r.oursLocked(oldPath, e, it) {
			e.ETag, e.Hash = it.ETag, it.Hash
			return
		}
		if e.Dirty {
			e.Err = ""
		}
		// someone changed the backup copy in the cloud: keep theirs, the MPC's goes up as a conflict copy when it
		// changes. ETag remains the MPC's own last upload, so the cloud refuses to replace the changed file (beside).
		if r.changedThere[it.ID] == it.ETag {
			return // said already
		}
		if r.changedThere == nil {
			r.changedThere = map[string]string{}
		}
		r.changedThere[it.ID] = it.ETag
		r.emit("conflict", oldPath, "The cloud copy was changed somewhere else. It was kept, and the MPC's version uploads as a conflict copy the next time it changes.", 0)
		return
	}
	e.ETag = it.ETag
}

// knownElsewhereLocked is asked when the entry e at p can't go up, because the cloud has it under that name. If the list
// has it already, under an old name, it was renamed or moved in the cloud and the change feed hasn't said so yet. That is
// applied first, because two names for one file in the cloud would mean that deleting one deletes the other's. same: it
// has the content of e. The answer is true when e has to be tried again, false when it can be matched with e.
func (r *Root) knownElsewhereLocked(p string, e *Entry, it cloud.Item, parentRID string, same bool) bool {
	old, known := r.ix.pathOfRID(it.ID)
	if !known || old == p {
		return false
	}
	if r.Spec.Kind == KindBackup {
		r.uploadAgainLocked(old, it.ID) // under its own name
		return false
	}
	if same && !r.ix.get(old).Moved {
		r.remoteGoneLocked(old)
		return false
	}
	it.ParentID = parentRID
	r.applyLocked(it, false)
	if q, ok := r.ix.pathOfRID(it.ID); ok && q == old {
		// it was renamed on the MPC too, or can't be renamed here now: that comes first
		if r.held == nil {
			r.held = map[*Entry]time.Time{}
		}
		r.held[e] = r.now().Add(time.Minute)
	}
	return true
}

func (r *Root) conflictName(p string) string { return r.altName(p, "MPC conflict", r.now()) }

// splitConflictLocked moves the MPC's version of p (the entry e, with its local copy and any open handles) to a
// conflict name as a new, unsynced file. If e had a cloud identity, p keeps it as a cloud-only entry the caller
// refreshes; otherwise p is left free.
func (r *Root) splitConflictLocked(p string, e *Entry) {
	q := r.conflictName(p)
	rid := e.RID
	cloudEntry := &Entry{ETag: e.ETag, Hash: e.Hash, Size: e.Size, MTime: e.MTime, Pin: e.Pin}
	if e.Local {
		if err := r.renameLocalLocked(p, q); err != nil {
			// It can't be renamed now, so the MPC's version is still at p. The index gets the cloud's, as in the cloud only,
			// and claim tries again. Until then nothing downloads over it (Fetch).
			r.ix.del(p)
			if rid != "" {
				r.ix.put(p, cloudEntry)
				r.ix.setRID(p, rid)
			}
			r.unclaimed = append(r.unclaimed, p)
			return
		}
	}
	r.ix.move(p, q)
	r.ix.setRID(q, "")
	e.ETag, e.Hash, e.Sent, e.Moved, e.Stale = "", "", nil, false, false
	if e.Local {
		e.Dirty = true
	}
	if rid != "" {
		r.ix.put(p, cloudEntry)
		r.ix.setRID(p, rid)
	}
	r.conflictN++
	r.emit("conflict", q, "Changed on the MPC and in the cloud. Both versions were kept.", 0)
}

// conflictMoveLocked moves whatever is at p (file or folder, with its contents) to a conflict name, as unsynced.
func (r *Root) conflictMoveLocked(p string, e *Entry) {
	q := r.conflictName(p)
	r.renameLocalLocked(p, q)
	r.ix.move(p, q)
	for k, ce := range r.ix.Entries {
		if k == q || strings.HasPrefix(k, q+"/") {
			r.ix.setRID(k, "")
			ce.ETag, ce.Hash, ce.Moved = "", "", false
			if !ce.Dir && ce.Local {
				ce.Dirty = true
			}
		}
	}
	r.conflictN++
	r.emit("conflict", q, "A file with this name was on the MPC and in the cloud. Both were kept.", 0)
}

func (r *Root) renameLocalLocked(p, q string) error {
	if r.Spec.Kind == KindBackup {
		return nil // the MPC's own folder: never touched
	}
	from, to := r.local(p), r.local(q)
	if _, err := os.Lstat(from); err != nil {
		return nil
	}
	os.MkdirAll(filepath.Dir(to), 0o755)
	return os.Rename(from, to)
}

// localHash runs with r.mu held, so MPC may be waiting for it: never at low priority.
func (r *Root) localHash(p string) string {
	file := r.local(p)
	if m, ok := r.hashed[file]; ok {
		if fi, err := os.Stat(file); err == nil && fi.Size() == m.size && fi.ModTime().Equal(m.mtime) {
			return m.hash
		}
	}
	return r.hashFile(file)
}

type hashMemo struct {
	size  int64
	mtime time.Time
	hash  string
}

// prehash hashes, without holding r.mu, the files on the MPC that applying items will compare with the cloud's
// copies: files the index has no cloud identity for yet, as after a rebuild, and those that changed on both sides. Hashing
// under r.mu held up everything else (the browser, the Cloud Sync screen) for as long as a folder's files took to read.
func (r *Root) prehash(ctx context.Context, items []cloud.Item) {
	r.mu.Lock()
	var files []string
	for _, it := range items {
		if it.Folder || it.Deleted || it.Hash == "" {
			continue
		}
		if p, known := r.ix.pathOfRID(it.ID); known {
			if e := r.ix.get(p); e.Dirty && !e.Dir && !sameContent(e, it) && !slices.Contains(e.Sent, it.Hash) {
				if fi, err := os.Stat(r.local(p)); err == nil && fi.Size() == it.Size {
					files = append(files, r.local(p))
				}
			}
			continue
		}
		parent, ok := r.ix.pathOfRID(it.ParentID)
		if !ok {
			continue
		}
		p := join(parent, it.Name)
		if e := r.ix.get(p); e != nil && !e.Dir && e.Local && e.RID == "" {
			files = append(files, r.local(p))
		}
	}
	r.mu.Unlock()
	if len(files) == 0 {
		return
	}
	memo := make(map[string]hashMemo, len(files))
	for _, f := range files {
		fi, err := os.Stat(f)
		if err != nil {
			continue
		}
		if h := r.hashFileLow(ctx, f); h != "" {
			memo[f] = hashMemo{fi.Size(), fi.ModTime(), h}
		}
	}
	r.mu.Lock()
	r.hashed = memo // only for the batch about to be applied
	r.mu.Unlock()
}

// hashFile hashes a file the way the account's cloud does ("" if it can't be read).
func (r *Root) hashFile(file string) string {
	f, err := os.Open(file)
	if err != nil {
		return ""
	}
	defer f.Close()
	h, err := r.hashOf(f)
	if err != nil {
		return ""
	}
	return h
}

// hashOf is the content hash in the form the account's cloud uses (cloud.Item.Hash), so the two can be compared.
func (r *Root) hashOf(f io.Reader) (string, error) {
	if r.env.HashFile != nil {
		return r.env.HashFile(f)
	}
	h := qxhash.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return qxhash.Base64(h), nil
}

// lowSize is the smallest file whose checksum is worked out in the other program. Smaller ones take less time than handing them over.
var lowSize int64 = 4 << 20

// hashLow is hashOf for work that nobody waits for: at low priority if the file is large. It must never run with r.mu
// held, or MPC could have to wait for it. If MPC starts to wait for the file (cloud.WithHurry), the rest is at normal
// priority. The checksum is never skipped: if the other program fails, it's worked out here.
func (r *Root) hashLow(ctx context.Context, f *os.File) (string, error) {
	if fi, err := f.Stat(); r.env.HashLow != nil && !cloud.HurryOf(ctx).Is() && err == nil && fi.Size() >= lowSize {
		h, err := r.env.HashLow(ctx, f)
		if err == nil && h != "" {
			return h, nil
		}
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	return r.hashOf(f)
}

// hashFileLow is hashFile the same way.
func (r *Root) hashFileLow(ctx context.Context, file string) string {
	f, err := os.Open(file)
	if err != nil {
		return ""
	}
	defer f.Close()
	h, err := r.hashLow(ctx, f)
	if err != nil {
		return ""
	}
	return h
}

func (r *Root) lowHash(ctx context.Context) func(string) string {
	return func(file string) string { return r.hashFileLow(ctx, file) }
}

func (r *Root) noteLocalStat(p string, e *Entry) {
	if fi, err := os.Stat(r.local(p)); err == nil {
		e.LSize, e.LMTime = fi.Size(), fi.ModTime()
	}
}

// ---- pushing local changes ----

// Run works until ctx ends: pushes local changes, fetches pinned files, frees up space.
func (r *Root) Run(ctx context.Context) {
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	r.cleanPartial()
	backoff := time.Duration(0)
	for {
		r.mu.Lock()
		again := r.unclaimed
		r.unclaimed = nil
		r.mu.Unlock()
		r.claim(again, r.lowHash(ctx))
		if !r.Paused() {
			err := r.Push(ctx)
			switch {
			case err == nil:
				backoff = 0
			case errors.Is(err, cloud.ErrAuth):
				r.setState("signin", "Sign in again")
			case cloud.Temporary(err):
				r.setState("offline", "Waiting for the network")
				if backoff == 0 {
					backoff = 5 * time.Second
				} else if backoff < 5*time.Minute {
					backoff *= 2
				}
			case ctx.Err() != nil:
				return
			default:
				r.setError(err)
			}
			if err == nil {
				if r.prefetch(ctx) {
					continue // changes to send came up
				}
				r.FreeUp(false)
			}
		}
		wait := backoff
		if wait == 0 {
			wait = r.untilDue()
		}
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-r.wake:
		case <-t.C:
		case <-tick.C:
		}
		t.Stop()
	}
}

// Push sends every local change it can to the cloud: deletes, new folders, moves, then files.
func (r *Root) Push(ctx context.Context) error {
	r.mu.Lock()
	ready := r.ix.RootRID != ""
	r.mu.Unlock()
	if !ready {
		if err := r.Relist(ctx); err != nil {
			return err
		}
	}
	p, err := r.provider()
	if err != nil {
		return err
	}
	// Several changes at once (order.go). A failure that stops pushing (sign-in, network, ctx) lets the jobs already
	// running finish, then returns.
	var stop error
	var failed []string    // jobs that failed: not tried again until the next push, or for a while if this one goes on
	var failedAt time.Time // when the last one did
	release := func() {
		r.mu.Lock()
		for _, k := range failed {
			delete(r.claimed, k)
		}
		r.mu.Unlock()
		failed = nil
	}
	defer func() { release() }()
	// Changes made meanwhile are sent too, next to a large file that takes long. What failed gets another try, as it
	// would if this push had ended.
	later := news{listen: func() bool { return stop == nil || cloud.Temporary(stop) }, came: func() {
		if ctx.Err() == nil && r.now().Sub(failedAt) >= r.env.QuietPeriod {
			stop = nil
			release()
		}
	}}
	next := func(small bool) (job, bool) {
		if stop != nil {
			return job{}, false
		}
		return r.nextJob(small)
	}
	inParallel(r, next, func(j job) error { return r.runJob(ctx, p, j) }, func(j job, err error) {
		stops := err != nil && (errors.Is(err, cloud.ErrAuth) || cloud.Temporary(err) || ctx.Err() != nil)
		r.mu.Lock()
		r.finishLocked(j, err != nil && !stops) // a failed one stays claimed for the rest of this push
		r.mu.Unlock()
		if err == nil {
			return
		}
		failedAt = r.now()
		if stops {
			if stop == nil {
				stop = err
			}
			return
		}
		failed = append(failed, j.key())
		if errors.Is(err, errNameHeld) {
			r.mu.Lock()
			if r.held == nil {
				r.held = map[*Entry]time.Time{}
			}
			r.held[j.e] = r.now().Add(HeldRetry)
			r.mu.Unlock()
			r.emit("info", j.path, "OneDrive is still holding this name for an earlier upload that didn't finish. "+
				"Cloud Sync tries again in 30 minutes.", 0)
			return
		}
		r.emit("error", j.path, err.Error(), 0)
		r.mu.Lock()
		if j.e != nil && r.ix.get(j.path) == j.e {
			// a file is only set aside (shown as can't sync) after failing 3 times in a row; Sync now and the next
			// start try it again
			if r.fails == nil {
				r.fails = map[*Entry]int{}
			}
			r.fails[j.e]++
			if r.fails[j.e] >= 3 {
				j.e.Err, j.e.Tech = shortErr(err), err.Error()
				delete(r.fails, j.e)
			}
		}
		if j.kind == "delete" {
			r.dropTombLocked(j.tomb.RID)
		}
		r.markDirty()
		r.mu.Unlock()
	}, &later)
	if stop != nil {
		return stop
	}
	r.mu.Lock()
	if r.state != "listing" {
		r.state, r.detail = "ok", ""
	}
	r.lastSync = r.now()
	// one entry for the files that were already in the cloud (a folder added again, or one already uploaded another
	// way): nothing was sent, but the history says what happened to them
	matched, mb := r.matched, r.matchedBytes
	r.matched, r.matchedBytes = 0, 0
	r.mu.Unlock()
	if matched > 0 {
		text := plural(matched, "file was", "files were") + " already in the cloud, so they weren't uploaded again."
		if matched == 1 {
			text = "1 file was already in the cloud, so it wasn't uploaded again."
		}
		r.emit("same", "", text, mb)
	}
	return nil
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return commas(n) + " " + many
}

func commas(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func underAny(p string, dirs []string) bool {
	for _, d := range dirs {
		if strings.HasPrefix(p, d) {
			return true
		}
	}
	return false
}

// NameNotAllowed starts the reason of a file or folder whose name the cloud refuses (": " and why follow). Such
// files are never renamed: a project finds its samples by name.
const NameNotAllowed = "Name not allowed in the cloud"

var (
	oldReasons = map[string]string{
		"it ends with a dot":                                           "it ends with a period",
		"The cloud couldn't find where this goes":                      "The folder for this file is missing in the cloud.",
		"Something with this name is already in the cloud":             "A file with this name is already in the cloud.",
		"names starting with ~$ are kept for Office's temporary files": "names that start with ~$ are reserved for Office temporary files",
		"Google Drive can't store that name":                           "it has no usable name",
	}
)

// errNameHeld: the cloud refused a new file's name, but nothing of that name is there. OneDrive does this while an
// earlier upload of the same name is unfinished (for example, Cloud Sync restarted part way), until that upload
// expires. Such a file waits HeldRetry and is tried again; it doesn't count toward being set aside.
var errNameHeld = errors.New("the cloud is holding this name for an unfinished upload")

// HeldRetry is how long a file whose name the cloud holds waits before it's tried again.
var HeldRetry = 30 * time.Minute

// IsNameProblem reports a reason that is about the name (retrying doesn't help; only a rename would).
func IsNameProblem(why string) bool { return strings.HasPrefix(why, NameNotAllowed) }

func shortErr(err error) string {
	switch {
	case errors.Is(err, cloud.ErrBadName):
		return NameNotAllowed
	case errors.Is(err, cloud.ErrNotFound):
		return "The folder for this file is missing in the cloud."
	case errors.Is(err, cloud.ErrConflict):
		return "A file with this name is already in the cloud."
	case errors.Is(err, errNotConfirmed):
		return errNotConfirmed.Error()
	}
	return "The upload failed 3 times in a row."
}

func depth(p string) int {
	if p == "" {
		return 0
	}
	return strings.Count(p, "/") + 1
}

func (r *Root) buriedLocked(rid string) bool {
	for _, t := range r.ix.Tomb {
		if t.RID == rid {
			return true
		}
	}
	return false
}

// goneLocked: a list that was asked for before Cloud Sync deleted the item (or right after, when the cloud may still
// list it) has it as it was. It's gone, so it isn't new in the cloud.
func (r *Root) goneLocked(it cloud.Item, asked time.Time) bool {
	for _, m := range r.moved[it.ID] {
		if !it.Deleted && it.ParentID == m.in && it.Name == m.name && asked.Before(m.at.Add(10*time.Second)) {
			return true // where it was before Cloud Sync moved it
		}
	}
	t, ok := r.deleted[it.ID]
	return ok && !it.Deleted && asked.Before(t.Add(10*time.Second))
}

func (r *Root) dropTombLocked(rid string) {
	for i, t := range r.ix.Tomb {
		if t.RID == rid {
			r.ix.Tomb = append(r.ix.Tomb[:i], r.ix.Tomb[i+1:]...)
			return
		}
	}
}

// badName notes that the cloud doesn't allow the name of j's file or folder.
func (r *Root) badName(p cloud.Provider, j job, what string) {
	why := p.NameProblem(baseOf(j.path))
	r.mu.Lock()
	if r.ix.get(j.path) == j.e {
		j.e.Err = NameNotAllowed + ": " + why
		r.markDirty()
	}
	r.mu.Unlock()
	r.emit("error", j.path, what+why+".", 0)
}

func (r *Root) runJob(ctx context.Context, p cloud.Provider, j job) error {
	switch j.kind {
	case "delete":
		if j.tomb.Dir {
			if kept, err := r.keepsFolder(ctx, p, j.tomb); kept || err != nil {
				return err
			}
		}
		err := p.Delete(ctx, j.tomb.RID, j.tomb.ETag)
		if errors.Is(err, cloud.ErrPrecondition) && j.tomb.Hash != "" {
			// a cloud can give a file a new version without a new content (see upload): it's still what the MPC deleted
			if now, ierr := p.Item(ctx, j.tomb.RID); ierr == nil && !now.Deleted && now.Hash == j.tomb.Hash {
				err = p.Delete(ctx, j.tomb.RID, now.ETag)
			}
		}
		if errors.Is(err, cloud.ErrNotFound) {
			err = nil
		}
		if err != nil {
			if errors.Is(err, cloud.ErrAuth) || cloud.Temporary(err) || ctx.Err() != nil {
				return err // it's tried again
			}
			// changed in the cloud after the MPC deleted it, or it can't be deleted: the cloud's version stays, so the MPC
			// gets it back
			now, ierr := p.Item(ctx, j.tomb.RID)
			if ierr != nil && !errors.Is(ierr, cloud.ErrNotFound) {
				return ierr
			}
			if ierr == nil && !now.Deleted {
				r.mu.Lock()
				r.dropTombLocked(j.tomb.RID)
				r.keepFolderLocked(now.ParentID) // or it would be deleted with its folder
				r.applyLocked(now, false)
				r.markDirty()
				r.mu.Unlock()
				if !errors.Is(err, cloud.ErrPrecondition) {
					return err
				}
				r.emit("conflict", j.tomb.Path, "Deleted on the MPC but changed in the cloud. The cloud copy was kept.", 0)
				return nil
			}
		}
		r.mu.Lock()
		r.dropTombLocked(j.tomb.RID)
		r.noteDeletedLocked(j.tomb.RID)
		r.markDirty()
		r.mu.Unlock()
		r.emit("info", j.tomb.Path, "Deleted in the cloud", 0)
		return nil
	case "mkdir":
		name := baseOf(j.path)
		if p.BadName(name) { // the folder, and everything in it, stays on the MPC only
			r.badName(p, j, "Folder not uploaded because ")
			return nil
		}
		parentRID := j.in
		it, err := p.Mkdir(ctx, parentRID, name)
		made := err == nil
		if errors.Is(err, cloud.ErrConflict) {
			it, err = findChild(ctx, p, parentRID, name)
		}
		if err != nil {
			return err
		}
		r.mu.Lock()
		if cur := r.ix.get(j.path); cur == j.e {
			if r.knownElsewhereLocked(j.path, j.e, it, parentRID, false) {
				// the cloud's folder took its new name here first; ours is tried again
			} else if it.Folder {
				r.ix.setRID(j.path, it.ID)
				j.e.ETag = it.ETag
				r.dropTombLocked(it.ID) // if it was deleted on the MPC before, it's in use again
			} else if r.Spec.Kind == KindBackup {
				// a backup never renames the MPC's own folders
				j.e.Err = "A file with this name is in the cloud backup"
			} else {
				// a file has that name in the cloud: our folder takes a conflict name
				r.conflictMoveLocked(j.path, j.e)
			}
			r.markDirty()
		} else if made || it.Folder && !r.knownLocked(it.ID) && !r.buriedLocked(it.ID) { // it can be there because an answer was lost
			r.madeLocked(j, it.ID, it.ETag)
			r.markDirty()
		}
		r.mu.Unlock()
		return nil
	case "move":
		if j.as == "" && p.BadName(j.name()) { // in the cloud, it keeps the name it has
			r.badName(p, j, "Not renamed in the cloud because ")
			return nil
		}
		r.mu.Lock()
		cur := r.ix.get(j.path)
		if cur != j.e {
			r.mu.Unlock()
			return nil
		}
		parentRID, rid := j.in, j.e.RID
		from, was := j.e.From, j.e.Was
		r.mu.Unlock()
		it, err := p.Move(ctx, rid, parentRID, j.name(), "")
		if errors.Is(err, cloud.ErrConflict) && j.as == "" {
			r.mu.Lock()
			if r.ix.get(j.path) != j.e {
				// moved again meanwhile
			} else if r.Spec.Kind == KindBackup {
				r.uploadAgainLocked(j.path, "") // the MPC's own folder is never changed, so the cloud's is
			} else {
				q := r.conflictName(j.path)
				r.renameLocalLocked(j.path, q)
				r.ix.move(j.path, q)
				r.emit("conflict", q, "A file with this name is already in the cloud. The MPC's version was uploaded as a conflict copy.", 0)
				r.markDirty()
			}
			r.mu.Unlock()
			return nil
		}
		if errors.Is(err, cloud.ErrNotFound) {
			r.mu.Lock()
			if r.ix.get(j.path) == j.e {
				r.forgetRemoteSubtreeLocked(j.path)
			}
			r.mu.Unlock()
			return nil
		}
		if err != nil {
			return err
		}
		r.mu.Lock()
		if from != parentRID || was != j.name() {
			r.noteMovedLocked(rid, from, was)
		}
		if r.ix.get(j.path) == j.e && j.as == "" {
			j.e.Moved = false
			if r.Spec.Kind != KindBackup || sameContent(j.e, it) { // else someone changed it: it isn't replaced (upload)
				j.e.ETag = it.ETag
			}
			r.markDirty()
		} else if j.e.Moved && j.e.RID == rid {
			j.e.From, j.e.Was = parentRID, j.name() // where it is in the cloud now: aside, or it was moved again on the MPC meanwhile
			r.markDirty()
		}
		for i, t := range r.ix.Tomb {
			if t.RID == rid { // and so if it was deleted meanwhile
				r.ix.Tomb[i].Parent, r.ix.Tomb[i].Name = parentRID, j.name()
				r.markDirty()
			}
		}
		r.mu.Unlock()
		return nil
	case "upload":
		return r.upload(ctx, p, j.path, j.e)
	}
	return nil
}

// forgetRemoteSubtreeLocked: the cloud copy is gone; make everything under p new again.
func (r *Root) forgetRemoteSubtreeLocked(p string) {
	for k, e := range r.ix.Entries {
		if k == p || strings.HasPrefix(k, p+"/") {
			r.ix.setRID(k, "")
			e.ETag, e.Hash, e.Moved, e.As = "", "", false, ""
			if !e.Dir && e.Local {
				e.Dirty = true
			}
		}
	}
}

func findChild(ctx context.Context, p cloud.Provider, parentRID, name string) (cloud.Item, error) {
	kids, err := p.Children(ctx, parentRID)
	if err != nil {
		return cloud.Item{}, err
	}
	for _, k := range kids {
		if strings.EqualFold(k.Name, name) {
			return k, nil
		}
	}
	return cloud.Item{}, cloud.ErrNotFound
}

func (r *Root) setTransfer(p string, done, total int64, up bool) {
	r.mu.Lock()
	if total < 0 {
		delete(r.transfers, p)
	} else {
		r.transfers[p] = &Progress{Path: p, Done: done, Total: total, Up: up}
	}
	r.mu.Unlock()
}

// has says whether the file e, which was at rel, is still in the folder: there, or under another name.
func (r *Root) has(rel string, e *Entry) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.pathLocked(rel, e)
	return ok
}

func (r *Root) upload(ctx context.Context, p cloud.Provider, rel string, e *Entry) error {
	if p.BadName(baseOf(rel)) {
		r.mu.Lock()
		e.Err = NameNotAllowed + ": " + p.NameProblem(baseOf(rel))
		r.markDirty()
		r.mu.Unlock()
		r.emit("error", rel, "Not uploaded because "+p.NameProblem(baseOf(rel))+".", 0)
		return nil
	}
	f, err := os.Open(r.local(rel))
	if err != nil {
		r.mu.Lock()
		if os.IsNotExist(err) && r.ix.get(rel) == e {
			if r.Spec.Kind == KindBackup && r.isAsideOnDrive(rel) {
				r.wroteLocked(e) // MPC is saving over it: the new one gets its turn
			} else if r.Spec.Kind == KindBackup { // as Scan does
				if r.Spec.MirrorDeletes {
					r.buryLocked(rel, e)
				}
				r.ix.del(rel)
			} else {
				e.Local, e.Dirty = false, false
			}
			r.markDirty()
		}
		r.mu.Unlock()
		return nil
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	if r.openElsewhere(rel, e, fi) {
		return nil // still open: its quiet period starts again
	}
	r.mu.Lock()
	same, change := r.sameLookLocked(e, fi) && !r.openLocked(rel, e), r.looks[e].n
	r.mu.Unlock()
	if !same {
		return nil // still being written: its quiet period starts again
	}
	hash, err := r.hashLow(ctx, f)
	if err != nil {
		return err
	}
	after, err := f.Stat() // reading a long file takes a while
	if err != nil {
		return err
	}

	r.mu.Lock()
	if r.ix.get(rel) != e || r.looks[e].n != change || !after.ModTime().Equal(fi.ModTime()) || after.Size() != fi.Size() {
		if r.ix.get(rel) == e && r.looks[e].n == change {
			r.sawLocked(e, after)
		}
		r.mu.Unlock()
		return nil
	}
	parentRID := r.ix.get(parentOf(rel)).RID
	rid, etag, remoteHash := e.RID, e.ETag, e.Hash
	r.mu.Unlock()

	if rid != "" && remoteHash == hash {
		r.mu.Lock()
		if r.ix.get(rel) == e && r.looks[e].n == change && sameStat(r.local(rel), fi) {
			r.uploadedLocked(rel, e)
			e.Size = fi.Size()
			r.noteLocalStat(rel, e)
			r.markDirty()
			r.matched, r.matchedBytes = r.matched+1, r.matchedBytes+e.Size
		}
		r.mu.Unlock()
		return nil
	}

	name := baseOf(rel)
	r.setTransfer(rel, 0, fi.Size(), true)
	defer r.setTransfer(rel, 0, -1, true)
	// A file that's deleted while it uploads isn't sent to the end. The upload stops between two parts, when the cloud
	// can't have all of it yet, so nothing is left there.
	sending, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	prog := func(n int64) {
		r.setTransfer(rel, n, fi.Size(), true)
		if n < fi.Size() && !r.has(rel, e) {
			stop(cloud.ErrUnwanted)
		}
	}
	r.mu.Lock()
	sent := e.Sent // the versions before this one
	e.Sent = append(slices.Clone(sent[max(0, len(sent)-3):]), hash)
	r.markDirty()
	r.mu.Unlock()
	it, err := p.Upload(sending, parentRID, name, f, fi.Size(), fi.ModTime(), rid, etag, prog)
	var theirs *cloud.Item // the cloud's file, when it isn't the one we knew
	if errors.Is(err, cloud.ErrPrecondition) && rid != "" {
		if now, ierr := p.Item(ctx, rid); ierr == nil {
			theirs = &now
			// a cloud can give a file a new version without a new content, for example when it's shared or renamed there:
			// that isn't a change by someone else, and neither is a version that this MPC sent
			if now.Hash != hash && now.ETag != etag && (remoteHash != "" && now.Hash == remoteHash || slices.Contains(sent, now.Hash)) {
				it, err = p.Upload(sending, parentRID, name, f, fi.Size(), fi.ModTime(), rid, now.ETag, prog)
			}
		}
	}
	switch {
	case err != nil && context.Cause(sending) == cloud.ErrUnwanted:
		return nil // as if it was deleted before its upload started
	case errors.Is(err, cloud.ErrNotFound) && rid == "":
		// new file, "not found": either its folder is gone from the cloud (make it again), or the upload's session
		// went away part way (try again later)
		if _, perr := p.Item(ctx, parentRID); errors.Is(perr, cloud.ErrNotFound) && parentOf(rel) != "" {
			r.mu.Lock()
			d := r.ix.get(parentOf(rel))
			first := d != nil && d.RID == parentRID // not another upload into it that found out, too
			if first {
				r.forgetRemoteSubtreeLocked(parentOf(rel))
				r.markDirty()
			}
			r.mu.Unlock()
			if !first {
				return nil
			}
			r.emit("info", parentOf(rel), "The folder was missing in the cloud. Cloud Sync is creating it again.", 0)
			return nil
		}
		return err
	case errors.Is(err, cloud.ErrPrecondition) && theirs != nil && theirs.Hash == hash && !theirs.Deleted:
		// it has this version already, for example because the answer to an earlier upload was lost
		r.mu.Lock()
		if r.ix.get(rel) == e && e.RID == rid {
			r.thereLocked(rel, e, *theirs, fi, change)
		}
		r.mu.Unlock()
		r.Wake()
		return nil
	case errors.Is(err, cloud.ErrPrecondition) || (errors.Is(err, cloud.ErrNotFound) && rid != ""):
		// the cloud copy changed (or vanished) since we last saw it: upload ours under a conflict name
		r.mu.Lock()
		if r.ix.get(rel) == e {
			if errors.Is(err, cloud.ErrNotFound) {
				r.ix.setRID(rel, "")
				e.ETag, e.Hash, e.As = "", "", ""
			} else if r.Spec.Kind == KindBackup {
				// backup: the MPC's file is the original; keep the cloud's edit and upload ours beside it
				r.ix.setRID(rel, "")
				e.ETag, e.Hash, e.As = "", "", ""
				r.markDirty()
				r.mu.Unlock()
				return r.beside(sending, p, rel, e, parentRID, f, fi, hash, change, prog)
			} else {
				r.splitConflictLocked(rel, e)
				if ne := r.ix.get(rel); ne != nil {
					ne.Stale = true
					if theirs != nil { // so it opens before the change feed has it; until then its size was the MPC's
						ne.ETag, ne.Hash, ne.Size, ne.MTime = theirs.ETag, theirs.Hash, theirs.Size, theirs.ModTime
					}
				}
			}
			r.markDirty()
		}
		r.mu.Unlock()
		r.Wake()
		return nil
	case errors.Is(err, cloud.ErrConflict):
		// a file of that name appeared in the cloud
		if r.Spec.Kind != KindBackup {
			f.Close() // it may be renamed below; a backup uploads it again instead
		}
		existing, ferr := findChild(ctx, p, parentRID, name)
		if ferr == cloud.ErrNotFound { // findChild's own answer: the folder is there, the name isn't
			// nothing of that name is there: OneDrive holds the name for an earlier upload of this file that never
			// finished (a restart part way), until that upload expires
			return fmt.Errorf("%w: %v", errNameHeld, err)
		}
		if ferr != nil {
			return ferr
		}
		r.mu.Lock()
		if r.ix.get(rel) == e {
			if r.knownElsewhereLocked(rel, e, existing, parentRID, existing.Hash == hash) {
				// the cloud's file took its new name here first; ours is tried again
			} else if existing.Hash == hash || slices.Contains(sent, existing.Hash) {
				r.thereLocked(rel, e, existing, fi, change)
			} else if r.Spec.Kind == KindBackup {
				r.mu.Unlock()
				return r.beside(sending, p, rel, e, parentRID, f, fi, hash, change, prog)
			} else {
				r.splitConflictLocked(rel, e)
				r.ix.put(rel, r.entryFor(existing))
			}
			r.markDirty()
		}
		r.mu.Unlock()
		r.Wake()
		return nil
	case err != nil:
		if now, serr := f.Stat(); serr == nil && ctx.Err() == nil && !errors.Is(err, cloud.ErrAuth) {
			r.mu.Lock()
			defer r.mu.Unlock()
			if r.looks[e].n != change || now.Size() != fi.Size() {
				r.sawLocked(e, now)
				return nil // it changed, so what was sent didn't fit: it's uploaded again when it's quiet
			}
		}
		return err
	}
	same, bad := r.confirm(ctx, p, &it, f, hash)
	r.mu.Lock()
	defer r.mu.Unlock()
	at, ok := r.pathLocked(rel, e)
	if !ok || e.RID != rid && (e.RID != "" || r.knownLocked(it.ID)) {
		r.surplusLocked(rel, parentRID, name, it)
		return nil
	}
	rel = at
	if d := r.ix.get(parentOf(rel)); (d == nil || d.RID != parentRID || baseOf(rel) != name) && !e.Moved {
		e.Moved, e.From, e.Was = true, parentRID, name // renamed while uploading
	}
	r.ix.setRID(rel, it.ID)
	e.ETag, e.Hash, e.MTime = it.ETag, it.Hash, it.ModTime
	if d, ok := r.ix.pathOfRID(parentRID); ok && isAside(rel) {
		defer r.takePlaceLocked(join(d, name)) // set aside while it uploaded, and there can be a new one already
	}
	r.sentLocked(rel, e, fi, change, same, bad)
	if !e.Dirty {
		e.Size = fi.Size()
	}
	r.markDirty()
	if bad != nil {
		return bad
	}
	r.emit("upload", rel, "Uploaded", fi.Size())
	return nil
}

// thereLocked: the cloud has a version of the file at p, there, that came from this MPC. If it's the one that upload just
// looked at (fi, change), the file is done. Otherwise, it's uploaded as the next version of it.
func (r *Root) thereLocked(p string, e *Entry, there cloud.Item, fi os.FileInfo, change uint64) {
	r.ix.setRID(p, there.ID)
	e.ETag, e.Hash = there.ETag, there.Hash
	r.markDirty()
	if n := len(e.Sent); n == 0 || there.Hash != e.Sent[n-1] || r.looks[e].n != change || !sameStat(r.local(p), fi) {
		return
	}
	r.uploadedLocked(p, e)
	e.MTime, e.Size = there.ModTime, there.Size
	r.noteLocalStat(p, e)
	r.matched, r.matchedBytes = r.matched+1, r.matchedBytes+e.Size
}

// pathLocked is where e, which was at p, is now.
func (r *Root) pathLocked(p string, e *Entry) (string, bool) {
	if r.ix.get(p) == e {
		return p, true
	}
	for q, v := range r.ix.Entries {
		if v == e {
			return q, true
		}
	}
	return "", false
}

func (r *Root) knownLocked(rid string) bool {
	_, ok := r.ix.pathOfRID(rid)
	return ok
}

// surplusLocked: the file that was at p was deleted while it uploaded, or it stands for another one in the cloud by now,
// because it was saved over that one. So what was just uploaded, it, isn't needed there.
func (r *Root) surplusLocked(p, parentRID, name string, it cloud.Item) {
	if q, ok := r.ix.pathOfRID(it.ID); ok {
		// a file saved over it has its place in the cloud now (Rename), so that one replaces what was just uploaded
		o := r.ix.get(q)
		o.ETag, o.Hash = it.ETag, it.Hash
	} else if r.Spec.Kind != KindBackup || r.Spec.MirrorDeletes { // else a backup keeps what's in the cloud
		r.dropTombLocked(it.ID) // that one has the version before it
		r.ix.Tomb = append(r.ix.Tomb, Tombstone{RID: it.ID, ETag: it.ETag, Hash: it.Hash, Path: p, Parent: parentRID, Name: name})
	}
	r.markDirty()
}

// beside uploads the MPC's version of a Backup Folder's file next to the cloud's, which someone changed or which was
// there already, as a conflict copy. From then on that copy is the file's place in the cloud (Entry.As), so later saves
// replace it: the cloud's version is never touched, and there's one copy, not one for each save.
func (r *Root) beside(ctx context.Context, p cloud.Provider, rel string, e *Entry, parentRID string, f *os.File, fi os.FileInfo, hash string, change uint64, prog func(int64)) error {
	kids, err := p.Children(ctx, parentRID)
	if err != nil {
		return err
	}
	r.mu.Lock()
	var it cloud.Item
	taken := map[string]bool{}
	for _, k := range kids {
		taken[strings.ToLower(k.Name)] = true
		if _, known := r.ix.pathOfRID(k.ID); !known && !k.Folder && k.Hash != "" && k.Hash == hash &&
			copyOf(k.Name, baseOf(rel)) && r.ix.get(join(parentOf(rel), k.Name)) == nil {
			it = k // uploaded before a reinstall
		}
	}
	q := r.conflictName(rel)
	for t := r.now(); taken[strings.ToLower(baseOf(q))]; {
		t = t.Add(time.Minute) // two in the same minute
		q = r.altName(rel, "MPC conflict", t)
	}
	r.mu.Unlock()
	same, bad := true, error(nil) // one that was there already has the right checksum
	if it.ID == "" {
		if it, err = p.Upload(ctx, parentRID, baseOf(q), f, fi.Size(), fi.ModTime(), "", "", prog); err != nil {
			if context.Cause(ctx) == cloud.ErrUnwanted {
				return nil // deleted meanwhile
			}
			return err
		}
		same, bad = r.confirm(ctx, p, &it, f, hash)
		it.Name = baseOf(q)
		r.emit("conflict", q, "The cloud has a different version of this file. It was kept, and the MPC's version was uploaded beside it as a conflict copy.", fi.Size())
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ix.get(rel) != e {
		r.surplusLocked(rel, parentRID, it.Name, it) // deleted meanwhile
		return nil
	}
	r.ix.setRID(rel, it.ID)
	e.As, e.ETag, e.Hash = it.Name, it.ETag, it.Hash
	r.sentLocked(rel, e, fi, change, same, bad)
	r.markDirty()
	return bad
}

func sameStat(file string, before os.FileInfo) bool {
	fi, err := os.Stat(file)
	return err == nil && fi.Size() == before.Size() && fi.ModTime().Equal(before.ModTime())
}

func marshalIndex(ix *index) ([]byte, error) { return json.Marshal(ix) }
