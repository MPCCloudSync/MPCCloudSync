package ui

import (
	"mpccloudsync.com/cloudsync/internal/device"
	"mpccloudsync.com/cloudsync/internal/testdir"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mpccloudsync.com/cloudsync/internal/app"
	"mpccloudsync.com/cloudsync/internal/vault"
)

// historySnapshot: three folders on two clouds, with uploads, downloads, a held name and files already in the cloud.
func historySnapshot() app.Snapshot {
	now := time.Now()
	accts := []app.AccountView{
		{ID: "gd", Label: "Google Drive", Email: "someone@contoso.com", Provider: "gdrive", State: "ok", Used: 101e9, Total: 214e9},
		{ID: "od", Label: "OneDrive - Contoso", Email: "someone@contoso.com", Provider: "onedrive", State: "ok", Used: 747e9, Total: 1.1e12},
	}
	roots := []app.RootView{
		{ID: "p", Kind: string(vault.KindCloudBacked), Label: "Projects", Account: "od", AccountLabel: "OneDrive - Contoso", RemotePath: "/Documents/MPCCloudSync/MPC One/Projects",
			Status:       vault.Status{State: "ok", Files: 7948, LocalFiles: 847, CloudOnly: 7101, Pending: 3, Problems: 1, LastSync: now},
			ProblemFiles: []vault.ProblemFile{{Path: "Beat?.xpj", Why: vault.NameNotAllowed + `: it contains "?"`}},
			Waiting: []vault.WaitingChange{
				{Path: "Trust me_[ProjectData]/Vocal Chop 2.WAV", Kind: "upload", Size: 31 << 20, Now: true, Done: 12 << 20, Total: 31 << 20, Why: "Uploading now."},
				{Path: "Trust me_[ProjectData]/AUDENTITY_VOCAL_DRY_A_MINOR.WAV", Kind: "upload", Size: 9 << 20, Held: true,
					Why: "OneDrive is still holding this name for an earlier upload that didn't finish. Cloud Sync tries again at 7:42 PM."},
				{Path: "A nice ride_[ProjectData]/TrapSoul-Melodic 1 Cmaj 130.WAV", Kind: "upload", Size: 22 << 20, Why: "Waiting to upload."},
			}},
		{ID: "s", Kind: string(vault.KindCloudBacked), Label: "Samples", Account: "gd", AccountLabel: "Google Drive", RemotePath: "/MPCCloudSync/MPC One/Samples", Where: "MPC-SSD › Samples", FreeUpDays: -1,
			Status: vault.Status{State: "ok", Files: 2316, LocalFiles: 1840, CloudOnly: 476, AllBytes: 38e9, LocalBytes: 29e9, LastSync: now}},
		{ID: "sp", Kind: string(vault.KindCloudBacked), Label: "Splice", Account: "od", AccountLabel: "OneDrive - Contoso", RemotePath: "/Documents/MPCCloudSync/MPC One/Splice", Status: vault.Status{State: "ok", Files: 41, LocalFiles: 41, LastSync: now}},
	}
	ev := []vault.Event{
		{Time: now.Add(-26 * time.Hour), Kind: "info", Text: "Signed in to Google Drive as someone@contoso.com"},
		{Time: now.Add(-25 * time.Hour), Root: "s", Kind: "info", Text: "Samples is now a Cloud Sync Folder. Uploading its files."},
		{Time: now.Add(-25 * time.Hour), Root: "s", Kind: "upload", Path: "Vocals/SHOUSE - Love Tonight (Acapella).mp3", Text: "Uploaded", Bytes: 4400000},
		{Time: now.Add(-14 * time.Minute), Root: "sp", Kind: "info", Text: "Splice is now a Cloud Sync Folder. Uploading its files."},
		{Time: now.Add(-13 * time.Minute), Root: "sp", Kind: "same", Text: "41 files were already in the cloud, so they weren't uploaded again.", Bytes: 138800000},
		{Time: now.Add(-9 * time.Minute), Root: "p", Kind: "upload", Path: "Night Drive_[ProjectData]/Kick 808 Long.WAV", Text: "Uploaded", Bytes: 2300000},
		{Time: now.Add(-8 * time.Minute), Root: "p", Kind: "upload", Path: "Night Drive.xpj", Text: "Uploaded", Bytes: 84000},
		{Time: now.Add(-6 * time.Minute), Root: "s", Kind: "download", Path: "Drums/Kick Punchy 03.wav", Text: "Downloaded", Bytes: 1200000},
		{Time: now.Add(-5 * time.Minute), Root: "p", Kind: "info", Path: "Trust me_[ProjectData]/AUDENTITY_VOCAL_DRY_A_MINOR.WAV",
			Text: "OneDrive is still holding this name for an earlier upload that didn't finish. Cloud Sync tries again in 30 minutes."},
		{Time: now.Add(-3 * time.Minute), Root: "p", Kind: "conflict", Path: "Beat Tape.xpj", Text: "Changed on the MPC and in the cloud. Both versions were kept."},
		{Time: now.Add(-1 * time.Minute), Root: "sp", Kind: "download", Path: "Loops/Guitar Loop 92 BPM.wav", Text: "Downloaded", Bytes: 5600000},
	}
	return app.Snapshot{Accounts: accts, Roots: roots, Activity: ev, DeviceName: "MPC ONE", ClientIDSet: true, FreeUpDays: 365,
		Storage: &device.Drive{Path: "/media/MPC-SSD", Label: "MPC-SSD", Free: 412e9, Total: 1e12},
		Update:  &app.UpdateView{On: true, Current: "1.2.18", CheckedAt: now}}
}

