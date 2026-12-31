package vault

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"mpccloudsync.com/cloudsync/internal/cloud"
)

// The cloud can have a version from this MPC that the list doesn't know of, because the connection was lost before the
// answer. That's no conflict, however Cloud Sync finds out, and whatever was saved since.
func TestLostAnswer(t *testing.T) {
	for _, isNew := range []bool{true, false} {
		for _, feedFirst := range []bool{true, false} {
			for _, more := range []string{"", "c"} {
				for _, restart := range []bool{false, true} {
					name := map[bool]string{true: "new", false: "known"}[isNew] + map[bool]string{true: ", feed first", false: ", upload first"}[feedFirst] +
						map[bool]string{true: ", unchanged", false: ", changed again"}[more == ""] + map[bool]string{true: ", restarted", false: ""}[restart]
					t.Run(name, func(t *testing.T) {
						bothKinds(t, func(t *testing.T, q *quietRig) {
							q.later(0)
							want := "b"
							if !isNew {
								q.add("take.wav", "a")
								q.later(quiet)
								q.take()
								want = "ab"
							}
							q.add("take.wav", "b")
							q.lost = true
							q.clock = q.clock.Add(quiet)
							if err := q.r.Push(context.Background()); !errors.Is(err, cloud.ErrOffline) {
								t.Fatalf("the answer isn't lost: %v", err)
							}
							q.lost = false
							if b, _ := q.fg.Get("/MPCCloudSync/One/Projects/take.wav"); string(b) != want {
								t.Fatalf("the cloud has %q", b)
							}
							if more != "" {
								q.add("take.wav", more)
							}
							if restart {
								must(t, q.r.Save())
								again, err := Open(q.r.Spec, q.r.env)
								must(t, err)
								q.use(again)
							}
							if feedFirst {
								q.take()
							}
							for range 3 { // the wait can start over after a restart
								q.later(quiet)
								q.take()
							}
							q.noConflict("take.wav", want+more)
						})
					})
				}
			}
		}
	}
}

// The same change on the MPC and in the cloud isn't a conflict either.
func TestSameChangeOnBothSides(t *testing.T) {
	bothKinds(t, func(t *testing.T, q *quietRig) {
		for i, feedFirst := range []bool{true, false} {
			name := []string{"one.wav", "two.wav"}[i]
			q.later(0)
			q.add(name, "a")
			q.later(quiet)
			q.take()
			q.add(name, "b")
			q.fg.Put("/MPCCloudSync/One/Projects/"+name, []byte("ab"))
			if feedFirst {
				q.take()
			}
			q.later(quiet)
			q.take()
			if b, _ := q.fg.Get("/MPCCloudSync/One/Projects/" + name); string(b) != "ab" || readFile(t, filepath.Join(q.dir, name)) != "ab" {
				t.Fatalf("%s: the cloud has %q", name, b)
			}
		}
		eq(t, remoteList(q.fg, "/MPCCloudSync/One/Projects"), []string{"one.wav", "two.wav"})
		if st := q.r.Status(); st.Pending != 0 || st.Problems != 0 || st.Conflicts != 0 {
			t.Fatalf("%+v", st)
		}
	})
}

// A different change with the same size still is one: both versions are kept.
func TestOtherChangeOnBothSides(t *testing.T) {
	bothKinds(t, func(t *testing.T, q *quietRig) {
		q.later(0)
		q.add("take.wav", "a")
		q.later(quiet)
		q.take()
		q.add("take.wav", "b")
		q.fg.Put("/MPCCloudSync/One/Projects/take.wav", []byte("xy"))
		q.take()
		q.later(quiet)
		q.take()
		q.later(quiet)
		l := remoteList(q.fg, "/MPCCloudSync/One/Projects")
		if len(l) != 2 {
			t.Fatalf("the cloud has %q, want both versions", l)
		}
		for _, name := range l {
			want := "ab"
			if name == "take.wav" {
				want = "xy"
			}
			if b, _ := q.fg.Get("/MPCCloudSync/One/Projects/" + name); string(b) != want {
				t.Errorf("%s: %q, want %q", name, b, want)
			}
		}
	})
}

// take reads the change feed.
func (q *quietRig) take() {
	q.t.Helper()
	asked := time.Now()
	ch, err := q.prov.Delta(context.Background(), q.cursor)
	if err != nil {
		q.t.Fatal(err)
	}
	q.cursor = ch.Next
	q.r.ApplyChanges(ch.Items, asked)
	time.Sleep(2 * time.Millisecond)
}

// noConflict: the one file is the same on the MPC and in the cloud, and there's nothing else.
func (q *quietRig) noConflict(name, text string) {
	q.t.Helper()
	eq(q.t, remoteList(q.fg, "/MPCCloudSync/One/Projects"), []string{name})
	if b, _ := q.fg.Get("/MPCCloudSync/One/Projects/" + name); string(b) != text {
		q.t.Errorf("the cloud has %q, want %q", b, text)
	}
	files, err := os.ReadDir(q.dir)
	if err != nil || len(files) != 1 || readFile(q.t, filepath.Join(q.dir, name)) != text {
		q.t.Errorf("the MPC has %v (%v), want only %s with %q", files, err, name, text)
	}
	if st := q.r.Status(); st.Pending != 0 || st.Problems != 0 || st.Conflicts != 0 {
		q.t.Errorf("%+v", st)
	}
	q.evMu.Lock()
	defer q.evMu.Unlock()
	for _, e := range q.events {
		if e.Kind == "conflict" {
			q.t.Errorf("a conflict: %s: %s", e.Path, e.Text)
		}
	}
}

// slowDownload is a cloud whose downloads end only when told, even if they're canceled.
type slowDownload struct {
	cloud.Provider
	once       *sync.Once
	began, end chan struct{}
}

func (s slowDownload) Download(ctx context.Context, id string, off int64, w io.Writer) error {
	s.once.Do(func() { close(s.began) })
	<-s.end
	return s.Provider.Download(context.WithoutCancel(ctx), id, off, w)
}

// After Close, nothing makes the folder's store again: not a download that ends then, not a late save, and no new download.
func TestNothingAfterClose(t *testing.T) {
	q := newQuietRig(t, KindCloudBacked)
	q.later(0)
	for _, name := range []string{"one.wav", "two.wav"} { // one at a time: the rig counts uploads
		q.add(name, "abc")
		q.later(quiet)
	}
	q.clock = q.clock.Add(time.Hour)
	if q.r.FreeUp(true) != 6 {
		t.Fatal("not freed up")
	}
	slow := slowDownload{q.prov, &sync.Once{}, make(chan struct{}), make(chan struct{})}
	q.r.env.Provider = func() (cloud.Provider, error) { return slow, nil }
	ended, closed := make(chan error, 1), make(chan error, 1)
	go func() { ended <- q.r.Fetch(context.Background(), "one.wav") }()
	<-slow.began
	go func() { closed <- q.r.Close() }()
	select {
	case <-closed:
		t.Fatal("it doesn't wait for the download")
	case <-time.After(50 * time.Millisecond):
	}
	close(slow.end)
	must(t, <-closed)
	<-ended
	must(t, os.RemoveAll(q.r.Spec.StoreDir))
	q.r.ApplyChanges(nil, time.Now())
	must(t, q.r.save(true))
	must(t, q.r.Save())
	if err := q.r.Fetch(context.Background(), "two.wav"); err == nil {
		t.Error("it downloads")
	}
	if _, err := os.Stat(q.r.Spec.StoreDir); !os.IsNotExist(err) {
		t.Errorf("the store is there again: %v", err)
	}
}
