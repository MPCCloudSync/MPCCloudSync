package vault

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"mpccloudsync.com/cloudsync/internal/cloud"
)

// These tests are about changes that are sent several at once: that they are, and that each one still waits for those that
// matter to it (order.go).

// slowProv is a cloud that takes a while to answer. It counts how many requests of each kind it had at once.
type slowProv struct {
	cloud.Provider
	takes func() time.Duration
	mu    sync.Mutex
	now   map[string]int
	most  map[string]int
}

func (s *slowProv) wait(kind string) func() {
	s.mu.Lock()
	s.now[kind]++
	s.most[kind] = max(s.most[kind], s.now[kind])
	d := s.takes()
	s.mu.Unlock()
	time.Sleep(d)
	return func() { s.mu.Lock(); s.now[kind]--; s.mu.Unlock() }
}

func (s *slowProv) Upload(ctx context.Context, parentID, name string, r io.ReaderAt, size int64, modTime time.Time, existingID, ifMatch string, progress func(int64)) (cloud.Item, error) {
	defer s.wait("upload")()
	return s.Provider.Upload(ctx, parentID, name, r, size, modTime, existingID, ifMatch, progress)
}

func (s *slowProv) Delete(ctx context.Context, id, ifMatch string) error {
	defer s.wait("delete")()
	return s.Provider.Delete(ctx, id, ifMatch)
}

func (s *slowProv) Move(ctx context.Context, id, newParentID, newName, ifMatch string) (cloud.Item, error) {
	defer s.wait("move")()
	return s.Provider.Move(ctx, id, newParentID, newName, ifMatch)
}

func (s *slowProv) Mkdir(ctx context.Context, parentID, name string) (cloud.Item, error) {
	defer s.wait("mkdir")()
	return s.Provider.Mkdir(ctx, parentID, name)
}

func (s *slowProv) Children(ctx context.Context, id string) ([]cloud.Item, error) {
	defer s.wait("list")()
	return s.Provider.Children(ctx, id)
}

// slow makes r's cloud slow, and gives it extra jobs.
func (g *rig) slow(r *Root, takes func() time.Duration) *slowProv {
	s := &slowProv{Provider: g.prov, takes: takes, now: map[string]int{}, most: map[string]int{}}
	r.env.Provider = func() (cloud.Provider, error) { return s, nil }
	r.env.Extra = NewExtra(10)
	return s
}

// onMPC changes files the way the MPC does: in the folder itself for a Backup Folder, through Cloud Sync otherwise.
type onMPC struct {
	t      *testing.T
	r      *Root
	lax    bool        // something may have gone or changed its name meanwhile
	unseen func() bool // whether Linux doesn't report a rename in a Backup Folder, so only the scan finds it (nil: it does)
}

func (m onMPC) must(err error) {
	m.t.Helper()
	if m.lax && (errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTEMPTY)) {
		return
	}
	must(m.t, err)
}

func (m onMPC) file(p string) string { return filepath.Join(m.r.FilesDir(), filepath.FromSlash(p)) }

func (m onMPC) scan() {
	m.t.Helper()
	m.must(m.r.Scan())
}

func (m onMPC) mkdir(p string) {
	m.t.Helper()
	if m.r.Spec.Kind == KindBackup {
		m.must(os.Mkdir(m.file(p), 0o755))
		m.scan()
		return
	}
	m.must(m.r.Mkdir(p))
}

func (m onMPC) write(p, text string) {
	m.t.Helper()
	if m.r.Spec.Kind == KindBackup {
		m.must(os.WriteFile(m.file(p), []byte(text), 0o644))
		m.scan()
		return
	}
	h, err := m.r.Create(p, os.O_WRONLY|os.O_TRUNC)
	if m.must(err); err != nil {
		return
	}
	h.F.WriteString(text)
	h.Wrote()
	m.must(h.Close())
}

// remove deletes a file, or a folder with everything in it.
func (m onMPC) remove(p string) {
	m.t.Helper()
	if m.r.Spec.Kind == KindBackup {
		m.must(os.RemoveAll(m.file(p)))
		m.scan()
		return
	}
	if a, ok := m.r.Stat(p); !ok || !a.Dir {
		m.must(m.r.Remove(p))
		return
	}
	m.r.mu.Lock()
	kids := m.r.ix.children(p)
	m.r.mu.Unlock()
	for _, k := range kids {
		m.remove(join(p, k))
	}
	m.must(m.r.Rmdir(p))
}

