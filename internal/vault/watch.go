package vault

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// A Backup Folder is watched with inotify: Linux reports each change, and the watcher sleeps in between. What matters
// most is that it reports when a program closes a file it was writing (IN_CLOSE_WRITE), so an upload can wait for that.

const watchFor = unix.IN_OPEN | unix.IN_MODIFY | unix.IN_CLOSE_WRITE | unix.IN_CREATE | unix.IN_DELETE |
	unix.IN_MOVED_FROM | unix.IN_MOVED_TO | unix.IN_ONLYDIR | unix.IN_EXCL_UNLINK

// watchEvent is one thing that Linux reported: about name in the folder that wd watches, or about that folder itself.
type watchEvent struct {
	wd     int32
	mask   uint32
	cookie uint32 // the same in both events of a move
	name   string
}

// watcher watches a folder and the folders in it. Only its events goroutine and Watch use it.
type watcher struct {
	root string
	fd   int
	f    *os.File
	dirs map[int32]string // the folder each watch is for, as a path in root
	wds  map[string]int32
	from map[uint32]string // what moved away since the last scan, by cookie
	gone *watchEvent       // a folder that just moved away. If it moved to another place in root, that's the next event.
}

func newWatcher(root string) (*watcher, error) {
	fd, err := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
	if err != nil {
		return nil, err
	}
	return &watcher{root: root, fd: fd, f: os.NewFile(uintptr(fd), "inotify"), dirs: map[int32]string{}, wds: map[string]int32{}, from: map[uint32]string{}}, nil
}

// events sends what Linux reports until the watcher is closed or ctx ends.
func (w *watcher) events(ctx context.Context, to chan<- []watchEvent) {
	buf := make([]byte, 64<<10)
	for {
		n, err := w.f.Read(buf)
		if err != nil {
			return
		}
		select {
		case to <- parseEvents(buf[:n]):
		case <-ctx.Done():
			return
		}
	}
}

// parseEvents reads struct inotify_event: wd, mask, cookie and the length of the name, then the name, padded with zeros.
func parseEvents(b []byte) (out []watchEvent) {
	for len(b) >= unix.SizeofInotifyEvent {
		ev := watchEvent{wd: int32(binary.NativeEndian.Uint32(b)), mask: binary.NativeEndian.Uint32(b[4:]), cookie: binary.NativeEndian.Uint32(b[8:])}
		n := int(binary.NativeEndian.Uint32(b[12:]))
		b = b[unix.SizeofInotifyEvent:]
		if n > len(b) {
			break
		}
		name, _, _ := bytes.Cut(b[:n], []byte{0})
		ev.name, b = string(name), b[n:]
		out = append(out, ev)
	}
	return out
}

// add watches the folder at p and the folders in it. Each is watched before it's read, so nothing in it is missed. It
// reports whether all of them are watched.
func (w *watcher) add(p string) bool {
	all := true
	filepath.WalkDir(filepath.Join(w.root, filepath.FromSlash(p)), func(full string, d fs.DirEntry, err error) error {
		if err != nil {
			if full == w.root {
				all = false
			}
			return nil
		}
		if !d.IsDir() {
			return nil
		}
		if full != w.root && skipName(d.Name()) {
			return filepath.SkipDir
		}
		rel, _ := filepath.Rel(w.root, full)
		if rel = filepath.ToSlash(rel); rel == "." {
			rel = ""
		}
		wd, err := unix.InotifyAddWatch(w.fd, full, watchFor)
		if err != nil {
			all = all && errors.Is(err, unix.ENOENT) && rel != "" // gone already
			return nil
		}
		w.dirs[int32(wd)], w.wds[rel] = rel, int32(wd)
		return nil
	})
	return all
}

// drop stops watching the folder at p, which was moved or deleted, and the folders in it.
func (w *watcher) drop(p string) {
	for dir, wd := range w.wds {
		if dir == p || strings.HasPrefix(dir, p+"/") {
			unix.InotifyRmWatch(w.fd, uint32(wd)) // fails if the folder is gone, and its watch with it
			delete(w.wds, dir)
			delete(w.dirs, wd)
		}
	}
}

