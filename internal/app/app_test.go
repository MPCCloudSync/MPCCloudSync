package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"mpccloudsync.com/cloudsync/internal/background"
	"mpccloudsync.com/cloudsync/internal/device"
	"mpccloudsync.com/cloudsync/internal/fakegdrive"
	"mpccloudsync.com/cloudsync/internal/fakegraph"
	"mpccloudsync.com/cloudsync/internal/msauth"
	"mpccloudsync.com/cloudsync/internal/testdir"
	"mpccloudsync.com/cloudsync/internal/vault"
)

func waitFor(t *testing.T, what string, f func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if f() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func newApp(t *testing.T, fg *fakegraph.Server, dir, drives string) (*App, context.CancelFunc) {
	bg := &background.Helper{Logf: t.Logf}
	t.Cleanup(bg.Close)
	a, err := New(Options{Dir: dir, ClientID: "test", Authority: fg.URL(), Graph: fg.URL() + "/v1.0", Background: bg,
		PollEvery: 100 * time.Millisecond, Logf: t.Logf, MountRoot: func(string) string { return drives }})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	if err := a.Start(ctx); err != nil {
		t.Fatal(err)
	}
	return a, cancel
}

func TestAppEndToEnd(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root for FUSE")
	}
	if _, err := os.Stat("/dev/fuse"); err != nil {
		t.Skip("no FUSE")
	}
	vault.FetchTimeout = 20 * time.Second
	fg := fakegraph.New()
	fg.PendingPolls = 1
	fg.Start()
	defer fg.Close()
	fg.Put("/Samples/Drums/kick.wav", []byte("KICK"))
	fg.Put("/Samples/pad.wav", []byte("PAD"))

	base := testdir.New(t)
	dir := filepath.Join(base, "addin")
	drive := filepath.Join(base, "drive") // one "drive": cache, Cloud folder and the working folder
	os.MkdirAll(drive, 0o755)
	device.SetDrivesHook(func() []device.Drive { return []device.Drive{{Path: drive, Label: "SDCARD", FS: "exfat"}} })
	defer func() { device.SetDrivesHook(nil) }()

	a, cancel := newApp(t, fg, dir, drive)
	if s := a.Snapshot(); !s.NeedsStorage || !s.ClientIDSet {
		t.Fatalf("first run: %+v", s)
	}
	if err := a.SetStorageDrive(drive); err != nil {
		t.Fatal(err)
	}
	a.StartSignIn("onedrive")
	waitFor(t, "a code", func() bool { s := a.Snapshot(); return s.SignIn != nil && s.SignIn.Code != "" })
	waitFor(t, "sign-in", func() bool { s := a.Snapshot(); return s.SignIn != nil && s.SignIn.State == "done" })
	s := a.Snapshot()
	if len(s.Accounts) != 1 || s.Accounts[0].Label != "OneDrive" {
		t.Fatalf("accounts %+v", s.Accounts)
	}
	acct := s.Accounts[0].ID
	a.CancelSignIn()

	folders, files, err := a.ListRemoteFolders(context.Background(), acct, "/")
	if err != nil || len(folders) != 1 || folders[0].Name != "Samples" || files != 0 {
		t.Fatalf("remote folders %+v %d %v", folders, files, err)
	}

	// a cloud folder in the browser
	if err := a.AddCloudFolder(acct, "/Samples", false); err != nil {
		t.Fatal(err)
	}
	mp := filepath.Join(drive, "Cloud", "OneDrive", "Samples")
	waitFor(t, "the cloud folder listing", func() bool {
		_, err := os.Stat(filepath.Join(mp, "Drums", "kick.wav"))
		return err == nil
	})
	if b, err := os.ReadFile(filepath.Join(mp, "pad.wav")); err != nil || string(b) != "PAD" {
		t.Fatalf("pad %q %v", b, err)
	}
	os.WriteFile(filepath.Join(mp, "new.wav"), []byte("NEW"), 0o644)
	waitFor(t, "upload from the browser folder", func() bool { b, ok := fg.Get("/Samples/new.wav"); return ok && string(b) == "NEW" })

	// a working folder, converted
	proj := filepath.Join(drive, "Projects")
	os.MkdirAll(filepath.Join(proj, "Song"), 0o755)
	os.WriteFile(filepath.Join(proj, "Song", "Song.xpj"), []byte("song"), 0o644)
	if err := a.AddWorkingFolder(acct, proj, vault.KindCloudBacked); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(proj, "Song", "Song.xpj")); err != nil || string(b) != "song" {
		t.Fatalf("converted folder reads %q %v", b, err)
	}
	remote := "/Documents/MPCCloudSync/" + a.Snapshot().DeviceName + "/Projects/Song/Song.xpj" // OneDrive: inside Documents
	defer func() {
		if t.Failed() {
			for _, r := range a.Snapshot().Roots {
				t.Logf("root %s %s: %+v problem=%q", r.Kind, r.Label, r.Status, r.Problem)
			}
			for _, e := range a.Snapshot().Activity {
				t.Logf("event %+v", e)
			}
			t.Logf("remote: %q", fg.List())
		}
	}()
	waitFor(t, "converted folder upload", func() bool { _, ok := fg.Get(remote); return ok })

	// a backup folder
	bk := filepath.Join(drive, "Samples Backup")
	os.MkdirAll(bk, 0o755)
	os.WriteFile(filepath.Join(bk, "vox.wav"), []byte("VOX"), 0o644)
	if err := a.AddWorkingFolder(acct, bk, vault.KindBackup); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "backup upload", func() bool {
		_, ok := fg.Get("/Documents/MPCCloudSync/" + a.Snapshot().DeviceName + "/Samples Backup/vox.wav")
		return ok
	})

	// a restart keeps everything
	cancel()
	time.Sleep(300 * time.Millisecond)
	a2, cancel2 := newApp(t, fg, dir, drive)
	defer func() { // let the workers' last index saves land before the temp folder goes
		cancel2()
		a2.Stop()
		time.Sleep(300 * time.Millisecond)
	}()
	waitFor(t, "remount after restart", func() bool {
		b, err := os.ReadFile(filepath.Join(proj, "Song", "Song.xpj"))
		return err == nil && string(b) == "song"
	})
	if n := len(a2.Snapshot().Roots); n != 3 {
		t.Fatalf("roots after restart: %d", n)
	}
	// the cloud's changes reach a restarted app through the saved cursor
	fg.Put("/Samples/later.wav", []byte("LATER"))
	waitFor(t, "a change made while stopped", func() bool {
		b, err := os.ReadFile(filepath.Join(mp, "later.wav"))
		return err == nil && string(b) == "LATER"
	})

	// bring the converted folder back
	var projID string
	for _, r := range a2.Snapshot().Roots {
		if r.Kind == "cloudbacked" {
			projID = r.ID
		}
	}
	a2.FreeUpNow(projID)
	if err := a2.RemoveRoot(projID, false); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(proj, "Song", "Song.xpj")); err != nil || string(b) != "song" {
		t.Fatalf("brought back %q %v", b, err)
	}
	if strings.Contains(mountsText(), proj) {
		t.Fatal("still mounted")
	}
}