func (m onMPC) rename(p, q string) {
	m.t.Helper()
	if m.r.Spec.Kind == KindBackup {
		err := os.Rename(m.file(p), m.file(q))
		if m.must(err); err == nil && (m.unseen == nil || !m.unseen()) {
			fi, _ := os.Stat(m.file(q))
			m.r.movedOnDrive(p, q, fi.IsDir())
		}
		m.scan()
		return
	}
	m.must(m.r.Rename(p, q, false))
}

// ordered runs f for a Cloud Sync Folder, and for a Backup Folder with Delete from the cloud too.
func ordered(t *testing.T, files map[string]string, f func(t *testing.T, g *rig, m onMPC)) {
	for _, k := range []Kind{KindCloudBacked, KindBackup} {
		t.Run(string(k), func(t *testing.T) {
			g := newRig(t)
			r := adopted(t, g, k, files)
			r.Spec.MirrorDeletes = true
			f(t, g, onMPC{t: t, r: r})
		})
	}
}

func noConflicts(t *testing.T, r *Root) {
	t.Helper()
	if n := len(r.ix.Tomb); n != 0 {
		t.Errorf("%d deletes are left", n)
	}
	for p, e := range r.ix.Entries {
		if e.Err != "" || strings.Contains(p, "conflict") {
			t.Errorf("%s: %s", p, e.Err)
		}
	}
}

// Every kind of change is sent up to 12 at once, and so are downloads.
func TestAllKindsAtOnce(t *testing.T) {
	files, moved := map[string]string{}, map[string]string{}
	for d := range 4 {
		for f := range 15 {
			files[fmt.Sprintf("Kit %d/Hit %02d.wav", d, f)] = fmt.Sprint("hit ", d, f)
		}
	}
	ordered(t, files, func(t *testing.T, g *rig, m onMPC) {
		s := g.slow(m.r, func() time.Duration { return 10 * time.Millisecond })
		want := func(kind string, least int) {
			t.Helper()
			if n := s.most[kind]; n < least || n > PushWorkers+10 {
				t.Errorf("%s: %d at once, want %d to %d", kind, n, least, PushWorkers+10)
			}
			clear(s.most)
		}
		for p, text := range files {
			moved["New "+p] = text
		}
		for d := range 4 {
			m.mkdir(fmt.Sprintf("New Kit %d", d))
			for f := range 15 {
				p := fmt.Sprintf("Kit %d/Hit %02d.wav", d, f)
				m.rename(p, "New "+p)
			}
			m.remove(fmt.Sprintf("Kit %d", d))
		}
		time.Sleep(5 * time.Millisecond)
		must(t, m.r.Push(context.Background()))
		want("move", 8)
		for d := range 4 {
			moved[fmt.Sprintf("New Kit %d/", d)] = ""
		}
		g.both(m.r, moved)
		noConflicts(t, m.r)
		clear(s.most)
		if m.r.Spec.Kind != KindBackup {
			must(t, m.r.Relist(context.Background()))
			want("list", 3)
		}
		for d := range 4 {
			m.remove(fmt.Sprintf("New Kit %d", d))
		}
		must(t, m.r.Push(context.Background()))
		want("delete", 8)
		g.both(m.r, map[string]string{})
		noConflicts(t, m.r)
	})
}

// slowDown counts the downloads under way.
type slowDown struct {
	cloud.Provider
	takes     time.Duration
	mu        sync.Mutex
	now, most int
}

func (s *slowDown) Download(ctx context.Context, id string, offset int64, w io.Writer) error {
	s.mu.Lock()
	s.now++
	s.most = max(s.most, s.now)
	s.mu.Unlock()
	time.Sleep(s.takes)
	defer func() { s.mu.Lock(); s.now--; s.mu.Unlock() }()
	return s.Provider.Download(ctx, id, offset, w)
}

