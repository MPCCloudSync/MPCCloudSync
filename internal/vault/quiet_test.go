package vault

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mpccloudsync.com/cloudsync/internal/cloud"
)

// These tests are about one rule, the same for both folder types: a file is uploaded only after nothing has changed it
// for the quiet period (settledLocked, sameLookLocked). The clock is the tests' own.

// quietRig is a folder with a clock that moves only when told, and a hook that runs during each upload.
type quietRig struct {
	*rig
	r        *Root
	kind     Kind
	dir      string // where the files are
	clock    time.Time
	uploads  int
	onUpload func()
	onSend   func()            // runs before an upload, after the file's checksum was worked out
	onPart   func()            // runs each time a part of a file has arrived
	spoil    bool              // the cloud receives something else than was sent
	answer   func(*cloud.Item) // changes what the cloud says about a file
	lost     bool              // the cloud has the file, but the MPC doesn't hear of it
	asked    int               // how often the cloud was asked about a file
}

type hookedProvider struct {
	cloud.Provider
	q *quietRig
}

func (h hookedProvider) Upload(ctx context.Context, parentID, name string, f io.ReaderAt, size int64, mtime time.Time, id, etag string, progress func(int64)) (cloud.Item, error) {
	h.q.uploads++
	if h.q.onSend != nil {
		h.q.onSend()
	}
	if h.q.spoil {
		f = spoiled{f}
	}
	part := func(n int64) {
		if h.q.onPart != nil {
			h.q.onPart()
		}
		progress(n)
	}
	it, err := h.Provider.Upload(ctx, parentID, name, f, size, mtime, id, etag, part)
	if err == nil && h.q.answer != nil {
		h.q.answer(&it)
	}
	if err == nil && h.q.lost {
		it, err = cloud.Item{}, cloud.ErrOffline
	}
	if h.q.onUpload != nil {
		h.q.onUpload()
	}
	return it, err
}

func (h hookedProvider) Item(ctx context.Context, id string) (cloud.Item, error) {
	h.q.asked++
	return h.Provider.Item(ctx, id)
}

// spoiled is a file whose first byte arrives wrong.
type spoiled struct{ io.ReaderAt }

func (s spoiled) ReadAt(b []byte, off int64) (int, error) {
	n, err := s.ReaderAt.ReadAt(b, off)
	if off == 0 && n > 0 {
		b[0] ^= 1
	}
	return n, err
}

func newQuietRig(t *testing.T, kind Kind) *quietRig {
	q := &quietRig{rig: newRig(t), kind: kind, clock: time.Now()}
	local := ""
	if kind == KindBackup {
		local = t.TempDir()
	}
	q.use(q.root(kind, "/MPCCloudSync/One/Projects", local))
	return q
}

// use makes r the rig's folder, with the rig's clock and hook.
func (q *quietRig) use(r *Root) {
	q.r, q.dir = r, r.FilesDir()
	r.env.QuietPeriod = 10 * time.Second
	r.env.Now = func() time.Time { return q.clock }
	r.env.Provider = func() (cloud.Provider, error) { return hookedProvider{q.prov, q}, nil }
}

// later moves the clock and does what's due.
func (q *quietRig) later(d time.Duration) {
	q.t.Helper()
	q.clock = q.clock.Add(d)
	if err := q.r.Push(context.Background()); err != nil {
		q.t.Fatal(err)
	}
}

// add writes more to a file the way the MPC does: straight into a Backup Folder, whose scan finds it, and through
// Cloud Sync in a Cloud Sync Folder.
func (q *quietRig) add(name, text string) {
	q.t.Helper()
	if q.kind == KindBackup {
		q.addUnseen(name, text)
		if err := q.r.Scan(); err != nil {
			q.t.Fatal(err)
		}
		return
	}
	h, err := q.r.Create(name, os.O_RDWR)
	if err != nil {
		q.t.Fatal(err)
	}
	end, _ := h.F.Seek(0, io.SeekEnd)
	h.F.WriteAt([]byte(text), end)
	h.Wrote()
	h.Close()
}

// addUnseen writes to a file without Cloud Sync noticing.
func (q *quietRig) addUnseen(name, text string) {
	q.t.Helper()
	f, err := os.OpenFile(filepath.Join(q.dir, name), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		q.t.Fatal(err)
	}
	f.WriteString(text)
	f.Close()
}

