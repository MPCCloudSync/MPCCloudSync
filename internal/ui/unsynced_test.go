package ui

import (
	"image"
	"strings"
	"testing"

	"mpccloudsync.com/cloudsync/internal/app"
	"mpccloudsync.com/cloudsync/internal/testdir"
	"mpccloudsync.com/cloudsync/internal/vault"
)

// A folder is only said to be stuck when nothing is moving: "can't sync now: Uploading" was wrong.
func TestStuckWhy(t *testing.T) {
	up := []vault.Progress{{Path: "a.wav", Done: 1, Total: 10, Up: true}}
	for _, c := range []struct {
		state   string
		pending int
		moving  []vault.Progress
		stuck   bool
	}{
		{"ok", 3, nil, false}, {"syncing", 3, up, false}, {"error", 3, up, false}, {"offline", 0, nil, false},
		{"error", 3, nil, true}, {"offline", 3, nil, true}, {"signin", 3, nil, true}, {"paused", 3, nil, true}, {"waiting", 3, nil, true},
	} {
		why := stuckWhy(app.RootView{Status: vault.Status{State: c.state, Pending: c.pending, Transfers: c.moving}})
		if (why != "") != c.stuck {
			t.Errorf("%s, %d waiting, %d moving: %q", c.state, c.pending, len(c.moving), why)
		}
	}
}

// Uninstall asks about changes that haven't synced, and only then. Finish syncing doesn't uninstall, and neither does the
// end of the syncing: that's always a tap and a confirmation.
func TestUninstallAsksAboutWaitingChanges(t *testing.T) {
	a, err := app.New(app.Options{Dir: testdir.New(t), ClientID: "c", NoMount: true})
	if err != nil {
		t.Fatal(err)
	}
	u := New(a, "test")
	u.mu.Lock()
	defer u.mu.Unlock()
	snap := func(pending int, state string) *app.Snapshot {
		r := app.RootView{ID: "r", Label: "Projects", Kind: string(vault.KindCloudBacked), Status: vault.Status{State: state, Pending: pending}}
		for i := 0; i < pending; i++ {
			r.Waiting = append(r.Waiting, vault.WaitingChange{Path: strings.Repeat("x", i+1) + ".xpj", Kind: "upload", Why: "Waiting to upload."})
		}
		return &app.Snapshot{Roots: []app.RootView{r}}
	}
	// tap taps a button of the bottom row: 0 is the rightmost
	tap := func(s *app.Snapshot, i int) {
		t.Helper()
		u.renderLocked(s)
		for _, h := range u.hits {
			if h.action != nil && h.r.Dy() == 72 && h.r == image.Rect(u.w-328-i*324, h.r.Min.Y, u.w-28-i*324, h.r.Max.Y) {
				h.action()
				return
			}
		}
		t.Fatalf("%T has no button %d", u.top(), i)
	}
	open := func(s *app.Snapshot) {
		t.Helper()
		u.modal = nil
		u.Home()
		u.Push(&uninstallScreen{measured: true, download: map[string]bool{}})
		tap(s, 0)
	}

	open(snap(0, "ok"))
	if _, ok := u.top().(*uninstallScreen); !ok || u.modal == nil || strings.Contains(u.modal.text, "synced yet") {
		t.Fatalf("nothing waiting: %T, %+v", u.top(), u.modal)
	}

	open(snap(2, "offline"))
	q, ok := u.top().(*unsyncedScreen)
	if !ok || u.modal != nil {
		t.Fatalf("two changes waiting: %T, %+v", u.top(), u.modal)
	}
	tap(snap(2, "offline"), 0) // Uninstall now
	if u.modal == nil || !strings.HasPrefix(u.modal.text, "2 changes haven't synced yet.") {
		t.Fatalf("Uninstall now: %+v", u.modal)
	}

	u.modal = nil
	tap(snap(1, "ok"), 1) // Finish syncing
	if !q.syncing || u.modal != nil {
		t.Fatalf("Finish syncing: %v, %+v", q.syncing, u.modal)
	}
	u.renderLocked(snap(0, "ok"))
	if u.top() != Screen(q) || u.modal != nil {
		t.Fatal("it uninstalls on its own when the syncing is done")
	}
	tap(snap(0, "ok"), 0) // Uninstall
	if u.modal == nil || strings.Contains(u.modal.text, "synced yet") {
		t.Fatalf("after syncing: %+v", u.modal)
	}
}