func TestDownloadsAtOnce(t *testing.T) {
	for _, how := range []string{"kept on the MPC", "all at once"} {
		t.Run(how, func(t *testing.T) {
			g := newRig(t)
			want := map[string]string{}
			for f := range 40 {
				p := fmt.Sprintf("Hit %02d.wav", f)
				want[p] = fmt.Sprint("hit ", f)
				g.fg.Put(confRemote+"/"+p, []byte(want[p]))
			}
			r := adopted(t, g, KindCloudBacked, nil)
			s := &slowDown{Provider: g.prov, takes: 10 * time.Millisecond}
			r.env.Provider = func() (cloud.Provider, error) { return s, nil }
			r.env.Extra = NewExtra(10)
			if how == "all at once" {
				last := 0
				r.FetchAll(context.Background(), r.CloudOnlyPaths(), func(n int, p string, err error) bool {
					if err != nil || n != last+1 {
						t.Errorf("%d after %d: %s: %v", n, last, p, err)
					}
					last = n
					return true
				})
				if last != len(want) {
					t.Errorf("%d files", last)
				}
			} else {
				r.Spec.KeepLocal = true
				r.prefetch(context.Background())
			}
			if n := len(r.CloudOnlyPaths()); n != 0 {
				t.Errorf("%d files aren't on the MPC", n)
			}
			if s.most < 8 || s.most > 12 {
				t.Errorf("%d downloads at once", s.most)
			}
			g.both(r, want)
		})
	}
}

// Downloads stop when they're no longer wanted, when the folder is paused, and when there are changes to send.
func TestDownloadsStop(t *testing.T) {
	for how, stop := range map[string]func(m onMPC){
		"not kept on the MPC": func(m onMPC) { m.r.UpdateSpec(func(s *Spec) { s.KeepLocal = false }) },
		"paused":              func(m onMPC) { m.r.UpdateSpec(func(s *Spec) { s.Paused = true }) },
		"a change to send":    func(m onMPC) { m.write("New.wav", "new") },
	} {
		t.Run(how, func(t *testing.T) {
			g := newRig(t)
			for f := range 200 {
				g.fg.Put(fmt.Sprintf("%s/Hit %03d.wav", confRemote, f), []byte("hit"))
			}
			r := adopted(t, g, KindCloudBacked, nil)
			s := &slowDown{Provider: g.prov, takes: 100 * time.Millisecond}
			r.env.Provider = func() (cloud.Provider, error) { return s, nil }
			r.Spec.KeepLocal = true
			time.AfterFunc(200*time.Millisecond, func() { stop(onMPC{t: t, r: r}) })
			if changes := r.prefetch(context.Background()); changes != (how == "a change to send") {
				t.Errorf("changes to send: %v", changes)
			}
			if n := len(r.CloudOnlyPaths()); n < 100 {
				t.Errorf("it went on: only %d files are left", n)
			}
		})
	}
}

// A file that's deleted or renamed while many download isn't a failed download.
func TestDeletedWhileDownloading(t *testing.T) {
	g := newRig(t)
	for f := range 40 {
		g.fg.Put(fmt.Sprintf("%s/Hit %02d.wav", confRemote, f), []byte("hit"))
	}
	r := adopted(t, g, KindCloudBacked, nil)
	s := &slowDown{Provider: g.prov, takes: 200 * time.Millisecond}
	r.env.Provider = func() (cloud.Provider, error) { return s, nil }
	m := onMPC{t: t, r: r}
	time.AfterFunc(100*time.Millisecond, func() { // the first ones are on their way, and the last ones wait
		m.remove("Hit 00.wav")
		m.remove("Hit 39.wav")
		m.rename("Hit 01.wav", "Kick.wav")
	})
	r.FetchAll(context.Background(), r.CloudOnlyPaths(), func(_ int, p string, err error) bool {
		if err != nil {
			t.Errorf("%s: %v", p, err)
		}
		return true
	})
	if left := r.CloudOnlyPaths(); len(left) > 0 {
		t.Errorf("not downloaded: %v", left)
	}
	for p, want := range map[string]bool{"Hit 00.wav": false, "Hit 39.wav": false, "Hit 01.wav": false, "Kick.wav": true} {
		if _, err := os.Stat(m.file(p)); (err == nil) != want {
			t.Errorf("%s: on the MPC: %v", p, err == nil)
		}
	}
}

