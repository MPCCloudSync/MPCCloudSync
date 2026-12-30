//go:build linux

package lowio

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func file(t *testing.T, content []byte) *os.File {
	t.Helper()
	name := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(name, content, 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(name, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// The pieces add up to the file, from any place, at its end, and after the file was deleted.
func TestReader(t *testing.T) {
	content := bytes.Repeat([]byte("0123456789abcdefg"), 20000) // no multiple of a piece
	f := file(t, content)
	os.Remove(f.Name())
	r := NewReader(f)
	defer r.Close()
	for _, off := range []int64{0, 1, readPiece, readPiece + 7, int64(len(content)) - 3} {
		b, err := io.ReadAll(io.NewSectionReader(r, off, 1<<62))
		if err != nil || !bytes.Equal(b, content[off:]) {
			t.Errorf("from %d: %d bytes, %v", off, len(b), err)
		}
	}
	if n, err := r.ReadAt(make([]byte, 10), int64(len(content))); n != 0 || err != io.EOF {
		t.Errorf("after the end: %d, %v", n, err)
	}
}

// Another program's place in the file, and its open file, aren't touched.
func TestReaderHasItsOwnFile(t *testing.T) {
	f := file(t, []byte("0123456789"))
	defer f.Close()
	fd, err := unix.Dup(int(f.Fd())) // the same open file, as when it's sent to another program
	if err != nil {
		t.Fatal(err)
	}
	f.Seek(4, io.SeekStart)
	r := NewReader(os.NewFile(uintptr(fd), "dup"))
	r.ReadAt(make([]byte, 10), 0)
	r.Close()
	if b, err := io.ReadAll(f); err != nil || string(b) != "456789" {
		t.Errorf("%q, %v", b, err)
	}
}

// The thread that flushes has its old priority again afterward.
func TestFlush(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	prio := func() int {
		p, _, _ := unix.Syscall(unix.SYS_IOPRIO_GET, Thread, 0, 0)
		return int(p)
	}
	before := prio()
	f := file(t, bytes.Repeat([]byte("x"), 200<<10))
	defer f.Close()
	for off := int64(0); off < 200<<10; off += WritePiece {
		if err := Flush(f, off, WritePiece); err != nil {
			t.Fatal(err)
		}
	}
	if err := Sync(f, nil); err != nil {
		t.Fatal(err)
	}
	if p := prio(); p != before || p>>13 == 3 {
		t.Errorf("priority is %x, and was %x", p, before)
	}
}

// Files are finished one after the other, but one that MPC waits for doesn't wait for its turn.
func TestSyncInTurn(t *testing.T) {
	f := file(t, []byte("x"))
	defer f.Close()
	turn <- struct{}{} // another one is at it
	hurry, done := make(chan struct{}), make(chan error, 1)
	go func() { done <- Sync(f, hurry) }()
	select {
	case <-done:
		t.Fatal("it didn't wait")
	case <-time.After(50 * time.Millisecond):
	}
	close(hurry)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := Sync(f, hurry); err != nil { // from the start
		t.Fatal(err)
	}
	<-turn
	if err := Sync(f, nil); err != nil || len(turn) != 0 {
		t.Fatal(err, len(turn))
	}
}
