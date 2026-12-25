package vault

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// oneEntryEach fails when two names in the list stand for one file in the cloud: deleting one would delete the other's.
func oneEntryEach(t *testing.T, r *Root) {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	seen := map[string]string{}
	for p, e := range r.ix.Entries {
		if e.RID == "" {
			continue
		}
		if q, ok := seen[e.RID]; ok {
			t.Errorf("%q and %q are the same file in the cloud", p, q)
		}
		seen[e.RID] = p
	}
}

func adopted(t *testing.T, g *rig, kind Kind, files map[string]string) *Root {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "Projects")
	os.MkdirAll(dir, 0o755)
	local := ""
	if kind == KindBackup {
		local = dir
	}
	r := g.root(kind, confRemote, local)
	for p, text := range files {
		f := filepath.Join(r.FilesDir(), p)
		os.MkdirAll(filepath.Dir(f), 0o755)
		os.WriteFile(f, []byte(text), 0o644)
	}
	if kind == KindBackup {
		r.Scan()
	} else if err := r.Adopt(); err != nil {
		t.Fatal(err)
	}
	if err := r.Relist(context.Background()); err != nil {
		t.Fatal(err)
	}
	g.sync(r)
	return r
}

// change saves a file on the MPC, as if from the Browser.
func (g *rig) change(r *Root, p, text string) {
	f := filepath.Join(r.FilesDir(), p)
	os.WriteFile(f, []byte(text), 0o644)
	if r.Spec.Kind == KindBackup {
		when := time.Now().Add(-time.Minute)
		os.Chtimes(f, when, when)
		r.Scan()
	} else {
		r.mu.Lock()
		e := r.ix.get(p)
		e.Dirty = true
		r.wroteLocked(e)
		r.noteLocalStat(p, e)
		r.mu.Unlock()
	}
	time.Sleep(5 * time.Millisecond)
}

// A file is changed on the MPC. In the cloud it's deleted, and another synced file is renamed to its name. The upload
// runs before the change feed says so, and finds a file it already knows under another name.
func TestRenamedInTheCloudBeforeAnUpload(t *testing.T) {
	for _, kind := range []Kind{KindCloudBacked, KindBackup} {
		t.Run(string(kind), func(t *testing.T) {
			g := newRig(t)
			r := adopted(t, g, kind, map[string]string{"Bass.wav": "bass", "Old bass.wav": "old bass"})
			g.change(r, "Bass.wav", "bass, changed")
			g.fg.Remove(confRemote + "/Bass.wav")
			g.fg.Rename(confRemote+"/Old bass.wav", confRemote+"/Bass.wav")
			for i := 0; i < 3; i++ { // no change feed yet
				if err := r.Push(context.Background()); err != nil {
					t.Fatal(err)
				}
				oneEntryEach(t, r)
			}
			g.sync(r)
			g.sync(r)
			oneEntryEach(t, r)
			texts := map[string]int{}
			for _, p := range remoteList(g.fg, confRemote) {
				b, _ := g.fg.Get(confRemote + "/" + p)
				texts[string(b)]++
			}
			if texts["bass, changed"] != 1 || texts["old bass"] < 1 {
				t.Errorf("in the cloud: %v", texts)
			}
			if b, _ := g.fg.Get(confRemote + "/Bass.wav"); string(b) != "old bass" {
				t.Errorf("the cloud's Bass.wav was replaced: %q", b)
			}
			if st := r.Status(); st.Pending != 0 || st.Problems != 0 {
				t.Errorf("status: %+v", st)
			}
			if kind == KindBackup {
				if readFile(t, filepath.Join(r.FilesDir(), "Bass.wav")) != "bass, changed" || readFile(t, filepath.Join(r.FilesDir(), "Old bass.wav")) != "old bass" {
					t.Error("a backup changed the MPC's files")
				}
			}
		})
	}
}

// The same with folders: one is renamed in the cloud to the name of a new folder on the MPC.
func TestFolderRenamedInTheCloudBeforeMkdir(t *testing.T) {
	for _, kind := range []Kind{KindCloudBacked, KindBackup} {
		t.Run(string(kind), func(t *testing.T) {
			g := newRig(t)
			r := adopted(t, g, kind, map[string]string{"Old kit/kick.wav": "kick"})
			g.fg.Rename(confRemote+"/Old kit", confRemote+"/Kit")
			os.MkdirAll(filepath.Join(r.FilesDir(), "Kit"), 0o755)
			os.WriteFile(filepath.Join(r.FilesDir(), "Kit", "snare.wav"), []byte("snare"), 0o644)
			if kind == KindBackup {
				r.Scan()
			} else {
				r.Adopt()
			}
			for i := 0; i < 3; i++ {
				time.Sleep(5 * time.Millisecond)
				if err := r.Push(context.Background()); err != nil {
					t.Fatal(err)
				}
				oneEntryEach(t, r)
			}
			g.sync(r)
			g.sync(r)
			oneEntryEach(t, r)
			texts := map[string]int{}
			for _, p := range remoteList(g.fg, confRemote) {
				b, _ := g.fg.Get(confRemote + "/" + p)
				texts[string(b)]++
			}
			if texts["kick"] < 1 || texts["snare"] != 1 {
				t.Errorf("in the cloud: %v", texts)
			}
		})
	}
}

// A list saved by 1.4.5 or earlier can have the mistake already. It's put right at the start, and nothing is lost.
func TestListWithOneFileTwiceIsRepaired(t *testing.T) {
	g := newRig(t)
	r := adopted(t, g, KindCloudBacked, map[string]string{"Bass.wav": "bass", "Kick.wav": "kick"})
	g.fg.Rename(confRemote+"/Bass.wav", confRemote+"/New bass.wav")
	r.mu.Lock()
	old := r.ix.get("Bass.wav")
	r.ix.put("New bass.wav", &Entry{RID: old.RID, ETag: old.ETag, Hash: old.Hash, Size: old.Size, MTime: old.MTime})
	r.markDirty()
	r.mu.Unlock()
	if err := r.Save(); err != nil {
		t.Fatal(err)
	}
	r = g.reopen(r)
	oneEntryEach(t, r)
	if r.Ready() {
		t.Error("the cloud folder isn't read again")
	}
	if err := r.Relist(context.Background()); err != nil {
		t.Fatal(err)
	}
	g.sync(r)
	g.sync(r)
	oneEntryEach(t, r)
	eq(t, remoteList(g.fg, confRemote), []string{"Bass.wav", "Kick.wav", "New bass.wav"})
	for p, want := range map[string]string{"Bass.wav": "bass", "Kick.wav": "kick", "New bass.wav": "bass"} {
		if err := r.Fetch(context.Background(), p); err != nil {
			t.Fatal(err)
		}
		if got := readFile(t, filepath.Join(r.FilesDir(), p)); got != want {
			t.Errorf("%s: %q", p, got)
		}
	}
}