func mountsText() string {
	b, _ := os.ReadFile("/proc/self/mounts")
	return string(b)
}

// A folder whose drive is away waits (nothing is created where the drive would be) and starts when it comes back.
func TestFolderWaitsForItsDrive(t *testing.T) {
	fg := fakegraph.New()
	fg.Start()
	defer fg.Close()
	base := testdir.New(t)
	dir := filepath.Join(base, "addin")
	card := filepath.Join(base, "SDCARD")
	var present atomic.Bool
	mr := func(p string) string {
		if present.Load() && strings.HasPrefix(p, card) {
			return card
		}
		return base
	}
	os.MkdirAll(filepath.Join(dir), 0o755)
	cfg := defaultConfig()
	cfg.StorageDrive = card
	cfg.Roots = []vault.Spec{{ID: "w-1", Kind: vault.KindBackup, Account: "nobody", Label: "Beats", RemotePath: "/MPCCloudSync/x/Beats",
		LocalPath: filepath.Join(card, "Beats"), StoreDir: filepath.Join(card, ".mpccloudsync", "roots", "w-1"), Drive: card}}
	saveJSON(filepath.Join(dir, "config.json"), cfg, 0o600)
	a, err := New(Options{Dir: dir, ClientID: "t", Authority: fg.URL(), Graph: fg.URL() + "/v1.0", NoMount: true,
		Logf: t.Logf, MountRoot: mr, DriveEvery: 50 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a.Start(ctx)
	s := a.Snapshot()
	if len(s.Roots) != 1 || s.Roots[0].Status.State != "waiting" {
		t.Fatalf("not waiting: %+v", s.Roots)
	}
	if _, err := os.Stat(card); !os.IsNotExist(err) {
		t.Fatal("something was created where the drive would be")
	}
	os.MkdirAll(filepath.Join(card, "Beats"), 0o755)
	present.Store(true)
	waitFor(t, "the folder to start", func() bool {
		s := a.Snapshot()
		return len(s.Roots) == 1 && s.Roots[0].Status.State != "waiting"
	})
}

// Version 1 stays off the MPC's internal drive: it isn't offered, can't be chosen, and a folder set up there waits.
func TestInternalDriveRefused(t *testing.T) {
	fg := fakegraph.New()
	fg.Start()
	defer fg.Close()
	base := testdir.New(t)
	internal := filepath.Join(base, "az01-internal")
	card := filepath.Join(base, "SDCARD")
	for _, d := range []string{filepath.Join(internal, "MPC Documents", "Projects"), filepath.Join(card, "Projects")} {
		os.MkdirAll(d, 0o755)
	}
	device.SetDrivesHook(func() []device.Drive {
		return []device.Drive{{Path: card, Label: "SDCARD", FS: "exfat"}, {Path: internal, Label: "Internal", FS: "ext4", Internal: true}}
	})
	defer func() { device.SetDrivesHook(nil) }()
	mr := func(p string) string {
		for _, d := range []string{internal, card} {
			if p == d || strings.HasPrefix(p, d+"/") {
				return d
			}
		}
		return base
	}
	dir := filepath.Join(base, "addin")
	os.MkdirAll(dir, 0o755)
	cfg := defaultConfig()
	cfg.Roots = []vault.Spec{{ID: "w-old", Kind: vault.KindBackup, Account: "x", Label: "Old", RemotePath: "/MPCCloudSync/x/Old",
		LocalPath: filepath.Join(internal, "MPC Documents", "Projects"), StoreDir: filepath.Join(internal, ".mpccloudsync", "roots", "w-old"), Drive: internal}}
	saveJSON(filepath.Join(dir, "config.json"), cfg, 0o600)
	a, err := New(Options{Dir: dir, ClientID: "t", Authority: fg.URL(), Graph: fg.URL() + "/v1.0", NoMount: true, Logf: t.Logf, MountRoot: mr})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a.Start(ctx)

	if ds := a.Drives(); len(ds) != 1 || ds[0].Path != card {
		t.Fatalf("drives offered: %+v", ds)
	}
	if err := a.SetStorageDrive(internal); !errors.Is(err, ErrInternal) {
		t.Fatalf("internal storage: %v", err)
	}
	if err := a.SetStorageDrive(card); err != nil {
		t.Fatal(err)
	}
	if err := a.AddWorkingFolder("x", filepath.Join(internal, "MPC Documents", "Projects"), vault.KindBackup); !errors.Is(err, ErrInternal) {
		t.Fatalf("internal working folder: %v", err)
	}
	if _, err := a.ListLocalFolders(filepath.Join(internal, "MPC Documents")); !errors.Is(err, ErrInternal) {
		t.Fatalf("browsing the internal drive: %v", err)
	}
	if lf, _ := a.ListLocalFolders(""); len(lf) != 1 || lf[0].Path != card {
		t.Fatalf("drive list: %+v", lf)
	}
	for _, p := range []string{"/media/az01-internal/MPC Documents", "/media/az01-internal-sd/x", "/media/acvs-data", "/nvme/Synths", "/data/x"} {
		if !device.IsSystemPath(p) {
			t.Errorf("%s not seen as the MPC's own storage", p)
		}
	}
	for _, p := range []string{"/media/SDCARD/Projects", "/media/MPC-SSD", "/media/az01x"} {
		if device.IsSystemPath(p) {
			t.Errorf("%s seen as the MPC's own storage", p)
		}
	}
	s := a.Snapshot()
	if len(s.Roots) != 1 || s.Roots[0].Status.State != "internal" {
		t.Fatalf("a folder on the internal drive should wait: %+v", s.Roots)
	}
	if _, err := os.Stat(filepath.Join(internal, ".mpccloudsync")); !os.IsNotExist(err) {
		t.Fatal("something was written to the internal drive")
	}
}

// Google Drive: QR sign-in, MPC folders backed up and cloud-backed; cloud folders are refused (drive.file).
func TestGoogleDrive(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root for FUSE")
	}
	if _, err := os.Stat("/dev/fuse"); err != nil {
		t.Skip("no FUSE")
	}
	vault.FetchTimeout = 20 * time.Second
	gd := fakegdrive.New()
	gd.PendingPolls = 1
	gd.Start()
	defer gd.Close()

	base := testdir.New(t)
	dir := filepath.Join(base, "addin")
	drive := filepath.Join(base, "SDCARD")
	os.MkdirAll(drive, 0o755)
	device.SetDrivesHook(func() []device.Drive { return []device.Drive{{Path: drive, Label: "SDCARD", FS: "exfat"}} })
	defer func() { device.SetDrivesHook(nil) }()
	a, err := New(Options{Dir: dir, ClientID: "ms", GoogleID: "g", GoogleSecret: "gs", GoogleAuth: gd.URL(), GoogleAPI: gd.URL(),
		PollEvery: 100 * time.Millisecond, Logf: t.Logf, MountRoot: func(string) string { return drive }})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer func() {
		cancel()
		a.Stop()
		time.Sleep(300 * time.Millisecond)
	}()
	if err := a.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := a.SetStorageDrive(drive); err != nil {
		t.Fatal(err)
	}

	a.StartSignIn("gdrive")
	waitFor(t, "a Google code", func() bool { s := a.Snapshot(); return s.SignIn != nil && s.SignIn.Code != "" })
	if s := a.Snapshot(); s.SignIn.URL != "https://www.google.com/device" || s.SignIn.Provider != "gdrive" {
		t.Fatalf("sign-in view: %+v", s.SignIn)
	}
	waitFor(t, "Google sign-in", func() bool { s := a.Snapshot(); return s.SignIn != nil && s.SignIn.State == "done" })
	s := a.Snapshot()
	if len(s.Accounts) != 1 || s.Accounts[0].Provider != "gdrive" || s.Accounts[0].Label != "Google Drive" || s.Accounts[0].Email != "musician@gmail.com" {
		t.Fatalf("accounts: %+v", s.Accounts)
	}
	acct := s.Accounts[0].ID
	a.CancelSignIn()

	if err := a.AddCloudFolder(acct, "/Anything", false); !errors.Is(err, ErrNoGoogleCloudFolders) {
		t.Fatalf("a Google cloud folder: %v", err)
	}

	defer func() {
		if t.Failed() {
			for _, r := range a.Snapshot().Roots {
				t.Logf("root %s %s: %+v problem=%q", r.Kind, r.Label, r.Status, r.Problem)
			}
			for _, e := range a.Snapshot().Activity {
				t.Logf("event %+v", e)
			}
		}
	}()
	dev := a.Snapshot().DeviceName

	// backed up: new files and changes go up
	bk := filepath.Join(drive, "Samples")
	os.MkdirAll(filepath.Join(bk, "Drums"), 0o755)
	os.WriteFile(filepath.Join(bk, "Drums", "kick.wav"), []byte("KICK"), 0o644)
	if err := a.AddWorkingFolder(acct, bk, vault.KindBackup); err != nil {
		t.Fatal(err)
	}
	remote := "/MPCCloudSync/" + dev + "/Samples/Drums/kick.wav"
	waitFor(t, "backup upload to Google Drive", func() bool { b, ok := gd.Get(remote); return ok && string(b) == "KICK" })
	os.WriteFile(filepath.Join(bk, "Drums", "kick.wav"), []byte("KICK v2"), 0o644)
	waitFor(t, "a change goes up", func() bool { b, _ := gd.Get(remote); return string(b) == "KICK v2" })

	// cloud-backed: freed up, then read back through the browser (downloads from Drive, hash checked)
	proj := filepath.Join(drive, "Projects")
	os.MkdirAll(proj, 0o755)
	os.WriteFile(filepath.Join(proj, "Song.xpj"), []byte("song"), 0o644)
	if err := a.AddWorkingFolder(acct, proj, vault.KindCloudBacked); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "cloud-backed upload", func() bool { _, ok := gd.Get("/MPCCloudSync/" + dev + "/Projects/Song.xpj"); return ok })
	var projID string
	for _, r := range a.Snapshot().Roots {
		if r.Kind == "cloudbacked" {
			projID = r.ID
		}
	}
	waitFor(t, "nothing pending", func() bool {
		for _, r := range a.Snapshot().Roots {
			if r.ID == projID {
				return r.Status.Pending == 0
			}
		}
		return false
	})
	a.FreeUpNow(projID)
	waitFor(t, "freed up", func() bool {
		for _, r := range a.Snapshot().Roots {
			if r.ID == projID {
				return r.Status.CloudOnly > 0
			}
		}
		return false
	})
	if b, err := os.ReadFile(filepath.Join(proj, "Song.xpj")); err != nil || string(b) != "song" {
		t.Fatalf("read back from Google Drive: %q %v", b, err)
	}
	// a change made in Drive reaches the MPC
	gd.Put("/MPCCloudSync/"+dev+"/Projects/Song.xpj", []byte("song, edited elsewhere"))
	waitFor(t, "a Drive change arrives", func() bool {
		b, err := os.ReadFile(filepath.Join(proj, "Song.xpj"))
		return err == nil && string(b) == "song, edited elsewhere"
	})
	if err := a.RemoveRoot(projID, false); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(proj, "Song.xpj")); err != nil || string(b) != "song, edited elsewhere" {
		t.Fatalf("brought back: %q %v", b, err)
	}
}

