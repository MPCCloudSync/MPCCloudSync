package ui

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"mpccloudsync.com/cloudsync/internal/app"
	"mpccloudsync.com/cloudsync/internal/testdir"
	"mpccloudsync.com/cloudsync/internal/vault"
)

// With the drive out, the screens say so and nothing else: no file counts (they'd all be 0, which reads as if the
// files were gone), and the account's status isn't shortened to make room for storage numbers that aren't known.
// To see the pictures: STRESS=/tmp/stress go test -run TestDriveOut ./internal/ui/
func TestDriveOut(t *testing.T) {
	a, err := app.New(app.Options{Dir: testdir.New(t), ClientID: "c", NoMount: true})
	if err != nil {
		t.Fatal(err)
	}
	u := New(a, "1.3.0")
	u.Touch("fullscreen", 0, 0)
	snap := func(used, total int64, files int) *app.Snapshot {
		return &app.Snapshot{ClientIDSet: true,
			Accounts: []app.AccountView{{ID: "od-1", Label: "OneDrive - Studio", Email: "someone@studio.example", Provider: "onedrive", State: "nodrive", Used: used, Total: total}},
			Roots: []app.RootView{{ID: "r1", Kind: string(vault.KindCloudBacked), Label: "Projects", Account: "od-1", AccountLabel: "OneDrive - Studio",
				RemotePath: "/Documents/MPCCloudSync/MPC One/Projects", Where: "MPC ONE SD › Projects", FreeUpDays: -1,
				Problem: "Its drive (MPC ONE SD) isn't connected", Status: vault.Status{State: "waiting", Files: files, LocalFiles: files}}}}
	}
	draw := func(s *app.Snapshot, sc Screen) []byte {
		u.mu.Lock()
		defer u.mu.Unlock()
		u.Home()
		if sc != nil {
			u.Push(sc)
		}
		return bytes.Clone(u.renderLocked(s))
	}
	for name, sc := range map[string]func() Screen{
		"driveout-home":   func() Screen { return nil },
		"driveout-folder": func() Screen { return &folderScreen{id: "r1"} },
	} {
		pic := draw(snap(0, 0, 0), sc())
		if !bytes.Equal(pic, draw(snap(5e9, 1e12, 7961), sc())) {
			t.Errorf("%s: shows storage or file counts while the drive is out", name)
		}
		if out := os.Getenv("STRESS"); out != "" {
			os.WriteFile(filepath.Join(out, name+".png"), pic, 0o644)
		}
	}
	if _, words := folderStats(snap(0, 0, 0).Roots[0]); words != "" {
		t.Errorf("the folder says %q while its drive is out", words)
	}
	// the account's status has 278 px without the storage numbers
	if st, _ := accountState(snap(0, 0, 0).Accounts[0]); Ellipsize(st, 278, 20, true) != st {
		t.Errorf("the account's status %q is shortened", st)
	}
}
