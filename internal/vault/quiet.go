package vault

import (
	"os"
	"time"
)

// When a changed file is uploaded: one rule for every folder type and every way a file can change. It's uploaded only
// after nothing has changed it for the quiet period (Env.QuietPeriod), so a recording or a copy that's still being
// written doesn't go to the cloud half done.
//
// Cloud Sync sees every write that goes through it (a Cloud Sync Folder), and notes when it was (wroteLocked). It
// doesn't see writes to a Backup Folder, or to a file it just took in that a program still has open. So for those it
// notes what the file looked like (sawLocked), and looks again just before the upload (sameLookLocked): a file that
// looks different then starts its quiet period again.
//
// Code that marks a file Dirty doesn't have to do anything for this. A file without a note gets one when its turn
// comes, and waits from then. That's also how files that were waiting when Cloud Sync stopped start over.

// look is when a file was last known to change, and what it looked like then.
type look struct {
	at    time.Time
	known bool // size and mtime are noted
	size  int64
	mtime time.Time
}

func (l look) same(fi os.FileInfo) bool {
	return l.known && l.size == fi.Size() && l.mtime.Equal(fi.ModTime())
}

// wroteLocked notes a write that went through Cloud Sync.
func (r *Root) wroteLocked(e *Entry) { r.looks[e] = look{at: r.now()} }

// sawLocked notes what the file looks like on the drive. If that's what it looked like before, its quiet period goes on.
func (r *Root) sawLocked(e *Entry, fi os.FileInfo) {
	if !r.looks[e].same(fi) {
		r.looks[e] = look{at: r.now(), known: true, size: fi.Size(), mtime: fi.ModTime()}
	}
}

// changingLocked: something has the file open for writing, or it changed within the quiet period.
func (r *Root) changingLocked(e *Entry) bool {
	l, ok := r.looks[e]
	return r.writers[e] > 0 || ok && r.now().Sub(l.at) < r.env.QuietPeriod
}

// settledLocked reports whether e's turn to upload has come. The first time it's asked about a file, the wait starts.
func (r *Root) settledLocked(e *Entry) bool {
	if _, ok := r.looks[e]; !ok {
		r.wroteLocked(e)
	}
	return !r.changingLocked(e)
}

// sameLookLocked is the second look, just before the upload: fi is the file as it is now. If it changed unseen, or this
// is the first look at a file whose writes Cloud Sync doesn't see, it isn't uploaded yet.
func (r *Root) sameLookLocked(e *Entry, fi os.FileInfo) bool {
	l := r.looks[e]
	if l.same(fi) || !l.known && r.Spec.Kind != KindBackup {
		return true
	}
	r.sawLocked(e, fi)
	return false
}

// uploadedLocked: the cloud has the file as it is on the MPC.
func (r *Root) uploadedLocked(e *Entry) {
	e.Dirty = false
	delete(r.looks, e)
}
