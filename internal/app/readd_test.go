package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mpccloudsync.com/cloudsync/internal/device"
	"mpccloudsync.com/cloudsync/internal/fakegdrive"
	"mpccloudsync.com/cloudsync/internal/testdir"
	"mpccloudsync.com/cloudsync/internal/vault"
)

// Adding a folder whose files are already in Google Drive uploads nothing and makes no copies.
func TestAddAgainGoogle(t *testing.T) {
	for _, kind := range []vault.Kind{vault.KindBackup, vault.KindCloudBacked} {
		t.Run(string(kind), func(t *testing.T) {
			gd := fakegdrive.New()
			gd.Start()
			defer gd.Close()
			base := testdir.New(t)
			drive := filepath.Join(base, "SDCARD")
			dir := filepath.Join(drive, "Samples")
			os.MkdirAll(dir, 0o755)
			os.WriteFile(filepath.Join(dir, "kick.wav"), []byte("kick"), 0o644)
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
			cloudDir := "/MPCCloudSync/" + a.Snapshot().DeviceName + "/Samples"
			gd.Put(cloudDir+"/kick.wav", []byte("kick")) // from an earlier install
			if err := a.AddWorkingFolder(acct, dir, kind); err != nil {
				t.Fatal(err)
			}
			waitFor(t, "in sync", func() bool { r := a.Snapshot().Roots[0]; return r.Status.Pending == 0 && r.Status.State == "ok" })
			time.Sleep(500 * time.Millisecond)
			if l := gd.List(cloudDir); len(l) != 1 || gd.Uploads() != 0 {
				t.Fatalf("in the cloud: %q, %d uploads", l, gd.Uploads())
			}
		})
	}
}

// Saving a file again soon after its upload replaces it: Drive raising the version on its own isn't someone else's change,
// though the change feed hasn't said so yet.
func TestSaveAgainGoogle(t *testing.T) {
	for _, kind := range []vault.Kind{vault.KindBackup, vault.KindCloudBacked} {
		t.Run(string(kind), func(t *testing.T) {
			gd := fakegdrive.New()
			gd.Start()
			defer gd.Close()
			base := testdir.New(t)
			drive := filepath.Join(base, "SDCARD")
			dir := filepath.Join(drive, "Projects")
			os.MkdirAll(dir, 0o755)
			song := filepath.Join(dir, "Song.xpj")
			os.WriteFile(song, []byte("v1"), 0o644)
			device.SetDrivesHook(func() []device.Drive { return []device.Drive{{Path: drive, Label: "SDCARD", FS: "exfat"}} })
			defer func() { device.SetDrivesHook(nil) }()
			a, err := New(Options{Dir: filepath.Join(base, "addin"), ClientID: "ms", GoogleID: "g", GoogleSecret: "gs", GoogleAuth: gd.URL(),
				GoogleAPI: gd.URL(), PollEvery: time.Hour, Logf: t.Logf, MountRoot: func(string) string { return drive }})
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
			cloudDir := "/MPCCloudSync/" + a.Snapshot().DeviceName + "/Projects"
			if err := a.AddWorkingFolder(acct, dir, kind); err != nil {
				t.Fatal(err)
			}
			for _, v := range []string{"v1", "v2, longer", "v3, longer still"} {
				if v != "v1" {
					if err := os.WriteFile(song, []byte(v), 0o644); err != nil {
						t.Fatal(err)
					}
				}
				waitFor(t, v, func() bool {
					for _, p := range gd.List(cloudDir) {
						if b, _ := gd.Get(cloudDir + "/" + filepath.Base(p)); string(b) == v {
							return true
						}
					}
					return false
				})
				time.Sleep(300 * time.Millisecond)
			}
			if l := gd.List(cloudDir); len(l) != 1 {
				t.Fatalf("in the cloud: %q", l)
			}
		})
	}
}
