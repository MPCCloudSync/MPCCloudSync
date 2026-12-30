package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mpccloudsync.com/cloudsync/internal/device"
	"mpccloudsync.com/cloudsync/internal/fakegdrive"
	"mpccloudsync.com/cloudsync/internal/testdir"
	"mpccloudsync.com/cloudsync/internal/vault"
)

// After a restart that finds a cloud-backed folder's index cut off, the
// folder still starts: rebuilt, its files there, nothing uploaded twice, and the activity list says what happened.
// A folder that can't start at all is shown with why, and stopping it puts its files back as a plain folder.
func TestRestartWithDamagedIndex(t *testing.T) {
	gd := fakegdrive.New()
	gd.Start()
	defer gd.Close()
	base := testdir.New(t)
	dir := filepath.Join(base, "addin")
	drive := filepath.Join(base, "SDCARD")
	os.MkdirAll(drive, 0o755)
	device.SetDrivesHook(func() []device.Drive { return []device.Drive{{Path: drive, Label: "SDCARD", FS: "exfat"}} })
	defer func() { device.SetDrivesHook(nil) }()
	start := func() (*App, context.CancelFunc) {
		a, err := New(Options{Dir: dir, ClientID: "ms", GoogleID: "g", GoogleSecret: "gs", GoogleAuth: gd.URL(), GoogleAPI: gd.URL(),
			PollEvery: 100 * time.Millisecond, Logf: t.Logf, MountRoot: func(string) string { return drive }})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		if err := a.Start(ctx); err != nil {
			t.Fatal(err)
		}
		return a, func() { cancel(); a.Stop(); time.Sleep(300 * time.Millisecond) }
	}
	a, stop := start()
	a.SetStorageDrive(drive)
	a.StartSignIn("gdrive")
	waitFor(t, "sign-in", func() bool { s := a.Snapshot(); return s.SignIn != nil && s.SignIn.State == "done" })
	acct := a.Snapshot().Accounts[0].ID
	a.CancelSignIn()
	proj := filepath.Join(drive, "Projects")
	os.MkdirAll(filepath.Join(proj, "Beat"), 0o755)
	os.WriteFile(filepath.Join(proj, "Beat", "Beat.xpj"), []byte("beat"), 0o644)
	os.WriteFile(filepath.Join(proj, "Beat", "kick.wav"), []byte("kick"), 0o644)
	if err := a.AddWorkingFolder(acct, proj, vault.KindCloudBacked); err != nil {
		t.Fatal(err)
	}
	dev := a.Snapshot().DeviceName
	waitFor(t, "uploaded", func() bool {
		_, ok1 := gd.Get("/MPCCloudSync/" + dev + "/Projects/Beat/Beat.xpj")
		_, ok2 := gd.Get("/MPCCloudSync/" + dev + "/Projects/Beat/kick.wav")
		return ok1 && ok2 && a.Snapshot().Roots[0].Status.Pending == 0
	})
	spec := a.Snapshot().Roots[0]
	stop()

	var store string
	for _, s := range a.cfg.Roots {
		store = s.StoreDir
	}
	os.WriteFile(filepath.Join(store, "index.json"), nil, 0o600) // cut off, as on the MPC
	os.Remove(filepath.Join(store, "index.json.bak"))
	uploads := gd.Uploads()

	a, stop = start()
	waitFor(t, "running again", func() bool {
		rs := a.Snapshot().Roots
		return len(rs) == 1 && rs[0].Problem == "" && rs[0].Status.State == "ok" && rs[0].Status.Pending == 0
	})
	if b, err := os.ReadFile(filepath.Join(proj, "Beat", "kick.wav")); err != nil || string(b) != "kick" {
		t.Fatalf("file through the browser: %q %v", b, err)
	}
	if n := gd.Uploads() - uploads; n != 0 {
		t.Fatalf("%d files uploaded again", n)
	}
	said := false
	for _, e := range a.Snapshot().Activity {
		said = said || strings.Contains(e.Text, "Projects: The list of files was damaged. It was rebuilt")
	}
	if !said {
		t.Fatal("the activity list doesn't say the file list was rebuilt")
	}
	stop()

	// a folder that can't start: shown with why, and Stop syncing still works and puts its files back
	files := filepath.Join(store, "files")
	os.Rename(files, files+".real")
	os.WriteFile(files, []byte("in the way"), 0o644) // so the folder can't open
	a, stop = start()
	defer stop()
	waitFor(t, "shown as failed", func() bool {
		rs := a.Snapshot().Roots
		return len(rs) == 1 && rs[0].ID == spec.ID && rs[0].Problem == CouldntStart && rs[0].ProblemTech != ""
	})
	os.Remove(files)
	os.Rename(files+".real", files)
	if err := a.RemoveRoot(spec.ID, false); err != nil {
		t.Fatal(err)
	}
	if len(a.Snapshot().Roots) != 0 {
		t.Fatal("still listed")
	}
	if b, err := os.ReadFile(filepath.Join(proj, "Beat", "kick.wav")); err != nil || string(b) != "kick" {
		t.Fatalf("put back: %q %v", b, err)
	}
	if lf, _ := a.ListLocalFolders(drive); len(lf) != 1 || lf[0].Synced {
		t.Fatalf("+ MPC folder still calls it synced: %+v", lf)
	}
}

