package vault

import (
	"context"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"mpccloudsync.com/cloudsync/internal/cloud"
)

// cloudTexts is what the cloud has: the content of the file called name, and of its conflict copies.
func cloudTexts(g *rig, name string) (plain string, copies []string) {
	ext := filepath.Ext(name)
	for _, p := range remoteList(g.fg, confRemote) {
		b, _ := g.fg.Get(confRemote + "/" + p)
		if p == name {
			plain = string(b)
		} else if strings.HasPrefix(p, strings.TrimSuffix(name, ext)+" (MPC conflict ") {
			copies = append(copies, string(b))
		}
	}
	sort.Strings(copies)
	return
}

func (g *rig) wantCloud(when, plain string, copies ...string) {
	g.t.Helper()
	p, c := cloudTexts(g, "Song.xpj")
	if p != plain || strings.Join(c, "|") != strings.Join(copies, "|") {
		g.t.Errorf("%s: the cloud has %q and copies %q, want %q and %q", when, p, c, plain, copies)
	}
}

// Someone changes a backed-up file in the cloud. Their version is never replaced, and however often the file is saved
// on the MPC after that, its version is one file beside theirs.
func TestBackupChangedInTheCloud(t *testing.T) {
	for _, feed := range []bool{true, false} { // the change feed says so before the MPC's next upload, or not
		g := newRig(t)
		r := adopted(t, g, KindBackup, map[string]string{"Song.xpj": "v1"})
		g.fg.Put(confRemote+"/Song.xpj", []byte("edited in the cloud"))
		if feed {
			g.sync(r)
		}
		g.change(r, "Song.xpj", "v2, longer")
		if !feed {
			r.Push(context.Background())
		}
		g.sync(r)
		g.wantCloud("first save", "edited in the cloud", "v2, longer")
		for _, v := range []string{"v3, longer still", "v4"} {
			g.change(r, "Song.xpj", v)
			g.sync(r)
			g.sync(r)
			g.wantCloud("save "+v, "edited in the cloud", v)
		}
		oneEntryEach(t, r)
		r.Save()
		r = g.reopen(r) // and after a restart
		g.change(r, "Song.xpj", "v5 after a restart")
		g.sync(r)
		g.wantCloud("after a restart", "edited in the cloud", "v5 after a restart")
		if st := r.Status(); st.Pending != 0 || st.Problems != 0 {
			t.Errorf("status %+v", st)
		}
		if got := readFile(t, filepath.Join(r.FilesDir(), "Song.xpj")); got != "v5 after a restart" {
			t.Errorf("the MPC's file: %q", got)
		}
	}
}

// A folder is added as a Backup Folder, and the cloud already has a different file of that name.
func TestBackupMeetsADifferentFile(t *testing.T) {
	g := newRig(t)
	g.fg.Put(confRemote+"/Song.xpj", []byte("from before"))
	r := adopted(t, g, KindBackup, map[string]string{"Song.xpj": "v1"})
	g.wantCloud("added", "from before", "v1")
	g.change(r, "Song.xpj", "v2, longer")
	g.sync(r)
	g.wantCloud("saved", "from before", "v2, longer")

	// added again, as after a reinstall: the copy that is there already is used
	r = adoptedAt(t, g, r.FilesDir())
	g.wantCloud("added again", "from before", "v2, longer")
	g.change(r, "Song.xpj", "v3")
	g.sync(r)
	g.wantCloud("saved again", "from before", "v3")

	// the copy is deleted in the cloud: it's uploaded again
	for _, p := range remoteList(g.fg, confRemote) {
		if strings.Contains(p, "MPC conflict") {
			g.fg.Remove(confRemote + "/" + p)
		}
	}
	g.sync(r)
	g.sync(r)
	g.wantCloud("copy deleted", "from before", "v3")

	// someone settles it in the cloud: the old file is deleted and the MPC's copy gets the name
	for _, p := range remoteList(g.fg, confRemote) {
		if strings.Contains(p, "MPC conflict") {
			g.fg.Remove(confRemote + "/Song.xpj")
			g.fg.Rename(confRemote+"/"+p, confRemote+"/Song.xpj")
		}
	}
	g.sync(r)
	g.wantCloud("settled", "v3")
	g.change(r, "Song.xpj", "v4, as usual")
	g.sync(r)
	g.wantCloud("saved after that", "v4, as usual")
}

func adoptedAt(t *testing.T, g *rig, dir string) *Root {
	t.Helper()
	r := g.root(KindBackup, confRemote, dir)
	r.Scan()
	if err := r.Relist(context.Background()); err != nil {
		t.Fatal(err)
	}
	g.sync(r)
	return r
}

// The change feed was read just before an upload finished, so it still has the version before it. That isn't a change by
// someone else: the next save replaces the MPC's own upload as usual.
func TestBackupLateFeed(t *testing.T) {
	g := newRig(t)
	r := adopted(t, g, KindBackup, map[string]string{"Song.xpj": "v1"})
	old, err := g.prov.Item(context.Background(), ridOf(r, "Song.xpj"))
	if err != nil {
		t.Fatal(err)
	}
	g.change(r, "Song.xpj", "v2, longer")
	g.sync(r)
	r.ApplyChanges([]cloud.Item{old}, time.Now())
	g.change(r, "Song.xpj", "v3")
	g.sync(r)
	g.wantCloud("after a late feed", "v3")
}
