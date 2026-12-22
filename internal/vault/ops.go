package vault

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// Attr is what the file system shows for an entry.
type Attr struct {
	Dir   bool
	Size  int64
	MTime time.Time
	Ino   uint64
	Local bool
}

func (r *Root) attrLocked(p string, e *Entry) Attr {
	a := Attr{Dir: e.Dir, Size: e.Size, MTime: e.MTime, Ino: e.ino, Local: e.Local}
	if e.Local && !e.Dir {
		if fi, err := os.Stat(r.local(p)); err == nil {
			a.Size, a.MTime = fi.Size(), fi.ModTime()
		}
	}
	if a.MTime.IsZero() {
		a.MTime = time.Unix(0, 0)
	}
	return a
}

// Stat returns the entry at p.
func (r *Root) Stat(p string) (Attr, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e := r.ix.get(p)
	if e == nil {
		return Attr{}, false
	}
	return r.attrLocked(p, e), true
}

// DirEntry is one name in a folder listing.
type DirEntry struct {
	Name string
	Attr Attr
}

// List returns the folder p's children.
func (r *Root) List(p string) ([]DirEntry, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e := r.ix.get(p)
	if e == nil || !e.Dir {
		return nil, false
	}
	var out []DirEntry
	for _, name := range r.ix.children(p) {
		c := r.ix.get(join(p, name))
		if c == nil {
			continue
		}
		out = append(out, DirEntry{Name: name, Attr: r.attrLocked(join(p, name), c)})
	}
	return out, true
}

// Handle is an open file of a root.
type Handle struct {
	r     *Root
	e     *Entry
	F     *os.File
	write bool
	wrote bool
}

func errno(err error) error {
	if err == nil {
		return nil
	}
	return err
}

