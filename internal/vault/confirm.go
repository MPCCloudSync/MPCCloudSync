package vault

import (
	"context"
	"errors"
	"io"
	"os"

	"mpccloudsync.com/cloudsync/internal/cloud"
)

// An upload counts only when the cloud has what the MPC has: the cloud's checksum of what it received is compared with
// the checksum of the file on the MPC. Until they match, the file is still waiting to be uploaded, so FreeUp leaves it
// on the MPC.

// errNotConfirmed: the cloud's copy isn't the MPC's file, although that didn't change. After 3 of these in a row, the
// file is listed as a problem, like any other upload that fails.
var errNotConfirmed = errors.New("The copy in the cloud doesn't match the file on the MPC.")

// confirm compares what the cloud received (it) with the file that was sent. hash is f's checksum from before the
// upload. It reports whether they're the same. If not, it's either because the file changed during the upload (no
// error), or because the cloud's copy is wrong (errNotConfirmed).
//
// A cloud can leave out the checksum. It's asked for once more, and if there's none, the upload counts, but it.Hash
// stays empty, which tells FreeUp that nothing was confirmed.
func (r *Root) confirm(ctx context.Context, p cloud.Provider, it *cloud.Item, f *os.File, hash string) (bool, error) {
	if it.Hash == "" {
		// a different version by now is someone else's change, which the change feed reports
		if now, err := p.Item(ctx, it.ID); err == nil && (now.ETag == it.ETag || now.Hash == hash) {
			it.Hash = now.Hash
		}
	}
	if it.Hash == hash || it.Hash == "" {
		return true, nil
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return false, errNotConfirmed
	}
	if again, err := r.hashLow(ctx, f); err == nil && again != hash {
		return false, nil
	}
	return false, errNotConfirmed
}

// sentLocked notes how the upload of the file at p ended, once e has the cloud's id, version and checksum. fi and
// change are what the file and its look were when its checksum was worked out. same and err are what confirm said.
func (r *Root) sentLocked(p string, e *Entry, fi os.FileInfo, change uint64, same bool, err error) {
	switch {
	case r.looks[e].n != change || !sameStat(r.local(p), fi):
		// changed meanwhile: it's uploaded again when it's quiet
	case same:
		r.uploadedLocked(p, e)
		r.noteLocalStat(p, e)
	case err == nil:
		r.changedLocked(e, fi) // changed in a way that only the checksum shows
	}
}
