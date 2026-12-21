package ui

import (
	"context"
	"image"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mpccloudsync.com/cloudsync/internal/app"
	"mpccloudsync.com/cloudsync/internal/device"
	"mpccloudsync.com/cloudsync/internal/fakegraph"
	"mpccloudsync.com/cloudsync/internal/testdir"
	"mpccloudsync.com/cloudsync/internal/vault"
)

// Files that can't sync have their own screen: each name, its folder and why, readable, with Try again.
func TestProblemsScreen(t *testing.T) {
	fg := fakegraph.New()
	fg.Start()
	defer fg.Close()
	drive := testdir.New(t)
	device.SetDrivesHook(func() []device.Drive {
		return []device.Drive{{Path: drive, Label: "SD", FS: "exfat", Free: 1e10, Total: 2e10}}
	})
	defer func() { device.SetDrivesHook(nil) }()
	a, err := app.New(app.Options{Dir: testdir.New(t), ClientID: "c", Authority: fg.URL(), Graph: fg.URL() + "/v1.0", NoMount: true,
		PollEvery: 100 * time.Millisecond, Logf: t.Logf, StatsURL: "-", MountRoot: func(string) string { return drive }})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a.Start(ctx)
	a.SetStorageDrive(drive)
	a.StartSignIn("onedrive")
	waitUntil(t, "sign-in", func() bool { s := a.Snapshot(); return s.SignIn != nil && s.SignIn.State == "done" })
	acct := a.Snapshot().Accounts[0].ID
	a.CancelSignIn()
	bk := filepath.Join(drive, "Projects")
	dir := filepath.Join(bk, "A nice ride_[ProjectData]")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "TrapSoul-Melodic 1 Cmaj 130?.WAV"), []byte("x"), 0o644)
	os.MkdirAll(filepath.Join(bk, "Vocals."), 0o755)
	os.WriteFile(filepath.Join(bk, "Vocals.", "take 1.wav"), []byte("v"), 0o644)
	os.WriteFile(filepath.Join(dir, "ok.WAV"), []byte("y"), 0o644)
	if err := a.AddWorkingFolder(acct, bk, vault.KindBackup); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "a problem", func() bool { r := a.Snapshot().Roots; return len(r) == 1 && r[0].Status.Problems == 2 })
	u := New(a, "1.0")
	u.mu.Lock()
	u.Push(&problemsScreen{id: a.Snapshot().Roots[0].ID})
	u.mu.Unlock()
	b := u.Render()
	if s := os.Getenv("SHOTS"); s != "" {
		os.WriteFile(filepath.Join(s, "20-problems.png"), b, 0o644)
	}
	pf := a.Snapshot().Roots[0].ProblemFiles
	if len(pf) != 2 || !strings.HasSuffix(pf[0].Path, "130?.WAV") || !strings.Contains(pf[0].Why, `it contains "?"`) {
		t.Fatalf("problems: %+v", pf)
	}
	tap(u, 28+180, 800-64) // Try again: no harm for a bad name (it stays until renamed)

	// the first card's Leave on MPC: it moves to "Left on the MPC only", and the folder no longer warns about it
	cardButtons := func() []image.Rectangle {
		u.Render()
		u.mu.Lock()
		defer u.mu.Unlock()
		var out []image.Rectangle
		for _, h := range u.hits {
			if h.r.Dx() == 300 && h.r.Dy() == 64 {
				out = append(out, h.r)
			}
		}
		return out
	}
	bs := cardButtons()
	if len(bs) != 2 {
		t.Fatalf("card buttons: %v", bs)
	}
	tap(u, bs[0].Min.X+20, bs[0].Min.Y+20)
	waitUntil(t, "left on the MPC", func() bool {
		st := a.Snapshot().Roots[0].Status
		return st.Left == 1 && st.Problems == 1
	})
	if lf := a.Snapshot().Roots[0].LeftFiles; len(lf) != 1 || !strings.HasSuffix(lf[0].Path, "130?.WAV") {
		t.Fatalf("left: %+v", lf)
	}
	b = u.Render()
	if s := os.Getenv("SHOTS"); s != "" {
		os.WriteFile(filepath.Join(s, "21-problems-left.png"), b, 0o644)
	}
	// Leave all on the MPC: nothing warns; the folder screen says how many are left there
	tap(u, 28+280+100, 800-64)
	waitUntil(t, "all left", func() bool { st := a.Snapshot().Roots[0].Status; return st.Left == 2 && st.Problems == 0 })
	if st, _ := rootState(a.Snapshot().Roots[0]); st != "Up to date" {
		t.Fatalf("folder state with everything left: %q", st)
	}
	u.mu.Lock()
	u.Home()
	u.Push(&folderScreen{id: a.Snapshot().Roots[0].ID})
	u.mu.Unlock()
	b = u.Render()
	if s := os.Getenv("SHOTS"); s != "" {
		os.WriteFile(filepath.Join(s, "22-folder-left.png"), b, 0o644)
	}
	// Sync it again on one: it is a problem again (its name still isn't allowed)
	u.mu.Lock()
	u.Push(&problemsScreen{id: a.Snapshot().Roots[0].ID})
	u.mu.Unlock()
	bs = cardButtons()
	if s := os.Getenv("SHOTS"); s != "" {
		os.WriteFile(filepath.Join(s, "23-left-only.png"), u.Render(), 0o644)
	}
	if len(bs) == 0 {
		t.Fatalf("no Sync it again buttons: %+v", a.Snapshot().Roots[0].LeftFiles)
	}
	tap(u, bs[0].Min.X+20, bs[0].Min.Y+20)
	waitUntil(t, "synced again", func() bool { st := a.Snapshot().Roots[0].Status; return st.Left == 1 && st.Problems == 1 })
}

