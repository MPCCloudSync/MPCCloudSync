package vault

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"mpccloudsync.com/cloudsync/internal/cloud"
)

// sizedProv counts the uploads under way, for large and small files. Large ones wait until all is closed.
type sizedProv struct {
	cloud.Provider
	n          *counts
	smallTakes time.Duration
}

type counts struct {
	mu                 sync.Mutex
	large, small       int
	mostLarge, mostAll int
	smallDone          int
	release            chan struct{}
}

func (s sizedProv) Upload(ctx context.Context, parentID, name string, r io.ReaderAt, size int64, modTime time.Time, existingID, ifMatch string, progress func(done int64)) (cloud.Item, error) {
	n, large := s.n, size > smallUpload
	n.mu.Lock()
	if large {
		n.large++
	} else {
		n.small++
	}
	n.mostLarge, n.mostAll = max(n.mostLarge, n.large), max(n.mostAll, n.large+n.small)
	n.mu.Unlock()
	if large {
		<-n.release
	} else {
		time.Sleep(s.smallTakes)
	}
	it, err := s.Provider.Upload(ctx, parentID, name, r, size, modTime, existingID, ifMatch, progress)
	n.mu.Lock()
	if large {
		n.large--
	} else {
		n.small--
		n.smallDone++
	}
	n.mu.Unlock()
	return it, err
}

// Folders that need extra uploads at the same time get equal shares, and one that no longer needs them leaves its share.
func TestExtraShares(t *testing.T) {
	x, a, b := NewExtra(4), &Root{}, &Root{}
	want := func(r *Root, want bool, why string) <-chan struct{} {
		t.Helper()
		ok, changed := x.take(r)
		if ok != want || ok != (changed == nil) {
			t.Fatalf("%s: got one: %v", why, ok)
		}
		return changed
	}
	for range 4 {
		want(a, true, "a alone")
	}
	wait := want(b, false, "all are taken")
	x.give(a)
	select {
	case <-wait:
	default:
		t.Fatal("b isn't told that one is free")
	}
	want(a, false, "a has more than half")
	want(b, true, "b has none")
	x.give(a)
	want(a, false, "a has half")
	want(b, true, "b has less than half")
	x.give(b)
	x.give(b)
	wait = want(a, false, "b can still use its half")
	x.leave(b)
	select {
	case <-wait:
	default:
		t.Fatal("a isn't told that b left")
	}
	want(a, true, "b left")
	want(a, true, "b left")
	if x.used != 4 {
		t.Fatalf("%d in use", x.used)
	}
}

// Two folders share the extra uploads. Large files never use them, and small files don't wait for the large ones.
func TestExtraUploads(t *testing.T) {
	was := smallUpload
	smallUpload = 1000
	defer func() { smallUpload = was }()
	g := newRig(t)
	n := &counts{release: make(chan struct{})}
	extra := NewExtra(3)
	var roots []*Root
	for i := range 2 {
		local := t.TempDir()
		for f := range 4 {
			os.WriteFile(filepath.Join(local, fmt.Sprintf("A large %d.wav", f)), make([]byte, 2000), 0o644) // first in line
		}
		for f := range 20 {
			os.WriteFile(filepath.Join(local, fmt.Sprintf("hit %02d.wav", f)), []byte(fmt.Sprint(i, f)), 0o644)
		}
		r := g.root(KindBackup, fmt.Sprintf("/MPCCloudSync/One/Folder %d", i), local)
		r.env.Provider = func() (cloud.Provider, error) { return sizedProv{g.prov, n, 20 * time.Millisecond}, nil }
		r.env.Extra = extra
		if err := r.Scan(); err != nil {
			t.Fatal(err)
		}
		roots = append(roots, r)
	}
	time.Sleep(5 * time.Millisecond) // the quiet period
	var wg sync.WaitGroup
	for _, r := range roots {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := r.Push(context.Background()); err != nil {
				t.Error(err)
			}
		}()
	}
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		n.mu.Lock()
		done := n.smallDone
		n.mu.Unlock()
		if done == 40 {
			break
		}
		if time.Now().After(end) {
			close(n.release)
			wg.Wait()
			t.Fatalf("%d of 40 small files uploaded while the large ones did", done)
		}
	}
	close(n.release)
	wg.Wait()
	if n.mostLarge != 2*PushWorkers || n.mostAll > 2*PushWorkers+3 {
		t.Errorf("at once: %d large, %d in all", n.mostLarge, n.mostAll)
	}
	if extra.used != 0 || len(extra.held) != 0 {
		t.Errorf("%d extra uploads are in use afterward", extra.used)
	}
	for i, r := range roots {
		if got := len(remoteList(g.fg, fmt.Sprintf("/MPCCloudSync/One/Folder %d", i))); got != 24 || r.Status().Pending != 0 {
			t.Errorf("folder %d: %d files in the cloud, %d waiting", i, got, r.Status().Pending)
		}
	}
}
