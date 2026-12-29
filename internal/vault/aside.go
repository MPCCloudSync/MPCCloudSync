package vault

import (
	"os"
	"path/filepath"
	"strings"
)

// MPC saves a project over an earlier one like this. It moves the project's file and its folder of samples into a hidden
// folder next to them, makes a new folder and moves the samples back into it one by one, writes the new project file, and
// deletes the hidden folder with what's left in it. That takes seconds, and longer for a large project.
//
// So what's in the hidden folder isn't deleted or moved, only set aside: in the cloud, nothing changes until MPC is done.
// What MPC then has under the same name is a new version of the same file, and only samples that didn't come back are
// deleted. If the MPC is turned off meanwhile, the cloud still has the project as it was.
//
// In a Backup Folder, the index leaves out the hidden folder, and Scan asks isAsideOnDrive about what it misses. In a Cloud
// Sync Folder, the index has the hidden folder too. Changes in it aren't sent, and what takes the place of something in it
// takes over its file or folder in the cloud (takePlaceLocked).

// asideName is the hidden folder's name.
const asideName = ".MPC_tmp_backups"

// isAside: p is the hidden folder, or in it.
func isAside(p string) bool {
	return strings.Contains(p, asideName) && strings.Contains("/"+p+"/", "/"+asideName+"/")
}

// asidePlaces are the places where p can be while it's set aside: next to p, or next to a folder that p is in.
func asidePlaces(p string) (out []string) {
	for d := parentOf(p); ; d = parentOf(d) {
		out = append(out, join(join(d, asideName), strings.TrimPrefix(strings.TrimPrefix(p, d), "/")))
		if d == "" {
			return out
		}
	}
}

// isAsideOnDrive: what a scan of a Backup Folder didn't find at p is set aside, or came back meanwhile.
func (r *Root) isAsideOnDrive(p string) bool {
	for _, q := range append(asidePlaces(p), p) { // p is last, because it can come back at any time
		if _, err := os.Lstat(filepath.Join(r.files, filepath.FromSlash(q))); err == nil {
			return true
		}
	}
	return false
}

// takePlaceLocked: something new is at p. If what was there is set aside, the new one takes over its file or folder in the
// cloud, and so becomes a new version of it.
func (r *Root) takePlaceLocked(p string) {
	e, d := r.ix.get(p), r.ix.get(parentOf(p))
	if e == nil || e.RID != "" || d == nil || d.RID == "" || isAside(p) {
		return
	}
	for _, q := range asidePlaces(p) {
		o := r.ix.get(q)
		if o == nil || o.RID == "" || o.Dir != e.Dir || !o.Local && !o.Dir {
			continue // one that's in the cloud only keeps its place there: the MPC has no other copy
		}
		if in, name := r.cloudPlaceLocked(q, o); in != d.RID || name != baseOf(p) || r.isMovingLocked(o) {
			continue
		}
		rid := o.RID
		if o.Dir {
			for _, k := range r.ix.children(q) { // these are still in it, in the cloud
				if c := r.ix.get(join(q, k)); c.RID != "" && !c.Moved {
					in, name := r.cloudPlaceLocked(join(q, k), c)
					c.Moved, c.From, c.Was, c.As = true, in, name, ""
				}
			}
		}
		e.ETag, e.Hash = o.ETag, o.Hash
		r.ix.setRID(q, "")
		o.ETag, o.Hash, o.Moved, o.From, o.Was, o.As = "", "", false, "", "", ""
		o.Dirty = !o.Dir // the cloud won't have this version, so it isn't freed up
		r.ix.setRID(p, rid)
		r.markDirty()
		return
	}
}

// cameBackLocked: what's at p was set aside. If it's where it is in the cloud, there's nothing to move there.
func (r *Root) cameBackLocked(p string) {
	e, d := r.ix.get(p), r.ix.get(parentOf(p))
	if e != nil && d != nil && e.Moved && e.From == d.RID && e.Was == baseOf(p) && !r.isMovingLocked(e) {
		e.Moved, e.From, e.Was = false, "", ""
	}
}

// isMovingLocked: e is being moved in the cloud just now.
func (r *Root) isMovingLocked(e *Entry) bool {
	for _, j := range r.running {
		if j.e == e && j.kind == "move" {
			return true
		}
	}
	return false
}
