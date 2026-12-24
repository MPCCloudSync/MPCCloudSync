package ui

import (
	"image"
	"os"
	"path/filepath"
	"testing"

	"mpccloudsync.com/cloudsync/internal/app"
	"mpccloudsync.com/cloudsync/internal/device"
	"mpccloudsync.com/cloudsync/internal/testdir"
	"mpccloudsync.com/cloudsync/internal/vault"
)

// After signing in to a new account, Add a folder opens with that account chosen, whichever cloud it is. After
// Google Drive, which shows Cloud Sync no folders it didn't create, only a folder on the MPC is offered.
// Signing in again to an account that has folders goes back to where it started.
func TestAfterSignIn(t *testing.T) {
	a, err := app.New(app.Options{Dir: testdir.New(t), ClientID: "c", NoMount: true})
	if err != nil {
		t.Fatal(err)
	}
	od := app.AccountView{ID: "od-1", Label: "OneDrive", Email: "someone@contoso.com", Provider: "onedrive", State: "ok"}
	od2 := app.AccountView{ID: "od-2", Label: "OneDrive 2", Email: "someone@outlook.com", Provider: "onedrive", State: "ok"}
	gd := app.AccountView{ID: "gd-1", Label: "Google Drive", Email: "someone@contoso.com", Provider: "gdrive", State: "ok"} // the same address
	folder := app.RootView{ID: "r1", Kind: string(vault.KindBackup), Label: "Projects", Account: "od-1"}
	const onMPC = 0

	for _, tc := range []struct {
		name     string
		accounts []app.AccountView
		roots    []app.RootView
		in       app.AccountView // who signed in
		under    Screen          // the screen the sign-in started from
		card     int             // the card to tap on Add a folder
		want     func(Screen) bool
	}{
		{"onedrive, on the MPC", []app.AccountView{od}, nil, od, nil, onMPC,
			func(s Screen) bool { l, ok := s.(*localBrowseScreen); return ok && l.acct == "od-1" }},
		{"google, on the MPC", []app.AccountView{od, gd}, []app.RootView{folder}, gd, nil, onMPC,
			func(s Screen) bool { l, ok := s.(*localBrowseScreen); return ok && l.acct == "gd-1" }},
		{"google only", []app.AccountView{gd}, nil, gd, nil, onMPC,
			func(s Screen) bool { l, ok := s.(*localBrowseScreen); return ok && l.acct == "gd-1" }},
		{"again, with folders", []app.AccountView{od, gd}, []app.RootView{folder}, od, &accountScreen{id: "od-1"}, -1,
			func(s Screen) bool { l, ok := s.(*accountScreen); return ok && l.id == "od-1" }},
		{"again, without folders", []app.AccountView{od, od2}, []app.RootView{folder}, od2, &accountScreen{id: "od-2"}, onMPC,
			func(s Screen) bool { l, ok := s.(*localBrowseScreen); return ok && l.acct == "od-2" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := New(a, "test")
			s := &app.Snapshot{ClientIDSet: true, Accounts: tc.accounts, Roots: tc.roots,
				SignIn: &app.SignInView{Provider: tc.in.Provider, State: "done", Who: tc.in.Email}}
			u.mu.Lock()
			defer u.mu.Unlock()
			if tc.under != nil {
				u.Push(tc.under)
			}
			u.Push(&signInScreen{provider: tc.in.Provider, started: true})
			u.renderLocked(s)
			if tc.card >= 0 {
				add, ok := u.top().(*addFolderScreen)
				if !ok || add.acct != tc.in.ID || len(u.stack) != 2 {
					t.Fatalf("after signing in: %T %+v, %d screens", u.top(), u.top(), len(u.stack))
				}
				u.toast = ""
				b := u.renderLocked(s)
				if out := os.Getenv("STRESS"); out != "" {
					os.WriteFile(filepath.Join(out, "after-"+tc.name+".png"), b, 0o644)
				}
				var cards []hit
				for _, h := range u.hits {
					if h.action != nil && h.r.Min.Y > 76 && h.r.Dy() > 200 {
						cards = append(cards, h)
					}
				}
				want := 2
				if tc.in.Provider == "gdrive" {
					want = 1
				}
				if len(cards) != want || !cards[want-1].r.In(image.Rect(0, 0, u.w, u.h)) {
					t.Fatalf("%d cards, want %d", len(cards), want)
				}
				cards[tc.card].action()
			}
			if !tc.want(u.top()) {
				t.Fatalf("ended on %T %+v", u.top(), u.top())
			}
		})
	}

	// in the cloud: straight to the folders of the OneDrive account just signed in to, though there are others
	u := New(a, "test")
	u.mu.Lock()
	defer u.mu.Unlock()
	three := app.Snapshot{Accounts: []app.AccountView{od, gd, od2}}
	u.startAddCloud(three, "od-2")
	if r, ok := u.top().(*remoteBrowseScreen); !ok || r.acct != "od-2" {
		t.Fatalf("in the cloud, after signing in to the second OneDrive: %T", u.top())
	}
	u.Home()
	u.startAddCloud(three, "gd-1")
	if _, ok := u.top().(*cloudAccountScreen); !ok {
		t.Fatalf("in the cloud, after signing in to Google Drive: %T", u.top())
	}
}

