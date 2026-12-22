package vault

import (
	"context"
	"os"
	"testing"
)

// An upload finds that the file changed in the cloud, before the change feed says so. The cloud's version, which now has
// the file's name, opens right away: its size and date in the list are the cloud's, not those of the MPC's version.
func TestOpenRightAfterAConflict(t *testing.T) {
	g := newRig(t)
	r := adopted(t, g, KindCloudBacked, map[string]string{"Bass.wav": "bass"})
	g.change(r, "Bass.wav", "bass, changed on the MPC")
	g.fg.Put(confRemote+"/Bass.wav", []byte("bass, cloud"))
	if err := r.Push(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := r.Fetch(context.Background(), "Bass.wav"); err != nil {
		t.Fatalf("open right after the conflict: %v", err)
	}
	if b, _ := os.ReadFile(r.local("Bass.wav")); string(b) != "bass, cloud" {
		t.Errorf("Bass.wav is %q", b)
	}
	g.sync(r)
	g.sync(r)
	oneEntryEach(t, r)
	if n := len(remoteList(g.fg, confRemote)); n != 2 {
		t.Errorf("%d files in the cloud, not 2: %v", n, remoteList(g.fg, confRemote))
	}
	if b, _ := os.ReadFile(r.local("Bass.wav")); string(b) != "bass, cloud" {
		t.Errorf("after syncing, Bass.wav is %q", b)
	}
}
