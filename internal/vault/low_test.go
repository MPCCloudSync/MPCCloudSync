package vault

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mpccloudsync.com/cloudsync/internal/cloud"
	"mpccloudsync.com/cloudsync/internal/lowio"
)

// The rig uploads in tiny parts, so a "large" file has 1,600 bytes in these tests.
func smallLowSize(t *testing.T) {
	was := lowSize
	lowSize = 1600
	t.Cleanup(func() { lowSize = was })
}

// Large files get their checksum at low priority before they upload, and never while the lock is held.
func TestLargeChecksumsAreLow(t *testing.T) {
	smallLowSize(t)
	bothKinds(t, func(t *testing.T, q *quietRig) {
		q.later(0)
		var low []string
		var fail error
		q.r.env.HashLow = func(ctx context.Context, f *os.File) (string, error) {
			if !q.r.mu.TryLock() {
				t.Error("the lock is held")
			} else {
				q.r.mu.Unlock()
			}
			low = append(low, filepath.Base(f.Name()))
			if fail != nil {
				f.Seek(100, 0)
				return "", fail
			}
			return q.r.hashOf(f)
		}
		big := string(bytes.Repeat([]byte("0123456789abcdef"), 100))
		q.add("small.wav", "abc")
		q.later(quiet) // one at a time: the rig counts uploads
		q.want("small", "small.wav", 1, "abc")
		q.add("big.wav", big)
		q.later(quiet)
		q.want("large", "big.wav", 2, big)
		if len(low) != 1 || low[0] != "big.wav" {
			t.Fatalf("at low priority: %q", low)
		}
		fail = errors.New("the other program ended") // so it's worked out here
		q.add("big.wav", "more")
		q.later(quiet)
		q.want("without the other program", "big.wav", 3, big+"more")
		if st := q.r.Status(); len(low) != 2 || st.Pending != 0 || st.Problems != 0 {
			t.Fatalf("%q, %+v", low, st)
		}
	})
}

// A download that MPC waits for is checked at normal priority, and one in the background isn't.
func TestDownloadChecksumPriority(t *testing.T) {
	smallLowSize(t)
	q := newQuietRig(t, KindCloudBacked)
	q.later(0)
	big := string(bytes.Repeat([]byte("0123456789abcdef"), 100))
	q.add("big.wav", big)
	q.later(quiet)
	low := 0
	q.r.env.HashLow = func(ctx context.Context, f *os.File) (string, error) {
		low++
		return q.r.hashOf(f)
	}
	for i, hurry := range []bool{true, false} {
		q.clock = q.clock.Add(time.Hour)
		if q.r.FreeUp(true) == 0 {
			t.Fatal("nothing was freed up")
		}
		if err := q.r.fetch(context.Background(), "big.wav", hurry); err != nil {
			t.Fatal(err)
		}
		if low != i || readFile(t, filepath.Join(q.dir, "big.wav")) != big {
			t.Fatalf("hurry %v: %d at low priority", hurry, low)
		}
	}
}

func TestHurryStartsHalfway(t *testing.T) {
	h := cloud.NewHurry(false)
	ctx := cloud.WithHurry(context.Background(), h)
	if cloud.HurryOf(ctx).Is() || cloud.HurryOf(context.Background()).Is() {
		t.Fatal("too early")
	}
	h.Start()
	h.Start()
	if !cloud.HurryOf(ctx).Is() {
		t.Fatal("not started")
	}
}

// A background download goes to the drive piece by piece. Once MPC waits for it, it doesn't wait for the drive anymore, and
// what the drive reports isn't lost.
func TestGentleFile(t *testing.T) {
	was := flush
	defer func() { flush = was }()
	f, err := os.Create(filepath.Join(t.TempDir(), "file"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	next, calls := int64(0), 0
	var fail error
	flush = func(g *os.File, off, n int64) error {
		if g != f || off != next || n <= 0 || (off+n)%lowio.WritePiece != 0 {
			t.Errorf("flush %d bytes from %d; want whole pieces from %d", n, off, next)
		}
		calls++
		next = off + n
		if fail == nil {
			return was(g, off, n)
		}
		return fail
	}
	h := cloud.NewHurry(false)
	g := &gentleFile{f: f, hurry: h}
	b := make([]byte, 24<<10)
	for range 12 { // 288 KB: 64 KB four times, and 32 KB that wait
		if n, err := g.Write(b); n != len(b) || err != nil {
			t.Fatal(n, err)
		}
	}
	if calls != 4 || next != 256<<10 {
		t.Fatalf("%d flushes, up to %d", calls, next)
	}
	fail = io.ErrShortWrite
	g.Write(b)
	if _, err := g.Write(b); err != fail {
		t.Fatalf("the drive's error is lost: %v", err)
	}
	h.Start()
	for range 12 {
		if _, err := g.Write(b); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 5 {
		t.Fatalf("%d flushes after MPC opened the file", calls-5)
	}
}
