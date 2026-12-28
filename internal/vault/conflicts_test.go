package vault

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const confRemote = "/MPCCloudSync/Live III/Projects"

// conflicted is a folder where Song.xpj was changed on the MPC and in the cloud, and the MPC's copy.
func conflicted(t *testing.T) (*rig, *Root, string) {
	t.Helper()
	g := newRig(t)
	g.fg.Put(confRemote+"/Song.xpj", []byte("the cloud's"))
	r := g.root(KindCloudBacked, confRemote, "")
	song := filepath.Join(r.FilesDir(), "Song.xpj")
	os.WriteFile(song, []byte("the MPC's, newer"), 0o644)
	saved := time.Now().Add(-3 * time.Hour)
	os.Chtimes(song, saved, saved)
	if err := r.Adopt(); err != nil {
		t.Fatal(err)
	}
	if err := r.Relist(context.Background()); err != nil {
		t.Fatal(err)
	}
	cs := r.Conflicts("OneDrive")
	if len(cs) != 1 || cs[0].Path != "Song.xpj" || r.Status().Conflicts != 1 {
		t.Fatalf("conflicts: %+v", cs)
	}
	return g, r, cs[0].Copy
}

// check: the folder holds these files, the same on the MPC and in the cloud, and nothing is left to do or resolve.
func (g *rig) check(r *Root, want map[string]string) {
	g.t.Helper()
	g.sync(r)
	g.sync(r)
	if got := remoteList(g.fg, confRemote); len(got) != len(want) {
		g.t.Errorf("the cloud has %q, want %q", got, want)
	}
	for p, text := range want {
		if err := r.Fetch(context.Background(), p); err != nil {
			g.t.Fatal(p, err)
		}
		if got := readFile(g.t, filepath.Join(r.FilesDir(), p)); got != text {
			g.t.Errorf("%s on the MPC: %q, want %q", p, got, text)
		}
		if b, _ := g.fg.Get(confRemote + "/" + p); string(b) != text {
			g.t.Errorf("%s in the cloud: %q, want %q", p, b, text)
		}
	}
	if st := r.Status(); st.Pending != 0 || st.Conflicts != 0 || st.Problems != 0 {
		g.t.Errorf("status: %+v", st)
	}
}

func TestResolveConflict(t *testing.T) {
	for _, uploaded := range []bool{false, true} { // the MPC's copy is in the cloud already, or not yet
		for _, useMPC := range []bool{true, false} {
			for _, onMPC := range []bool{false, true} { // the cloud's version is on the MPC, or in the cloud only
				g, r, cp := conflicted(t)
				if uploaded {
					g.sync(r)
				}
				if onMPC {
					if err := r.Fetch(context.Background(), "Song.xpj"); err != nil {
						t.Fatal(err)
					}
				}
				before := puts(g.fg)
				dates := r.Conflicts("OneDrive")[0]
				becomes := r.Conflicts("OneDrive")[0].IfCloud
				if useMPC {
					becomes = r.Conflicts("OneDrive")[0].IfMPC
				}
				other, err := r.Resolve(cp, useMPC, "OneDrive")
				if err != nil {
					t.Fatal(err)
				}
				if other != becomes {
					t.Errorf("it became %q, but the screen said %q", other, becomes)
				}
				want := map[string]string{"Song.xpj": "the MPC's, newer", other: "the cloud's"}
				tag := "Song (OneDrive "
				if !useMPC {
					want = map[string]string{"Song.xpj": "the cloud's", other: "the MPC's, newer"}
					tag = "Song (MPC "
				}
				if !strings.HasPrefix(other, tag) || strings.Contains(other, "conflict") {
					t.Errorf("the other version's name: %q", other)
				}
				g.check(r, want)
				// a new name isn't a new version: both keep their dates
				mine, theirs := "Song.xpj", other
				if !useMPC {
					mine, theirs = other, "Song.xpj"
				}
				if a, b := r.ix.get(mine).MTime, r.ix.get(theirs).MTime; a.Sub(dates.MPCTime).Abs() > 2*time.Second || !b.Equal(dates.CloudTime) {
					t.Errorf("the dates changed: %v and %v, were %v and %v", a, b, dates.MPCTime, dates.CloudTime)
				}
				if n := puts(g.fg) - before; uploaded && n != 0 {
					t.Errorf("%d uploads to rename two files", n)
				}
				if _, err := r.Resolve(cp, useMPC, "OneDrive"); err != ErrNoConflict {
					t.Errorf("a second time: %v", err)
				}
			}
		}
	}
}

// Without internet, the names change on the MPC at once. The cloud follows later, also after a restart in between.
func TestResolveOfflineThenRestart(t *testing.T) {
	g, r, cp := conflicted(t)
	g.sync(r)
	other, err := r.Resolve(cp, true, "OneDrive")
	if err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, filepath.Join(r.FilesDir(), "Song.xpj")); got != "the MPC's, newer" {
		t.Errorf("Song.xpj before syncing: %q", got)
	}
	r = g.reopen(r)
	r.ClaimUnseen()
	if err := r.Relist(context.Background()); err != nil { // the cloud still has the old names
		t.Fatal(err)
	}
	g.check(r, map[string]string{"Song.xpj": "the MPC's, newer", other: "the cloud's"})
}

// The cloud's version changes again, on a computer, before the new names reach the cloud. Nothing is lost.
func TestResolveWhileTheCloudChanges(t *testing.T) {
	g, r, cp := conflicted(t)
	g.sync(r)
	other, err := r.Resolve(cp, true, "OneDrive")
	if err != nil {
		t.Fatal(err)
	}
	g.fg.Put(confRemote+"/Song.xpj", []byte("changed again"))
	g.check(r, map[string]string{"Song.xpj": "the MPC's, newer", other: "changed again"})
}