// want checks how many uploads there were so far, and what the cloud has ("" for nothing).
func (q *quietRig) want(when, name string, uploads int, text string) {
	q.t.Helper()
	b, _ := q.fg.Get("/MPCCloudSync/One/Projects/" + name)
	if q.uploads != uploads || !bytes.Equal(b, []byte(text)) {
		q.t.Fatalf("%s: %d uploads and %q in the cloud; want %d and %q", when, q.uploads, b, uploads, text)
	}
}

func bothKinds(t *testing.T, f func(t *testing.T, q *quietRig)) {
	for _, k := range []Kind{KindBackup, KindCloudBacked} {
		t.Run(string(k), func(t *testing.T) { f(t, newQuietRig(t, k)) })
	}
}

// A file that's still growing, new or not, isn't uploaded. Once it's quiet, it's uploaded once.
func TestGrowingFileWaits(t *testing.T) {
	bothKinds(t, func(t *testing.T, q *quietRig) {
		q.later(0) // the folder in the cloud is made first
		q.add("take.wav", "a")
		q.later(0)
		q.want("a new file, at once", "take.wav", 0, "")
		for _, more := range []string{"b", "c", "d"} {
			q.later(6 * time.Second)
			q.add("take.wav", more)
			q.later(0)
			q.want("still growing", "take.wav", 0, "")
		}
		q.later(11 * time.Second)
		q.want("quiet", "take.wav", 1, "abcd")
		q.later(time.Minute)
		q.want("nothing more to do", "take.wav", 1, "abcd")

		q.add("take.wav", "e")
		q.later(6 * time.Second)
		q.want("changed again", "take.wav", 1, "abcd")
		q.later(6 * time.Second)
		q.want("quiet again", "take.wav", 2, "abcde")
	})
}

// A file that changes while it uploads is uploaded again, after another quiet period.
func TestChangedDuringUpload(t *testing.T) {
	bothKinds(t, func(t *testing.T, q *quietRig) {
		q.later(0)
		q.add("take.wav", "a")
		q.onUpload = func() { q.onUpload = nil; q.add("take.wav", "b") }
		q.later(11 * time.Second)
		if q.uploads != 1 {
			t.Fatalf("%d uploads right after the change, want 1", q.uploads)
		}
		q.later(6 * time.Second)
		if q.uploads != 1 {
			t.Fatalf("%d uploads 6 seconds after the change, want 1", q.uploads)
		}
		q.later(6 * time.Second)
		q.want("quiet again", "take.wav", 2, "ab")
	})
}

// Cloud Sync doesn't see writes to a Backup Folder as they happen, so it looks at the file again before it uploads.
// The same goes for files just taken in to a Cloud Sync Folder, which a program can still have open.
func TestUnseenWriteWaits(t *testing.T) {
	bothKinds(t, func(t *testing.T, q *quietRig) {
		q.later(0)
		q.addUnseen("take.wav", "a")
		if err := q.r.Adopt(); err != nil {
			t.Fatal(err)
		}
		q.addUnseen("take.wav", "b")
		q.later(11 * time.Second)
		q.want("changed since the scan", "take.wav", 0, "")
		q.addUnseen("take.wav", "c")
		q.later(11 * time.Second)
		q.want("changed again", "take.wav", 0, "")
		q.later(11 * time.Second)
		q.want("quiet", "take.wav", 1, "abc")
	})
}

// One file that keeps changing doesn't hold up the others: scans don't restart the wait of a file that didn't change.
func TestGrowingFileHoldsUpNoOther(t *testing.T) {
	bothKinds(t, func(t *testing.T, q *quietRig) {
		q.later(0)
		q.add("song.xpj", "1")
		q.later(11 * time.Second)
		q.want("first version", "song.xpj", 1, "1")
		q.add("song.xpj", "2")
		q.add("take.wav", "a")
		q.later(6 * time.Second)
		q.add("take.wav", "b")
		q.later(6 * time.Second)
		q.want("the project, while the take is recorded", "song.xpj", 2, "12")
		q.want("the take", "take.wav", 2, "")
	})
}

// Cloud Sync restarts, for example for an update, while a file is still being written.
func TestQuietPeriodAfterRestart(t *testing.T) {
	bothKinds(t, func(t *testing.T, q *quietRig) {
		q.later(0)
		q.add("take.wav", "a")
		if err := q.r.Save(); err != nil {
			t.Fatal(err)
		}
		again, err := Open(q.r.Spec, q.r.env)
		if err != nil {
			t.Fatal(err)
		}
		q.use(again)
		q.later(time.Minute)
		q.want("right after the restart", "take.wav", 0, "")
		q.add("take.wav", "b")
		q.later(6 * time.Second)
		q.want("still growing", "take.wav", 0, "")
		q.later(6 * time.Second)
		q.want("quiet", "take.wav", 1, "ab")
	})
}

