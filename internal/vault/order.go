package vault

import (
	"context"
	"errors"
	"strings"
	"time"

	"mpccloudsync.com/cloudsync/internal/cloud"
)

// Which change is sent to the cloud next, and what it has to wait for. Changes are sent several at once, in both folder
// types, so each one waits only for those that matter to it:
//
//   - Something new under a name waits until the name is free in the cloud: until what was deleted or renamed there on
//     the MPC is deleted or renamed in the cloud too, and nothing else is on its way to that name (takenLocked).
//   - A folder is deleted only after everything that was moved out of it on the MPC has left it in the cloud too, or it
//     would be deleted with it. It also waits for deletes in it, because a file that was changed in the cloud is kept,
//     and for anything that's on its way into it (inFoldersLocked). If there's still something in it then, it's kept
//     (keepsFolder).
//   - A folder is moved when nothing is being sent into it, and what's in it waits for that. So a folder that's moved into
//     one that was in it goes second.
//   - There's never more than one change under way for one file or folder.
//   - Changes can wait for each other: a folder is renamed, a new one gets its old name, and the old one is moved into the
//     new one. Or two files change places. Then one of them gets a name in the cloud that nothing else has, for a moment
//     (asideLocked).
//
// Of those that can go, deletes are first, then new folders, moves, and uploads, and the shallowest first.

// job is a change to send.
type job struct {
	kind string // "delete", "mkdir", "move", "upload"
	path string
	e    *Entry
	tomb Tombstone
	in   string // all but deletes: the remote id of the folder it goes into
	as   string // a move: the name it has for a moment, because something else waits for the one it has
}

// name is what the item is called in the cloud afterward.
func (j job) name() string {
	if j.as != "" {
		return j.as
	}
	return baseOf(j.path)
}

// key identifies a job while it runs, so no other worker takes the same one.
func (j job) key() string {
	if j.kind == "delete" {
		return "\x00" + j.tomb.RID
	}
	return j.path
}

// place is a name in a folder in the cloud. OneDrive takes "Kick.wav" and "kick.wav" for the same.
type place struct{ in, name string }

func placeOf(in, name string) place { return place{in, strings.ToLower(name)} }

// nextJob picks a change that can be sent now, and claims it. With small, a large file isn't considered.
func (r *Root) nextJob(small bool) (job, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	j, ok := r.pickLocked(small)
	if ok {
		if r.claimed == nil {
			r.claimed, r.running = map[string]bool{}, map[string]job{}
		}
		r.claimed[j.key()], r.running[j.key()] = true, j
	}
	return j, ok
}

// hasJob reports whether there's a change that can be sent now.
func (r *Root) hasJob() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.pickLocked(false)
	return ok
}

// finishLocked: j no longer runs. If it's kept, it isn't tried again until its key is taken out of claimed.
func (r *Root) finishLocked(j job, keep bool) {
	delete(r.running, j.key())
	if !keep {
		delete(r.claimed, j.key())
	}
}

func (r *Root) pickLocked(small bool) (job, bool) {
	if r.Spec.Paused {
		return job{}, false // Pause stops new uploads at once; the ones running finish
	}
	if j, ok := r.pickDeleteLocked(); ok {
		return j, true
	}
	return r.pickChangeLocked(small)
}

func (r *Root) pickDeleteLocked() (job, bool) {
	var in map[string]bool
	dirs := false
	for i := 0; i < len(r.ix.Tomb); i++ {
		t := r.ix.Tomb[i]
		j := job{kind: "delete", path: t.Path, tomb: t}
		dirs = dirs || t.Dir
		if r.claimed[j.key()] {
			continue
		}
		if _, ok := r.ix.pathOfRID(t.RID); ok {
			// something on the MPC is this very item: it must not be deleted
			r.ix.Tomb = append(r.ix.Tomb[:i], r.ix.Tomb[i+1:]...)
			r.markDirty()
			i--
			continue
		}
		if r.sendingLocked(t.RID) {
			continue
		}
		if t.Dir {
			if in == nil {
				in = r.inFoldersLocked()
			}
			if in[t.RID] {
				continue
			}
		}
		return j, true
	}
	if dirs {
		r.keepFoldersLocked()
	}
	return job{}, false
}

