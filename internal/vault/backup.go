package vault

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// NoteName is Cloud Sync's own list, left in a folder that stopped syncing, of the files that stayed in the cloud. It's for
// whoever opens that folder on the MPC, so it's never backed up.
const NoteName = "In the cloud only - MPC Cloud Sync.txt"

// skipName: files never synced (hidden files, editor and OS litter, our own store and list).
func skipName(name string) bool {
	if name == NoteName {
		return true
	}
	if strings.HasPrefix(name, ".") || strings.HasPrefix(name, "~$") {
		return true
	}
	switch strings.ToLower(name) {
	case "thumbs.db", "desktop.ini", "system volume information", "$recycle.bin", "lost+found":
		return true
	}
	return strings.HasSuffix(name, ".tmp") || strings.HasSuffix(name, ".partial")
}

// Scan compares a backup root's folder with the index: new and changed files become uploads; files gone from the
// folder are deleted in the cloud only if MirrorDeletes is on.
func (r *Root) Scan() error {
	if r.Spec.Kind != KindBackup {
		return nil
	}
	type seenFile struct {
		dir bool
		fi  os.FileInfo
	}
	seen := map[string]seenFile{"": {dir: true}}
	err := filepath.WalkDir(r.files, func(full string, d fs.DirEntry, err error) error {
		if err != nil {
			if full == r.files {
				return err
			}
			return nil
		}
		rel, _ := filepath.Rel(r.files, full)
		rel = filepath.ToSlash(rel)
		if rel == "." {
			return nil
		}
		if skipName(d.Name()) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return nil
		}
		seen[rel] = seenFile{dir: d.IsDir(), fi: fi}
		return nil
	})
	if err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	changed := false
	// gone from the folder: what's in a folder first, as when it's deleted in a Cloud Sync Folder
	var gone []string
	for p, e := range r.ix.Entries {
		if s, ok := seen[p]; p != "" && (!ok || s.dir != e.Dir) {
			gone = append(gone, p)
		}
	}
	sortByDepth(gone)
	for i := len(gone) - 1; i >= 0; i-- {
		if r.Spec.MirrorDeletes {
			r.buryLocked(gone[i], r.ix.get(gone[i]))
		}
		r.ix.del(gone[i])
		changed = true
	}
	// new and changed, parents first
	keys := make([]string, 0, len(seen))
	for p := range seen {
		keys = append(keys, p)
	}
	sortByDepth(keys)
	for _, p := range keys {
		if p == "" {
			continue
		}
		s := seen[p]
		e := r.ix.get(p)
		if e == nil {
			e = &Entry{Dir: s.dir, Local: true, MTime: s.fi.ModTime(), Size: s.fi.Size()}
			if !s.dir {
				e.Dirty = true
				r.sawLocked(e, s.fi)
			}
			r.ix.put(p, e)
			changed = true
			continue
		}
		if s.dir {
			continue
		}
		if s.fi.Size() != e.LSize || !s.fi.ModTime().Equal(e.LMTime) {
			if !e.Dirty {
				e.Dirty, e.Err = true, ""
				changed = true
			}
			e.Size, e.MTime = s.fi.Size(), s.fi.ModTime()
		}
		if e.Dirty {
			r.sawLocked(e, s.fi)
		}
	}
	if changed {
		r.markDirty()
		go r.Wake()
	}
	return nil
}

func sortByDepth(keys []string) {
	sort.Slice(keys, func(i, j int) bool {
		di, dj := depth(keys[i]), depth(keys[j])
		return di < dj || di == dj && keys[i] < keys[j]
	})
}

// Adopt takes in the files already in a cloud-backed root's store (just moved there from the working folder) as new,
// unsynced files. Files the index already knows are left alone, except the ones it takes to be in the cloud only
// (claim).
func (r *Root) Adopt() error {
	if r.Spec.Kind == KindBackup {
		return r.Scan()
	}
	var found []struct {
		rel string
		fi  os.FileInfo
	}
	err := filepath.WalkDir(r.files, func(full string, d fs.DirEntry, err error) error {
		if err != nil || full == r.files {
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		rel, _ := filepath.Rel(r.files, full)
		fi, err := d.Info()
		if err != nil {
			return nil
		}
		found = append(found, struct {
			rel string
			fi  os.FileInfo
		}{filepath.ToSlash(rel), fi})
		return nil
	})
	if err != nil {
		return err
	}
	open := r.openFiles() // a program can still have one of these open: it did so before the files went through Cloud Sync
	var unseen []string
	r.mu.Lock()
	for _, f := range found {
		if e := r.ix.get(f.rel); e != nil {
			if unseenEntry(e) && !f.fi.IsDir() {
				unseen = append(unseen, f.rel)
			}
			continue
		}
		// Free up after counts from now: when a file was last opened isn't known, and its date says when it was
		// last changed, not used (an old project you play every day would go first).
		e := &Entry{Dir: f.fi.IsDir(), Local: true, Size: f.fi.Size(), MTime: f.fi.ModTime(), LMTime: f.fi.ModTime(), Access: r.now()}
		if !e.Dir {
			e.Dirty = true
			r.sawLocked(e, f.fi)
			if id, ok := fileID(f.fi); ok && open[id] {
				r.check[f.rel] = true
			}
		}
		r.ix.put(f.rel, e)
	}
	r.markDirty()
	r.mu.Unlock()
	r.claim(unseen, r.lowHash(context.Background()))
	go r.Wake()
	return nil
}

// unseenEntry: the index takes this file to be in the cloud only.
func unseenEntry(e *Entry) bool { return !e.Dir && !e.Local && !e.Dirty && e.RID != "" }

// ClaimUnseen looks for files on the MPC that the index takes to be in the cloud only, and claims them. It runs before
// anything can open a file: an index saved by 1.4.1 or earlier can have missed some. The folder only shows in MPC once
// it's done, so it isn't at low priority. It returns how many it found.
func (r *Root) ClaimUnseen() int {
	if r.Spec.Kind == KindBackup {
		return 0
	}
	var unseen []string
	r.mu.Lock()
	known := map[string]bool{}
	for p, e := range r.ix.Entries {
		if unseenEntry(e) {
			known[p] = true
		}
	}
	r.mu.Unlock()
	if len(known) == 0 {
		return 0
	}
	filepath.WalkDir(r.files, func(full string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return nil
		}
		if rel, err := filepath.Rel(r.files, full); err == nil && known[filepath.ToSlash(rel)] {
			unseen = append(unseen, filepath.ToSlash(rel))
		}
		return nil
	})
	return r.claim(unseen, r.hashFile)
}