// In a Backup Folder too, what's renamed or moved on the MPC isn't uploaded again, whether or not deletes go to the cloud.
func TestBackupMoves(t *testing.T) {
	for _, mirror := range []bool{false, true} {
		t.Run(fmt.Sprint(mirror), func(t *testing.T) {
			g := newRig(t)
			r := adopted(t, g, KindBackup, map[string]string{"A.wav": "a", "B.wav": "b", "Kit/Hat.wav": "hat", "Kit/Sub/Tom.wav": "tom"})
			r.Spec.MirrorDeletes = mirror
			m := onMPC{t: t, r: r}
			up := &uploadCount{Provider: g.prov}
			r.env.Provider = func() (cloud.Provider, error) { return up, nil }
			m.rename("Kit", "Drums")
			m.rename("Drums/Sub/Tom.wav", "Tom.wav")
			m.rename("A.wav", "Drums/A.wav")
			g.sync(r)
			g.both(r, map[string]string{"B.wav": "b", "Tom.wav": "tom", "Drums/": "", "Drums/Sub/": "", "Drums/Hat.wav": "hat", "Drums/A.wav": "a"})
			noConflicts(t, r)
			if n := up.n.Load(); n != 0 {
				t.Errorf("%d uploads", n)
			}
			// two files that change places
			m.rename("B.wav", "x")
			m.rename("Tom.wav", "B.wav")
			m.rename("x", "Tom.wav")
			for range 3 { // they wait for their quiet period
				g.sync(r)
				time.Sleep(20 * time.Millisecond)
			}
			g.both(r, map[string]string{"B.wav": "tom", "Tom.wav": "b", "Drums/": "", "Drums/Sub/": "", "Drums/Hat.wav": "hat", "Drums/A.wav": "a"})
			noConflicts(t, r)
			if n := up.n.Load(); n != 0 {
				t.Errorf("%d uploads", n)
			}
		})
	}
}

// Someone changes a file in the cloud, and it's renamed on the MPC before the MPC hears of it. Their version is never
// replaced.
func TestBackupMovesAChangedFile(t *testing.T) {
	g := newRig(t)
	r := adopted(t, g, KindBackup, map[string]string{"A.wav": "a"})
	m := onMPC{t: t, r: r}
	g.fg.Put(confRemote+"/A.wav", []byte("someone's"))
	m.rename("A.wav", "B.wav")
	must(t, r.Push(context.Background()))
	m.write("B.wav", "the MPC's new one")
	g.sync(r)
	texts := []string{}
	for _, p := range remoteList(g.fg, confRemote) {
		b, _ := g.fg.Get(confRemote + "/" + p)
		texts = append(texts, string(b))
	}
	sort.Strings(texts)
	if strings.Join(texts, "|") != "someone's|the MPC's new one" {
		t.Errorf("in the cloud: %q", texts)
	}
}

// uploadCount counts the uploads.
type uploadCount struct {
	cloud.Provider
	n atomic.Int32
}

func (u *uploadCount) Upload(ctx context.Context, parentID, name string, f io.ReaderAt, size int64, mtime time.Time, id, etag string, progress func(int64)) (cloud.Item, error) {
	u.n.Add(1)
	return u.Provider.Upload(ctx, parentID, name, f, size, mtime, id, etag, progress)
}

// A name that the cloud doesn't allow holds up only that file, until it gets another name.
func TestRenamedToABadName(t *testing.T) {
	ordered(t, map[string]string{"A.wav": "a", "Kit/Hat.wav": "hat"}, func(t *testing.T, g *rig, m onMPC) {
		m.rename("A.wav", "CON.wav")
		g.sync(m.r)
		if e := m.r.ix.get("CON.wav"); e == nil || !IsNameProblem(e.Err) {
			t.Errorf("CON.wav: %+v", e)
		}
		if b, _ := g.fg.Get(confRemote + "/A.wav"); string(b) != "a" {
			t.Errorf("in the cloud, A.wav is %q", b)
		}
		m.rename("CON.wav", "B.wav")
		g.sync(m.r)
		g.both(m.r, map[string]string{"B.wav": "a", "Kit/": "", "Kit/Hat.wav": "hat"})
		noConflicts(t, m.r)
	})
}

