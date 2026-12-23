package ui

import (
	"image"
	"os"
	"path/filepath"
	"testing"

	"mpccloudsync.com/cloudsync/internal/app"
	"mpccloudsync.com/cloudsync/internal/testdir"
	"mpccloudsync.com/cloudsync/internal/vault"
)

// After signing in to a new account, Add a folder opens with that account chosen, whichever cloud it is. With only
// Google Drive, which shows Cloud Sync no folders it didn't create, a folder in the cloud leads to a OneDrive sign-in.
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
	const inCloud, onMPC = 1, 0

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
		{"google only, in the cloud", []app.AccountView{gd}, nil, gd, nil, inCloud,
			func(s Screen) bool { l, ok := s.(*signInScreen); return ok && l.provider == "onedrive" }},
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
					if h.action != nil && h.r.Dy() > 400 {
						cards = append(cards, h)
					}
				}
				if len(cards) != 2 || !cards[1].r.In(image.Rect(0, 0, u.w, u.h)) {
					t.Fatalf("%d cards", len(cards))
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