// moved keeps the watches of the folder at p, and of the folders in it, which are at q now. Watching them anew would miss
// what happens in them meanwhile.
func (w *watcher) moved(p, q string) {
	at := map[string]int32{}
	for dir, wd := range w.wds {
		if dir == p || strings.HasPrefix(dir, p+"/") {
			at[q+strings.TrimPrefix(dir, p)] = wd
			delete(w.wds, dir)
		}
	}
	for dir, wd := range at {
		w.wds[dir], w.dirs[wd] = wd, dir
	}
}

// left stops watching the folder that moved away: it left root.
func (w *watcher) left() {
	if w.gone != nil {
		w.drop(w.gone.name)
		w.gone = nil
	}
}

// Watch keeps a Backup Folder's index up to date with what programs do in the folder, until ctx ends. Every interval
// it also looks at the whole folder, in case something wasn't reported.
func (r *Root) Watch(ctx context.Context, interval time.Duration) {
	if r.Spec.Kind != KindBackup {
		return
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var events chan []watchEvent
	w, err := newWatcher(r.files)
	if err == nil {
		defer w.f.Close()
		events = make(chan []watchEvent)
		go w.events(ctx, events)
	}
	// everything watches the whole folder again and looks at all of it: at the start, now and then, and after lost events
	everything := func() error {
		r.setWatching(w != nil && w.add(""))
		err := r.Scan()
		r.findOpen()
		return err
	}
	if err := everything(); err != nil {
		r.mu.Lock()
		r.state, r.detail, r.tech = "error", "Can't read this folder on the MPC. Check that its drive is connected.", err.Error()
		r.mu.Unlock()
	}
	full := time.NewTicker(interval)
	defer full.Stop()
	var soon <-chan time.Time // a scan is due: files came or went
	search := false           // and there are new folders, whose files can have been opened before they were watched
	for {
		select {
		case <-ctx.Done():
			return
		case evs := <-events:
			for _, ev := range evs {
				if ev.mask&unix.IN_Q_OVERFLOW != 0 {
					everything()
					continue
				}
				scan, folder := r.watched(w, ev)
				search = search || folder
				if scan && soon == nil {
					soon = time.After(2 * time.Second)
				}
			}
		case <-soon:
			soon = nil
			w.left()
			clear(w.from)
			r.Scan()
			if search {
				search = false
				r.findOpen()
			}
		case <-full.C:
			everything()
		}
	}
}

// watched takes in one event. It reports whether the folder has to be scanned, and whether a folder was added.
func (r *Root) watched(w *watcher, ev watchEvent) (scan, folder bool) {
	if w.gone != nil && (ev.mask&unix.IN_MOVED_TO == 0 || ev.cookie != w.gone.cookie) {
		w.left()
	}
	dir, ok := w.dirs[ev.wd]
	if !ok {
		return false, false
	}
	if ev.mask&unix.IN_IGNORED != 0 { // the folder is gone, or its drive is
		delete(w.dirs, ev.wd)
		if w.wds[dir] == ev.wd {
			delete(w.wds, dir)
		}
		if dir == "" {
			r.setWatching(false)
		}
		return true, false
	}
	if ev.name == asideName && ev.mask&(unix.IN_DELETE|unix.IN_MOVED_FROM) != 0 {
		return true, false // MPC finished saving: what didn't come back is deleted
	}
	if ev.name == "" || skipName(ev.name) {
		return false, false
	}
	p := join(dir, ev.name)
	moved := false
	if ev.mask&unix.IN_MOVED_FROM != 0 {
		w.from[ev.cookie] = p
	} else if from, ok := w.from[ev.cookie]; ok && ev.mask&unix.IN_MOVED_TO != 0 {
		delete(w.from, ev.cookie)
		moved = r.movedOnDrive(from, p, ev.mask&unix.IN_ISDIR != 0)
	}
	if ev.mask&unix.IN_ISDIR != 0 {
		switch {
		case ev.mask&(unix.IN_CREATE|unix.IN_MOVED_TO) != 0:
			if w.gone != nil { // to here
				w.moved(w.gone.name, p)
				w.gone = nil
			}
			if !w.add(p) {
				r.setWatching(false)
			}
			return true, true
		case ev.mask&(unix.IN_DELETE|unix.IN_MOVED_FROM) != 0:
			if ev.mask&unix.IN_MOVED_FROM != 0 {
				w.gone = &watchEvent{cookie: ev.cookie, name: p}
			} else {
				w.drop(p)
			}
			r.forgetOpen(p)
			return true, false
		}
		return false, false
	}
	switch {
	case ev.mask&unix.IN_MODIFY != 0:
		r.noteWriting(p)
	case ev.mask&unix.IN_CLOSE_WRITE != 0:
		return r.noteClosed(p), false
	case ev.mask&unix.IN_OPEN != 0:
		r.noteOpened(p)
	case ev.mask&unix.IN_MOVED_TO != 0:
		if !moved {
			r.noteReplaced(p)
		}
		return true, false
	case ev.mask&(unix.IN_DELETE|unix.IN_MOVED_FROM) != 0:
		r.forgetOpen(p)
		return true, false
	case ev.mask&unix.IN_CREATE != 0:
		return true, false
	}
	return false, false
}

// setWatching notes whether Linux reports on the whole folder from now on. What was known about open files before may
// be out of date, so those files are looked up again when their turn comes.
func (r *Root) setWatching(on bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.watching = on
	for p := range r.writing {
		r.check[p] = true
	}
	clear(r.writing)
	if !on {
		go r.Wake() // no close to wait for
	}
}

// noteWriting: a program wrote to the file at p, so it has it open.
func (r *Root) noteWriting(p string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.writing[p] = true
	if e := r.ix.get(p); e != nil && !e.Dir {
		r.wroteLocked(e)
		r.touchedLocked(e)
	}
}

// noteClosed: a program that had the file at p open for writing closed it. It reports whether the file is new.
func (r *Root) noteClosed(p string) bool {
	fi, err := os.Lstat(r.local(p))
	r.mu.Lock()
	defer r.mu.Unlock()
	wrote := r.writing[p]
	delete(r.writing, p)
	r.closes++
	e := r.ix.get(p)
	if e == nil || err != nil {
		return true
	}
	if e.Dir {
		return false
	}
	if wrote || fi.Size() != e.LSize || !fi.ModTime().Equal(e.LMTime) {
		r.touchedLocked(e)
		e.Size, e.MTime = fi.Size(), fi.ModTime()
	}
	if e.Dirty {
		r.changedLocked(e, fi)
		go r.Wake()
	}
	return false
}

// touchedLocked: the file's content may have changed, so it has to be uploaded. If an upload of it had failed, this is
// a new version, which gets its own chance.
func (r *Root) touchedLocked(e *Entry) {
	if e.Left {
		return
	}
	if !e.Dirty || e.Err != "" && !IsNameProblem(e.Err) {
		e.Dirty, e.Local = true, true
		if !IsNameProblem(e.Err) {
			e.Err, e.Tech = "", ""
		}
		r.markDirty()
	}
}

// noteOpened: a program opened the file at p. Linux doesn't say whether to read or to write it, which matters only if
// it's waiting to be uploaded.
func (r *Root) noteOpened(p string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if e := r.ix.get(p); e == nil || e.Dirty && !e.Dir {
		r.check[p] = true
	}
}

// noteReplaced: a file was moved to p, perhaps over the one that was there (many programs save that way). It can still
// be open under its earlier name.
func (r *Root) noteReplaced(p string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.writing, p)
	r.check[p] = true
	if e := r.ix.get(p); e != nil && !e.Dir {
		r.wroteLocked(e)
		r.touchedLocked(e)
		go r.Wake() // so that the worker knows when the file is due
	}
}

// forgetOpen: the file or folder at p was moved or deleted.
func (r *Root) forgetOpen(p string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, m := range []map[string]bool{r.writing, r.check} {
		for q := range m {
			if q == p || strings.HasPrefix(q, p+"/") {
				delete(m, q)
			}
		}
	}
}