// claim takes in files that are on the MPC although the index has them as in the cloud only: the cloud's list came
// before they were taken in, or they were saved while Cloud Sync wasn't running. The same content is one file that's in
// both places. Otherwise both versions are kept, as for any conflict: without this, opening the file would download the
// cloud's version over the MPC's.
func (r *Root) claim(paths []string, checksum func(string) string) int {
	n := 0
	for _, p := range paths {
		hash := checksum(r.local(p)) // reads the whole file, so not while holding the lock
		r.mu.Lock()
		e := r.ix.get(p)
		if fi, err := os.Stat(r.local(p)); err == nil && e != nil && unseenEntry(e) && r.fetching[e] == nil && r.open[e] == 0 {
			n++
			e.Local, e.Access = true, r.now()
			if hash != "" && hash == e.Hash {
				r.noteLocalStat(p, e)
			} else {
				r.splitConflictLocked(p, e)
				if r.ix.get(p) != e && e.Dirty { // it has its new name; if not, it's tried again later
					e.Size, e.MTime, e.LSize, e.LMTime = fi.Size(), fi.ModTime(), fi.Size(), fi.ModTime()
				}
			}
			r.markDirty()
		}
		r.mu.Unlock()
	}
	return n
}

// movedOnDrive: what was at p in a Backup Folder is at q now, so it's renamed or moved in the cloud too, as in a Cloud Sync
// Folder. It reports whether it is. If not, for example because it took another file's place, the next scan takes q for new
// and p for deleted.
func (r *Root) movedOnDrive(p, q string, dir bool) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	e := r.ix.get(p)
	if e == nil || e.Dir != dir || r.ix.get(q) != nil {
		return false
	}
	var made []string // folders that no scan has seen yet
	for d := parentOf(q); d != ""; d = parentOf(d) {
		if o := r.ix.get(d); o == nil {
			made = append(made, d)
		} else if !o.Dir {
			return false
		} else {
			break
		}
	}
	for i := len(made) - 1; i >= 0; i-- {
		r.ix.put(made[i], &Entry{Dir: true, Local: true, MTime: r.now()})
	}
	r.movedLocked(p, e)
	r.ix.move(p, q)
	r.check[q] = true // it can still be open under its earlier name
	r.markDirty()
	go r.Wake()
	return true
}

// placeTakenLocked: the cloud refused to move e to p in a Backup Folder, because something there has the name. The MPC's own
// folder is never changed, so the cloud's is.
func (r *Root) placeTakenLocked(p string, e *Entry, in string) {
	want := placeOf(in, baseOf(p))
	for q, o := range r.ix.Entries {
		if o == e || o.RID == "" || placeOf(r.cloudPlaceLocked(q, o)) != want {
			continue
		}
		if o.Dir || e.Dir {
			break
		}
		// Two files that changed places: each one replaces what's in its new place.
		oin, oname := r.cloudPlaceLocked(q, o)
		ein, ename := e.From, e.Was
		erid, orid := e.RID, o.RID
		r.ix.setRID(p, "")
		r.ix.setRID(q, "")
		r.ix.setRID(p, orid)
		r.ix.setRID(q, erid)
		e.ETag, o.ETag = o.ETag, e.ETag
		e.Hash, o.Hash = o.Hash, e.Hash
		at := func(x string, f *Entry, in, name string) {
			f.From, f.Was, f.As, f.Dirty = in, name, "", true
			d := r.ix.get(parentOf(x))
			f.Moved = d == nil || d.RID != in || baseOf(x) != name
		}
		at(p, e, oin, oname)
		at(q, o, ein, ename)
		r.markDirty()
		return
	}
	// Something else has the name. It's uploaded again, which finds out what that is.
	if r.Spec.MirrorDeletes {
		var in []string
		for k := range r.ix.Entries {
			if k == p || strings.HasPrefix(k, p+"/") {
				in = append(in, k)
			}
		}
		sortByDepth(in)
		for i := len(in) - 1; i >= 0; i-- {
			r.buryLocked(in[i], r.ix.get(in[i]))
		}
	}
	r.forgetRemoteLocked(p)
	r.markDirty()
}
