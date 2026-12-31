package app

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"mpccloudsync.com/cloudsync/internal/device"
	"mpccloudsync.com/cloudsync/internal/fakegdrive"
	"mpccloudsync.com/cloudsync/internal/testdir"
	"mpccloudsync.com/cloudsync/internal/vault"
)

// The screens say Offline soon after the connection is lost, for the account and its folders, though nothing has failed
// for good yet: at once without a network, and in seconds when the cloud stops answering.
func TestOfflineShowsSoon(t *testing.T) {
	gd := fakegdrive.New()
	gd.Start()
	closed := false
	defer func() {
		if !closed {
			gd.Close()
		}
	}()
	base := testdir.New(t)
	drive := filepath.Join(base, "SDCARD")
	dir := filepath.Join(drive, "Samples")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "kick.wav"), []byte("kick"), 0o644)
	device.SetDrivesHook(func() []device.Drive { return []device.Drive{{Path: drive, Label: "SDCARD", FS: "exfat"}} })
	defer func() { device.SetDrivesHook(nil) }()
	var unplugged atomic.Bool
	a, err := New(Options{Dir: filepath.Join(base, "addin"), ClientID: "ms", GoogleID: "g", GoogleSecret: "gs", GoogleAuth: gd.URL(),
		GoogleAPI: gd.URL(), PollEvery: 100 * time.Millisecond, Logf: t.Logf, MountRoot: func(string) string { return drive },
		Connected: func() bool { return !unplugged.Load() }})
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
	if err := a.AddWorkingFolder(acct, dir, vault.KindBackup); err != nil {
		t.Fatal(err)
	}
	states := func() (string, string) { s := a.Snapshot(); return s.Accounts[0].State, s.Roots[0].Status.State }
	online := func() bool { ac, r := states(); return ac == "ok" && r == "ok" }
	waitFor(t, "in sync", func() bool { return online() && a.Snapshot().Roots[0].Status.Pending == 0 })

	unplugged.Store(true)
	if ac, r := states(); ac != "offline" || r != "offline" {
		t.Errorf("without a network: the account is %q and the folder %q", ac, r)
	}
	unplugged.Store(false)
	waitFor(t, "back online", online)

	gd.Close()
	closed = true
	began := time.Now()
	for {
		ac, r := states()
		if ac == "offline" && r == "offline" {
			break
		}
		if time.Since(began) > 20*time.Second {
			t.Fatalf("20 seconds after the cloud stopped answering: the account is %q and the folder %q", ac, r)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// An upload that had begun doesn't say that it's uploading while nothing gets through.
func TestUploadsWaitForTheNetwork(t *testing.T) {
	for _, c := range []struct {
		name            string
		account, folder bool
		want            [3]bool // which ones upload now
	}{
		{"online", false, false, [3]bool{true, true, false}},
		{"no network", true, true, [3]bool{}},
		{"trying again", false, true, [3]bool{true, false, false}},
	} {
		ws := []vault.WaitingChange{{Now: true, Done: 5, Why: "Uploading now."}, {Now: true, Why: "Uploading now."}, {Why: "Waiting to upload."}}
		waitForNetwork(ws, c.account, c.folder)
		for i, w := range ws {
			why := map[bool]string{true: "Uploading now.", false: "Waiting for the network."}[c.want[i]]
			if i == 2 {
				why = "Waiting to upload."
			}
			if w.Now != c.want[i] || w.Why != why {
				t.Errorf("%s, file %d: %v, %q", c.name, i, w.Now, w.Why)
			}
		}
	}
}