// Something new takes a name that something else just left.
func TestNamesInOrder(t *testing.T) {
	files := map[string]string{"A.wav": "a", "B.wav": "b", "C.wav": "c", "Kit/Hat.wav": "hat", "Kit/Sub/Tom.wav": "tom"}
	ordered(t, files, func(t *testing.T, g *rig, m onMPC) {
		g.slow(m.r, func() time.Duration { return 3 * time.Millisecond })
		m.remove("C.wav")
		m.rename("B.wav", "C.wav")
		m.rename("A.wav", "B.wav")
		m.write("A.wav", "new a")
		m.remove("Kit")
		m.mkdir("Kit")
		m.write("Kit/Hat.wav", "new hat")
		g.sync(m.r)
		g.both(m.r, map[string]string{"A.wav": "new a", "B.wav": "a", "C.wav": "b", "Kit/": "", "Kit/Hat.wav": "new hat"})
		noConflicts(t, m.r)
		m.rename("Kit", "Drums") // and a folder with a file on its way into it
		m.write("Drums/Snare.wav", "snare")
		m.mkdir("Kit")
		m.rename("Drums/Hat.wav", "Kit/Hat.wav")
		g.sync(m.r)
		g.both(m.r, map[string]string{"A.wav": "new a", "B.wav": "a", "C.wav": "b", "Kit/": "", "Kit/Hat.wav": "new hat",
			"Drums/": "", "Drums/Snare.wav": "snare"})
		noConflicts(t, m.r)
	})
}

// Changes that wait for each other. Nothing gets a conflict name, and nothing is uploaded again.
func TestChangesInACircle(t *testing.T) {
	files := map[string]string{"A.wav": "a", "B.wav": "b", "C.wav": "c", "Kit/Hat.wav": "hat", "Kit/Sub/Tom.wav": "tom", "Loops/1.wav": "1"}
	ordered(t, files, func(t *testing.T, g *rig, m onMPC) {
		up := &uploadCount{Provider: g.prov}
		m.r.env.Provider = func() (cloud.Provider, error) { return up, nil }
		// a folder goes into a new one that has its old name
		m.rename("Kit", "Old kit")
		m.mkdir("Kit")
		m.rename("Old kit", "Kit/Old kit")
		// three files change places
		m.rename("A.wav", "x")
		m.rename("B.wav", "A.wav")
		m.rename("C.wav", "B.wav")
		m.rename("x", "C.wav")
		// and a folder with one that was in the other
		m.rename("Loops", "y")
		m.rename("Kit/Old kit/Sub", "Loops")
		m.rename("y", "Loops/Sub")
		for range 2 {
			g.sync(m.r)
		}
		g.both(m.r, map[string]string{"A.wav": "b", "B.wav": "c", "C.wav": "a", "Kit/": "", "Kit/Old kit/": "", "Kit/Old kit/Hat.wav": "hat",
			"Loops/": "", "Loops/Tom.wav": "tom", "Loops/Sub/": "", "Loops/Sub/1.wav": "1"})
		noConflicts(t, m.r)
		if n := up.n.Load(); n != 0 {
			t.Errorf("%d uploads", n)
		}
	})
}

// Two new folders were on their way to the cloud, and on the MPC they became one. The other one is deleted in the cloud.
func TestTwoNewFoldersBecomeOne(t *testing.T) {
	ordered(t, map[string]string{"A.wav": "a"}, func(t *testing.T, g *rig, m onMPC) {
		ctx := context.Background()
		var js []job
		for _, p := range []string{"Kit", "Drums"} {
			m.mkdir(p)
			j, ok := m.r.nextJob(false)
			if !ok || j.kind != "mkdir" || j.path != p {
				t.Fatalf("%+v", j)
			}
			js = append(js, j)
		}
		m.remove("Kit")
		m.rename("Drums", "Kit")
		for _, j := range js {
			must(t, m.r.runJob(ctx, g.prov, j))
			m.r.mu.Lock()
			m.r.finishLocked(j, false)
			m.r.mu.Unlock()
		}
		g.sync(m.r)
		g.both(m.r, map[string]string{"A.wav": "a", "Kit/": ""})
		noConflicts(t, m.r)
	})
}

