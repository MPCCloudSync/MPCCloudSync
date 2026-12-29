package vault

import (
	"context"
	"fmt"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"mpccloudsync.com/cloudsync/internal/cloud"
)

// These tests are about MPC saving a project over an earlier one, which it first sets aside (aside.go).

// sentLog notes what's sent to the cloud.
type sentLog struct {
	cloud.Provider
	mu  sync.Mutex
	all []string
}

func (s *sentLog) note(what string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.all = append(s.all, what)
}

func (s *sentLog) take() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	sort.Strings(s.all)
	all := strings.Join(s.all, ", ")
	s.all = nil
	return all
}

func (s *sentLog) Upload(ctx context.Context, parentID, name string, f io.ReaderAt, size int64, mtime time.Time, id, etag string, progress func(int64)) (cloud.Item, error) {
	what := "new version of "
	if id == "" {
		what = "new "
	}
	s.note(what + name)
	return s.Provider.Upload(ctx, parentID, name, f, size, mtime, id, etag, progress)
}

func (s *sentLog) Delete(ctx context.Context, id, ifMatch string) error {
	it, _ := s.Provider.Item(ctx, id)
	s.note("delete " + it.Name)
	return s.Provider.Delete(ctx, id, ifMatch)
}

func (s *sentLog) Move(ctx context.Context, id, newParentID, newName, ifMatch string) (cloud.Item, error) {
	s.note("move " + newName)
	return s.Provider.Move(ctx, id, newParentID, newName, ifMatch)
}

func (s *sentLog) Mkdir(ctx context.Context, parentID, name string) (cloud.Item, error) {
	s.note("new folder " + name)
	return s.Provider.Mkdir(ctx, parentID, name)
}

// project is a saved project, in the folder Songs.
var project = map[string]string{"Songs/P.xpj": "v1", "Songs/P_[ProjectData]/kick.wav": "kick", "Songs/P_[ProjectData]/snare.wav": "snare",
	"Songs/P_[ProjectData]/Sub/hat.wav": "hat", "Songs/P_[ProjectData]/old.wav": "old", "Songs/other.wav": "other"}

// saves saves the project with text in it, as MPC does. The sample old isn't in it anymore, and the sample add is new.
// step is called after each step.
func (m onMPC) saves(text, old, add string, step func()) {
	m.t.Helper()
	const aside, data = "Songs/" + asideName, "Songs/P_[ProjectData]"
	do := func(f func()) { m.t.Helper(); f(); step() }
	do(func() { m.mkdir(aside) })
	do(func() { m.rename("Songs/P.xpj", aside+"/P.xpj") })
	do(func() { m.rename(data, aside+"/P_[ProjectData]") })
	do(func() { m.mkdir(data) })
	kids, err := os.ReadDir(m.file(aside + "/P_[ProjectData]"))
	must(m.t, err)
	for _, k := range kids {
		if k.Name() != old {
			do(func() { m.rename(aside+"/P_[ProjectData]/"+k.Name(), data+"/"+k.Name()) })
		}
	}
	do(func() { m.write(data+"/"+add, add) })
	do(func() { m.write("Songs/P.xpj", text[:1]) })
	do(func() { m.write("Songs/P.xpj", text) })
	if old != "" {
		do(func() { m.remove(aside + "/P_[ProjectData]/" + old) })
	}
	do(func() { m.remove(aside + "/P_[ProjectData]") })
	do(func() { m.remove(aside + "/P.xpj") })
	do(func() { m.remove(aside) })
}

// projects runs f for a Cloud Sync Folder, and for a Backup Folder with and without Delete from the cloud too.
func projects(t *testing.T, f func(t *testing.T, g *rig, m onMPC, sent *sentLog)) {
	for _, k := range []string{"sync", "backup", "backup that deletes"} {
		t.Run(k, func(t *testing.T) {
			g := newRig(t)
			kind := KindBackup
			if k == "sync" {
				kind = KindCloudBacked
			}
			r := adopted(t, g, kind, project)
			r.Spec.MirrorDeletes = k == "backup that deletes"
			sent := &sentLog{Provider: g.prov}
			r.env.Provider = func() (cloud.Provider, error) { return sent, nil }
			// Linux doesn't report a move into the hidden folder as one, because that folder isn't watched
			f(t, g, onMPC{t: t, r: r, unseen: func() bool { return true }}, sent)
		})
	}
}

