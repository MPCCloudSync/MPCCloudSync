package ui

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"mpccloudsync.com/cloudsync/internal/app"
	"mpccloudsync.com/cloudsync/internal/testdir"
	"mpccloudsync.com/cloudsync/internal/vault"
)

// conflictSnapshot has three folders, two of them with conflicts.
func conflictSnapshot() app.Snapshot {
	now := time.Now()
	f := func(id string, k vault.Kind, l, ac, acl, rem string, n, on int, all, lb int64, cs ...vault.Conflict) app.RootView {
		return app.RootView{ID: id, Kind: string(k), Label: l, Account: ac, AccountLabel: acl, RemotePath: rem, Where: "MPC SD › " + l, FreeUpDays: -1, Conflicts: cs,
			Status: vault.Status{State: "ok", Files: n, LocalFiles: on, CloudOnly: n - on, AllBytes: all, LocalBytes: lb, Conflicts: len(cs), LastSync: now.Add(-24 * time.Second)}}
	}
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 46, 0, 0, time.Local)
	return app.Snapshot{ClientIDSet: true, FreeUpDays: 365, DeviceName: "MPC One",
		Accounts: []app.AccountView{{ID: "od", Label: "OneDrive", Email: "someone@outlook.com", Provider: "onedrive", State: "ok", Used: 212e9, Total: 1e12},
			{ID: "gd", Label: "Google Drive", Email: "someone@gmail.com", Provider: "gdrive", State: "ok", Used: 6.2e9, Total: 15e9}},
		Activity: []vault.Event{{Time: day, Root: "p", Kind: "conflict", Path: "That turnaround (MPC conflict 2026-12-22 0046).xpj", Text: "Changed on the MPC and in the cloud. Both versions were kept."}},
		Roots: []app.RootView{
			f("p", vault.KindCloudBacked, "Projects", "od", "OneDrive", "/Documents/MPCCloudSync/MPC One/Projects", 7962, 44, 4.2e9, 40e6,
				vault.Conflict{Path: "That turnaround.xpj", Copy: "That turnaround (MPC conflict 2026-12-22 0046).xpj", MPCTime: day, CloudTime: day.Add(-267 * time.Minute), MPCSize: 49612, CloudSize: 49613,
					IfMPC: "That turnaround (OneDrive 2026-12-21 2019).xpj", IfCloud: "That turnaround (MPC 2026-12-22 0046).xpj"},
				vault.Conflict{Path: "Pc down.xpj", Copy: "Pc down (MPC conflict 2026-12-20 2219).xpj", MPCTime: day.Add(-26 * time.Hour), CloudTime: day.Add(-5 * time.Hour), MPCSize: 43100, CloudSize: 44000,
					IfMPC: "Pc down (OneDrive 2026-12-21 1946).xpj", IfCloud: "Pc down (MPC 2026-12-20 2219).xpj"}),
			f("s", vault.KindCloudBacked, "Samples", "gd", "Google Drive", "/MPCCloudSync/MPC One/Samples", 2316, 2316, 38e9, 38e9,
				vault.Conflict{Path: "Drums/Kicks/Kick 09.wav", Copy: "Drums/Kicks/Kick 09 (MPC conflict 2026-12-21 2102).wav", MPCTime: day.Add(-4 * time.Hour), CloudTime: day.Add(-60 * time.Hour), MPCSize: 124000, CloudSize: 131000,
					IfMPC: "Drums/Kicks/Kick 09 (Google Drive 2026-12-19 1246).wav", IfCloud: "Drums/Kicks/Kick 09 (MPC 2026-12-21 2046).wav"}),
			f("r", vault.KindBackup, "Recordings", "gd", "Google Drive", "/MPCCloudSync/MPC One/Recordings", 264, 264, 5.8e9, 5.8e9)}}
}

// The home screen's pill, a folder's status and an entry in the history all lead to the choice, which begins with the
// MPC's version. CONFLICTS=dir saves the pictures.
func TestConflictScreens(t *testing.T) {
	a, err := app.New(app.Options{Dir: testdir.New(t), ClientID: "c", NoMount: true})
	if err != nil {
		t.Fatal(err)
	}
	u := New(a, "1.4.3")
	u.Touch("fullscreen", 0, 0)
	s := conflictSnapshot()
	draw := func(name string) {
		b := u.renderLocked(&s)
		if d := os.Getenv("CONFLICTS"); d != "" {
			os.WriteFile(filepath.Join(d, name+".png"), b, 0o644)
		}
	}
	tap := func(x, y int) {
		for i := len(u.hits) - 1; i >= 0; i-- {
			if h := u.hits[i]; h.action != nil && x >= h.r.Min.X && x < h.r.Max.X && y >= h.r.Min.Y && y < h.r.Max.Y {
				h.action()
				return
			}
		}
		t.Fatalf("nothing to tap at %d,%d", x, y)
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if w, _ := overallStatus(&s); w != "3 conflicts to resolve" {
		t.Errorf("the pill says %q", w)
	}
	if w, _ := rootState(s.Roots[1]); w != "1 conflict to resolve" {
		t.Errorf("the folder says %q", w)
	}
	draw("1-home")
	tap(860, 38) // the pill: every folder's conflicts
	as, ok := u.top().(*activityScreen)
	if !ok || as.filter != "conflicts" || as.root != "" {
		t.Fatalf("the pill opens %T %+v", u.top(), u.top())
	}
	draw("3-conflicts")
	tap(1130, 230) // Resolve on the first row
	rs, ok := u.top().(*resolveScreen)
	if !ok || rs.root != "p" || rs.cloud {
		t.Fatalf("Resolve opens %T %+v", u.top(), u.top())
	}
	draw("4-choose")
	tap(900, 280) // the cloud's version
	if !rs.cloud {
		t.Error("the cloud's version can't be chosen")
	}
	draw("5-choose-cloud")
	tap(150, 730) // Decide later
	draw("3-conflicts")
	tap(1150, 128) // Resolve all
	if ra, ok := u.top().(*resolveAllScreen); !ok || ra.root != "" || ra.cloud {
		t.Fatalf("Resolve all opens %T %+v", u.top(), u.top())
	}
	draw("6-resolve-all")

	u.Home()
	u.Push(&folderScreen{id: "p"})
	draw("2-folder")
	tap(300, 248)
	if as, ok := u.top().(*activityScreen); !ok || as.filter != "conflicts" || as.root != "p" {
		t.Fatalf("a folder's status opens %T %+v", u.top(), u.top())
	}
	draw("7-folder-conflicts")
	u.Home()
	u.Push(&activityScreen{})
	draw("8-all")
	tap(400, 240) // the entry about it, while it's still to resolve
	if _, ok := u.top().(*resolveScreen); !ok {
		t.Errorf("the entry opens %T", u.top())
	}
	s.Paused = true
	if w, _ := overallStatus(&s); w != "Paused" {
		t.Errorf("paused, the pill says %q", w)
	}
}
