package vault

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"mpccloudsync.com/cloudsync/internal/cloud"
)

const quiet = 11 * time.Second // a little more than the quiet period

// The cloud received something else than was sent. The file is uploaded again, to the same place.
func TestWrongChecksumOnce(t *testing.T) {
	bothKinds(t, func(t *testing.T, q *quietRig) {
		q.later(0)
		q.add("take.wav", "abc")
		q.spoil = true
		q.later(quiet)
		q.want("spoiled", "take.wav", 1, "`bc")
		if st := q.r.Status(); st.Pending != 1 || st.Problems != 0 {
			t.Fatalf("after the first try: %+v", st)
		}
		if n := q.r.FreeUp(true); n != 0 || readFile(t, filepath.Join(q.dir, "take.wav")) != "abc" {
			t.Fatal("the only good copy was freed up")
		}
		q.spoil = false
		q.later(quiet)
		q.want("again", "take.wav", 2, "abc")
		if l := remoteList(q.fg, "/MPCCloudSync/One/Projects"); len(l) != 1 {
			t.Fatalf("the cloud has %q", l)
		}
		if st := q.r.Status(); st.Pending != 0 || st.Problems != 0 || st.Conflicts != 0 {
			t.Fatalf("in the end: %+v", st)
		}
	})
}

// It's wrong every time: a problem to show, and never a file to free up. Sync now tries again.
func TestWrongChecksumAlways(t *testing.T) {
	bothKinds(t, func(t *testing.T, q *quietRig) {
		q.later(0)
		q.add("take.wav", "abc")
		q.spoil = true
		for i := 0; i < 6; i++ {
			q.later(quiet)
		}
		if q.uploads != 3 {
			t.Fatalf("%d uploads, want 3", q.uploads)
		}
		pf := q.r.ProblemFiles(10, false)
		if len(pf) != 1 || pf[0].Path != "take.wav" || pf[0].Why != "The copy in the cloud doesn't match the file on the MPC." {
			t.Fatalf("problems: %+v", pf)
		}
		if n := q.r.FreeUp(true); n != 0 || readFile(t, filepath.Join(q.dir, "take.wav")) != "abc" {
			t.Fatal("the only good copy was freed up")
		}
		q.spoil = false
		if q.r.RetryProblems() != 1 {
			t.Fatal("not tried again")
		}
		q.later(quiet)
		q.want("tried again", "take.wav", 4, "abc")
		if st := q.r.Status(); st.Pending != 0 || st.Problems != 0 {
			t.Fatalf("in the end: %+v", st)
		}
	})
}

// The file gets other content while it's uploaded, with the same size and date, and nothing reports it. Only the
// checksum shows it. That isn't a failure.
func TestChangedUnseenDuringUpload(t *testing.T) {
	bothKinds(t, func(t *testing.T, q *quietRig) {
		q.later(0)
		q.add("take.wav", "abc")
		f := filepath.Join(q.dir, "take.wav")
		q.onSend = func() {
			q.onSend = nil
			fi, err := os.Stat(f)
			if err != nil {
				t.Fatal(err)
			}
			os.WriteFile(f, []byte("xyz"), 0o644)
			os.Chtimes(f, fi.ModTime(), fi.ModTime())
		}
		q.later(quiet)
		q.want("sent as it was then", "take.wav", 1, "xyz")
		if st := q.r.Status(); st.Pending != 1 {
			t.Fatalf("it counts as uploaded: %+v", st)
		}
		if len(q.r.fails) != 0 {
			t.Fatal("it counts as a failure")
		}
		q.later(quiet)
		q.want("compared again", "take.wav", 1, "xyz")
		if st := q.r.Status(); st.Pending != 0 || st.Problems != 0 {
			t.Fatalf("in the end: %+v", st)
		}
	})
}