// saved is what the cloud has after a save.
func saved(r *Root, text, old string, add ...string) map[string]string {
	want := map[string]string{"Songs/": "", "Songs/P_[ProjectData]/": "", "Songs/P_[ProjectData]/Sub/": ""}
	for p, text := range project {
		if p != "Songs/P_[ProjectData]/"+old {
			want[p] = text
		}
	}
	want["Songs/P.xpj"] = text
	for _, a := range add {
		want["Songs/P_[ProjectData]/"+a] = a
	}
	return want
}

// A save is a new version of the same project in the cloud. Its samples aren't sent again, and nothing else changes there.
func TestProjectSaved(t *testing.T) {
	for _, often := range []bool{false, true} { // whether it syncs after each step of the save, too
		t.Run(fmt.Sprint("often ", often), func(t *testing.T) {
			projects(t, func(t *testing.T, g *rig, m onMPC, sent *sentLog) {
				r := m.r
				ids := map[string]string{}
				for _, p := range []string{"Songs/P.xpj", "Songs/P_[ProjectData]", "Songs/P_[ProjectData]/kick.wav", "Songs/P_[ProjectData]/Sub/hat.wav"} {
					ids[p] = ridOf(r, p)
				}
				step := func() {}
				if often {
					step = func() {
						g.sync(r)
						if b, ok := g.fg.Get(confRemote + "/Songs/P.xpj"); !ok || len(b) == 0 {
							t.Errorf("during the save, the project in the cloud is %q %v", b, ok)
						}
						if b, _ := g.fg.Get(confRemote + "/Songs/P_[ProjectData]/kick.wav"); string(b) != "kick" {
							t.Error("during the save, a sample isn't in the cloud")
						}
						if st := r.Status(); st.Problems+st.Conflicts > 0 {
							t.Errorf("during the save: %+v", st)
						}
					}
				}
				mirror := r.Spec.Kind != KindBackup || r.Spec.MirrorDeletes
				m.saves("v2, longer", "old.wav", "new.wav", step)
				g.sync(r)
				want := "new new.wav, new version of P.xpj"
				if often {
					want = "new new.wav, new version of P.xpj, new version of P.xpj" // it was synced while MPC wrote it
				}
				if mirror {
					want = "delete old.wav, " + want
				}
				if got := sent.take(); got != want {
					t.Errorf("sent: %s\nwant: %s", got, want)
				}
				m.saves("v3", "", "newer.wav", func() {})
				g.sync(r)
				if got, want := sent.take(), "new newer.wav, new version of P.xpj"; got != want {
					t.Errorf("sent the second time: %s\nwant: %s", got, want)
				}
				for p, id := range ids {
					if now := ridOf(r, p); now != id {
						t.Errorf("%s is another item in the cloud now: %s, was %s", p, now, id)
					}
				}
				all := saved(r, "v3", "old.wav", "new.wav", "newer.wav")
				if !mirror {
					if b, _ := g.fg.Get(confRemote + "/Songs/P_[ProjectData]/old.wav"); string(b) != "old" {
						t.Error("the backup lost the sample that isn't in the project anymore")
					}
					g.fg.Remove(confRemote + "/Songs/P_[ProjectData]/old.wav")
				}
				g.both(r, all)
				noConflicts(t, r)
			})
		})
	}
}

// The MPC is turned off while it saves. Until then nothing was sent, so the cloud has the project as it was. The hidden
// folder remains on the MPC, and it isn't waiting for anything.
func TestTurnedOffWhileSaving(t *testing.T) {
	projects(t, func(t *testing.T, g *rig, m onMPC, sent *sentLog) {
		n := 0
		func() {
			defer func() { recover() }()
			m.saves("v2", "old.wav", "new.wav", func() {
				if n++; n == 6 {
					panic("off")
				}
			})
		}()
		must(t, m.r.Save())
		r := g.reopen(m.r)
		r.env.Provider = func() (cloud.Provider, error) { return sent, nil }
		r.Scan()
		must(t, r.Relist(context.Background()))
		g.sync(r)
		if got := sent.take(); got != "" {
			t.Errorf("sent: %s", got)
		}
		for p, text := range project {
			if b, _ := g.fg.Get(confRemote + "/" + p); string(b) != text {
				t.Errorf("in the cloud, %s is %q, want %q", p, b, text)
			}
		}
		if st := r.Status(); st.Pending+st.Problems+st.Conflicts != 0 {
			t.Errorf("%+v", st)
		}
		if w, _ := r.WaitingChanges(10); len(w) != 0 {
			t.Errorf("waiting: %+v", w)
		}
		if _, due := r.nextDue(); due {
			t.Error("something is due")
		}
		// the project is saved again: what MPC does with the leftover isn't known, so it's as if it was deleted
		m.r = r
		m.remove("Songs/" + asideName)
		m.write("Songs/P.xpj", "v2")
		g.sync(r)
		if b, _ := g.fg.Get(confRemote + "/Songs/other.wav"); string(b) != "other" {
			t.Error("another file is gone")
		}
		if st := r.Status(); st.Pending+st.Problems != 0 {
			t.Errorf("after the leftover was deleted: %+v", st)
		}
	})
}