// sendingLocked: a change to the cloud's item rid is under way.
func (r *Root) sendingLocked(rid string) bool {
	for _, j := range r.running {
		if j.e != nil && j.e.RID == rid {
			return true
		}
	}
	return false
}

// inFoldersLocked has the remote ids of the folders that can't be deleted yet, because of what's in them in the cloud, or
// on its way there.
func (r *Root) inFoldersLocked() map[string]bool {
	in := r.movedOutLocked()
	for _, t := range r.ix.Tomb {
		in[t.Parent] = true
	}
	for _, j := range r.running {
		in[j.in] = true
	}
	return in
}

// movedOutLocked has the remote ids of the folders that something was moved out of on the MPC, but not in the cloud yet.
func (r *Root) movedOutLocked() map[string]bool {
	out := map[string]bool{}
	for _, e := range r.ix.Entries {
		if e.Moved && e.RID != "" && e.From != "" {
			out[e.From] = true
		}
	}
	return out
}

// keepFoldersLocked: a folder made again under the same name, while the deleted one can't be deleted in the cloud yet, is the
// one in the cloud. The last one deleted comes first: it's the folder that the others are in.
func (r *Root) keepFoldersLocked() {
	out := r.movedOutLocked()
	for _, t := range r.ix.Tomb {
		if t.Dir && out[t.RID] {
			out[t.Parent] = true // it's in that one
		}
	}
	for i := len(r.ix.Tomb) - 1; i >= 0; i-- {
		t := r.ix.Tomb[i]
		if !t.Dir || !out[t.RID] || r.claimed[(job{kind: "delete", tomb: t}).key()] {
			continue
		}
		d, ok := r.ix.pathOfRID(t.Parent)
		if !ok {
			continue
		}
		name := t.Name
		if name == "" { // from before 1.5
			name = baseOf(t.Path)
		}
		for _, k := range r.ix.children(d) {
			p := join(d, k)
			if e := r.ix.get(p); strings.EqualFold(k, name) && e.Dir && e.RID == "" && !r.claimed[p] {
				r.ix.setRID(p, t.RID)
				if k != name {
					e.Moved, e.From, e.Was = true, t.Parent, name
				}
				r.ix.Tomb = append(r.ix.Tomb[:i], r.ix.Tomb[i+1:]...)
				r.markDirty()
				break
			}
		}
	}
}

// takenLocked has the names that aren't free in the cloud yet, and which file or folder on the MPC has each (nil: none, or
// several).
func (r *Root) takenLocked() map[place]*Entry {
	taken := map[place]*Entry{}
	take := func(p place, e *Entry) {
		if o, ok := taken[p]; ok && o != e {
			e = nil
		}
		taken[p] = e
	}
	for _, t := range r.ix.Tomb {
		in, name := t.Parent, t.Name
		if name == "" {
			name = baseOf(t.Path)
		}
		if in == "" { // from before 1.5
			if d := r.ix.get(parentOf(t.Path)); d != nil {
				in = d.RID
			}
		}
		take(placeOf(in, name), nil)
	}
	for _, e := range r.ix.Entries {
		if e.Moved && e.RID != "" && e.Was != "" && e.Err == "" && !e.Left {
			take(placeOf(e.From, e.Was), e)
		}
	}
	for _, j := range r.running {
		if j.kind != "delete" {
			take(placeOf(j.in, j.name()), j.e)
		}
	}
	return taken
}

