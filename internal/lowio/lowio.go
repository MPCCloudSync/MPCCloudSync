//go:build linux

// Package lowio reads and writes files so that MPC's use of the drive goes first.
//
// A low priority alone isn't enough. A drive can't stop what it's doing, and Linux gives it up to 1 MB to do in one go.
// So MPC would wait for that, at any priority. Here, the drive gets small pieces, one after the other.
package lowio

import (
	"fmt"
	"io"
	"os"
	"runtime"

	"golang.org/x/sys/unix"
)

// Priorities for the drive, and what they're set for.
const (
	Normal = 2<<13 | 4 // the usual class, in the middle
	Idle   = 3 << 13   // only when no other program uses the drive

	Thread = 1 // or a process's first thread
	Group  = 2 // a process group
)

// Set gives a thread or a process group a priority for the drive. who 0 is the thread that calls.
func Set(which, who, prio int) error {
	if _, _, e := unix.Syscall(unix.SYS_IOPRIO_SET, uintptr(which), uintptr(who), uintptr(prio)); e != 0 {
		return e
	}
	return nil
}

const (
	readPiece  = 32 << 10
	WritePiece = 64 << 10 // how much to give Write at a time
)

// Reader reads a file in small pieces, without reading ahead.
type Reader struct{ f *os.File }

// NewReader takes over f.
func NewReader(f *os.File) *Reader {
	// Another program may have the same open file, and reading ahead is a setting of that. So this opens it again.
	if own, err := os.Open(fmt.Sprintf("/proc/self/fd/%d", f.Fd())); err == nil {
		f.Close()
		f = own
	}
	unix.Fadvise(int(f.Fd()), 0, 0, unix.FADV_RANDOM) // without it, reading is only less considerate
	return &Reader{f}
}

func (r *Reader) ReadAt(b []byte, off int64) (int, error) {
	done := 0
	for done < len(b) {
		n, err := r.f.ReadAt(b[done:min(done+readPiece, len(b))], off+int64(done))
		if done += n; err != nil {
			return done, err
		}
	}
	return done, nil
}

func (r *Reader) Close() error { return r.f.Close() }

var _ io.ReaderAt = (*Reader)(nil)

// Write adds b to the end of f, which has off bytes so far, for work that nobody waits for. It returns when b is on the
// drive. All these writes take turns, at the lowest priority.
//
// What waits for its turn has to remain in b, not in f. Linux has a limit of 50 KB for what's in files and not on the drive
// yet. Above it, Linux starts to write at a priority of its own, and with 12 small downloads at once, MPC waited 4 times as
// long for an SD card.
//
// Once hurry is closed, b goes to f at once, and Linux does the rest in its own time.
func Write(f *os.File, b []byte, off int64, hurry <-chan struct{}) error {
	return inTurn(hurry, func(low bool) error {
		if _, err := f.Write(b); err != nil || !low {
			return err
		}
		return flush(f, off, int64(len(b)))
	})
}

// Finish writes the last bytes of f, b, in the same way, and does what f.Sync does. On an SD card, that writes everything
// that waits for the card, not only this file.
func Finish(f *os.File, b []byte, hurry <-chan struct{}) error {
	return inTurn(hurry, func(bool) error {
		if _, err := f.Write(b); err != nil {
			return err
		}
		return f.Sync()
	})
}

// flush writes a part of f to the drive now, and waits for it.
func flush(f *os.File, off, n int64) error {
	err := unix.SyncFileRange(int(f.Fd()), off, n, unix.SYNC_FILE_RANGE_WAIT_BEFORE|unix.SYNC_FILE_RANGE_WRITE|unix.SYNC_FILE_RANGE_WAIT_AFTER)
	if err == unix.EINVAL || err == unix.ENOSYS || err == unix.ESPIPE {
		return nil // this drive can't do it, so Linux writes it later
	}
	return err
}

// idle runs do at the lowest priority for the drive: only this thread, and only until do ends.
func idle(do func()) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if Set(Thread, 0, Idle) == nil {
		defer Set(Thread, 0, 0) // 0: none of its own, as before
	}
	do()
}

var turn = make(chan struct{}, 1)

// inTurn runs do at the lowest priority (low) once no other of these writes runs. When hurry is closed before that, do
// doesn't wait for its turn, and has the usual priority.
func inTurn(hurry <-chan struct{}, do func(low bool) error) error {
	select {
	case <-hurry:
		return do(false)
	default:
	}
	select {
	case <-hurry:
		return do(false)
	case turn <- struct{}{}:
	}
	defer func() { <-turn }()
	var err error
	idle(func() { err = do(true) })
	return err
}