// Pictures of Recent activity and Sync history with each filter: HISTORY=/tmp/history go test -run TestHistoryShots ./internal/ui/
func TestHistoryShots(t *testing.T) {
	out := os.Getenv("HISTORY")
	if out == "" {
		t.Skip("set HISTORY to a folder for the pictures")
	}
	a, err := app.New(app.Options{Dir: testdir.New(t), ClientID: "c", NoMount: true})
	if err != nil {
		t.Fatal(err)
	}
	u := New(a, "1.2.18")
	s := historySnapshot()
	for _, sh := range []struct {
		name string
		sc   Screen
	}{
		{"home", nil}, {"all", &activityScreen{}}, {"waiting", &activityScreen{filter: "waiting"}}, {"uploaded", &activityScreen{filter: "up"}},
		{"problems", &activityScreen{filter: "problems"}}, {"folder-waiting", &activityScreen{root: "p", label: "Projects", filter: "waiting"}},
		{"folder-all", &activityScreen{root: "sp", label: "Splice"}},
		{"detail-upload", &eventScreen{e: s.Activity[5], label: "Projects", provider: "onedrive", dest: "OneDrive - Contoso › Documents › MPCCloudSync › MPC One › Projects"}},
		{"folder", &folderScreen{id: "s"}}, {"settings", &settingsScreen{}},
		{"add", &addFolderScreen{}},
		{"add-mpc", &workModeScreen{local: "/media/SD/Samples"}},
		{"add-mpc-chosen", &workModeScreen{local: "/media/SD/Samples", acct: "od", label: "OneDrive - Contoso", mode: vault.KindCloudBacked}},
		{"add-cloud", &cloudAccountScreen{}},
		{"uninstall", &uninstallScreen{measured: true, download: map[string]bool{}, plan: []app.UninstallFolder{
			{ID: "k", Label: "Kits", Kind: string(vault.KindBackup), LocalFiles: 312, LocalBytes: 2 << 30, Free: 20 << 30, Drive: "sd"},
			{ID: "p", Label: "Projects", Kind: string(vault.KindCloudBacked), LocalFiles: 847, LocalBytes: 492 << 20, CloudOnly: 7101, CloudBytes: 12 << 30, Free: 20 << 30, Drive: "sd"},
			{ID: "s", Label: "Samples", Kind: string(vault.KindCloudBacked), LocalFiles: 1, LocalBytes: 4 << 20, Free: 20 << 30, Drive: "sd"},
			{ID: "sp", Label: "Splice", Kind: string(vault.KindCloudBacked), LocalFiles: 41, LocalBytes: 132 << 20, CloudOnly: 2400, CloudBytes: 9 << 30, Free: 20 << 30, Drive: "sd"},
			{ID: "v", Label: "Vinyl Rips", Kind: string(vault.KindCloud), LocalFiles: 12, LocalBytes: 300 << 20, CloudOnly: 5000, CloudBytes: 80 << 30, Free: 20 << 30, Drive: "sd"},
		}}},
		{"uninstall-download", &uninstallScreen{measured: true, download: map[string]bool{"p": true, "sp": true}, plan: []app.UninstallFolder{
			{ID: "k", Label: "Kits", Kind: string(vault.KindBackup), LocalFiles: 312, LocalBytes: 2 << 30, Free: 20 << 30, Drive: "sd"},
			{ID: "p", Label: "Projects", Kind: string(vault.KindCloudBacked), LocalFiles: 847, LocalBytes: 492 << 20, CloudOnly: 7101, CloudBytes: 12 << 30, Free: 20 << 30, Drive: "sd"},
			{ID: "sp", Label: "Splice", Kind: string(vault.KindCloudBacked), LocalFiles: 41, LocalBytes: 132 << 20, CloudOnly: 2400, CloudBytes: 9 << 30, Free: 20 << 30, Drive: "sd"},
		}}},
		{"detail-waiting", &eventScreen{e: vault.Event{Kind: "waiting", Root: "p", Path: s.Roots[0].Waiting[1].Path, Text: s.Roots[0].Waiting[1].Why, Bytes: 9 << 20}, label: "Projects", provider: "onedrive", dest: "OneDrive - Contoso › Documents › MPCCloudSync › MPC One › Projects"}},
	} {
		u.mu.Lock()
		u.Home()
		if sh.sc != nil {
			u.Push(sh.sc)
		}
		b := u.renderLocked(&s)
		u.mu.Unlock()
		os.WriteFile(filepath.Join(out, sh.name+".png"), b, 0o644)
	}
}