// OpenFile opens p, downloading it first if it is only in the cloud (not when it is truncated anyway).
func (r *Root) OpenFile(ctx context.Context, p string, flags int) (*Handle, error) {
	write := flags&(os.O_WRONLY|os.O_RDWR) != 0
	r.mu.Lock()
	e := r.ix.get(p)
	if e == nil {
		r.mu.Unlock()
		return nil, os.ErrNotExist
	}
	if e.Dir {
		r.mu.Unlock()
		return nil, syscall.EISDIR
	}
	trunc := flags&os.O_TRUNC != 0 && write
	needFetch := (!e.Local || e.Stale) && !trunc
	r.open[e]++ // counts from here, so the file isn't freed up while it downloads
	r.mu.Unlock()

	if needFetch {
		if err := r.Fetch(ctx, p); err != nil {
			r.mu.Lock()
			r.open[e]--
			if r.open[e] <= 0 {
				delete(r.open, e)
			}
			r.mu.Unlock()
			return nil, err
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ix.get(p) != e {
		r.dropOpenLocked(e)
		return nil, os.ErrNotExist
	}
	local := r.local(p)
	if trunc && !e.Local {
		os.MkdirAll(filepath.Dir(local), 0o755)
	}
	of := flags &^ (os.O_CREATE | os.O_EXCL)
	if trunc {
		of |= os.O_CREATE
	}
	f, err := os.OpenFile(local, of, 0o644)
	if err != nil {
		r.dropOpenLocked(e)
		return nil, err
	}
	e.Access = r.now()
	if trunc {
		e.Local, e.Stale, e.Dirty, e.Size = true, false, true, 0
		r.lastWrite[e] = r.now()
	}
	h := &Handle{r: r, e: e, F: f, write: write}
	if write {
		r.writers[e]++
	}
	r.markDirty()
	return h, nil
}

func (r *Root) dropOpenLocked(e *Entry) {
	r.open[e]--
	if r.open[e] <= 0 {
		delete(r.open, e)
	}
}

// Create makes a new file p and opens it for writing. An existing file is opened instead (downloaded first if it is
// in the cloud only, so a create that doesn't truncate never replaces cloud content with an empty file).
func (r *Root) Create(p string, flags int) (*Handle, error) {
	r.mu.Lock()
	if e := r.ix.get(p); e != nil {
		r.mu.Unlock()
		if flags&os.O_EXCL != 0 {
			return nil, os.ErrExist
		}
		ctx, cancel := context.WithTimeout(context.Background(), FetchTimeout)
		defer cancel()
		return r.OpenFile(ctx, p, flags&^os.O_CREATE)
	}
	defer r.mu.Unlock()
	parent := r.ix.get(parentOf(p))
	if parent == nil || !parent.Dir {
		return nil, os.ErrNotExist
	}
	local := r.local(p)
	if err := os.MkdirAll(filepath.Dir(local), 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(local, (flags|os.O_CREATE)&^os.O_EXCL, 0o644)
	if err != nil {
		return nil, err
	}
	e := r.ix.get(p)
	if e == nil {
		e = &Entry{}
		r.ix.put(p, e)
	}
	now := r.now()
	e.Local, e.Dirty, e.Stale, e.Access, e.MTime = true, true, false, now, now
	if fi, err := f.Stat(); err == nil {
		e.Size = fi.Size()
	}
	r.open[e]++
	r.writers[e]++
	r.lastWrite[e] = now
	r.markDirty()
	return &Handle{r: r, e: e, F: f, write: true, wrote: true}, nil
}

// Wrote records a write through h.
func (h *Handle) Wrote() {
	h.r.mu.Lock()
	h.wrote = true
	h.e.Dirty = true
	h.r.lastWrite[h.e] = h.r.now()
	h.r.mu.Unlock()
}

// Close closes the handle; a written file is uploaded once it has been quiet for a moment.
func (h *Handle) Close() error {
	err := h.F.Close()
	r := h.r
	r.mu.Lock()
	r.dropOpenLocked(h.e)
	if h.write {
		r.writers[h.e]--
		if r.writers[h.e] <= 0 {
			delete(r.writers, h.e)
		}
	}
	if h.wrote {
		h.e.Dirty = true
		h.e.Err = ""
		r.lastWrite[h.e] = r.now()
		for p, v := range r.ix.Entries {
			if v == h.e {
				if fi, err := os.Stat(r.local(p)); err == nil {
					h.e.Size, h.e.MTime = fi.Size(), fi.ModTime()
				}
				break
			}
		}
	}
	if r.open[h.e] == 0 && h.e.Stale && !h.e.Dirty {
		// the cloud changed it while it was open: drop the old copy now
		for p, v := range r.ix.Entries {
			if v == h.e {
				os.Remove(r.local(p))
				h.e.Local = false
				break
			}
		}
	}
	r.markDirty()
	r.mu.Unlock()
	if h.wrote {
		r.Wake()
	}
	return err
}

// Truncate sets the size of p.
func (r *Root) Truncate(ctx context.Context, p string, size int64) error {
	r.mu.Lock()
	e := r.ix.get(p)
	if e == nil || e.Dir {
		r.mu.Unlock()
		return os.ErrNotExist
	}
	local := e.Local && !e.Stale
	r.mu.Unlock()
	if !local && size > 0 {
		if err := r.Fetch(ctx, p); err != nil {
			return err
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	lp := r.local(p)
	if !e.Local || e.Stale {
		os.MkdirAll(filepath.Dir(lp), 0o755)
		f, err := os.Create(lp)
		if err != nil {
			return err
		}
		f.Close()
	}
	if err := os.Truncate(lp, size); err != nil {
		return err
	}
	e.Local, e.Stale, e.Dirty, e.Size = true, false, true, size
	r.lastWrite[e] = r.now()
	r.markDirty()
	r.Wake()
	return nil
}

// SetMTime changes p's modification time (on the MPC; it goes up with the next upload).
func (r *Root) SetMTime(p string, t time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	e := r.ix.get(p)
	if e == nil {
		return os.ErrNotExist
	}
	if e.Local && !e.Dir {
		os.Chtimes(r.local(p), t, t)
	}
	e.MTime = t
	r.markDirty()
	return nil
}

// Mkdir makes a folder.
func (r *Root) Mkdir(p string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ix.get(p) != nil {
		return os.ErrExist
	}
	parent := r.ix.get(parentOf(p))
	if parent == nil || !parent.Dir {
		return os.ErrNotExist
	}
	os.MkdirAll(r.local(p), 0o755)
	r.ix.put(p, &Entry{Dir: true, MTime: r.now(), Local: true})
	r.markDirty()
	r.Wake()
	return nil
}

// Remove deletes the file p (in the cloud too).
func (r *Root) Remove(p string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	e := r.ix.get(p)
	if e == nil {
		return os.ErrNotExist
	}
	if e.Dir {
		return syscall.EISDIR
	}
	if e.RID != "" {
		r.ix.Tomb = append(r.ix.Tomb, Tombstone{RID: e.RID, ETag: e.ETag, Path: p})
	}
	os.Remove(r.local(p))
	r.ix.del(p)
	r.markDirty()
	r.Wake()
	return nil
}

// Rmdir deletes the empty folder p (in the cloud too).
func (r *Root) Rmdir(p string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	e := r.ix.get(p)
	if e == nil {
		return os.ErrNotExist
	}
	if !e.Dir {
		return syscall.ENOTDIR
	}
	if len(r.ix.children(p)) > 0 {
		return syscall.ENOTEMPTY
	}
	if e.RID != "" {
		r.ix.Tomb = append(r.ix.Tomb, Tombstone{RID: e.RID, ETag: "", Path: p})
	}
	os.RemoveAll(r.local(p))
	r.ix.del(p)
	r.markDirty()
	r.Wake()
	return nil
}

// Rename moves p to q, replacing a file at q. Replacing a file with one that was just written (the usual "save to a
// temporary name, then rename" pattern) keeps the cloud file's identity, so its version history carries on.
func (r *Root) Rename(p, q string, noReplace bool) error {
	if p == q {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	e := r.ix.get(p)
	if e == nil {
		return os.ErrNotExist
	}
	qp := r.ix.get(parentOf(q))
	if qp == nil || !qp.Dir {
		return os.ErrNotExist
	}
	if len(q) > len(p) && q[:len(p)+1] == p+"/" {
		return syscall.EINVAL
	}
	if t := r.ix.get(q); t != nil {
		if noReplace {
			return os.ErrExist
		}
		if t.Dir != e.Dir {
			if t.Dir {
				return syscall.EISDIR
			}
			return syscall.ENOTDIR
		}
		if t.Dir {
			if len(r.ix.children(q)) > 0 {
				return syscall.ENOTEMPTY
			}
			if t.RID != "" {
				r.ix.Tomb = append(r.ix.Tomb, Tombstone{RID: t.RID, Path: q})
			}
			os.RemoveAll(r.local(q))
			r.ix.del(q)
		} else if e.RID == "" && t.RID != "" && !e.Dir {
			// p takes over q's cloud identity: its content replaces q's
			rid, etag, hash := t.RID, t.ETag, t.Hash
			os.Remove(r.local(q))
			r.ix.del(q)
			if err := r.renameLocalLocked(p, q); err != nil {
				return err
			}
			r.ix.move(p, q)
			r.ix.setRID(q, rid)
			e.ETag, e.Hash, e.Dirty = etag, hash, true
			r.lastWrite[e] = r.now()
			r.markDirty()
			r.Wake()
			return nil
		} else {
			if t.RID != "" {
				r.ix.Tomb = append(r.ix.Tomb, Tombstone{RID: t.RID, ETag: t.ETag, Path: q})
			}
			os.Remove(r.local(q))
			r.ix.del(q)
		}
	}
	if err := r.renameLocalLocked(p, q); err != nil {
		return err
	}
	r.ix.move(p, q)
	if e.RID != "" {
		e.Moved = true
	}
	r.markDirty()
	r.Wake()
	return nil
}

// Statfs reports the space on the drive that holds the local copies.
func (r *Root) Statfs() (syscall.Statfs_t, error) {
	var st syscall.Statfs_t
	err := syscall.Statfs(r.files, &st)
	return st, err
}

var errNotLocal = errors.New("not on the MPC")
