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
		dir   bool
		size  int64
		mtime time.Time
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
		seen[rel] = seenFile{dir: d.IsDir(), size: fi.Size(), mtime: fi.ModTime()}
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
			e = &Entry{Dir: s.dir, Local: true, MTime: s.mtime, Size: s.size}
			if !s.dir {
				e.Dirty = true
			}
			r.ix.put(p, e)
			changed = true
			continue
		}
		if s.dir {
			continue
		}
		if s.size != e.LSize || !s.mtime.Equal(e.LMTime) {
			if !e.Dirty {
				e.Dirty, e.Err = true, ""
				changed = true
			}
			e.Size, e.MTime = s.size, s.mtime
			r.lastWrite[e] = r.now()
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
// unsynced files. Files the index already knows are left alone.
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
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, f := range found {
		if r.ix.get(f.rel) != nil {
			continue
		}
		// Free up after counts from now: when a file was last opened isn't known, and its date says when it was
		// last changed, not used (an old project you play every day would go first).
		e := &Entry{Dir: f.fi.IsDir(), Local: true, Size: f.fi.Size(), MTime: f.fi.ModTime(), LMTime: f.fi.ModTime(), Access: r.now()}
		if !e.Dir {
			e.Dirty = true
			e.Size = f.fi.Size()
		}
		r.ix.put(f.rel, e)
	}
	r.markDirty()
	go r.Wake()
	return nil
}
