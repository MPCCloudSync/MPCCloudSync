package vault

import (
	"os"
	"time"
)

// When a changed file is uploaded: one rule for every folder type and every way a file can change. It's uploaded
// QuietPeriod after the program that was writing it closed it, if it stays closed and nothing changes it. So a
// recording or a copy that's still being written doesn't go to the cloud half done, however long it pauses.
//
// Cloud Sync knows that a file is open for writing, or was written to, in two ways:
//   - In a Cloud Sync Folder, every open, write and close goes through Cloud Sync (writers, wroteLocked).
//   - In a Backup Folder, Linux reports them (watch.go: writing, changedLocked).
//
// Neither covers a file that was open before Cloud Sync started to look. Those are searched for once (findOpen). And
// Linux reports that a waiting file was opened, but not whether for writing, so such a file is looked up when its turn
// comes (check, openElsewhere).
//
// As a safety net, for a change that wasn't reported, the file's size and date are compared just before the upload
// with what they were when it started waiting (sameLookLocked).
//
// Code that marks a file Dirty doesn't have to do anything for this. A file without a note gets one when its turn
// comes, and waits from then. That's also how files that were waiting when Cloud Sync stopped start over.

// QuietPeriod is how long a file has to be closed and unchanged before it's uploaded.
var QuietPeriod = 10 * time.Second

// look is when a file was last known to change, and what it looked like then.
type look struct {
	at    time.Time
	n     uint64 // a new number for each change, so that a change during an upload shows
	known bool   // size and mtime are noted
	size  int64
	mtime time.Time
}

func (l look) same(fi os.FileInfo) bool {
	return l.known && l.size == fi.Size() && l.mtime.Equal(fi.ModTime())
}

// changedLocked notes that the file changed now, or was closed: its quiet period starts again. fi is what it looks
// like, or nil if that isn't known.
func (r *Root) changedLocked(e *Entry, fi os.FileInfo) {
	r.lookN++
	l := look{at: r.now(), n: r.lookN}
	if fi != nil {
		l.known, l.size, l.mtime = true, fi.Size(), fi.ModTime()
	}
	r.looks[e] = l
}

// wroteLocked notes a write that Cloud Sync saw as it happened.
func (r *Root) wroteLocked(e *Entry) { r.changedLocked(e, nil) }

// sawLocked notes what the file looks like on the drive. If that's what it looked like before, its quiet period goes on.
func (r *Root) sawLocked(e *Entry, fi os.FileInfo) {
	if !r.looks[e].same(fi) {
		r.changedLocked(e, fi)
	}
}

// openLocked: a program has the file at p open for writing.
func (r *Root) openLocked(p string, e *Entry) bool { return r.writers[e] > 0 || r.writing[p] }

// changingLocked: a program has the file open for writing, or it changed within the quiet period.
func (r *Root) changingLocked(p string, e *Entry) bool {
	l, ok := r.looks[e]
	return r.openLocked(p, e) || ok && r.now().Sub(l.at) < r.env.QuietPeriod
}

// settledLocked reports whether e's turn to upload has come. The first time it's asked about a file, the wait starts.
func (r *Root) settledLocked(p string, e *Entry) bool {
	if _, ok := r.looks[e]; !ok {
		r.wroteLocked(e)
	}
	return !r.changingLocked(p, e)
}

// sameLookLocked is the second look, just before the upload: fi is the file as it is now. If it changed unseen, or this
// is the first look at a file in a Backup Folder, it isn't uploaded yet.
func (r *Root) sameLookLocked(e *Entry, fi os.FileInfo) bool {
	l := r.looks[e]
	if l.same(fi) || !l.known && r.Spec.Kind != KindBackup {
		return true
	}
	r.sawLocked(e, fi)
	return false
}

// uploadedLocked: the cloud has the file at p as it is on the MPC.
func (r *Root) uploadedLocked(p string, e *Entry) {
	e.Dirty, e.Sent = false, nil
	delete(r.looks, e)
	delete(r.check, p)
	delete(r.fails, e)
}

// nextDue is how long until the next waiting file's turn comes. A file that's open has no time of its own: closing it
// wakes the worker. One whose turn has come and that still waits (its upload failed, or its folder isn't in the cloud
// yet) is looked at again after a quiet period.
func (r *Root) nextDue() (time.Duration, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.Spec.Paused {
		return 0, false
	}
	now, next, found := r.now(), r.env.QuietPeriod, false
	for p, e := range r.ix.Entries {
		if !e.Dirty || e.Dir || e.Err != "" || e.Left || r.openLocked(p, e) || now.Before(r.held[e]) || isAside(p) {
			continue
		}
		found = true
		if l, ok := r.looks[e]; ok {
			if left := r.env.QuietPeriod - now.Sub(l.at); left > 0 && left < next {
				next = left
			}
		}
	}
	return next, found
}

// untilDue is how long the worker can wait before it looks for work again, if nothing wakes it.
func (r *Root) untilDue() time.Duration {
	if due, ok := r.nextDue(); ok && due < 30*time.Second {
		return due + 10*time.Millisecond
	}
	return 30 * time.Second
}