// The project is saved again and again, while the cloud answers in any order.
func TestProjectSavedOften(t *testing.T) {
	for seed := range 10 {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			projects(t, func(t *testing.T, g *rig, m onMPC, _ *sentLog) {
				r := m.r
				rnd := rand.New(rand.NewSource(int64(seed)))
				delays := rand.New(rand.NewSource(int64(seed) + 100))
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
				var add []string
				for n := range 5 {
					add = append(add, fmt.Sprintf("new %d.wav", n))
					m.saves(fmt.Sprintf("v%d", n+2), "", add[n], func() { time.Sleep(time.Duration(rnd.Intn(2500)) * time.Microsecond) })
				}
				cancel()
				wg.Wait()
				m.scan()
				for range 4 {
					g.sync(r)
				}
				g.both(r, saved(r, "v6", "", add...))
				noConflicts(t, r)
			})
		})
	}
}

// The same with the real events of Linux, and with the time that MPC takes.
func TestWatchProjectSaved(t *testing.T) {
	for _, mirror := range []bool{false, true} {
		t.Run(fmt.Sprint("delete too ", mirror), func(t *testing.T) {
			t.Parallel()
			w := newWatchRig(t)
			w.r.Spec.MirrorDeletes = mirror
			at := func(p string) string { return filepath.Join(w.dir, filepath.FromSlash(p)) }
			for p, text := range project {
				must(t, os.MkdirAll(filepath.Dir(at(p)), 0o755))
				must(t, os.WriteFile(at(p), []byte(text), 0o644))
			}
			w.start()
			w.once("P.xpj", "Songs/P.xpj", "v1")
			w.once("old.wav", "Songs/P_[ProjectData]/old.wav", "old")
			w.once("hat.wav", "Songs/P_[ProjectData]/Sub/hat.wav", "hat")
			id := ridOf(w.r, "Songs/P.xpj")

			aside, data := at("Songs/"+asideName), at("Songs/P_[ProjectData]")
			must(t, os.Mkdir(aside, 0o755))
			must(t, os.Rename(at("Songs/P.xpj"), aside+"/P.xpj"))
			must(t, os.Rename(data, aside+"/P_[ProjectData]"))
			time.Sleep(3 * time.Second) // it's scanned meanwhile
			must(t, os.Mkdir(data, 0o755))
			for _, k := range []string{"kick.wav", "snare.wav", "Sub"} {
				must(t, os.Rename(aside+"/P_[ProjectData]/"+k, data+"/"+k))
			}
			time.Sleep(3 * time.Second)
			must(t, os.WriteFile(at("Songs/P.xpj"), []byte("v2, longer"), 0o644))
			must(t, os.RemoveAll(aside))
			for end := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
				b, _ := w.fg.Get("/P/Songs/P.xpj")
				if string(b) == "v2, longer" && w.fg.Exists("/P/Songs/P_[ProjectData]/old.wav") != mirror {
					break
				}
				if time.Now().After(end) {
					t.Fatalf("the project is %q; %q", b, w.fg.List())
				}
			}
			time.Sleep(watchQuiet + 3*time.Second)
			if now := ridOf(w.r, "Songs/P.xpj"); now != id {
				t.Error("the project is another file in the cloud now")
			}
			w.mu.Lock()
			defer w.mu.Unlock()
			for name, n := range w.uploads {
				if want := map[bool]int{true: 2, false: 1}[name == "P.xpj"]; n != want {
					t.Errorf("%s: %d uploads, want %d", name, n, want)
				}
			}
			if n := len(remoteList(w.fg, "/P")); n != map[bool]int{true: 8, false: 9}[mirror] {
				t.Errorf("in the cloud: %q", remoteList(w.fg, "/P"))
			}
		})
	}
}
