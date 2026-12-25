package vault

import (
	"context"
	"testing"
	"time"
)

// Files are moved out of a folder that was just uploaded, and the folder is deleted, before the MPC has read what the
// change feed says about the upload. The feed then has the files in a folder that's no longer on the MPC. That's where
// they were, not a sign that someone moved them out of the synced folder.
func TestMovedOutBeforeTheFeedIsRead(t *testing.T) {
	ctx := context.Background()
	setup := func(t *testing.T) (*rig, *Root) {
		g := newRig(t)
		r := adopted(t, g, KindCloudBacked, map[string]string{"Kit/Hat.wav": "hat"})
		must(t, r.Mkdir("Old"))
		must(t, r.Mkdir("Old/Sub"))
		write(t, r, "Old/Snare.wav", "snare")
		write(t, r, "Old/Sub/Kick.wav", "kick")
		must(t, r.Push(ctx)) // uploaded; the feed hasn't been read since
		if p := r.Status().Pending; p != 0 {
			t.Fatalf("%d changes still waiting", p)
		}
		return g, r
	}
	move := func(t *testing.T, r *Root) {
		must(t, r.Rename("Old/Snare.wav", "Kit/Snare.wav", false))
		must(t, r.Rename("Old/Sub/Kick.wav", "Kit/Kick.wav", false))
		must(t, r.Rmdir("Old/Sub"))
		must(t, r.Rmdir("Old"))
	}
	kept := func(t *testing.T, r *Root, when string) { // the MPC's copies are never removed
		t.Helper()
		for _, p := range []string{"Kit/Snare.wav", "Kit/Kick.wav"} {
			r.mu.Lock()
			e := r.ix.get(p)
			ok := e != nil && e.Local
			r.mu.Unlock()
			if !ok {
				t.Errorf("%s, %s isn't on the MPC", when, p)
			}
		}
	}
	want := map[string]string{"Kit/": "", "Kit/Hat.wav": "hat", "Kit/Snare.wav": "snare", "Kit/Kick.wav": "kick"}

	t.Run("read before the move is sent", func(t *testing.T) {
		g, r := setup(t)
		move(t, r)
		g.sync(r)
		kept(t, r, "after a sync")
		g.sync(r)
		g.both(r, want)
	})
	t.Run("restarted", func(t *testing.T) {
		g, r := setup(t)
		move(t, r)
		must(t, r.Save())
		r, err := Open(r.Spec, r.env)
		must(t, err)
		g.sync(r)
		kept(t, r, "after a sync")
		g.sync(r)
		g.both(r, want)
	})
	t.Run("listed again before the move is sent", func(t *testing.T) {
		g, r := setup(t)
		move(t, r)
		must(t, r.Relist(ctx))
		kept(t, r, "after the listing")
		g.sync(r)
		g.sync(r)
		g.both(r, want)
	})
	t.Run("asked before the move, read after it's sent", func(t *testing.T) {
		g, r := setup(t)
		asked := time.Now()
		ch, err := g.prov.Delta(ctx, g.cursor)
		must(t, err)
		if len(ch.Items) == 0 {
			t.Fatal("the feed is empty")
		}
		move(t, r)
		must(t, r.Push(ctx))
		r.ApplyChanges(ch.Items, asked)
		kept(t, r, "after a late feed")
		g.cursor = ch.Next
		g.sync(r)
		kept(t, r, "after a sync")
		g.sync(r)
		g.both(r, want)
	})
}

// Someone moves a file in the cloud into a folder that was deleted on the MPC, before the delete is sent. The folder
// can't take the file with it.
func TestMovedIntoADeletedFolderInTheCloud(t *testing.T) {
	g := newRig(t)
	r := adopted(t, g, KindCloudBacked, map[string]string{"Bass.wav": "bass", "Old/Hat.wav": "hat"})
	must(t, r.Remove("Old/Hat.wav"))
	must(t, r.Rmdir("Old"))
	g.fg.Rename(confRemote+"/Bass.wav", confRemote+"/Old/Bass.wav")
	g.sync(r)
	g.sync(r)
	g.both(r, map[string]string{"Bass.wav": "bass"})
}

// A file is moved into a folder on the MPC while someone deletes that folder in the cloud. The file isn't in the cloud's
// folder yet, so it isn't deleted with it.
func TestMovedIntoAFolderDeletedInTheCloud(t *testing.T) {
	g := newRig(t)
	r := adopted(t, g, KindCloudBacked, map[string]string{"Bass.wav": "bass", "Kit/Hat.wav": "hat", "Kit/Sub/Tom.wav": "tom"})
	must(t, r.Rename("Bass.wav", "Kit/Sub/Bass.wav", false))
	g.fg.Remove(confRemote + "/Kit")
	g.sync(r)
	g.sync(r)
	g.both(r, map[string]string{"Kit/": "", "Kit/Sub/": "", "Kit/Sub/Bass.wav": "bass"})
}
