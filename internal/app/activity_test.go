package app

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mpccloudsync.com/cloudsync/internal/device"
	"mpccloudsync.com/cloudsync/internal/msauth"
	"mpccloudsync.com/cloudsync/internal/testdir"
	"mpccloudsync.com/cloudsync/internal/vault"
)

// a drive for cloud files, as a folder that's its own mount point
func privateDrive(t *testing.T) (dir, drive string, opt Options) {
	t.Helper()
	base := testdir.New(t)
	dir, drive = filepath.Join(base, "service"), filepath.Join(base, "SDCARD")
	os.MkdirAll(drive, 0o755)
	device.SetDrivesHook(func() []device.Drive { return []device.Drive{{Path: drive, Label: "SDCARD", FS: "exfat"}} })
	t.Cleanup(func() { device.SetDrivesHook(nil) })
	return dir, drive, Options{Dir: dir, ClientID: "c", NoMount: true, MountRoot: func(string) string { return drive }}
}

// sealedFiles lists the files under the drive's .mpccloudsync folder.
func sealedFiles(drive string) []string {
	f, _ := filepath.Glob(filepath.Join(drive, ".mpccloudsync", "mpc-*", "*"))
	g, _ := filepath.Glob(filepath.Join(drive, ".mpccloudsync", "mpc-*", "accounts", "*"))
	return append(f, g...)
}

func fileHas(t *testing.T, file, s string) bool {
	t.Helper()
	b, _ := os.ReadFile(file)
	return bytes.Contains(b, []byte(s))
}

// The history is sealed on the drive for cloud files, so a restart (an update restarts Cloud Sync) doesn't empty
// it, and it keeps the latest KeepActivity entries. While the drive is out it's kept in memory only, never on the
// MPC, and merged into the drive's history when the drive is back.
func TestHistorySurvivesARestart(t *testing.T) {
	dir, drive, opt := privateDrive(t)
	a, err := New(opt)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.SetStorageDrive(drive); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < KeepActivity+5; i++ {
		a.emit(vault.Event{Time: time.Now(), Root: "r", Kind: "upload", Path: "secret-name.wav", Text: "Uploaded", Bytes: int64(i)})
	}
	a.Stop() // saves it
	files := sealedFiles(drive)
	if len(files) != 1 || filepath.Base(files[0]) != "activity.sealed" || fileHas(t, files[0], "secret-name") {
		t.Fatalf("on the drive: %v", files)
	}
	if _, err := os.Stat(filepath.Join(dir, "activity.json")); err == nil {
		t.Fatal("the history is on the MPC too")
	}

	b, err := New(opt)
	if err != nil {
		t.Fatal(err)
	}
	ev := b.Snapshot().Activity
	if len(ev) != KeepActivity || ev[len(ev)-1].Bytes != KeepActivity+4 || ev[0].Bytes != 5 {
		t.Fatalf("after a restart: %d entries, first %d, last %d", len(ev), ev[0].Bytes, ev[len(ev)-1].Bytes)
	}

	// the drive is out when the service starts: an empty history, kept in memory only
	os.Rename(drive, drive+".out")
	c, err := New(opt)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(c.Snapshot().Activity); n != 0 {
		t.Fatalf("%d entries with the drive out", n)
	}
	c.emit(vault.Event{Time: time.Now(), Root: "r", Kind: "upload", Path: "new.wav", Bytes: -1})
	c.saveActivity()
	if e, _ := os.ReadDir(dir); len(e) > 2 { // config.json, token.key
		t.Fatalf("saved on the MPC: %v", e)
	}
	// back: the drive's history, then what happened meanwhile, and saved there
	os.Rename(drive+".out", drive)
	c.retryPrivate()
	ev = c.Snapshot().Activity
	if len(ev) != KeepActivity || ev[len(ev)-1].Bytes != -1 || ev[len(ev)-2].Bytes != KeepActivity+4 {
		t.Fatalf("merged: %d entries, last %d", len(ev), ev[len(ev)-1].Bytes)
	}
	c.saveActivity()
	d, _ := New(opt)
	if ev := d.Snapshot().Activity; len(ev) != KeepActivity || ev[len(ev)-1].Bytes != -1 {
		t.Fatalf("the merged history wasn't saved: %d", len(ev))
	}
}

// Sign-ins are sealed on the drive for cloud files with the key in the service's folder: the account's file on the
// MPC has no tokens, the drive's file can't be read, another MPC can't open it, and uninstalling removes both.
func TestSignInsSealedOnTheDrive(t *testing.T) {
	dir, drive, opt := privateDrive(t)
	a, err := New(opt)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.SetStorageDrive(drive); err != nil {
		t.Fatal(err)
	}
	af := AccountFile{ID: "od-1", Provider: "onedrive", Label: "OneDrive", Email: "me@example.com",
		Token: msauth.Token{Access: "a-secret", Refresh: "r-secret", Expiry: time.Now().Add(time.Hour)}}
	if err := a.saveAccount(af); err != nil {
		t.Fatal(err)
	}
	if fileHas(t, a.accountFile("od-1"), "r-secret") || !fileHas(t, a.accountFile("od-1"), "me@example.com") {
		t.Fatal("the account's file on the MPC has its tokens, or lost its name")
	}
	files := sealedFiles(drive)
	if len(files) == 0 {
		t.Fatal("nothing sealed on the drive")
	}
	for _, f := range files {
		if fileHas(t, f, "r-secret") || fileHas(t, f, "a-secret") {
			t.Fatalf("%s can be read", f)
		}
	}
	if tok, err := a.loadToken("od-1"); err != nil || tok.Refresh != "r-secret" {
		t.Fatalf("open: %v %+v", err, tok)
	}

	// the drive is out: the account waits for it, and starts when it's back
	os.Rename(drive, drive+".out")
	b, _ := New(opt)
	var f AccountFile
	loadJSON(b.accountFile("od-1"), &f)
	if b.withToken(&f) || !b.accountWaiting("od-1") {
		t.Fatal("the account didn't wait for its drive")
	}
	os.Rename(drive+".out", drive)
	if !b.withToken(&f) || f.Token.Refresh != "r-secret" {
		t.Fatal("the drive is back, but the sign-in wasn't read")
	}

	// another MPC with this drive: it can't open this MPC's sign-in
	other, _ := New(Options{Dir: filepath.Join(filepath.Dir(dir), "other"), ClientID: "c", NoMount: true, MountRoot: opt.MountRoot})
	other.SetStorageDrive(drive)
	if _, err := other.loadToken("od-1"); err == nil {
		t.Fatal("another MPC opened the sign-in")
	}

	// uninstalling: the key and the sealed files are gone
	a.ForgetPrivate()
	if _, err := os.Stat(a.keyFile()); err == nil {
		t.Fatal("the key remains")
	}
	if f, _ := filepath.Glob(filepath.Join(drive, ".mpccloudsync", "mpc-*")); len(f) != 0 {
		t.Fatalf("left on the drive: %v", f)
	}
}