// Add a folder, right after a sign-in, leads to the next account and back to itself: the back arrow in the folder list
// returns to it. With one drive, the list of drives is skipped, in both directions.
func TestAddFolderBack(t *testing.T) {
	a, err := app.New(app.Options{Dir: testdir.New(t), ClientID: "c", NoMount: true})
	if err != nil {
		t.Fatal(err)
	}
	one, two := testdir.New(t), testdir.New(t)
	drives := []device.Drive{{Path: one, Label: "MPC ONE SD", FS: "exfat"}}
	device.SetDrivesHook(func() []device.Drive { return drives })
	defer device.SetDrivesHook(nil)
	s := &app.Snapshot{ClientIDSet: true, Accounts: []app.AccountView{{ID: "gd-1", Label: "Google Drive", Email: "someone@contoso.com", Provider: "gdrive", State: "ok"}}}
	u := New(a, "test")
	u.mu.Lock()
	defer u.mu.Unlock()
	back := func() {
		t.Helper()
		u.renderLocked(s)
		for _, h := range u.hits {
			if h.r == image.Rect(0, 0, 96, 76) {
				h.action()
				return
			}
		}
		t.Fatal("no back arrow")
	}

	// another account, without going home first
	add := &addFolderScreen{acct: "gd-1"}
	u.Push(add)
	u.renderLocked(s)
	for _, h := range u.hits {
		if h.action != nil && h.r.Dy() == 64 && h.r.Min.X > u.w/2 {
			h.action()
			break
		}
	}
	if _, ok := u.top().(*providerScreen); !ok {
		t.Fatalf("+ Add another account opened %T", u.top())
	}
	back()
	if u.top() != Screen(add) {
		t.Fatalf("back from Add an account: %T", u.top())
	}

	// one drive: its folders at once, and back to Add a folder
	u.Push(&localBrowseScreen{acct: "gd-1"})
	u.renderLocked(s)
	if l := u.top().(*localBrowseScreen); l.path != one {
		t.Fatalf("one drive: %q", l.path)
	}
	back()
	if u.top() != Screen(add) {
		t.Fatalf("back from the only drive: %T", u.top())
	}

	// two drives: the list first, and back to it
	drives = append(drives, device.Drive{Path: two, Label: "USB", FS: "exfat"})
	l := &localBrowseScreen{acct: "gd-1"}
	u.Push(l)
	u.renderLocked(s)
	if l.path != "" {
		t.Fatalf("two drives: %q", l.path)
	}
	l.path, l.loaded = two, false
	back()
	if u.top() != Screen(l) || l.path != "" {
		t.Fatalf("back from one of two drives: %T %q", u.top(), l.path)
	}
	back()
	if u.top() != Screen(add) {
		t.Fatalf("back from the drives: %T", u.top())
	}
}