// The MPC's name is still taken in the cloud while the other file can't be renamed there: the MPC's waits.
func TestResolveOrder(t *testing.T) {
	g, r, cp := conflicted(t)
	g.sync(r)
	if _, err := r.Resolve(cp, true, "OneDrive"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond)
	j, ok := r.nextJob(false, false)
	if !ok || j.kind != "move" || j.path == "Song.xpj" {
		t.Fatalf("first: %+v", j)
	}
	if j2, ok := r.nextJob(false, false); ok {
		t.Errorf("%s %s didn't wait", j2.kind, j2.path)
	}
}

// Several files, one of them with two copies from the MPC: the newest is used, and every version is kept.
func TestResolveAll(t *testing.T) {
	for _, useMPC := range []bool{true, false} {
		g := newRig(t)
		r := g.root(KindCloudBacked, confRemote, "")
		at := time.Date(2026, 12, 20, 12, 0, 0, 0, time.Local)
		for p, text := range map[string]string{
			"A.xpj": "cloud A", "A (MPC conflict 2026-12-20 1200).xpj": "old A", "A (MPC conflict 2026-12-21 1200).xpj": "new A",
			"B.wav": "cloud B", "B (MPC conflict 2026-12-20 1200 2).wav": "my B",
			"C (MPC conflict 2026-12-20 1200).wav": "no C beside it",
		} {
			f := filepath.Join(r.FilesDir(), p)
			os.WriteFile(f, []byte(text), 0o644)
			mt := at
			if text == "new A" {
				mt = at.Add(24 * time.Hour)
			}
			os.Chtimes(f, mt, mt)
		}
		if err := r.Adopt(); err != nil {
			t.Fatal(err)
		}
		if err := r.Relist(context.Background()); err != nil {
			t.Fatal(err)
		}
		g.sync(r)
		if n := r.Status().Conflicts; n != 3 {
			t.Fatalf("%d conflicts, want 3", n)
		}
		if n, err := r.ResolveAll(useMPC, "Google Drive"); n != 3 || err != nil {
			t.Fatal(n, err)
		}
		g.sync(r)
		g.sync(r)
		a, b := "cloud A", "cloud B"
		if useMPC {
			a, b = "new A", "my B"
		}
		have := map[string]bool{}
		for _, p := range remoteList(g.fg, confRemote) {
			c, _ := g.fg.Get(confRemote + "/" + p)
			have[string(c)] = true
			if got := readFile(t, filepath.Join(r.FilesDir(), p)); got != string(c) {
				t.Errorf("%s: %q on the MPC, %q in the cloud", p, got, c)
			}
			if p == "A.xpj" && string(c) != a || p == "B.wav" && string(c) != b {
				t.Errorf("%s is %q", p, c)
			}
		}
		if len(have) != 6 || r.Status().Conflicts != 0 || r.Status().Pending != 0 {
			t.Errorf("have %v, status %+v", have, r.Status())
		}
	}
}

// A file on the drive that the index doesn't know about is never renamed along or replaced.
func TestResolveLeavesUnknownFilesAlone(t *testing.T) {
	g, r, cp := conflicted(t)
	g.sync(r)
	os.WriteFile(filepath.Join(r.FilesDir(), "Song.xpj"), []byte("unknown"), 0o644)
	if _, err := r.Resolve(cp, true, "OneDrive"); err != ErrBusy {
		t.Fatal(err)
	}
	if got := readFile(t, filepath.Join(r.FilesDir(), "Song.xpj")); got != "unknown" {
		t.Errorf("Song.xpj: %q", got)
	}
}

func TestResolveAVeryLongName(t *testing.T) {
	g := newRig(t)
	long := strings.Repeat("a", 240) + ".wav"
	g.fg.Put(confRemote+"/"+long, []byte("the cloud's"))
	r := g.root(KindCloudBacked, confRemote, "")
	os.WriteFile(filepath.Join(r.FilesDir(), long), []byte("the MPC's, newer"), 0o644)
	r.Adopt()
	if err := r.Relist(context.Background()); err != nil {
		t.Fatal(err)
	}
	cs := r.Conflicts("OneDrive")
	if len(cs) != 1 || cs[0].Path != long {
		t.Fatalf("%+v", cs)
	}
	other, err := r.Resolve(cs[0].Copy, true, "OneDrive")
	if err != nil {
		t.Fatal(err)
	}
	g.check(r, map[string]string{long: "the MPC's, newer", other: "the cloud's"})
}

// MPC sees the chosen version under the file's name, through the mounted folder, within seconds.
func TestResolveThroughFUSE(t *testing.T) {
	needFUSE(t)
	_, r, cp := conflicted(t)
	mnt := mount(t, r)
	if got := readFile(t, filepath.Join(mnt, "Song.xpj")); got != "the cloud's" {
		t.Fatalf("before: %q", got)
	}
	readFile(t, filepath.Join(mnt, cp))
	other, err := r.Resolve(cp, true, "OneDrive")
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(1500 * time.Millisecond) // the kernel remembers names for a second
	if got := readFile(t, filepath.Join(mnt, "Song.xpj")); got != "the MPC's, newer" {
		t.Errorf("Song.xpj: %q", got)
	}
	if got := readFile(t, filepath.Join(mnt, other)); got != "the cloud's" {
		t.Errorf("%s: %q", other, got)
	}
	if _, err := os.Stat(filepath.Join(mnt, cp)); err == nil {
		t.Errorf("%s is still there", cp)
	}
}
