package vault

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A folder that starts syncing while the cloud already has it (after a reinstall, say): the cloud's list can arrive
// before the MPC's files are taken in. The files on the MPC must still be seen. The same content is one file, and with
// different content both versions are kept: opening the file must never download the cloud's over the MPC's.
func TestFilesOnTheMPCAreNeverOverwritten(t *testing.T) {
	ctx := context.Background()
	const remote = "/MPCCloudSync/Live III/Projects"
	setup := func(t *testing.T) (*rig, *Root) {
		g := newRig(t)
		g.fg.Put(remote+"/Same.xpj", []byte("same"))
		g.fg.Put(remote+"/Song/Song.xpj", []byte("the cloud's"))
		r := g.root(KindCloudBacked, remote, "")
		os.MkdirAll(filepath.Join(r.FilesDir(), "Song"), 0o755)
		os.WriteFile(filepath.Join(r.FilesDir(), "Same.xpj"), []byte("same"), 0o644)
		os.WriteFile(filepath.Join(r.FilesDir(), "Song", "Song.xpj"), []byte("the MPC's, newer"), 0o644)
		if err := r.Relist(ctx); err != nil { // the cloud's list comes first
			t.Fatal(err)
		}
		return g, r
	}
	check := func(t *testing.T, g *rig, r *Root) {
		t.Helper()
		if e := r.ix.get("Same.xpj"); e == nil || !e.Local || e.Dirty || e.RID == "" {
			t.Errorf("the same file isn't seen as on the MPC: %+v", e)
		}
		for _, p := range r.CloudOnlyPaths() {
			if p == "Same.xpj" {
				t.Error("a file on the MPC is listed as in the cloud only")
			}
		}
		// opening it brings the cloud's version, beside the MPC's
		if err := r.Fetch(ctx, "Song/Song.xpj"); err != nil {
			t.Fatal(err)
		}
		if got := readFile(t, filepath.Join(r.FilesDir(), "Song", "Song.xpj")); got != "the cloud's" {
			t.Errorf("Song.xpj: %q", got)
		}
		g.sync(r)
		var kept string
		for _, p := range remoteList(g.fg, remote+"/Song") {
			if strings.Contains(p, "MPC conflict") {
				kept = p
			}
		}
		if kept == "" {
			t.Fatalf("the MPC's version is lost: the cloud has %q", remoteList(g.fg, remote+"/Song"))
		}
		if got := readFile(t, filepath.Join(r.FilesDir(), "Song", kept)); got != "the MPC's, newer" {
			t.Errorf("%s on the MPC: %q", kept, got)
		}
		if b, _ := g.fg.Get(remote + "/Song/" + kept); string(b) != "the MPC's, newer" {
			t.Errorf("%s in the cloud: %q", kept, b)
		}
	}
	t.Run("a folder that starts syncing", func(t *testing.T) {
		g, r := setup(t)
		if err := r.Adopt(); err != nil {
			t.Fatal(err)
		}
		check(t, g, r)
	})
	// an index that missed them, saved by an earlier version
	t.Run("at the next start", func(t *testing.T) {
		g, r := setup(t)
		if n := r.ClaimUnseen(); n != 2 {
			t.Errorf("%d files seen, want 2", n)
		}
		check(t, g, r)
	})
}

// The last safeguards, for a file on the MPC that the index doesn't know about whatever the reason: a download doesn't
// replace it, and a file deleted in the cloud doesn't take it along.
func TestUnknownFilesOnTheMPCAreKept(t *testing.T) {
	ctx := context.Background()
	const remote = "/MPCCloudSync/Live III/Projects"
	g := newRig(t)
	g.fg.Put(remote+"/A.xpj", []byte("cloud A"))
	g.fg.Put(remote+"/B.xpj", []byte("cloud B"))
	r := g.root(KindCloudBacked, remote, "")
	if err := r.Relist(ctx); err != nil {
		t.Fatal(err)
	}
	g.sync(r)
	os.WriteFile(filepath.Join(r.FilesDir(), "A.xpj"), []byte("my A"), 0o644)
	os.WriteFile(filepath.Join(r.FilesDir(), "B.xpj"), []byte("my B"), 0o644)

	if err := r.Fetch(ctx, "A.xpj"); err != nil {
		t.Fatal(err)
	}
	g.fg.Remove(remote + "/B.xpj")
	g.sync(r)
	have := map[string]bool{}
	for _, p := range remoteList(g.fg, remote) {
		b, _ := g.fg.Get(remote + "/" + p)
		have[string(b)] = true
		if got := readFile(t, filepath.Join(r.FilesDir(), p)); got != string(b) {
			t.Errorf("%s: %q on the MPC, %q in the cloud", p, got, b)
		}
	}
	for _, want := range []string{"cloud A", "my A", "my B"} {
		if !have[want] {
			t.Errorf("%q is gone: %q", want, remoteList(g.fg, remote))
		}
	}
}

// A conflict copy's name fits in a file name's 255 bytes, however long the file's own name is.
func TestConflictCopyOfAVeryLongName(t *testing.T) {
	g := newRig(t)
	r := g.root(KindCloudBacked, "/X", "")
	for _, stem := range []string{strings.Repeat("a", 250), strings.Repeat("é", 120), "short"} {
		n := r.conflictName(stem + ".wav")
		if len(n) > 255 || !strings.HasSuffix(n, ".wav") || !strings.Contains(n, " (MPC conflict ") || strings.ContainsRune(n, '�') {
			t.Errorf("%d bytes: %q", len(n), n)
		}
	}
}