// Google asks for Drive only (so its approval page has nothing to untick), and a sign-in without Drive access says
// what to do instead of failing with an HTTP error, whether Google reports the granted scope or not.
func TestGoogleWithoutDrive(t *testing.T) {
	for _, reportScope := range []bool{true, false} {
		gd := fakegdrive.New()
		gd.NoDrive, gd.NoScope = true, !reportScope
		gd.Start()
		a, err := New(Options{Dir: testdir.New(t), ClientID: "ms", GoogleID: "g", GoogleSecret: "gs", GoogleAuth: gd.URL(),
			GoogleAPI: gd.URL(), PollEvery: 100 * time.Millisecond, Logf: t.Logf})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		a.Start(ctx)
		a.StartSignIn("gdrive")
		waitFor(t, "sign-in result", func() bool { s := a.Snapshot(); return s.SignIn != nil && s.SignIn.State == "error" })
		if e := a.Snapshot().SignIn.Err; !strings.Contains(e, "Google didn't give MPC Cloud Sync access to Google Drive") {
			t.Fatalf("error shown (scope reported %v): %q", reportScope, e)
		}
		if gd.LastScope != msauth.GoogleDriveScope {
			t.Fatalf("asked Google for %q", gd.LastScope)
		}
		if n := len(a.Snapshot().Accounts); n != 0 {
			t.Fatalf("%d accounts added", n)
		}
		cancel()
		a.Stop()
		gd.Close()
	}
}