// The status pill and a folder's "changes waiting" open the waiting changes; tapping a chip filters.
func TestWaitingOpensFilteredHistory(t *testing.T) {
	a, err := app.New(app.Options{Dir: testdir.New(t), ClientID: "c", NoMount: true})
	if err != nil {
		t.Fatal(err)
	}
	u := New(a, "1.2.18")
	s := historySnapshot()
	render := func() {
		u.mu.Lock()
		u.renderLocked(&s)
		u.mu.Unlock()
	}
	tapAt := func(x, y int) {
		render()
		u.Touch("down", x, y)
		u.Touch("up", x, y)
	}
	top := func() Screen { u.mu.Lock(); defer u.mu.Unlock(); return u.top() }
	// the header pill (its left part, which is always on the pill)
	render()
	pillX := u.w - 304 - 8 - 40
	tapAt(pillX, 38)
	if as, ok := top().(*activityScreen); !ok || as.filter != "waiting" || as.root != "" {
		t.Fatalf("the pill opened %T %+v", top(), top())
	}
	// the Problems chip
	u.mu.Lock()
	u.Home()
	u.mu.Unlock()
	render()
	// a folder's status on the home screen: Projects is the first folder row
	u.mu.Lock()
	var hitX, hitY int
	for _, h := range u.hits {
		if h.r.Min.X == 28+400+28+84 && h.action != nil { // the status on a folder card

			hitX, hitY = h.r.Min.X+20, h.r.Min.Y+50
			break
		}
	}
	u.mu.Unlock()
	if hitX == 0 {
		t.Fatal("no tap area on a folder's status")
	}
	tapAt(hitX, hitY)
	if as, ok := top().(*activityScreen); !ok || as.filter != "waiting" || as.root != "p" {
		t.Fatalf("a folder's status opened %T %+v", top(), top())
	}
}

// Many accounts: the account lists scroll, and Sync to is one row that opens the list.
func TestManyAccountsShots(t *testing.T) {
	out := os.Getenv("HISTORY")
	if out == "" {
		t.Skip("set HISTORY to a folder for the pictures")
	}
	a, err := app.New(app.Options{Dir: testdir.New(t), ClientID: "c", NoMount: true})
	if err != nil {
		t.Fatal(err)
	}
	u := New(a, "1.2.18")
	s := historySnapshot()
	for _, n := range []string{"Studio", "Home", "Band", "Label", "School"} {
		s.Accounts = append(s.Accounts, app.AccountView{ID: "od-" + n, Label: "OneDrive - " + n, Email: "someone@" + strings.ToLower(n) + ".example", Provider: "onedrive", State: "ok"})
	}
	for _, sh := range []struct {
		name string
		sc   Screen
	}{
		{"many-home", nil}, {"many-cloud", &cloudAccountScreen{}}, {"many-mpc", &workModeScreen{local: "/media/SD/Samples"}},
		{"many-mpc-chosen", &workModeScreen{local: "/media/SD/Samples", acct: "od-Band", label: "OneDrive - Band", mode: vault.KindBackup}},
		{"many-pick", &accountPickScreen{title: "Sync Samples to", then: func(string, string) {}}},
	} {
		u.mu.Lock()
		u.Home()
		if sh.sc != nil {
			u.Push(sh.sc)
		}
		b := u.renderLocked(&s)
		u.mu.Unlock()
		os.WriteFile(filepath.Join(out, sh.name+".png"), b, 0o644)
	}
}
