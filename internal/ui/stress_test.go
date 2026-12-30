package ui

import (
	"errors"
	"image"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"mpccloudsync.com/cloudsync/internal/app"
	"mpccloudsync.com/cloudsync/internal/testdir"
	"mpccloudsync.com/cloudsync/internal/vault"
)

// Every screen with the most and longest content it can get (seven accounts, seven folders, long names, paths,
// errors and counts), drawn from a made-up snapshot. It always runs and fails when anything tappable lands outside
// the screen, which is what a list that doesn't scroll or a row of cards that doesn't wrap does. To see the
// pictures as well: the pictures file of the Tests run on GitHub (stress)
func TestStress(t *testing.T) {
	out := os.Getenv("STRESS")
	a, err := app.New(app.Options{Dir: testdir.New(t), ClientID: "c", NoMount: true})
	if err != nil {
		t.Fatal(err)
	}
	u := New(a, "1.2.18")
	u.Touch("fullscreen", 0, 0) // as the tile shows it: the home screen has the back arrow to MPC
	long := "A Very Extremely Long Sample Library Folder Name 2026"
	accts := []app.AccountView{
		{ID: "od-1", Label: "OneDrive - contoso-music-production-studio.onmicrosoft.com", Email: "music.production.team@contoso-music-production-studio.onmicrosoft.com", Provider: "onedrive", DriveType: "business", State: "signin", Detail: "Sign in again", Used: 912e9, Total: 1e12, Folders: 3},
		{ID: "gd-1", Label: "Google Drive", Email: "a.very.long.google.address.for.testing@gmail.com", Provider: "gdrive", State: "ok", Used: 14e9, Total: 15e9, Folders: 2},
		{ID: "od-2", Label: "OneDrive", Email: "someone@outlook.com", Provider: "onedrive", State: "offline", Used: 1, Total: 5e9},
		{ID: "od-3", Label: "OneDrive - school.edu", Email: "student@school.edu", Provider: "onedrive", State: "ok", Used: 1, Total: 5e9},
		{ID: "od-4", Label: "OneDrive - Studio", Email: "someone@studio.example", Provider: "onedrive", State: "error", Detail: strings.Repeat("HTTP 403 accessDenied: Access denied ", 6), Used: 1, Total: 5e9},
		{ID: "gd-2", Label: "Google Drive", Email: "band.account.with.a.long.name@gmail.com", Provider: "gdrive", State: "ok", Used: 1, Total: 15e9},
		{ID: "od-5", Label: "OneDrive - Label", Email: "someone@label.example", Provider: "onedrive", State: "ok", Used: 1, Total: 5e9},
	}
	tr := []vault.Progress{{Path: "Kits/" + long + ".wav", Done: 40 << 20, Total: 100 << 20, Up: true}, {Path: "b.wav", Done: 1, Total: 10, Up: false}}
	pf := []vault.ProblemFile{
		{Path: strings.Repeat("Deep Folder/", 6) + "TrapSoul-Melodic 1 Cmaj 130 BPM Final Mix Version 12 (copy) (copy)?.WAV", Why: vault.NameNotAllowed + `: it contains "?"`},
		{Path: "Vocals.", Why: vault.NameNotAllowed + ": it ends with a period", Dir: true},
		{Path: "a/b.wav", Why: "The upload failed 3 times in a row.", Tech: "HTTP 507 quotaLimitReached: Insufficient Space Available " + strings.Repeat("x", 80)},
		{Path: "c.wav", Why: "The upload failed 3 times in a row."},
		{Path: "d.wav", Why: "A file with this name is already in the cloud."},
	}
	var waiting []vault.WaitingChange
	for i := 0; i < 40; i++ {
		waiting = append(waiting, vault.WaitingChange{Path: "Projects/" + long + "/" + long + " " + strconv.Itoa(i) + ".wav", Kind: "upload", Size: 4e9,
			Why: "Waiting for the files ahead of it.", Now: i < 12, Done: 1e9, Total: 4e9, Held: i == 12})
	}
	var confs []vault.Conflict
	for i := 0; i < 60; i++ {
		p := "Projects/" + strings.Repeat("Deep Folder/", 5) + long + " " + long + " " + strconv.Itoa(i)
		confs = append(confs, vault.Conflict{Path: p + ".xpj", Copy: p + " (MPC conflict 2026-09-30 1246).xpj", MPCTime: time.Date(2025, 9, 30, 12, 46, 0, 0, time.Local),
			CloudTime: time.Date(2025, 9, 30, 10, 59, 0, 0, time.Local), MPCSize: 1023e9, CloudSize: 1023e9,
			IfMPC: p + " (OneDrive 2025-09-30 1059 12).xpj", IfCloud: p + " (MPC 2025-09-30 1246 12).xpj"})
	}
	root := func(id, kind, state string) app.RootView {
		return app.RootView{ID: id, Kind: kind, Label: long, Account: "od-1", AccountLabel: accts[0].Label,
			RemotePath: "/Documents/MPCCloudSync/MPC Live III Studio B Main Unit/" + long, Where: "MPC ONE SD › Projects › " + long,
			FreeUpDays: -1, Conflicts: confs, ProblemFiles: pf, LeftFiles: pf[:2],
			Status: vault.Status{State: state, Detail: "Can't find this folder in the cloud. Nothing was uploaded. Cloud Sync tries again in a minute, or tap Sync now.",
				Tech:  "not found: HTTP 404 notFound: File not found: 0AH6OQbi0qhk5Uk9PVA. " + strings.Repeat("x", 120),
				Files: 1234567, Folders: 4567, LocalFiles: 1234000, CloudOnly: 567, LocalBytes: 4e12, AllBytes: 5e12, Pending: 7948, Problems: 12345, Left: 9876, Conflicts: 12345,
				Transfers: tr, LastSync: time.Now().Add(-3 * time.Hour)}, Waiting: waiting}
	}
	roots := []app.RootView{
		root("r1", string(vault.KindCloudBacked), "error"), root("r2", string(vault.KindBackup), "syncing"),
		root("r3", string(vault.KindCloud), "offline"), root("r4", string(vault.KindCloudBacked), "signin"),
		root("r5", string(vault.KindBackup), "paused"), root("r6", string(vault.KindCloud), "ok"),
	}
	r7 := root("r7", string(vault.KindCloudBacked), "ok")
	r7.ProblemFiles = pf[2:]
	roots = append(roots, r7)
	r8 := root("r8", string(vault.KindCloudBacked), "ok") // every file is on the MPC
	r8.Status.CloudOnly, r8.Status.LocalFiles = 0, 1234567
	for _, a := range accts {
		if a.Provider == "gdrive" {
			r8.Account, r8.AccountLabel = a.ID, a.Label
		}
	}
	roots = append(roots, r8)
	roots[2].Problem, roots[2].ProblemTech = "The MPC can't show this folder. Your files aren't lost. To try again, restart the MPC.", "mount: "+strings.Repeat("transport endpoint is not connected ", 6)
	roots[1].Problem = "Folders on the MPC's internal drive aren't supported."
	var plan []app.UninstallFolder
	for _, r := range roots {
		f := app.UninstallFolder{ID: r.ID, Label: long, Kind: r.Kind, Drive: "MPC ONE SD", LocalFiles: 1234000, LocalBytes: 4e12, Free: 20e9}
		if r.Kind != string(vault.KindBackup) { // a Backup Folder has everything on the MPC
			f.CloudOnly, f.CloudBytes = 567, 12e9
		}
		plan = append(plan, f)
	}
	var acts []vault.Event
	for i := 0; i < 20; i++ {
		acts = append(acts, vault.Event{Time: time.Now(), Root: "r1", Kind: "conflict", Path: "Projects/" + long + "/" + long + ".xpj",
			Text: "The cloud copy was changed somewhere else. It was kept, and the MPC's version uploads as a conflict copy the next time it changes.", Bytes: 123456789})
	}
	s := app.Snapshot{Accounts: accts, Roots: roots, Activity: acts, DeviceName: "MPC Live III Studio B Main Unit", FreeUpDays: 3650, ClientIDSet: true,
		Update: &app.UpdateView{On: true, Current: "1.2.18", Newer: "1.10.100", CanUpdate: true, Message: strings.Repeat("A long message about what's new. ", 6), CheckErr: "Couldn't reach mpccloudsync.com. Check that the MPC is connected to the internet."},
		SignIn: &app.SignInView{Code: "ABCD-EFGH-IJKL", URL: "https://www.microsoft.com/link/devicelogin", Provider: "onedrive", State: "error", Err: "Microsoft didn't let Cloud Sync sign in. Details: " + strings.Repeat("AADSTS50020 ", 12), ExpiresIn: 14 * time.Minute}}
	var onMPC []app.LocalFolder
	var inCloud []app.RemoteFolder
	for i := 0; i < 60; i++ {
		n := long + " " + long + " " + strconv.Itoa(i)
		onMPC = append(onMPC, app.LocalFolder{Name: n, Path: "/media/SD/" + n, Synced: i%2 == 0})
		inCloud = append(inCloud, app.RemoteFolder{Name: n, Path: "/" + n, Synced: i%2 == 0})
	}
	shots := []struct {
		name string
		sc   Screen
	}{
		{"home", nil}, {"account", &accountScreen{id: "od-1"}}, {"account-error", &accountScreen{id: "od-4"}}, {"folder-error", &folderScreen{id: "r1"}}, {"folder-backup", &folderScreen{id: "r2"}},
		{"folder-cloud", &folderScreen{id: "r3"}}, {"folder-signin", &folderScreen{id: "r4"}}, {"problems", &problemsScreen{id: "r1"}}, {"problems-tech", &problemsScreen{id: "r7"}},
		{"history", &activityScreen{root: "r1", label: long}}, {"event", &eventScreen{e: vault.Event{Time: time.Now().Add(-90 * time.Second), Root: "r1", Kind: "error",
			Path: "Projects/" + long + "_[ProjectData]/" + long + " Final Mix Version 12 (copy).WAV",
			Text: "Download failed. Open the file to try again. Details: HTTP 503 serviceNotAvailable: " + strings.Repeat("The service is temporarily unavailable. ", 5), Bytes: 4397096}, label: long}}, {"activity", &activityScreen{}}, {"settings", &settingsScreen{}},
		{"workmode", &workModeScreen{local: "/media/SD/" + long, acct: "od-1"}}, {"signin", &signInScreen{provider: "onedrive", started: true}},
		{"provider", &providerScreen{}}, {"workmode-chosen", &workModeScreen{local: "/media/SD/" + long, acct: r8.Account, mode: vault.KindCloudBacked}},
		{"pick-synced", &localBrowseScreen{acct: "od-1", path: "/media/SD/" + long, loadedFor: "/media/SD/" + long, loaded: true, folders: onMPC, cant: long + " has a folder in it that already syncs. Choose another folder in it."}},
		{"pick-cloud-synced", &remoteBrowseScreen{acct: "od-1", label: accts[0].Label, path: "/" + long, loadedFor: "/" + long, folders: inCloud, cant: "This folder is inside a folder that already syncs with the MPC."}},
		{"pick-cloud", &remoteBrowseScreen{acct: "od-1", label: accts[0].Label, path: "/" + long, loadedFor: "/" + long, folders: inCloud, files: 1234567}},
		{"workmode-drive", &workModeScreen{local: "/media/SD/" + long, acct: "od-1", mode: vault.KindBackup, cantSync: long + " can only be a Backup Folder. For a Cloud Sync Folder, choose a folder in it, such as Projects."}},
		{"add", &addFolderScreen{acct: "od-1"}}, {"add-google", &addFolderScreen{acct: r8.Account}}, {"pick", &accountPickScreen{}},
		{"stop-account", &stopScreen{account: "od-1", label: accts[0].Label}}, {"uninstall", &uninstallScreen{measured: true, plan: plan, download: map[string]bool{"r1": true}}}, {"waiting", &activityScreen{filter: "waiting"}}, {"unsynced", &unsyncedScreen{syncing: true}}, {"folder-ok", &folderScreen{id: "r7"}},
		{"conflicts", &activityScreen{filter: "conflicts"}}, {"resolve", &resolveScreen{root: "r7", copy: confs[1].Copy}}, {"resolve-cloud", &resolveScreen{root: "r7", copy: confs[1].Copy, cloud: true}},
		{"resolve-busy", &resolveScreen{root: "r7", copy: confs[1].Copy, busy: true}}, {"resolved", &resolveScreen{root: "r7", copy: "gone"}}, {"resolve-all", &resolveAllScreen{}}, {"resolve-all-cloud", &resolveAllScreen{root: "r1", cloud: true}},
		{"stop-choice", &stopScreen{rootID: "r7", label: long}}, {"stop-all-here", &stopScreen{rootID: "r8", label: long}}, {"resolve-google", &resolveScreen{root: "r8", copy: confs[1].Copy}}, {"resolve-google-cloud", &resolveScreen{root: "r8", copy: confs[1].Copy, cloud: true}},
		{"update", &updateScreen{}}, {"days", &daysScreen{title: "Free up after for " + long, cur: 3650, allowDefault: true}},
	}
	shots = append(shots, struct {
		name string
		sc   Screen
	}{"toast", &problemsScreen{id: "r1"}}, struct {
		name string
		sc   Screen
	}{"fail", &problemsScreen{id: "r1"}})
	for _, sh := range shots {
		u.mu.Lock()
		u.Home()
		if sh.sc != nil {
			u.Push(sh.sc)
		}
		switch sh.name {
		case "toast":
			u.Toast("Stopped syncing 12,345 files.")
		case "fail":
			u.Fail(errors.New("Couldn't download Kick.wav. Check that the MPC is connected to the internet. Details: dial tcp: i/o timeout"))
		}
		b := u.renderLocked(&s)
		screen := image.Rect(0, 0, u.w, u.h)
		for _, h := range u.hits {
			if !h.r.Empty() && !h.r.In(screen) {
				t.Errorf("%s: something tappable at %v is outside the screen; make that list scroll", sh.name, h.r)
			}
		}
		u.toast, u.modal = "", nil
		u.mu.Unlock()
		if out != "" {
			os.WriteFile(filepath.Join(out, sh.name+".png"), b, 0o644)
		}
	}
}