// Stopping a cloud-backed folder (or signing out) can leave the files that are only in the cloud there: nothing is
// downloaded, the folder is plain again with what the MPC has, and a note lists the rest.
func TestStopLeavingFilesInTheCloud(t *testing.T) {
	gd := fakegdrive.New()
	gd.Start()
	defer gd.Close()
	base := testdir.New(t)
	drive := filepath.Join(base, "SDCARD")
	os.MkdirAll(drive, 0o755)
	device.SetDrivesHook(func() []device.Drive { return []device.Drive{{Path: drive, Label: "SDCARD", FS: "exfat"}} })
	defer func() { device.SetDrivesHook(nil) }()
	a, err := New(Options{Dir: filepath.Join(base, "addin"), ClientID: "ms", GoogleID: "g", GoogleSecret: "gs", GoogleAuth: gd.URL(),
		GoogleAPI: gd.URL(), PollEvery: 100 * time.Millisecond, Logf: t.Logf, MountRoot: func(string) string { return drive }})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer func() { cancel(); a.Stop(); time.Sleep(300 * time.Millisecond) }()
	a.Start(ctx)
	a.SetStorageDrive(drive)
	a.StartSignIn("gdrive")
	waitFor(t, "sign-in", func() bool { s := a.Snapshot(); return s.SignIn != nil && s.SignIn.State == "done" })
	acct := a.Snapshot().Accounts[0].ID
	a.CancelSignIn()
	proj := filepath.Join(drive, "Projects")
	os.MkdirAll(proj, 0o755)
	os.WriteFile(filepath.Join(proj, "old.xpj"), []byte("old"), 0o644)
	os.WriteFile(filepath.Join(proj, "new.xpj"), []byte("new"), 0o644)
	if err := a.AddWorkingFolder(acct, proj, vault.KindCloudBacked); err != nil {
		t.Fatal(err)
	}
	id := a.Snapshot().Roots[0].ID
	waitFor(t, "uploaded", func() bool { r := a.Snapshot().Roots[0]; return r.Status.Pending == 0 && r.Status.State == "ok" })
	a.FreeUpNow(id)
	os.ReadFile(filepath.Join(proj, "new.xpj")) // opened again: back on the MPC
	waitFor(t, "one cloud only", func() bool { return a.Snapshot().Roots[0].Status.CloudOnly == 1 })
	if need, free := a.BringBackNeed(id); need != 3 || free <= 0 {
		t.Fatalf("bring back needs %d, free %d", need, free)
	}
	if err := a.RemoveAccount(acct, false); err != nil {
		t.Fatal(err)
	}
	if len(a.Snapshot().Roots) != 0 || len(a.Snapshot().Accounts) != 0 {
		t.Fatal("still there")
	}
	if b, err := os.ReadFile(filepath.Join(proj, "new.xpj")); err != nil || string(b) != "new" {
		t.Fatalf("the file on the MPC: %q %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(proj, "old.xpj")); !os.IsNotExist(err) {
		t.Fatal("the cloud-only file was downloaded")
	}
	note, err := os.ReadFile(filepath.Join(proj, NoteName))
	if err != nil || !strings.Contains(string(note), "old.xpj") || strings.Contains(string(note), "new.xpj") {
		t.Fatalf("note: %q %v", note, err)
	}
}
