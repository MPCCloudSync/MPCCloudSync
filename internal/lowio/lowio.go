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
	WritePiece = 64 << 10 // how much a download writes before it calls Flush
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

// Flush writes a part of f to the drive now, at the lowest priority, and waits for it. Without it, Linux collects what's
// written, and writes it later in large pieces at a priority of its own.
func Flush(f *os.File, off, n int64) error {
	var err error
	idle(func() {
		err = unix.SyncFileRange(int(f.Fd()), off, n, unix.SYNC_FILE_RANGE_WAIT_BEFORE|unix.SYNC_FILE_RANGE_WRITE|unix.SYNC_FILE_RANGE_WAIT_AFTER)
	})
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

// Sync is f.Sync for work that nobody waits for: at the lowest priority, and one file after the other. On an SD card, it
// writes everything that waits for the card, not only this file, so with 12 small downloads at once, loading a project took
// twice as long. Once hurry is closed, it no longer waits for its turn, and the priority is the usual one.
func Sync(f *os.File, hurry <-chan struct{}) error {
	select {
	case <-hurry:
		return f.Sync()
	default:
	}
	select {
	case <-hurry:
		return f.Sync()
	case turn <- struct{}{}:
	}
	defer func() { <-turn }()
	var err error
	idle(func() { err = f.Sync() })
	return err
}
