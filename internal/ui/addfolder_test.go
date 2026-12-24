package ui

import (
	"image"
	"testing"
	"time"

	"mpccloudsync.com/cloudsync/internal/app"
	"mpccloudsync.com/cloudsync/internal/device"
	"mpccloudsync.com/cloudsync/internal/testdir"
	"mpccloudsync.com/cloudsync/internal/vault"
)

// + Add folder starts with the account: with none, signing in comes first; with one, it's that one; with more, every
// account is listed, and another can be added. After that, each screen shows only that account and what it can do: a
// folder in the cloud isn't offered for Google Drive. Start needs a folder type.
func TestAddFolderFlow(t *testing.T) {
	a, err := app.New(app.Options{Dir: testdir.New(t), ClientID: "c", NoMount: true})
	if err != nil {
		t.Fatal(err)
	}
	sd := testdir.New(t)
	device.SetDrivesHook(func() []device.Drive { return []device.Drive{{Path: sd, Label: "MPC ONE SD", FS: "exfat"}} })
	defer device.SetDrivesHook(nil)
	u := New(a, "test")
	u.mu.Lock()
	defer u.mu.Unlock()
	gd := app.AccountView{ID: "gd-1", Label: "Google Drive", Provider: "gdrive", State: "ok"}
	od := app.AccountView{ID: "od-1", Label: "OneDrive - Contoso", Provider: "onedrive", State: "ok"}
	od2 := app.AccountView{ID: "od-2", Label: "OneDrive", Provider: "onedrive", State: "signin"}
	all := &app.Snapshot{Accounts: []app.AccountView{gd, od, od2}}

	// tap taps the i-th thing on the top screen that match accepts, and returns how many there are
	tap := func(s *app.Snapshot, i int, match func(image.Rectangle) bool) (n int) {
		t.Helper()
		u.renderLocked(s)
		var hits []hit
		for _, h := range u.hits {
			if h.action != nil && match(h.r) {
				hits = append(hits, h)
			}
		}
		if i >= 0 {
			if i >= len(hits) {
				t.Fatalf("%T has %d of them, not %d", u.top(), len(hits), i+1)
			}
			hits[i].action()
		}
		return len(hits)
	}
	row := func(r image.Rectangle) bool { return r.Min.X == 28 && r.Dy() == 100 }
	card := func(r image.Rectangle) bool { return r.Min.Y > 76 && r.Dy() > 200 }
	bottomRight := func(r image.Rectangle) bool { return r.Min.X == u.w-360 && r.Dy() == 72 }

	u.startAdd(&app.Snapshot{})
	if _, ok := u.top().(*providerScreen); !ok {
		t.Fatalf("with no account, + Add folder opened %T", u.top())
	}
	for _, only := range []app.AccountView{gd, od} {
		u.Home()
		u.startAdd(&app.Snapshot{Accounts: []app.AccountView{only}})
		if f, ok := u.top().(*addFolderScreen); !ok || f.acct != only.ID {
			t.Fatalf("with only %s, + Add folder opened %T %+v", only.ID, u.top(), u.top())
		}
	}

	// more than one: every account, and one more row to add another
	u.Home()
	u.startAdd(all)
	if n := tap(all, 3, row); n != 4 {
		t.Fatalf("%d rows; want 3 accounts and Add another account", n)
	}
	if _, ok := u.top().(*providerScreen); !ok {
		t.Fatalf("Add another account opened %T", u.top())
	}

	for i, want := range all.Accounts {
		u.Home()
		u.startAdd(all)
		tap(all, i, row)
		if f, ok := u.top().(*addFolderScreen); !ok || f.acct != want.ID {
			t.Fatalf("row %d opened %T %+v; want %s", i, u.top(), u.top(), want.ID)
		}
		choices := 2
		if want.Provider == "gdrive" {
			choices = 1
		}
		if n := tap(all, choices-1, card); n != choices {
			t.Fatalf("%s offers %d choices; want %d", want.ID, n, choices)
		}
		if want.Provider != "gdrive" { // in the cloud: that account's folders
			if r, ok := u.top().(*remoteBrowseScreen); !ok || r.acct != want.ID {
				t.Fatalf("in the cloud, %s opened %T %+v", want.ID, u.top(), u.top())
			}
			u.Pop()
			tap(all, 0, card)
		}
		tap(all, 0, bottomRight) // Use this folder
		w, ok := u.top().(*workModeScreen)
		if !ok || w.acct != want.ID || w.local != sd {
			t.Fatalf("on the MPC, %s ended on %T %+v", want.ID, u.top(), u.top())
		}
		// the account is shown, not asked again: the only choices are the two types
		if n := tap(all, -1, func(r image.Rectangle) bool { return r.Min.Y > 76 }); n != 2 {
			t.Fatalf("%d things to tap before a type is chosen; want 2", n)
		}
		tap(all, 1, card)
		if w.mode != vault.KindBackup || tap(all, -1, bottomRight) != 1 {
			t.Fatalf("after choosing a type: %q, and Start can't be tapped", w.mode)
		}
	}

	// in the cloud, the drive for cloud files comes first if there's none
	u.Home()
	none := &app.Snapshot{Accounts: []app.AccountView{od}, NeedsStorage: true}
	u.startAdd(none)
	tap(none, 1, card)
	if _, ok := u.top().(*driveScreen); !ok {
		t.Fatalf("without a drive for cloud files: %T", u.top())
	}

	// the account was signed out meanwhile
	for _, sc := range []Screen{&addFolderScreen{acct: "gone"}, &workModeScreen{local: sd, acct: "gone"}} {
		u.Home()
		u.Push(sc)
		u.renderLocked(all)
		if u.top() == sc {
			t.Fatalf("%T stays without its account", sc)
		}
	}
}

// Tapping an entry in Sync history opens it in full.
func TestHistoryEntryOpensDetails(t *testing.T) {
	a, err := app.New(app.Options{Dir: testdir.New(t), ClientID: "c", NoMount: true})
	if err != nil {
		t.Fatal(err)
	}
	u := New(a, "test")
	ev := vault.Event{Time: time.Now(), Root: "r1", Kind: "error", Path: "Song/Kick.wav", Text: "not found"}
	s := app.Snapshot{Roots: []app.RootView{{ID: "r1", Label: "Projects"}}, Activity: []vault.Event{ev}}
	u.mu.Lock()
	u.Push(&activityScreen{root: "r1", label: "Projects"})
	u.renderLocked(&s)
	var row image.Rectangle
	for _, h := range u.hits {
		if h.action != nil && h.r.Dy() == rowH {
			row = h.r
		}
	}
	u.mu.Unlock()
	if row.Empty() {
		t.Fatal("the entry isn't tappable")
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	for _, h := range u.hits {
		if h.action != nil && h.r == row {
			h.action()
		}
	}
	if es, ok := u.top().(*eventScreen); !ok || es.e.Path != "Song/Kick.wav" || es.label != "Projects" {
		t.Fatalf("after tapping: %T", u.top())
	}
}