func (r *Root) pickChangeLocked(small bool) (job, bool) {
	var best, stuck job // stuck: a change that waits only for its name
	var has *Entry      // what has that name in the cloud, if it's one thing, and it's to be moved
	var bp, bd, sp int
	better := func(b job, prio int, p string) bool {
		d := depth(p)
		return b.e == nil || prio < bp || prio == bp && (d < bd || d == bd && p < b.path)
	}
	busy := make(map[*Entry]bool, len(r.running))
	for _, j := range r.running {
		busy[j.e] = true
	}
	var taken map[place]*Entry
	now := r.now()
	for p, e := range r.ix.Entries {
		if p == "" || e.Err != "" || e.Left || r.claimed[p] || busy[e] || now.Before(r.held[e]) || isAside(p) {
			continue
		}
		kind, prio := "", 0
		switch {
		case e.Dir && e.RID == "":
			kind, prio = "mkdir", 1
		case e.Moved && e.RID != "":
			kind, prio = "move", 2
		case !e.Dir && e.Dirty && e.Local:
			kind, prio = "upload", 3
		}
		if kind == "" || !better(best, prio, p) || small && kind == "upload" && e.Size > smallFile {
			continue
		}
		parent := r.ix.get(parentOf(p))
		if parent == nil || parent.RID == "" {
			continue // its folder isn't in the cloud yet
		}
		if r.waitsLocked(e) || r.movingAboveLocked(p) || kind == "upload" && !r.settledLocked(p, e) {
			continue
		}
		if kind == "move" && e.Dir && r.sendingIntoLocked(p) {
			continue
		}
		j := job{kind: kind, path: p, e: e, in: parent.RID}
		if kind != "upload" || e.RID == "" {
			if taken == nil {
				taken = r.takenLocked()
			}
			if o, ok := taken[placeOf(j.in, baseOf(p))]; ok && o != e {
				if stuck.e == nil || prio < sp || prio == sp && p < stuck.path {
					stuck, sp, has = j, prio, o
				}
				continue
			}
		}
		best, bp, bd = j, prio, depth(p)
	}
	if best.e == nil && stuck.e != nil && len(r.claimed) == 0 && !small {
		// nothing runs, and nothing failed, so these wait for each other
		if j, ok := r.asideLocked(has); ok {
			return j, true
		}
		return stuck, true // the cloud refuses the name, and the answer to that sorts it out
	}
	return best, best.e != nil
}

// asideLocked gives e another name in the cloud, in the folder it's in there, so that something else can have the one it has.
// Its move to where it belongs is still to come.
func (r *Root) asideLocked(e *Entry) (job, bool) {
	if e == nil {
		return job{}, false
	}
	p, ok := r.ix.pathOfRID(e.RID)
	if !ok {
		return job{}, false
	}
	return job{kind: "move", path: p, e: e, in: e.From, as: baseOf(r.altName(p, "moving", r.now()))}, true
}

// movingAboveLocked: a folder that p is in has to be moved in the cloud first.
func (r *Root) movingAboveLocked(p string) bool {
	for d := parentOf(p); d != ""; d = parentOf(d) {
		if e := r.ix.get(d); e != nil && e.Moved && e.RID != "" && e.Err == "" && !e.Left {
			return true
		}
	}
	return false
}

// sendingIntoLocked: something is on its way into the folder p, or into a folder in it.
func (r *Root) sendingIntoLocked(p string) bool {
	for _, j := range r.running {
		if j.kind == "delete" {
			continue
		}
		if q, ok := r.ix.pathOfRID(j.in); ok && (q == p || strings.HasPrefix(q, p+"/")) {
			return true
		}
	}
	return false
}

// buryLocked notes that e, at p, was deleted on the MPC, so that it's deleted in the cloud too.
func (r *Root) buryLocked(p string, e *Entry) {
	if e.RID == "" {
		return
	}
	in, name := r.cloudPlaceLocked(p, e)
	t := Tombstone{RID: e.RID, ETag: e.ETag, Hash: e.Hash, Path: p, Dir: e.Dir, Parent: in, Name: name}
	if e.Dir {
		t.ETag = "" // a folder's version can change with what's in it
	}
	r.ix.Tomb = append(r.ix.Tomb, t)
}

