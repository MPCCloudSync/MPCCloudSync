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
}

type hookedProvider struct {
	cloud.Provider
	q *quietRig
}

func (h hookedProvider) Upload(ctx context.Context, parentID, name string, f io.ReaderAt, size int64, mtime time.Time, id, etag string, progress func(int64)) (cloud.Item, error) {
	h.q.uploads++
	it, err := h.Provider.Upload(ctx, parentID, name, f, size, mtime, id, etag, progress)
	if h.q.onUpload != nil {
		h.q.onUpload()
	}
	return it, err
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
	r.env.QuietPeriod = 3 * time.Second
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
			q.later(2 * time.Second)
			q.add("take.wav", more)
			q.later(0)
			q.want("still growing", "take.wav", 0, "")
		}
		q.later(4 * time.Second)
		q.want("quiet", "take.wav", 1, "abcd")
		q.later(time.Minute)
		q.want("nothing more to do", "take.wav", 1, "abcd")

		q.add("take.wav", "e")
		q.later(2 * time.Second)
		q.want("changed again", "take.wav", 1, "abcd")
		q.later(2 * time.Second)
		q.want("quiet again", "take.wav", 2, "abcde")
	})
}

// A file that changes while it uploads is uploaded again, after another quiet period.
func TestChangedDuringUpload(t *testing.T) {
	bothKinds(t, func(t *testing.T, q *quietRig) {
		q.later(0)
		q.add("take.wav", "a")
		q.onUpload = func() { q.onUpload = nil; q.add("take.wav", "b") }
		q.later(4 * time.Second)
		if q.uploads != 1 {
			t.Fatalf("%d uploads right after the change, want 1", q.uploads)
		}
		q.later(2 * time.Second)
		if q.uploads != 1 {
			t.Fatalf("%d uploads 2 seconds after the change, want 1", q.uploads)
		}
		q.later(2 * time.Second)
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
		q.later(4 * time.Second)
		q.want("changed since the scan", "take.wav", 0, "")
		q.addUnseen("take.wav", "c")
		q.later(4 * time.Second)
		q.want("changed again", "take.wav", 0, "")
		q.later(4 * time.Second)
		q.want("quiet", "take.wav", 1, "abc")
	})
}

// One file that keeps changing doesn't hold up the others: scans don't restart the wait of a file that didn't change.
func TestGrowingFileHoldsUpNoOther(t *testing.T) {
	bothKinds(t, func(t *testing.T, q *quietRig) {
		q.later(0)
		q.add("song.xpj", "1")
		q.later(4 * time.Second)
		q.want("first version", "song.xpj", 1, "1")
		q.add("song.xpj", "2")
		q.add("take.wav", "a")
		q.later(2 * time.Second)
		q.add("take.wav", "b")
		q.later(2 * time.Second)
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
		q.later(2 * time.Second)
		q.want("still growing", "take.wav", 0, "")
		q.later(2 * time.Second)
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
		q.later(4 * time.Second)
		q.later(4 * time.Second)
		q.want("dated in the future", "song.xpj", 1, "1")
		q.add("song.xpj", "2")
		q.later(4 * time.Second)
		q.want("changed", "song.xpj", 2, "12")
	})
}
