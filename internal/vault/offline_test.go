package vault

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"mpccloudsync.com/cloudsync/internal/cloud"
)

// write saves a new file, as MPC does through the mounted folder.
func write(t *testing.T, r *Root, p, text string) {
	t.Helper()
	h, err := r.Create(p, os.O_WRONLY)
	if err != nil {
		t.Fatal(err)
	}
	h.F.WriteString(text)
	h.Wrote()
	h.Close()
	time.Sleep(5 * time.Millisecond)
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// both checks what's in the cloud and on the MPC. Folders end in "/".
func (g *rig) both(r *Root, want map[string]string) {
	g.t.Helper()
	got := remoteList(g.fg, confRemote)
	if len(got) != len(want) {
		g.t.Errorf("in the cloud: %q, want %d", got, len(want))
	}
	for p, text := range want {
		if strings.HasSuffix(p, "/") {
			if !g.fg.Exists(confRemote + "/" + p) {
				g.t.Errorf("%s isn't in the cloud: %q", p, got)
			}
			if a, ok := r.Stat(strings.TrimSuffix(p, "/")); !ok || !a.Dir {
				g.t.Errorf("%s isn't on the MPC", p)
			}
			continue
		}
		if b, ok := g.fg.Get(confRemote + "/" + p); !ok || string(b) != text {
			g.t.Errorf("in the cloud, %s is %q %v, want %q (all: %q)", p, b, ok, text, got)
		}
		if err := r.Fetch(context.Background(), p); err != nil {
			g.t.Errorf("on the MPC, %s: %v", p, err)
		} else if b, err := os.ReadFile(filepath.Join(r.FilesDir(), filepath.FromSlash(p))); err != nil || string(b) != text {
			g.t.Errorf("on the MPC, %s is %q %v, want %q", p, b, err, text)
		}
	}
	oneEntryEach(g.t, r)
	if st := r.Status(); st.Pending != 0 {
		g.t.Errorf("%d changes still waiting", st.Pending)
	}
}

// A file is replaced on the MPC by deleting it and writing a new one, and the change feed still has the old file's last
// upload when the MPC is online again.
func TestReplacedWhileOffline(t *testing.T) {
	for name, text := range map[string]string{"same": "bass v2", "other": "bass v3, longer", "as before": "bass"} {
		t.Run(name, func(t *testing.T) {
			g := newRig(t)
			r := adopted(t, g, KindCloudBacked, map[string]string{"Bass.wav": "bass"})
			g.change(r, "Bass.wav", "bass v2")
			must(t, r.Push(context.Background())) // uploaded; the feed hasn't been read since
			must(t, r.Remove("Bass.wav"))
			write(t, r, "Bass.wav", text)
			g.sync(r)
			g.sync(r)
			g.both(r, map[string]string{"Bass.wav": text})
		})
	}
}

// The same, when the feed was read before the delete reached the cloud, and is applied after it.
func TestLateFeedAfterADelete(t *testing.T) {
	g := newRig(t)
	ctx := context.Background()
	r := adopted(t, g, KindCloudBacked, map[string]string{"Bass.wav": "bass"})
	g.change(r, "Bass.wav", "bass v2")
	must(t, r.Push(ctx))
	asked := time.Now()
	ch, err := g.prov.Delta(ctx, g.cursor)
	must(t, err)
	if len(ch.Items) == 0 {
		t.Fatal("the feed is empty")
	}
	must(t, r.Remove("Bass.wav"))
	must(t, r.Push(ctx))
	write(t, r, "Bass.wav", "bass v2")
	g.cursor = ch.Next
	r.ApplyChanges(ch.Items, asked)
	g.sync(r)
	g.sync(r)
	g.both(r, map[string]string{"Bass.wav": "bass v2"})
}

// Someone changed the file in the cloud too: their version is kept, and so is the new one from the MPC.
func TestReplacedWhileOfflineAndChangedInTheCloud(t *testing.T) {
	for _, again := range []bool{true, false} {
		g := newRig(t)
		r := adopted(t, g, KindCloudBacked, map[string]string{"Bass.wav": "bass"})
		must(t, r.Remove("Bass.wav"))
		if again {
			write(t, r, "Bass.wav", "bass, MPC")
		}
		g.fg.Put(confRemote+"/Bass.wav", []byte("bass, cloud"))
		g.sync(r)
		g.sync(r)
		want := map[string]string{"Bass.wav": "bass, cloud"}
		for _, p := range remoteList(g.fg, confRemote) {
			if strings.Contains(p, "MPC conflict") {
				want[p] = "bass, MPC"
			}
		}
		if (len(want) == 2) != again {
			t.Errorf("in the cloud: %q", remoteList(g.fg, confRemote))
		}
		g.both(r, want)
	}
}

// A new version in the cloud without new content isn't a change by someone else, so the delete goes through.
func TestDeletedAfterATouchInTheCloud(t *testing.T) {
	g := newRig(t)
	r := adopted(t, g, KindCloudBacked, map[string]string{"Bass.wav": "bass"})
	g.fg.Put(confRemote+"/Bass.wav", []byte("bass"))
	must(t, r.Remove("Bass.wav"))
	must(t, r.Push(context.Background()))
	g.sync(r)
	g.both(r, map[string]string{})
}

// Deleted in the cloud and replaced on the MPC.
func TestReplacedWhileDeletedInTheCloud(t *testing.T) {
	g := newRig(t)
	r := adopted(t, g, KindCloudBacked, map[string]string{"Bass.wav": "bass"})
	must(t, r.Remove("Bass.wav"))
	write(t, r, "Bass.wav", "bass")
	g.fg.Remove(confRemote + "/Bass.wav")
	g.sync(r)
	g.sync(r)
	g.both(r, map[string]string{"Bass.wav": "bass"})
}

// A whole folder is deleted and made again.
func TestFolderReplacedWhileOffline(t *testing.T) {
	g := newRig(t)
	r := adopted(t, g, KindCloudBacked, map[string]string{"Kit/Sub/Kick.wav": "kick", "Kit/Snare.wav": "snare"})
	g.change(r, "Kit/Snare.wav", "snare v2")
	must(t, r.Push(context.Background()))
	must(t, r.Remove("Kit/Sub/Kick.wav"))
	must(t, r.Remove("Kit/Snare.wav"))
	must(t, r.Rmdir("Kit/Sub"))
	must(t, r.Rmdir("Kit"))
	must(t, r.Mkdir("Kit"))
	must(t, r.Mkdir("Kit/Sub"))
	write(t, r, "Kit/Sub/Kick.wav", "kick")
	write(t, r, "Kit/Snare.wav", "snare v2")
	g.sync(r)
	g.sync(r)
	g.both(r, map[string]string{"Kit/": "", "Kit/Sub/": "", "Kit/Sub/Kick.wav": "kick", "Kit/Snare.wav": "snare v2"})
}

// Files are moved out of a folder, and the folder is deleted, before the cloud knows about either. Deleting the folder
// there first would delete the files with it.
func TestMovedOutOfADeletedFolder(t *testing.T) {
	setup := func(t *testing.T) (*rig, *Root) {
		g := newRig(t)
		r := adopted(t, g, KindCloudBacked, map[string]string{"Old/Sub/Kick.wav": "kick", "Old/Snare.wav": "snare", "Other/Hat.wav": "hat"})
		r.mu.Lock() // one of them is only in the cloud
		os.Remove(r.local("Old/Sub/Kick.wav"))
		r.ix.get("Old/Sub/Kick.wav").Local = false
		r.mu.Unlock()
		must(t, r.Mkdir("New"))
		must(t, r.Rename("Old/Sub/Kick.wav", "New/Kick.wav", false))
		must(t, r.Rename("Old/Snare.wav", "New/Snare.wav", false))
		must(t, r.Rmdir("Old/Sub"))
		must(t, r.Rmdir("Old"))
		return g, r
	}
	moved := func(more map[string]string) map[string]string {
		m := map[string]string{"New/": "", "New/Kick.wav": "kick", "New/Snare.wav": "snare"}
		for k, v := range more {
			m[k] = v
		}
		return m
	}
	t.Run("deleted", func(t *testing.T) {
		g, r := setup(t)
		g.sync(r)
		g.sync(r)
		g.both(r, moved(map[string]string{"Other/": "", "Other/Hat.wav": "hat"}))
	})
	t.Run("restarted", func(t *testing.T) {
		g, r := setup(t)
		must(t, r.Save())
		spec := r.Spec
		r, err := Open(spec, r.env)
		must(t, err)
		g.sync(r)
		g.sync(r)
		g.both(r, moved(map[string]string{"Other/": "", "Other/Hat.wav": "hat"}))
	})
	t.Run("made again", func(t *testing.T) {
		g, r := setup(t)
		must(t, r.Mkdir("Old"))
		must(t, r.Mkdir("Old/Sub"))
		must(t, r.Rename("New/Kick.wav", "Old/Sub/Kick.wav", false))
		write(t, r, "Old/Sub/Tom.wav", "tom")
		g.sync(r)
		g.sync(r)
		g.both(r, map[string]string{"New/": "", "New/Snare.wav": "snare", "Old/": "", "Old/Sub/": "", "Old/Sub/Kick.wav": "kick",
			"Old/Sub/Tom.wav": "tom", "Other/": "", "Other/Hat.wav": "hat"})
	})
	t.Run("another takes the name", func(t *testing.T) {
		g, r := setup(t)
		must(t, r.Rename("Other", "Old", false))
		g.sync(r)
		g.sync(r)
		g.both(r, moved(map[string]string{"Old/": "", "Old/Hat.wav": "hat"}))
	})
	t.Run("a new folder takes the name", func(t *testing.T) {
		g, r := setup(t)
		must(t, r.Mkdir("Temp"))
		must(t, r.Rename("Temp", "Old", false))
		must(t, r.Rename("New/Kick.wav", "Old/Kick.wav", false))
		g.sync(r)
		g.sync(r)
		g.both(r, map[string]string{"New/": "", "New/Snare.wav": "snare", "Old/": "", "Old/Kick.wav": "kick", "Other/": "", "Other/Hat.wav": "hat"})
	})
}

// during runs f once, while an upload is on its way.
type during struct {
	cloud.Provider
	f func()
}

func (d *during) Upload(ctx context.Context, parentID, name string, r io.ReaderAt, size int64, mt time.Time, id, ifMatch string, prog func(int64)) (cloud.Item, error) {
	it, err := d.Provider.Upload(ctx, parentID, name, r, size, mt, id, ifMatch, prog)
	if f := d.f; f != nil {
		d.f = nil
		if c, ok := r.(io.Closer); ok && runtime.GOOS == "windows" {
			c.Close() // Windows doesn't replace open files
		}
		f()
	}
	return it, err
}

// A file is saved again, in each of the ways a program can do that, while its last version is still uploading.
func TestReplacedWhileUploading(t *testing.T) {
	for name, save := range map[string]func(*testing.T, *Root, string){
		"deleted and written": func(t *testing.T, r *Root, text string) {
			must(t, r.Remove("Song.xpj"))
			write(t, r, "Song.xpj", text)
		},
		"renamed over": func(t *testing.T, r *Root, text string) {
			write(t, r, "Song.new", text)
			must(t, r.Rename("Song.new", "Song.xpj", false))
		},
		"deleted, then renamed": func(t *testing.T, r *Root, text string) {
			write(t, r, "Song.new", text)
			must(t, r.Remove("Song.xpj"))
			must(t, r.Rename("Song.new", "Song.xpj", false))
		},
	} {
		for _, text := range []string{"v1", "v2", "v3, longer"} {
			for _, first := range []bool{false, true} { // the upload under way is the file's first
				t.Run(name+", "+text, func(t *testing.T) {
					g := newRig(t)
					files := map[string]string{"Song.xpj": "v1"}
					if first {
						files = nil
					}
					r := adopted(t, g, KindCloudBacked, files)
					d := &during{Provider: g.prov}
					r.env.Provider = func() (cloud.Provider, error) { return d, nil }
					if first {
						write(t, r, "Song.xpj", "v2")
					} else {
						g.change(r, "Song.xpj", "v2")
					}
					d.f = func() { save(t, r, text) }
					must(t, r.Push(context.Background()))
					if d.f != nil {
						t.Fatal("nothing was uploaded")
					}
					g.sync(r)
					g.sync(r)
					g.both(r, map[string]string{"Song.xpj": text})
				})
			}
		}
	}
}

// noNet is a network without internet: every request fails.
type noNet struct{ asked chan struct{} }

func (n noNet) RoundTrip(*http.Request) (*http.Response, error) {
	select {
	case n.asked <- struct{}{}:
	default:
	}
	return nil, &net.DNSError{Err: "no internet", Name: "example.com"}
}

// Opening a file that's only in the cloud says within seconds that the MPC is offline, even when the file was already
// being downloaded in the background, which is tried for longer.
func TestOpenWhileOffline(t *testing.T) {
	setup := func(t *testing.T) (*Root, noNet) {
		g := newRig(t)
		r := adopted(t, g, KindCloudBacked, nil)
		g.fg.Put(confRemote+"/Bass.wav", []byte("bass"))
		g.sync(r)
		n := noNet{make(chan struct{}, 1)}
		g.prov.HTTP, g.prov.Bulk = &http.Client{Transport: n}, &http.Client{Transport: n}
		g.prov.Sleep, g.prov.Link = nil, &cloud.Link{}
		return r, n
	}
	open := func(t *testing.T, r *Root, most time.Duration) {
		t.Helper()
		began := time.Now()
		_, err := r.OpenFile(context.Background(), "Bass.wav", os.O_RDONLY)
		if !errors.Is(err, cloud.ErrOffline) || time.Since(began) > most {
			t.Errorf("after %v: %v", time.Since(began).Round(time.Second), err)
		}
	}
	t.Run("no internet", func(t *testing.T) {
		t.Parallel()
		r, _ := setup(t)
		open(t, r, 12*time.Second)
	})
	t.Run("no network", func(t *testing.T) {
		t.Parallel()
		r, _ := setup(t)
		r.env.Connected = func() bool { return false }
		open(t, r, time.Second)
	})
	t.Run("downloading already", func(t *testing.T) {
		t.Parallel()
		r, n := setup(t)
		done := make(chan error, 1)
		go func() { done <- r.Fetch(context.Background(), "Bass.wav") }()
		<-n.asked
		open(t, r, 14*time.Second)
		<-done
	})
}
