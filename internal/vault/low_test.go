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

// A background download goes to the drive piece by piece, and until a piece is whole, it isn't in the file.
func TestGentleFile(t *testing.T) {
	was := putPiece
	defer func() { putPiece = was }()
	f, err := os.Create(filepath.Join(t.TempDir(), "file"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	next, calls := int64(0), 0
	var fail error
	putPiece = func(g *os.File, b []byte, off int64, hurry <-chan struct{}) error {
		if n := int64(len(b)); g != f || off != next || n == 0 || n > lowio.WritePiece || (off+n)%lowio.WritePiece != 0 {
			t.Errorf("%d bytes at %d; want whole pieces from %d", n, off, next)
		}
		if fi, _ := g.Stat(); fi.Size() != off {
			t.Errorf("%d bytes are in the file before the piece at %d", fi.Size(), off)
		}
		calls++
		if fail != nil {
			return fail
		}
		next = off + int64(len(b))
		return was(g, b, off, hurry)
	}
	content := make([]byte, 300<<10)
	for i := range content {
		content[i] = byte(i >> 8 * 7)
	}
	// it carries on from the 10,000 bytes that were there
	f.Write(content[:10000])
	next = 10000
	g := &gentleFile{f: f, off: next}
	for at := 10000; at < len(content); at += 24 << 10 {
		b := content[at:min(at+24<<10, len(content))]
		if n, err := g.Write(b); n != len(b) || err != nil {
			t.Fatal(n, err)
		}
	}
	if calls != 4 || next != 256<<10 {
		t.Fatalf("%d pieces, up to %d", calls, next)
	}
	if err := g.finish(); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(f.Name()); err != nil || !bytes.Equal(b, content) {
		t.Fatalf("the file has %d bytes (%v), and isn't what was written", len(b), err)
	}

	// what the drive reports isn't lost, and nothing goes in after it
	fail = io.ErrShortWrite
	next = int64(len(content))
	g = &gentleFile{f: f, off: next}
	if _, err := g.Write(content); err != fail {
		t.Fatalf("the drive's error is lost: %v", err)
	}
	calls = 0
	if _, err := g.Write(content); err != fail || calls != 0 {
		t.Fatalf("%d more pieces, %v", calls, err)
	}
	if err := g.finish(); err != fail {
		t.Fatalf("finished with %v", err)
	}
}