// The cloud doesn't say what the checksum is. It's asked once more.
func TestNoChecksum(t *testing.T) {
	bothKinds(t, func(t *testing.T, q *quietRig) {
		q.later(0)
		q.add("take.wav", "abc")
		q.answer = func(it *cloud.Item) { it.Hash = "" }
		q.later(quiet)
		q.want("asked again", "take.wav", 1, "abc")
		if q.asked != 1 {
			t.Fatalf("the cloud was asked %d times, want 1", q.asked)
		}
		if st := q.r.Status(); st.Pending != 0 {
			t.Fatalf("not uploaded: %+v", st)
		}
		if n := q.r.FreeUp(true); q.kind != KindBackup && n != 3 {
			t.Fatalf("freed up %d bytes, want 3", n)
		}
	})
}

// And if there's still no checksum, the file counts as uploaded, but it isn't freed up.
func TestNoChecksumAtAll(t *testing.T) {
	q := newQuietRig(t, KindCloudBacked)
	q.later(0)
	q.add("take.wav", "abc")
	q.answer = func(it *cloud.Item) { it.Hash, it.ETag = "", "another" } // so what it's told next is about another version
	q.spoil = true
	q.later(quiet)
	if st := q.r.Status(); q.uploads != 1 || st.Pending != 0 {
		t.Fatalf("%d uploads, %+v", q.uploads, st)
	}
	if n := q.r.FreeUp(true); n != 0 || readFile(t, filepath.Join(q.dir, "take.wav")) != "abc" {
		t.Fatal("a file that wasn't confirmed was freed up")
	}
}

// The MPC's version goes beside the cloud's in a Backup Folder. That copy is checked too, and there's only ever one.
func TestWrongChecksumBeside(t *testing.T) {
	q := newQuietRig(t, KindBackup)
	q.later(0)
	q.add("song.xpj", "v1")
	q.later(quiet)
	q.fg.Put("/MPCCloudSync/One/Projects/song.xpj", []byte("edited in the cloud"))
	q.add("song.xpj", ", v2")
	q.spoil = true
	q.later(quiet)
	if st := q.r.Status(); st.Pending != 1 {
		t.Fatalf("a wrong copy counts as uploaded: %+v", st)
	}
	q.spoil = false
	q.later(quiet)
	l := remoteList(q.fg, "/MPCCloudSync/One/Projects")
	if len(l) != 2 {
		t.Fatalf("the cloud has %q, want the two versions", l)
	}
	for _, name := range l {
		b, _ := q.fg.Get("/MPCCloudSync/One/Projects/" + name)
		want := "v1, v2"
		if name == "song.xpj" {
			want = "edited in the cloud"
		}
		if string(b) != want {
			t.Fatalf("%s: %q, want %q", name, b, want)
		}
	}
	if st := q.r.Status(); st.Pending != 0 || st.Problems != 0 {
		t.Fatalf("in the end: %+v", st)
	}
}

// Nothing is freed up on its own while that's turned off, and a file that isn't what was uploaded never is.
func TestFreeUpOnlyWhatsConfirmed(t *testing.T) {
	q := newQuietRig(t, KindCloudBacked)
	q.later(0)
	q.add("take.wav", "abc")
	q.later(quiet)
	f := filepath.Join(q.dir, "take.wav")
	q.r.UpdateSpec(func(s *Spec) { s.FreeUpDays = -1 })
	q.clock = q.clock.Add(1000 * 24 * time.Hour)
	if n := q.r.FreeUp(false); n != 0 {
		t.Fatal("freed up while it's turned off")
	}
	q.r.UpdateSpec(func(s *Spec) { s.FreeUpDays = 30 })
	if err := os.WriteFile(f, []byte("changed"), 0o644); err != nil {
		t.Fatal(err)
	}
	if n := q.r.FreeUp(false); n != 0 || readFile(t, f) != "changed" {
		t.Fatal("a file that changed since its upload was freed up")
	}
	q.later(quiet)
	q.want("the change", "take.wav", 2, "changed")
	if n := q.r.FreeUp(false); n != 7 {
		t.Fatalf("freed up %d bytes, want 7", n)
	}
	if _, err := os.Stat(f); err == nil {
		t.Fatal("still on the MPC")
	}
}