// keepsFolder looks into a folder just before it's deleted in the cloud, when everything the MPC knows of has left it. If
// something else is in it, for example because someone added a file there, the folder is kept, and the MPC gets it back.
func (r *Root) keepsFolder(ctx context.Context, p cloud.Provider, t Tombstone) (bool, error) {
	kids, err := p.Children(ctx, t.RID)
	if errors.Is(err, cloud.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	r.mu.Lock()
	waits, more := false, false
	for _, it := range kids {
		if _, gone := r.deleted[it.ID]; gone || r.buriedLocked(it.ID) {
			continue // the list can be from before the delete
		}
		if _, known := r.ix.pathOfRID(it.ID); !known {
			more = true
			continue
		}
		it.ParentID = t.RID
		r.applyLocked(it, false) // someone moved it here: on the MPC it has its own place, so it leaves this folder first
		waits = true
	}
	if more {
		r.keepFolderLocked(t.RID)
	}
	r.markDirty()
	r.mu.Unlock()
	if !more {
		return waits, nil
	}
	r.emit("conflict", t.Path, "Deleted on the MPC, but something new is in it in the cloud. The folder in the cloud was kept.", 0)
	if r.Spec.Kind == KindBackup {
		return true, nil // it's the cloud's only
	}
	r.relistMu.Lock()
	defer r.relistMu.Unlock()
	return true, r.walk(ctx, p, t.RID, map[string]bool{})
}

// keepFolderLocked: the deleted folder rid isn't deleted in the cloud after all, and neither are those it's in. In a Cloud
// Sync Folder, the MPC gets them back.
func (r *Root) keepFolderLocked(rid string) {
	for _, t := range r.ix.Tomb {
		if t.RID != rid {
			continue
		}
		r.dropTombLocked(rid)
		r.keepFolderLocked(t.Parent)
		if _, ok := r.ix.pathOfRID(t.Parent); ok && r.Spec.Kind != KindBackup {
			name := t.Name
			if name == "" {
				name = baseOf(t.Path)
			}
			r.applyLocked(cloud.Item{ID: rid, ParentID: t.Parent, Name: name, Folder: true}, false)
		}
		return
	}
}

// cloudPlaceLocked is where e, at p, is in the cloud: the remote id of its folder, and its name.
func (r *Root) cloudPlaceLocked(p string, e *Entry) (in, name string) {
	if e.Moved {
		return e.From, e.Was
	}
	if d := r.ix.get(parentOf(p)); d != nil {
		in = d.RID
	}
	if e.As != "" {
		return in, e.As
	}
	return in, baseOf(p)
}

// movedLocked notes that e leaves p for another name or folder. It's called before the index has the new name. In the
// cloud, it's where it was until the move is sent.
func (r *Root) movedLocked(p string, e *Entry) {
	if e.Err != "" && !e.Left { // what was wrong with the old name or place may not be with the new one
		e.Err, e.Tech = "", ""
		delete(r.fails, e)
	}
	if e.RID == "" {
		e.Moved = false
		return
	}
	e.From, e.Was = r.cloudPlaceLocked(p, e)
	e.Moved, e.As = true, ""
}

// madeLocked: Cloud Sync made the folder it in the cloud for j, but on the MPC it was renamed or deleted meanwhile.
func (r *Root) madeLocked(j job, id, etag string) {
	name := baseOf(j.path)
	if cur := r.ix.get(j.path); cur != nil && cur.Dir && cur.RID == "" {
		r.ix.setRID(j.path, id) // deleted and made again
		cur.ETag = etag
		return
	}
	for q, e := range r.ix.Entries {
		if e == j.e && e.RID == "" {
			r.ix.setRID(q, id)
			e.ETag, e.Moved, e.From, e.Was = etag, true, j.in, name
			return
		}
		if e.RID == id {
			return
		}
	}
	// deleted, or it was renamed to a place where Cloud Sync was just making a folder too, and it has that one
	if r.Spec.Kind != KindBackup || r.Spec.MirrorDeletes {
		r.ix.Tomb = append(r.ix.Tomb, Tombstone{RID: id, Path: j.path, Dir: true, Parent: j.in, Name: name})
	}
}

// sentMove is a place in the cloud that Cloud Sync moved something out of, and when.
type sentMove struct {
	in, name string
	at       time.Time
}

// noteMovedLocked: Cloud Sync moved the item in the cloud just now. It was called name, in the folder in.
func (r *Root) noteMovedLocked(rid, in, name string) {
	now := time.Now()
	if r.moved == nil {
		r.moved = map[string][]sentMove{}
	}
	for k, all := range r.moved {
		if now.Sub(all[len(all)-1].at) > time.Hour {
			delete(r.moved, k)
		}
	}
	r.moved[rid] = append(r.moved[rid], sentMove{in, name, now})
}

// noteDeletedLocked: Cloud Sync deleted the item in the cloud just now.
func (r *Root) noteDeletedLocked(rid string) {
	now := time.Now()
	if r.deleted == nil {
		r.deleted = map[string]time.Time{}
	}
	for k, t := range r.deleted {
		if now.Sub(t) > time.Hour {
			delete(r.deleted, k)
		}
	}
	r.deleted[rid] = now
}
