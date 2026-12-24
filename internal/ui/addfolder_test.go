package ui

import (
	"image"
	"testing"
	"time"

	"mpccloudsync.com/cloudsync/internal/app"
	"mpccloudsync.com/cloudsync/internal/testdir"
	"mpccloudsync.com/cloudsync/internal/vault"
)

// + Add folder asks where the files are now. A folder on the MPC: with two accounts, none is picked for it, so Start
// can't be tapped until an account is; with one, it's that one. A folder in the cloud: only OneDrive
// accounts are listed, and with one, it's that one. With only Google Drive, a folder in the cloud isn't offered.
func TestAddFolderFlow(t *testing.T) {
	a, err := app.New(app.Options{Dir: testdir.New(t), ClientID: "c", NoMount: true})
	if err != nil {
		t.Fatal(err)
	}
	u := New(a, "test")
	two := app.Snapshot{Accounts: []app.AccountView{
		{ID: "gd-1", Label: "Google Drive", Provider: "gdrive"},
		{ID: "od-1", Label: "OneDrive - Contoso", Provider: "onedrive"},
	}}
	u.mu.Lock()
	u.startAdd(&two)
	_, ok := u.top().(*addFolderScreen)
	u.mu.Unlock()
	if !ok {
		t.Fatalf("+ Add folder opened %T", u.top())
	}

	// on the MPC, two accounts: Start only once one is tapped (and a type)
	w := &workModeScreen{local: "/media/SD/Projects", mode: vault.KindBackup}
	render := func(scr Screen, s *app.Snapshot) []hit {
		u.mu.Lock()
		defer u.mu.Unlock()
		u.Home()
		u.Push(scr)
		u.renderLocked(s)
		return append([]hit(nil), u.hits...)
	}
	starts := func(hits []hit) bool {
		for _, h := range hits {
			if h.action != nil && h.r.Min.X == u.w-360 && h.r.Dy() == 72 {
				return true
			}
		}
		return false
	}
	if starts(render(w, &two)) {
		t.Fatal("Start can be tapped before an account is chosen")
	}
	for _, h := range render(w, &two) { // the second account card
		if h.action != nil && h.r.Min.X > u.w/2 && h.r.Dy() == 72 && h.r.Min.Y < 300 {
			h.action()
		}
	}
	if w.acct != "od-1" || !starts(render(w, &two)) {
		t.Fatalf("after tapping the account: %q", w.acct)
	}
	if starts(render(&workModeScreen{local: "/media/SD/Projects", acct: "od-1"}, &two)) {
		t.Fatal("Start can be tapped before a folder type is chosen")
	}

	// in the cloud: only OneDrive accounts are listed
	rows := func(s *app.Snapshot) (n int) {
		for _, h := range render(&cloudAccountScreen{}, s) {
			if h.action != nil && h.r.Min.X == 28 && h.r.Dy() == 100 {
				n++
			}
		}
		return
	}
	three := two
	three.Accounts = append(three.Accounts[:2:2], app.AccountView{ID: "od-2", Label: "OneDrive", Provider: "onedrive"})
	if rows(&two) != 1 || rows(&three) != 2 {
		t.Fatalf("%d and %d accounts are listed; want the OneDrive ones, 1 and 2", rows(&two), rows(&three))
	}
	u.mu.Lock()
	u.startAddCloud(two, "")
	r, ok := u.top().(*remoteBrowseScreen)
	u.mu.Unlock()
	if !ok || r.acct != "od-1" {
		t.Fatalf("in the cloud, with one OneDrive account: %T", u.top())
	}

	// + Add folder: both choices with a OneDrive account, only the MPC with Google Drive alone
	cards := func(s *app.Snapshot) (n int) {
		for _, h := range render(&addFolderScreen{}, s) {
			if h.action != nil && h.r.Min.Y > 76 && h.r.Dy() > 200 {
				n++
			}
		}
		return
	}
	google := app.Snapshot{Accounts: two.Accounts[:1]}
	if cards(&two) != 2 || cards(&google) != 1 {
		t.Fatalf("+ Add folder offers %d and %d choices; want 2 and 1", cards(&two), cards(&google))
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