// A folder is deleted and made again, and a file goes from the old one to the new one. The delete waits for the file, the
// file for the new folder, and the new folder for its name.
func TestFolderMadeAgain(t *testing.T) {
	ordered(t, map[string]string{"A/D/Hat.wav": "hat", "A/D/Tom.wav": "tom"}, func(t *testing.T, g *rig, m onMPC) {
		g.slow(m.r, func() time.Duration { return time.Millisecond })
		m.rename("A/D/Hat.wav", "Hat.wav")
		m.remove("A/D")
		m.rename("A", "B")
		m.mkdir("B/d") // OneDrive takes it for the same name
		m.rename("Hat.wav", "B/d/Hat.wav")
		for range 3 {
			g.sync(m.r)
		}
		g.both(m.r, map[string]string{"B/": "", "B/d/": "", "B/d/Hat.wav": "hat"})
		noConflicts(t, m.r)
	})
}

// A folder is deleted on the MPC, but in the cloud someone changed a file in it, or added one. What they did is kept.
func TestDeletedFolderIsUsedInTheCloud(t *testing.T) {
	files := map[string]string{"Kit/Hat.wav": "hat", "Kit/Sub/Tom.wav": "tom", "Kit/Sub/Bass.wav": "bass"}
	for name, path := range map[string]string{"changed": "Kit/Sub/Tom.wav", "added": "Kit/Sub/New.wav", "added in a new folder": "Kit/New/New.wav"} {
		t.Run(name, func(t *testing.T) {
			ordered(t, files, func(t *testing.T, g *rig, m onMPC) {
				g.slow(m.r, func() time.Duration { return time.Millisecond })
				m.remove("Kit")
				g.fg.Put(confRemote+"/"+path, []byte("someone's"))
				must(t, m.r.Push(context.Background())) // before the MPC hears of it
				g.sync(m.r)
				got := remoteList(g.fg, confRemote)
				want := []string{"Kit/", parentOf(path) + "/", path}
				sort.Strings(want)
				if strings.Join(got, "|") != strings.Join(want, "|") {
					t.Errorf("in the cloud: %q, want %q", got, want)
				}
				if m.r.Spec.Kind != KindBackup {
					g.both(m.r, map[string]string{"Kit/": "", parentOf(path) + "/": "", path: "someone's"})
				} else if len(m.r.ix.Entries) != 1 {
					t.Errorf("the MPC's own folder has %d entries", len(m.r.ix.Entries)-1)
				}
				if n := len(m.r.ix.Tomb); n != 0 {
					t.Errorf("%d deletes are left", n)
				}
			})
		})
	}
}

// While a file uploads, it's deleted, and another one takes its name. That one is a file of its own.
func TestNameTakenWhileUploading(t *testing.T) {
	for name, take := range map[string]func(m onMPC){
		"by a new file":  func(m onMPC) { m.remove("X.wav"); m.write("X.wav", "y") },
		"by another one": func(m onMPC) { m.remove("X.wav"); m.rename("Y.wav", "X.wav") },
		"saved over":     func(m onMPC) { m.write("Z.wav", "y"); m.rename("Z.wav", "X.wav") },
	} {
		t.Run(name, func(t *testing.T) {
			for _, file := range []string{"X.wav", "New.wav"} { // in the cloud already, or not
				ordered(t, map[string]string{"X.wav": "x", "Y.wav": "y"}, func(t *testing.T, g *rig, m onMPC) {
					q := &quietRig{rig: g}
					m.r.env.Provider = func() (cloud.Provider, error) { return hookedProvider{g.prov, q}, nil }
					want := map[string]string{"X.wav": "y"}
					if name != "by another one" {
						want["Y.wav"] = "y"
					}
					q.onUpload = func() {
						q.onUpload = nil
						if file != "X.wav" {
							m.remove("X.wav")
							m.rename(file, "X.wav") // the one that uploads
						}
						take(m)
					}
					m.write(file, "changed")
					for range 3 {
						g.sync(m.r)
					}
					g.both(m.r, want)
					noConflicts(t, m.r)
				})
			}
		})
	}
}

