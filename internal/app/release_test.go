package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mpccloudsync.com/cloudsync/internal/device"
	"mpccloudsync.com/cloudsync/internal/fakegraph"
	"mpccloudsync.com/cloudsync/internal/testdir"
	"mpccloudsync.com/cloudsync/internal/vault"
)

// Uninstalling offline downloads nothing, and hides nothing: each Cloud Sync Folder becomes a plain folder in the same
// place with exactly the files on the MPC (new, not yet uploaded ones included), plus a note listing what remains in
// the cloud; that holds for a folder added from OneDrive too; nothing of the add-in is left on the drive.
func TestReleaseAll(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root for FUSE")
	}
	if _, err := os.Stat("/dev/fuse"); err != nil {
		t.Skip("no FUSE")
	}
	vault.FetchTimeout = 5 * time.Second
	fg := fakegraph.New()
	fg.Start()
	fg.Put("/Samples/pad.wav", []byte("PAD"))

	base := testdir.New(t)
	drive := filepath.Join(base, "drive")
	os.MkdirAll(drive, 0o755)
	device.SetDrivesHook(func() []device.Drive { return []device.Drive{{Path: drive, Label: "SDCARD", FS: "exfat"}} })
	defer func() { device.SetDrivesHook(nil) }()
	a, cancel := newApp(t, fg, filepath.Join(base, "addin"), drive)
	defer cancel()
	if err := a.SetStorageDrive(drive); err != nil {
		t.Fatal(err)
	}
	a.StartSignIn("onedrive")
	waitFor(t, "sign-in", func() bool { s := a.Snapshot(); return s.SignIn != nil && s.SignIn.State == "done" })
	acct := a.Snapshot().Accounts[0].ID
	a.CancelSignIn()

	if err := a.AddCloudFolder(acct, "/Samples", false); err != nil {
		t.Fatal(err)
	}
	mp := filepath.Join(drive, "Cloud", "OneDrive", "Samples")
	waitFor(t, "cloud folder", func() bool { _, err := os.Stat(filepath.Join(mp, "pad.wav")); return err == nil })
	if b, err := os.ReadFile(filepath.Join(mp, "pad.wav")); err != nil || string(b) != "PAD" { // proves downloads are counted
		t.Fatalf("pad %q %v", b, err)
	}
	bk := filepath.Join(drive, "Kits")
	os.MkdirAll(bk, 0o755)
	os.WriteFile(filepath.Join(bk, "kit.xpm"), []byte("KIT"), 0o644)
	if err := a.AddWorkingFolder(acct, bk, vault.KindBackup); err != nil {
		t.Fatal(err)
	}

	proj := filepath.Join(drive, "Projects")
	os.MkdirAll(filepath.Join(proj, "Song"), 0o755)
	os.WriteFile(filepath.Join(proj, "Song", "Song.xpj"), []byte("song"), 0o644)
	os.WriteFile(filepath.Join(proj, "Song", "Vox.wav"), []byte("VOX"), 0o644)
	if err := a.AddWorkingFolder(acct, proj, vault.KindCloudBacked); err != nil {
		t.Fatal(err)
	}
	remote := "/Documents/MPCCloudSync/" + a.Snapshot().DeviceName + "/Projects/Song/Vox.wav"
	waitFor(t, "upload", func() bool { _, ok := fg.Get(remote); return ok })
	var projID string
	for _, r := range a.Snapshot().Roots {
		if r.Kind == "cloudbacked" {
			projID = r.ID
		}
	}
	waitFor(t, "all uploaded", func() bool {
		for _, r := range a.Snapshot().Roots {
			if r.ID == projID && r.Status.Pending == 0 && len(r.Status.Transfers) == 0 {
				return true
			}
		}
		return false
	})
	a.FreeUpNow(projID) // Song.xpj and Vox.wav: in the cloud only now
	if _, err := os.Stat(filepath.Join(drive, ".mpccloudsync")); err != nil {
		t.Fatal("no store on the drive")
	}

	// offline from here: changes that can't be uploaded
	fg.Close()
	os.WriteFile(filepath.Join(proj, "Song", "Take 2.wav"), []byte("TAKE2"), 0o644)
	os.WriteFile(filepath.Join(mp, "edited.wav"), []byte("EDIT"), 0o644)
	time.Sleep(300 * time.Millisecond)
	fetches := 0
	for _, r := range fg.Requests {
		if strings.HasSuffix(r, "/content") && strings.HasPrefix(r, "GET") {
			fetches++
		}
	}

	start := time.Now()
	lines, err := a.ReleaseAll()
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("took %v:\n%s", time.Since(start), strings.Join(lines, "\n"))
	a.ForgetPrivate() // the rest of an uninstall (mpccloudsyncd --restore): sign-ins and the history, sealed on the drive
	if time.Since(start) > 75*time.Second {
		t.Fatal("waited too long offline")
	}
	n := 0
	for _, r := range fg.Requests {
		if strings.HasSuffix(r, "/content") && strings.HasPrefix(r, "GET") {
			n++
		}
	}
	if fetches == 0 {
		t.Fatal("the download counter saw nothing (it would miss downloads)")
	}
	if n != fetches {
		t.Fatalf("downloaded %d files while releasing", n-fetches)
	}
	if b, err := os.ReadFile(filepath.Join(bk, "kit.xpm")); err != nil || string(b) != "KIT" {
		t.Fatalf("backed-up folder changed: %q %v", b, err)
	}

	// the cloud-backed folder: a plain folder with what was on the MPC, and the list
	if strings.Contains(mountsText(), proj) || strings.Contains(mountsText(), mp) {
		t.Fatal("still mounted")
	}
	if b, err := os.ReadFile(filepath.Join(proj, "Song", "Take 2.wav")); err != nil || string(b) != "TAKE2" {
		t.Fatalf("the new file %q %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(proj, "Song", "Vox.wav")); !os.IsNotExist(err) {
		t.Fatalf("a cloud-only file was downloaded: %v", err)
	}
	note, err := os.ReadFile(filepath.Join(proj, NoteName))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Song/Vox.wav", "Song/Song.xpj", "OneDrive › Documents › MPCCloudSync › " + a.cfg.DeviceName + " › Projects"} {
		if !strings.Contains(string(note), want) {
			t.Fatalf("note doesn't say %q:\n%s", want, note)
		}
	}
	if strings.Contains(string(note), "Take 2") {
		t.Fatalf("note lists a file that's on the MPC:\n%s", note)
	}

	// the folder added from OneDrive: a plain folder in the same place, with the file downloaded earlier and the edit
	// that never uploaded; nothing hidden away
	for name, want := range map[string]string{"pad.wav": "PAD", "edited.wav": "EDIT"} {
		if b, err := os.ReadFile(filepath.Join(mp, name)); err != nil || string(b) != want {
			t.Fatalf("%s in the plain folder: %q %v", name, b, err)
		}
	}
	if _, err := os.Stat(filepath.Join(mp, NoteName)); !os.IsNotExist(err) {
		t.Fatalf("a note though every file is on the MPC: %v", err)
	}
	if _, err := os.Stat(filepath.Join(drive, ".mpccloudsync")); !os.IsNotExist(err) {
		t.Fatalf("store left behind: %v", err)
	}
	if len(a.cfg.Roots) != 0 {
		t.Fatalf("folders left in the settings: %d", len(a.cfg.Roots))
	}
}