// A file dated in the future, from when the MPC's clock was wrong, is uploaded each time it changes, like any other.
func TestFutureDateUploads(t *testing.T) {
	bothKinds(t, func(t *testing.T, q *quietRig) {
		q.later(0)
		q.add("song.xpj", "1")
		future := q.clock.Add(1000 * time.Hour)
		os.Chtimes(filepath.Join(q.dir, "song.xpj"), future, future)
		q.r.Scan()
		q.later(11 * time.Second)
		q.later(11 * time.Second)
		q.want("dated in the future", "song.xpj", 1, "1")
		q.add("song.xpj", "2")
		q.later(11 * time.Second)
		q.want("changed", "song.xpj", 2, "12")
	})
}

// A program can keep a file open for as long as it likes without writing anything: a recording that waits for a trigger,
// or MPC while Cloud Sync's screens pause it. The file is uploaded once it's closed, and not before.
func TestOpenFileWaits(t *testing.T) {
	bothKinds(t, func(t *testing.T, q *quietRig) {
		q.later(0)
		closeIt := q.openAndWrite("take.wav", "a")
		q.later(time.Hour)
		q.want("open for an hour", "take.wav", 0, "")
		if _, ok := q.r.nextDue(); ok {
			t.Fatal("the worker looks again although only closing the file matters")
		}
		closeIt()
		q.later(6 * time.Second)
		q.want("just closed", "take.wav", 0, "")
		if d, ok := q.r.nextDue(); !ok || d != 4*time.Second {
			t.Fatalf("next look in %v (%v), want 4s", d, ok)
		}
		q.later(6 * time.Second)
		q.want("closed", "take.wav", 1, "a")
	})
}

// A file has to stay closed: opening it again to write starts the wait again, even if nothing is written.
func TestReopenedFileWaits(t *testing.T) {
	bothKinds(t, func(t *testing.T, q *quietRig) {
		q.later(0)
		q.openAndWrite("take.wav", "a")()
		q.later(6 * time.Second)
		closeIt := q.openAndWrite("take.wav", "")
		q.later(6 * time.Second)
		q.want("open again", "take.wav", 0, "")
		q.later(time.Hour)
		q.want("still open", "take.wav", 0, "")
		closeIt()
		q.later(6 * time.Second)
		q.want("just closed", "take.wav", 0, "")
		q.later(6 * time.Second)
		q.want("closed", "take.wav", 1, "a")
	})
}

// openAndWrite opens a file for writing the way a program on the MPC does, writes text, and returns what closes it. In a
// Backup Folder, it stands in for what Linux reports; watch_test.go has the real thing.
func (q *quietRig) openAndWrite(name, text string) (closeIt func()) {
	q.t.Helper()
	if q.kind != KindBackup {
		h, err := q.r.Create(name, os.O_RDWR)
		if err != nil {
			q.t.Fatal(err)
		}
		if text != "" {
			h.F.WriteString(text)
			h.Wrote()
		}
		return func() { h.Close() }
	}
	q.r.setWatching(true)
	q.addUnseen(name, text)
	if text != "" {
		q.r.noteWriting(name)
	}
	q.r.Scan()
	q.r.noteOpened(name)
	fi, err := os.Stat(filepath.Join(q.dir, name))
	if err != nil {
		q.t.Fatal(err)
	}
	id, _ := fileID(fi)
	q.r.env.OpenForWriting = func() map[FileID]bool { return map[FileID]bool{id: true} }
	return func() { q.r.env.OpenForWriting = nil; q.r.noteClosed(name) }
}

// A file gets shorter while it's being sent, so the cloud can't have all of it. That's not a problem with the connection.
func TestShorterWhileUploading(t *testing.T) {
	bothKinds(t, func(t *testing.T, q *quietRig) {
		q.prov.Uploads = &cloud.Uploads{File: filepath.Join(t.TempDir(), "uploads.json")}
		q.later(0)
		q.add("take.wav", "a longer take")
		q.onSend = func() {
			q.onSend = nil
			if err := os.Truncate(filepath.Join(q.dir, "take.wav"), 4); err != nil {
				t.Error(err)
			}
		}
		q.later(quiet) // no error
		q.want("while it changed", "take.wav", 1, "")
		q.later(quiet)
		q.later(quiet)
		q.want("quiet again", "take.wav", 2, "a lo")
		q.nothingLeft()
	})
}