// Random changes on the MPC, while others are being sent to a cloud that answers in any order. In the end, both have the
// same, and nothing is lost.
func TestRandomChanges(t *testing.T) {
	seeds, _ := strconv.Atoi(os.Getenv("RANDOM_CHANGES")) // GitHub tries more
	if seeds == 0 {
		seeds = 20
	}
	for seed := range seeds {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			ordered(t, map[string]string{"A/1.wav": "1", "A/B/2.wav": "2", "C/3.wav": "3", "4.wav": "4"}, func(t *testing.T, g *rig, m onMPC) {
				randomChanges(t, g, m, rand.New(rand.NewSource(int64(seed))))
			})
		})
	}
}

func randomChanges(t *testing.T, g *rig, m onMPC, rnd *rand.Rand) {
	r := m.r
	m.lax = true
	m.unseen = func() bool { return rnd.Intn(4) == 0 }
	delays := rand.New(rand.NewSource(rnd.Int63()))
	g.slow(r, func() time.Duration { return time.Duration(delays.Intn(3000)) * time.Microsecond })
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for ctx.Err() == nil {
			if err := r.Push(context.Background()); err != nil {
				t.Error(err)
			}
			time.Sleep(time.Millisecond)
		}
	}()
	names := []string{"A", "B", "C", "a", "x.wav", "y.wav", "z.wav", "X.wav"}
	did := []string{}
	for n := range 60 {
		var dirs, all []string
		r.mu.Lock()
		for p, e := range r.ix.Entries {
			if e.Dir {
				dirs = append(dirs, p)
			}
			if p != "" {
				all = append(all, p)
			}
		}
		r.mu.Unlock()
		sort.Strings(dirs)
		sort.Strings(all)
		q := join(dirs[rnd.Intn(len(dirs))], names[rnd.Intn(len(names))])
		taken := false // the MPC's card and OneDrive don't tell upper from lower case
		for _, p := range all {
			taken = taken || strings.EqualFold(p, q)
		}
		if strings.HasSuffix(q, ".wav") && rnd.Intn(3) == 0 && !taken {
			did = append(did, "write "+q)
			m.write(q, fmt.Sprintf("text %d", n))
		} else if len(all) > 0 {
			p := all[rnd.Intn(len(all))]
			switch a, _ := r.Stat(p); {
			case rnd.Intn(4) == 0:
				did = append(did, "delete "+p)
				m.remove(p)
			case !taken && a.Dir != strings.HasSuffix(q, ".wav") && !strings.HasPrefix(strings.ToLower(q)+"/", strings.ToLower(p)+"/"):
				did = append(did, "rename "+p+" to "+q)
				m.rename(p, q)
			case !taken && !strings.HasSuffix(q, ".wav"):
				did = append(did, "mkdir "+q)
				m.mkdir(q)
			case !a.Dir:
				did = append(did, "change "+p)
				m.write(p, fmt.Sprintf("changed, %d", n))
			}
		}
		if t.Failed() {
			break
		}
		time.Sleep(time.Duration(rnd.Intn(2500)) * time.Microsecond)
	}
	cancel()
	wg.Wait()
	texts := func(files map[string]string) string {
		var out []string
		for _, text := range files {
			out = append(out, text)
		}
		sort.Strings(out)
		return strings.Join(out, "|")
	}
	read := func() map[string]string {
		files := map[string]string{}
		filepath.WalkDir(r.FilesDir(), func(full string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				b, _ := os.ReadFile(full)
				rel, _ := filepath.Rel(r.FilesDir(), full)
				files[filepath.ToSlash(rel)] = string(b)
			}
			return nil
		})
		return files
	}
	before := texts(read())
	m.scan()
	for range 4 {
		g.sync(r)
	}
	files := read()
	want := map[string]string{}
	for p, text := range files {
		want[p] = text
	}
	r.mu.Lock()
	for p, e := range r.ix.Entries {
		if e.Dir && p != "" {
			want[p+"/"] = ""
		}
	}
	r.mu.Unlock()
	if after := texts(files); after != before {
		t.Errorf("files on the MPC: %s, before: %s", after, before)
	}
	g.both(r, want)
	if n := len(r.ix.Tomb); n != 0 {
		t.Errorf("%d deletes are left", n)
	}
	if t.Failed() {
		t.Log("done on the MPC:\n" + strings.Join(did, "\n"))
		for _, e := range g.events {
			t.Log(e.Kind, e.Path, e.Text)
		}
	}
}