// Uninstall downloads the files in the cloud only of the folders chosen, then starts the uninstaller; a folder that
// doesn't fit is refused before anything happens.
func TestUninstallDownloadsThenRuns(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root for FUSE")
	}
	if _, err := os.Stat("/dev/fuse"); err != nil {
		t.Skip("no FUSE")
	}
	vault.FetchTimeout = 5 * time.Second
	fg := fakegraph.New()
	fg.Start()
	defer fg.Close()
	base := testdir.New(t)
	drive := filepath.Join(base, "drive")
	os.MkdirAll(drive, 0o755)
	device.SetDrivesHook(func() []device.Drive { return []device.Drive{{Path: drive, Label: "SDCARD", FS: "exfat"}} })
	defer func() { device.SetDrivesHook(nil) }()
	addin := filepath.Join(base, "addin")
	a, cancel := newApp(t, fg, addin, drive)
	defer func() { cancel(); a.Stop(); time.Sleep(300 * time.Millisecond) }()
	var ran string
	a.opt.RunDetached = func(script string) error { b, _ := os.ReadFile(script); ran = string(b); return nil }
	if err := a.SetStorageDrive(drive); err != nil {
		t.Fatal(err)
	}
	a.StartSignIn("onedrive")
	waitFor(t, "sign-in", func() bool { s := a.Snapshot(); return s.SignIn != nil && s.SignIn.State == "done" })
	acct := a.Snapshot().Accounts[0].ID
	a.CancelSignIn()
	proj := filepath.Join(drive, "Projects")
	os.MkdirAll(proj, 0o755)
	os.WriteFile(filepath.Join(proj, "Vox.wav"), []byte("VOX"), 0o644)
	if err := a.AddWorkingFolder(acct, proj, vault.KindCloudBacked); err != nil {
		t.Fatal(err)
	}
	var id string
	waitFor(t, "uploaded", func() bool {
		for _, r := range a.Snapshot().Roots {
			id = r.ID
			return r.Status.Pending == 0 && len(r.Status.Transfers) == 0 && r.Status.Files == 1
		}
		return false
	})
	a.FreeUpNow(id) // Vox.wav: in the cloud only
	plan := a.UninstallPlan()
	if len(plan) != 1 || plan[0].CloudOnly != 1 || plan[0].CloudBytes != 3 || plan[0].Free <= 0 {
		t.Fatalf("plan: %+v", plan)
	}
	if msg := UninstallNeed([]UninstallFolder{{ID: "x", Label: "Big", CloudOnly: 1, CloudBytes: 10 << 30, Free: 1 << 30, Drive: "d"}}, map[string]bool{"x": true}); !strings.Contains(msg, "needs 10.7 GB") {
		t.Fatalf("too big: %q", msg)
	}
	// no uninstaller found: nothing happens
	if err := a.Uninstall(map[string]bool{id: true}); err == nil {
		t.Fatal("uninstalled without the uninstaller")
	}
	os.MkdirAll(addin, 0o755)
	os.WriteFile(filepath.Join(addin, UninstallScript), []byte("#!/bin/sh\n"), 0o755)
	if err := a.Uninstall(map[string]bool{id: true}); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(proj, "Vox.wav")); err != nil || string(b) != "VOX" {
		t.Fatalf("not downloaded before uninstalling: %q %v", b, err)
	}
	if !strings.Contains(ran, UninstallScript+"' -y") {
		t.Fatalf("the uninstaller wasn't started: %q", ran)
	}
}