// In OneDrive, MPC folders go inside the Documents folder, whatever it's called in the account's language.
func TestOneDriveFoldersGoInDocuments(t *testing.T) {
	fg := fakegraph.New()
	fg.DocumentsName = "Dokumente"
	fg.Start()
	defer fg.Close()
	drive := testdir.New(t)
	device.SetDrivesHook(func() []device.Drive { return []device.Drive{{Path: drive, Label: "SD", FS: "exfat"}} })
	defer func() { device.SetDrivesHook(nil) }()
	a, err := New(Options{Dir: testdir.New(t), ClientID: "c", Authority: fg.URL(), Graph: fg.URL() + "/v1.0", NoMount: true,
		PollEvery: 100 * time.Millisecond, Logf: t.Logf, MountRoot: func(string) string { return drive }})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer func() { cancel(); a.Stop(); time.Sleep(300 * time.Millisecond) }()
	a.Start(ctx)
	a.SetStorageDrive(drive)
	a.StartSignIn("onedrive")
	waitFor(t, "sign-in", func() bool { s := a.Snapshot(); return s.SignIn != nil && s.SignIn.State == "done" })
	acct := a.Snapshot().Accounts[0].ID
	bk := filepath.Join(drive, "Beats")
	os.MkdirAll(bk, 0o755)
	os.WriteFile(filepath.Join(bk, "kick.wav"), []byte("K"), 0o644)
	if err := a.AddWorkingFolder(acct, bk, vault.KindBackup); err != nil {
		t.Fatal(err)
	}
	if rp := a.Snapshot().Roots[0].RemotePath; rp != "/Dokumente/MPCCloudSync/"+a.Snapshot().DeviceName+"/Beats" {
		t.Fatalf("remote path %q", rp)
	}
	waitFor(t, "upload", func() bool {
		_, ok := fg.Get("/Dokumente/MPCCloudSync/" + a.Snapshot().DeviceName + "/Beats/kick.wav")
		return ok
	})
}

