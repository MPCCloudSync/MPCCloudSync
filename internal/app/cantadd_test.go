package app

import (
	"context"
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

// What the screens don't offer is also refused, for the same reason: a folder that already syncs, on the MPC or in
// OneDrive, one inside it, one around it on the MPC, and a whole drive as a Cloud Sync Folder. What they do offer works.
func TestCantAdd(t *testing.T) {
	fg := fakegraph.New()
	fg.Start()
	defer fg.Close()
	fg.Put("/Music/Loops/a.wav", []byte("A"))
	fg.Put("/Music/Loops/Deep/b.wav", []byte("B"))
	fg.Put("/Music/Loops 2/c.wav", []byte("C"))
	base := testdir.New(t)
	drive := filepath.Join(base, "drive")
	for _, d := range []string{"Projects/Old", "Samples", "MPC Documents/Kits"} {
		if err := os.MkdirAll(filepath.Join(drive, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	device.SetDrivesHook(func() []device.Drive { return []device.Drive{{Path: drive, Label: "SDCARD", FS: "exfat"}} })
	defer device.SetDrivesHook(nil)
	a, err := New(Options{Dir: filepath.Join(base, "addin"), ClientID: "test", Authority: fg.URL(), Graph: fg.URL() + "/v1.0", NoMount: true,
		PollEvery: 100 * time.Millisecond, Logf: t.Logf, MountRoot: func(string) string { return drive }})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	if err := a.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() { cancel(); a.Stop(); time.Sleep(300 * time.Millisecond) }()
	if err := a.SetStorageDrive(drive); err != nil {
		t.Fatal(err)
	}
	a.StartSignIn("onedrive")
	waitFor(t, "sign-in", func() bool { s := a.Snapshot(); return s.SignIn != nil && s.SignIn.State == "done" })
	acct := a.Snapshot().Accounts[0].ID
	a.CancelSignIn()

	// nothing syncs yet: only the whole drive has a limit
	for p, whole := range map[string]bool{"": true, "MPC Documents": true, "Projects": false, "MPC Documents/Kits": false} {
		if cant, cantSync := a.CantAdd(filepath.Join(drive, p)); cant != "" || (cantSync != "") != whole {
			t.Errorf("before, %q: %q, %q", p, cant, cantSync)
		}
	}
	if err := a.AddWorkingFolder(acct, drive, vault.KindCloudBacked); err == nil || !strings.Contains(err.Error(), "can only be a Backup Folder") {
		t.Fatalf("the whole drive as a Cloud Sync Folder: %v", err)
	}

	if err := a.AddWorkingFolder(acct, filepath.Join(drive, "Projects"), vault.KindBackup); err != nil {
		t.Fatal(err)
	}
	if err := a.AddCloudFolder(acct, "/Music/Loops", false); err != nil {
		t.Fatal(err)
	}
	for p, bad := range map[string]bool{"": true, "Projects": true, "Projects/Old": true, "Samples": false} {
		local := filepath.Join(drive, p)
		if cant, _ := a.CantAdd(local); (cant != "") != bad {
			t.Errorf("after, %q: %q", p, cant)
		}
		if bad {
			if err := a.AddWorkingFolder(acct, local, vault.KindBackup); err == nil {
				t.Errorf("%q was added", p)
			}
		}
	}
	up := "/Documents/MPCCloudSync/" + a.Snapshot().DeviceName + "/Projects"
	for p, bad := range map[string]bool{"/Music/Loops": true, "/music/LOOPS/": true, "/Music/Loops/Deep": true, up: true, up + "/Old": true,
		"/Music/Loops 2": false, "/Music": false, "/Documents": false, "/": false} {
		if cant := a.CantAddCloud(acct, p); (cant != "") != bad {
			t.Errorf("in OneDrive, %q: %q", p, cant)
		}
		if bad {
			if err := a.AddCloudFolder(acct, p, false); err == nil {
				t.Errorf("%q was added from OneDrive", p)
			}
		}
	}
	if cant := a.CantAddCloud("another", "/Music/Loops"); cant != "" {
		t.Errorf("the same path in another account: %q", cant)
	}
	fs, _, err := a.ListRemoteFolders(context.Background(), acct, "/Music")
	if err != nil || len(fs) != 2 || !fs[0].Synced || fs[1].Synced {
		t.Fatalf("the list: %+v %v", fs, err)
	}
	if n := len(a.Snapshot().Roots); n != 2 {
		t.Fatalf("%d folders; want 2", n)
	}
	// a folder around one that syncs gets it too
	if err := a.AddCloudFolder(acct, "/Music", false); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "Music, with the files of both", func() bool {
		for _, r := range a.Snapshot().Roots {
			if r.RemotePath == "/Music" {
				return r.Status.Files == 3
			}
		}
		return false
	})
}
