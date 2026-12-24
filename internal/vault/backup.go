package vault

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fsnotify/fsnotify"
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
	// gone from the folder
	for p, e := range r.ix.Entries {
		if p == "" {
			continue
		}
		if s, ok := seen[p]; ok && s.dir == e.Dir {
			continue
		}
		if r.ix.get(p) == nil {
			continue // removed with its folder already
		}
		if r.Spec.MirrorDeletes && e.RID != "" {
			r.ix.Tomb = append(r.ix.Tomb, Tombstone{RID: e.RID, ETag: "", Path: p})
		}
		r.ix.del(p)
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
	// insertion by (depth, name) keeps parents before children
	less := func(a, b string) bool {
		da, db := depth(a), depth(b)
		if da != db {
			return da < db
		}
		return a < b
	}
	for i := 1; i < len(keys); i++ {
		for j := i; j > 0 && less(keys[j], keys[j-1]); j-- {
			keys[j], keys[j-1] = keys[j-1], keys[j]
		}
	}
}

// Watch rescans a backup root when its folder changes (and every interval anyway), until ctx ends.
func (r *Root) Watch(ctx context.Context, interval time.Duration) {
	if r.Spec.Kind != KindBackup {
		return
	}
	if err := r.Scan(); err != nil {
		r.mu.Lock()
		r.state, r.detail, r.tech = "error", "Can't read this folder on the MPC. Check that its drive is connected.", err.Error()
		r.mu.Unlock()
	}
	w, err := fsnotify.NewWatcher()
	if err == nil {
		defer w.Close()
		addTree(w, r.files)
	}
	var events <-chan fsnotify.Event
	var errs <-chan error
	if w != nil {
		events, errs = w.Events, w.Errors
	}
	full := time.NewTicker(interval)
	defer full.Stop()
	var debounce <-chan time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-events:
			if !ok {
				events = nil
				continue
			}
			if ev.Op&fsnotify.Create != 0 {
				if fi, err := os.Stat(ev.Name); err == nil && fi.IsDir() && !skipName(fi.Name()) {
					addTree(w, ev.Name)
				}
			}
			if debounce == nil {
				debounce = time.After(2 * time.Second)
			}
		case <-errs:
		case <-debounce:
			debounce = nil
			r.Scan()
		case <-full.C:
			r.Scan()
		}
	}
}

func addTree(w *fsnotify.Watcher, dir string) {
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if p != dir && skipName(d.Name()) {
				return filepath.SkipDir
			}
			w.Add(p)
		}
		return nil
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
		}
		r.ix.put(f.rel, e)
	}
	r.markDirty()
	r.mu.Unlock()
	r.claim(unseen)
	go r.Wake()
	return nil
}

// unseenEntry: the index takes this file to be in the cloud only.
func unseenEntry(e *Entry) bool { return !e.Dir && !e.Local && !e.Dirty && e.RID != "" }

// ClaimUnseen looks for files on the MPC that the index takes to be in the cloud only, and claims them. It runs before
// anything can open a file: an index saved by 1.4.1 or earlier can have missed some. It returns how many it found.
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
	return r.claim(unseen)
}

// claim takes in files that are on the MPC although the index has them as in the cloud only: the cloud's list came
// before they were taken in, or they were saved while Cloud Sync wasn't running. The same content is one file that's in
// both places. Otherwise both versions are kept, as for any conflict: without this, opening the file would download the
// cloud's version over the MPC's.
func (r *Root) claim(paths []string) int {
	n := 0
	for _, p := range paths {
		hash := r.hashFile(r.local(p)) // reads the whole file, so not while holding the lock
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
