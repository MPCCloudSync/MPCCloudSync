package vault

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mpccloudsync.com/cloudsync/internal/cloud"
)

// These tests are about files that are deleted or renamed on the MPC while they upload.

var long = strings.Repeat("x", 1000) // many parts

// everyKind runs f for a Cloud Sync Folder, and for a Backup Folder with "Delete from the cloud too" off and on. mirrors
// says whether deleting a file on the MPC deletes it in the cloud.
func everyKind(t *testing.T, f func(t *testing.T, q *quietRig, mirrors bool)) {
	bothKinds(t, func(t *testing.T, q *quietRig) { f(t, q, q.kind != KindBackup) })
	t.Run("backup, deletes too", func(t *testing.T) {
		q := newQuietRig(t, KindBackup)
		q.r.Spec.MirrorDeletes = true
		f(t, q, true)
	})
}

// remove deletes a file the way the MPC does.
func (q *quietRig) remove(name string) {
	q.t.Helper()
	var err error
	if q.kind == KindBackup {
		if err = os.Remove(filepath.Join(q.dir, name)); err == nil {
			err = q.r.Scan()
		}
	} else {
		err = q.r.Remove(name)
	}
	if err != nil {
		q.t.Error(err)
	}
}

// nothingLeft checks that no upload is unfinished, in the cloud or in the list of those to carry on with, and that
// nothing waits.
func (q *quietRig) nothingLeft() {
	q.t.Helper()
	if n, k := q.fg.Sessions(), q.prov.Uploads.Len(); n != 0 || k != 0 {
		q.t.Fatalf("%d unfinished uploads in the cloud, %d kept to carry on with", n, k)
	}
	if st := q.r.Status(); st.Pending != 0 || st.Problems != 0 || st.Conflicts != 0 || len(q.r.ix.Tomb) != 0 || len(q.r.fails) != 0 {
		q.t.Fatalf("something is left to do: %+v, %d deletes, %d failures", st, len(q.r.ix.Tomb), len(q.r.fails))
	}
}

// A new file is deleted part way. The rest isn't sent, nothing is left in the cloud, and the name is free.
func TestDeletedPartWay(t *testing.T) {
	everyKind(t, func(t *testing.T, q *quietRig, _ bool) {
		q.prov.Uploads = &cloud.Uploads{File: filepath.Join(t.TempDir(), "uploads.json")}
		q.later(0)
		q.add("take.wav", long)
		q.onPart = func() { q.onPart = nil; q.remove("take.wav") }
		q.later(quiet)
		if n := q.fg.Received(); n == 0 || n > 100 {
			t.Fatalf("%d bytes were sent", n)
		}
		if l := remoteList(q.fg, "/MPCCloudSync/One/Projects"); len(l) != 0 {
			t.Fatalf("the cloud has %q", l)
		}
		q.nothingLeft()

		q.add("take.wav", "another "+long)
		q.later(quiet)
		q.want("saved again", "take.wav", 2, "another "+long)
		q.nothingLeft()
	})
}

// A file that's in the cloud already changes, and is deleted while the new version uploads. The cloud's file goes only
// if deletes go to the cloud. A backup keeps the version it had.
func TestDeletedWhileReplaced(t *testing.T) {
	everyKind(t, func(t *testing.T, q *quietRig, mirrors bool) {
		q.prov.Uploads = &cloud.Uploads{File: filepath.Join(t.TempDir(), "uploads.json")}
		q.later(0)
		q.add("take.wav", "v1")
		q.later(quiet)
		q.want("the first version", "take.wav", 1, "v1")
		q.add("take.wav", long)
		q.onPart = func() { q.onPart = nil; q.remove("take.wav") }
		q.later(quiet)
		if n := q.fg.Received(); n == 0 || n > 100 {
			t.Fatalf("%d bytes were sent", n)
		}
		kept := "v1"
		if mirrors {
			kept = ""
		}
		q.want("deleted", "take.wav", 2, kept)
		q.nothingLeft()
	})
}

// The file is deleted when all of it is in the cloud, but Cloud Sync hasn't noted that yet. A backup keeps it, though it
// was once deleted there.
func TestDeletedAsItArrives(t *testing.T) {
	for _, before := range []string{"", "v1"} {
		everyKind(t, func(t *testing.T, q *quietRig, mirrors bool) {
			q.later(0)
			uploads := 1
			if before != "" {
				q.add("take.wav", before)
				q.later(quiet)
				uploads++
			}
			q.add("take.wav", " and more")
			q.onUpload = func() { q.onUpload = nil; q.remove("take.wav") }
			q.later(quiet)
			kept := before + " and more"
			if mirrors {
				kept = ""
			}
			q.want("deleted", "take.wav", uploads, kept)
			if st := q.r.Status(); st.Pending != 0 || st.Problems != 0 || len(q.r.ix.Tomb) != 0 {
				t.Fatalf("something is left to do: %+v, %d deletes", st, len(q.r.ix.Tomb))
			}
		})
	}
}

// A file with a new name is still wanted: its upload goes on, and it gets the name in the cloud afterward.
func TestRenamedPartWay(t *testing.T) {
	q := newQuietRig(t, KindCloudBacked)
	q.prov.Uploads = &cloud.Uploads{File: filepath.Join(t.TempDir(), "uploads.json")}
	q.later(0)
	q.add("take.wav", long)
	q.onPart = func() {
		q.onPart = nil
		if err := q.r.Rename("take.wav", "best take.wav", false); err != nil {
			t.Error(err)
		}
	}
	q.later(quiet)
	q.want("renamed", "best take.wav", 1, long)
	if l := remoteList(q.fg, "/MPCCloudSync/One/Projects"); len(l) != 1 {
		t.Fatalf("the cloud has %q", l)
	}
	q.nothingLeft()
}

// The MPC's version of a backed-up file goes beside the cloud's, and is deleted part way. The cloud's remains.
func TestDeletedPartWayBeside(t *testing.T) {
	q := newQuietRig(t, KindBackup)
	q.prov.Uploads = &cloud.Uploads{File: filepath.Join(t.TempDir(), "uploads.json")}
	q.later(0)
	q.add("song.xpj", "v1")
	q.later(quiet)
	q.fg.Put("/MPCCloudSync/One/Projects/song.xpj", []byte("edited in the cloud"))
	q.add("song.xpj", long)
	parts := q.fg.Received()
	q.onPart = func() { q.onPart = nil; q.remove("song.xpj") }
	q.later(quiet)
	if n := q.fg.Received() - parts; n > 100 {
		t.Fatalf("%d bytes were sent", n)
	}
	if b, _ := q.fg.Get("/MPCCloudSync/One/Projects/song.xpj"); string(b) != "edited in the cloud" {
		t.Fatalf("the cloud's version is %q now", b)
	}
	if l := remoteList(q.fg, "/MPCCloudSync/One/Projects"); len(l) != 1 {
		t.Fatalf("the cloud has %q", l)
	}
	q.nothingLeft()
}