// Adding a folder that the cloud already has, with a different version of a file: nothing on the MPC is overwritten.
func TestAddFolderTheCloudAlreadyHas(t *testing.T) {
	for i := 0; i < 5; i++ {
		fg := fakegraph.New()
		fg.Start()
		base := testdir.New(t)
		dir, drive := filepath.Join(base, "addin"), filepath.Join(base, "drive")
		proj := filepath.Join(drive, "Projects")
		os.MkdirAll(proj, 0o755)
		device.SetDrivesHook(func() []device.Drive { return []device.Drive{{Path: drive, Label: "SDCARD", FS: "exfat"}} })
		os.WriteFile(filepath.Join(proj, "Song.xpj"), []byte("the MPC's, newer"), 0o644)
		os.WriteFile(filepath.Join(proj, "Same.xpj"), []byte("same"), 0o644)
		a, err := New(Options{Dir: dir, ClientID: "test", Authority: fg.URL(), Graph: fg.URL() + "/v1.0", NoMount: true, StatsURL: "-",
			PollEvery: 5 * time.Millisecond, Logf: t.Logf, MountRoot: func(string) string { return drive }})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		a.Start(ctx)
		if err := a.SetStorageDrive(drive); err != nil {
			t.Fatal(err)
		}
		a.StartSignIn("onedrive")
		waitFor(t, "sign-in", func() bool { s := a.Snapshot(); return s.SignIn != nil && s.SignIn.State == "done" })
		s := a.Snapshot()
		cloud := "/Documents/MPCCloudSync/" + s.DeviceName + "/Projects/"
		fg.Put(cloud+"Song.xpj", []byte("the cloud's"))
		fg.Put(cloud+"Same.xpj", []byte("same"))
		if err := a.AddWorkingFolder(s.Accounts[0].ID, proj, vault.KindCloudBacked); err != nil {
			t.Fatal(err)
		}
		defer func() {
			if t.Failed() {
				t.Logf("the cloud has %q", fg.List())
				for _, r := range a.Snapshot().Roots {
					t.Logf("%+v %s", r.Status, r.Problem)
				}
				for _, e := range a.Snapshot().Activity {
					t.Logf("%s %s %s", e.Kind, e.Path, e.Text)
				}
			}
		}()
		waitFor(t, "both versions in the cloud", func() bool {
			mine, theirs := false, false
			for _, p := range fg.List() {
				b, _ := fg.Get(p)
				mine = mine || strings.HasPrefix(p, cloud+"Song (MPC conflict") && string(b) == "the MPC's, newer"
				theirs = theirs || p == cloud+"Song.xpj" && string(b) == "the cloud's"
			}
			return mine && theirs
		})
		for _, r := range a.Snapshot().Roots {
			if r.Status.CloudOnly > 1 { // only the cloud's Song.xpj
				t.Errorf("%d files listed as in the cloud only", r.Status.CloudOnly)
			}
		}
		cancel()
		a.Stop()
		fg.Close()
		device.SetDrivesHook(nil)
	}
}
