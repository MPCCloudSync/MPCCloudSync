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

// The list left in a folder that stopped syncing never goes to the cloud: it's deleted when the folder syncs with the
// same place again, and skipped in a Backup Folder. Everything else in the folder is kept and uploaded.
func TestOldListStaysOutOfTheCloud(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root for FUSE")
	}
	if _, err := os.Stat("/dev/fuse"); err != nil {
		t.Skip("no FUSE")
	}
	fg := fakegraph.New()
	fg.Start()
	defer fg.Close()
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

	mp := filepath.Join(drive, "Cloud", "OneDrive", "Samples")
	list := filepath.Join(mp, NoteName)
	add := func() {
		t.Helper()
		if err := a.AddCloudFolder(acct, "/Samples", false); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "the folder", func() bool { _, err := os.Stat(filepath.Join(mp, "pad.wav")); return err == nil })
	}
	stop := func() {
		t.Helper()
		if err := a.RemoveRootLeaveInCloud(a.Snapshot().Roots[0].ID); err != nil {
			t.Fatal(err)
		}
	}
	add()
	stop()
	b, err := os.ReadFile(list)
	if err != nil || !strings.Contains(string(b), "pad.wav") {
		t.Fatalf("no list after it stopped syncing: %v", err)
	}
	os.WriteFile(filepath.Join(mp, "mine.wav"), []byte("MINE"), 0o644)
	add()
	waitFor(t, "what was saved meanwhile to upload", func() bool { _, ok := fg.Get("/Samples/mine.wav"); return ok })
	if _, err := os.Stat(list); !os.IsNotExist(err) {
		t.Fatal("the old list is still in the folder")
	}
	if _, ok := fg.Get("/Samples/" + NoteName); ok {
		t.Fatal("the old list was uploaded")
	}

	// a file of that name that isn't the list, and a list about another place, aren't touched
	s := a.roots[a.Snapshot().Roots[0].ID].r.SpecCopy()
	dir := testdir.New(t)
	for name, text := range map[string]string{
		"someone's own file":  "my notes",
		"about another place": cloudNote("Samples", "OneDrive › Elsewhere", nil),
	} {
		p := filepath.Join(dir, NoteName)
		os.WriteFile(p, []byte(text), 0o644)
		a.dropOldNote(dir, s)
		if got, _ := os.ReadFile(p); string(got) != text {
			t.Errorf("%s was deleted", name)
		}
	}

	bk := filepath.Join(drive, "Kits")
	os.MkdirAll(bk, 0o755)
	os.WriteFile(filepath.Join(bk, NoteName), b, 0o644)
	os.WriteFile(filepath.Join(bk, "kit.xpm"), []byte("KIT"), 0o644)
	if err := a.AddWorkingFolder(acct, bk, vault.KindBackup); err != nil {
		t.Fatal(err)
	}
	cloud := "/Documents/MPCCloudSync/" + a.Snapshot().DeviceName + "/Kits/"
	waitFor(t, "the backup", func() bool { _, ok := fg.Get(cloud + "kit.xpm"); return ok })
	time.Sleep(300 * time.Millisecond)
	if _, ok := fg.Get(cloud + NoteName); ok {
		t.Fatal("the list was backed up")
	}
	if _, err := os.Stat(filepath.Join(bk, NoteName)); err != nil {
		t.Fatal("the list left the Backup Folder")
	}
}