// Sync now says Syncing… on the button while it works, and nothing pops up after.
func TestSyncNowJustSyncs(t *testing.T) {
	fg := fakegraph.New()
	fg.Start()
	defer fg.Close()
	drive := testdir.New(t)
	device.SetDrivesHook(func() []device.Drive {
		return []device.Drive{{Path: drive, Label: "SD", FS: "exfat", Free: 1e10, Total: 2e10}}
	})
	defer func() { device.SetDrivesHook(nil) }()
	a, err := app.New(app.Options{Dir: testdir.New(t), ClientID: "c", Authority: fg.URL(), Graph: fg.URL() + "/v1.0", NoMount: true,
		PollEvery: time.Hour, Logf: t.Logf, StatsURL: "-", MountRoot: func(string) string { return drive }})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a.Start(ctx)
	a.SetStorageDrive(drive)
	a.StartSignIn("onedrive")
	waitUntil(t, "sign-in", func() bool { s := a.Snapshot(); return s.SignIn != nil && s.SignIn.State == "done" })
	a.CancelSignIn()
	bk := filepath.Join(drive, "Beats")
	os.MkdirAll(bk, 0o755)
	os.WriteFile(filepath.Join(bk, "kick.wav"), []byte("k"), 0o644)
	if err := a.AddWorkingFolder(a.Snapshot().Accounts[0].ID, bk, vault.KindBackup); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "first sync", func() bool {
		r := a.Snapshot().Roots
		return len(r) == 1 && r[0].Status.Pending == 0 && !r[0].Status.LastSync.IsZero()
	})
	u := New(a, "1.0")
	u.mu.Lock()
	u.Push(&folderScreen{id: a.Snapshot().Roots[0].ID})
	u.mu.Unlock()
	time.Sleep(10 * time.Millisecond)
	u.mu.Lock()
	screens := len(u.stack)
	u.mu.Unlock()
	// Sync now, looked at before anything is drawn again: a quick pass is over by then, and drawing clears syncAt
	u.Render()
	u.Touch("down", 668+150, 80+24+36)
	u.Touch("up", 668+150, 80+24+36)
	u.mu.Lock()
	syncing := !u.top().(*folderScreen).syncAt.IsZero()
	u.mu.Unlock()
	if !syncing {
		t.Fatal("Sync now didn't start")
	}
	waitUntil(t, "the pass to finish", func() bool {
		u.Render()
		u.mu.Lock()
		defer u.mu.Unlock()
		return u.top().(*folderScreen).syncAt.IsZero()
	})
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.toast != "" || len(u.stack) != screens {
		t.Fatalf("something popped up after Sync now: toast %q, %d screens", u.toast, len(u.stack))
	}
}
