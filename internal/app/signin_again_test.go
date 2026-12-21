package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mpccloudsync.com/cloudsync/internal/device"
	"mpccloudsync.com/cloudsync/internal/fakegdrive"
	"mpccloudsync.com/cloudsync/internal/fakegraph"
	"mpccloudsync.com/cloudsync/internal/testdir"
	"mpccloudsync.com/cloudsync/internal/vault"
)

// A password change ends the sign-in (the refresh token is refused). For OneDrive and Google alike the account shows
// "Sign in again", its folders wait, and signing in again as the same person keeps the same account and folders and
// carries on: nothing is added twice and nothing waiting is lost.
func TestSignInAgainAfterPasswordChange(t *testing.T) {
	for _, provider := range []string{"onedrive", "gdrive"} {
		t.Run(provider, func(t *testing.T) {
			drive := testdir.New(t)
			device.SetDrivesHook(func() []device.Drive { return []device.Drive{{Path: drive, Label: "SD", FS: "exfat"}} })
			defer func() { device.SetDrivesHook(nil) }()
			opt := Options{Dir: testdir.New(t), ClientID: "c", NoMount: true, PollEvery: 100 * time.Millisecond, Logf: t.Logf,
				MountRoot: func(string) string { return drive }}
			var revoke func()
			var exists func(p string) bool
			cloudDir := ""
			if provider == "onedrive" {
				fg := fakegraph.New()
				fg.Start()
				defer fg.Close()
				opt.Authority, opt.Graph = fg.URL(), fg.URL()+"/v1.0"
				revoke, exists, cloudDir = fg.RevokeAll, fg.Exists, "/Documents"
			} else {
				gd := fakegdrive.New()
				gd.Start()
				defer gd.Close()
				opt.GoogleID, opt.GoogleSecret, opt.GoogleAuth, opt.GoogleAPI = "g", "gs", gd.URL(), gd.URL()
				revoke, exists = gd.RevokeAll, gd.Exists
			}
			a, err := New(opt)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer func() { cancel(); a.Stop(); time.Sleep(300 * time.Millisecond) }()
			a.Start(ctx)
			a.SetStorageDrive(drive)
			signIn := func() {
				a.StartSignIn(provider)
				waitFor(t, "sign-in", func() bool { s := a.Snapshot(); return s.SignIn != nil && s.SignIn.State == "done" })
				a.CancelSignIn()
			}
			signIn()
			acct := a.Snapshot().Accounts[0].ID
			bk := filepath.Join(drive, "Beats")
			os.MkdirAll(bk, 0o755)
			os.WriteFile(filepath.Join(bk, "kick.wav"), []byte("K"), 0o644)
			if err := a.AddWorkingFolder(acct, bk, vault.KindBackup); err != nil {
				t.Fatal(err)
			}
			remote := cloudDir + "/MPCCloudSync/" + a.Snapshot().DeviceName + "/Beats/"
			waitFor(t, "first upload", func() bool { return exists(remote + "kick.wav") })

			revoke() // the password changed
			os.WriteFile(filepath.Join(bk, "snare.wav"), []byte("S"), 0o644)
			a.SyncNow(a.Snapshot().Roots[0].ID)
			waitFor(t, "Sign in again", func() bool { s := a.Snapshot(); return len(s.Accounts) == 1 && s.Accounts[0].State == "signin" })
			if exists(remote + "snare.wav") {
				t.Fatal("uploaded without a sign-in")
			}

			signIn()
			s := a.Snapshot()
			if len(s.Accounts) != 1 || s.Accounts[0].ID != acct || len(s.Roots) != 1 || s.Roots[0].Account != acct {
				t.Fatalf("after signing in again: accounts %+v roots %d", s.Accounts, len(s.Roots))
			}
			waitFor(t, "the waiting file uploads", func() bool { return exists(remote + "snare.wav") })
			waitFor(t, "the account is fine", func() bool { return a.Snapshot().Accounts[0].State != "signin" })
		})
	}
}
