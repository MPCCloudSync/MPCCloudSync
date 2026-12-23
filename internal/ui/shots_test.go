package ui

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mpccloudsync.com/cloudsync/internal/app"
	"mpccloudsync.com/cloudsync/internal/device"
	"mpccloudsync.com/cloudsync/internal/fakegraph"
	"mpccloudsync.com/cloudsync/internal/testdir"
	"mpccloudsync.com/cloudsync/internal/vault"
)

func waitUntil(t *testing.T, what string, f func() bool) {
	t.Helper()
	for i := 0; i < 300; i++ {
		if f() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out: %s", what)
}

// tap sends a full touch at the centre of the first hit area containing p.
func tap(u *UI, x, y int) {
	u.Render()
	u.Touch("down", x, y)
	u.Touch("up", x, y)
	u.Render()
}

func topName(u *UI) string {
	u.mu.Lock()
	defer u.mu.Unlock()
	switch u.top().(type) {
	case *homeScreen:
		return "home"
	case *signInScreen:
		return "signin"
	case *driveScreen:
		return "drive"
	case *settingsScreen:
		return "settings"
	case *updateScreen:
		return "update"
	case *daysScreen:
		return "days"
	case *stopScreen:
		return "stop"
	case *activityScreen:
		return "activity"
	case *folderScreen:
		return "folder"
	case *remoteBrowseScreen:
		return "remote"
	case *localBrowseScreen:
		return "local"
	case *workModeScreen:
		return "workmode"
	case *helpScreen:
		return "help"
	case *providerScreen:
		return "provider"
	case *addFolderScreen:
		return "add"
	}
	return "?"
}

// TestScreens walks the UI through first run, sign-in and adding folders, checking that taps land and frames decode.
// With SHOTS=<dir> it also saves every screen as a PNG.
func TestScreens(t *testing.T) {
	shots := os.Getenv("SHOTS")
	save := func(u *UI, name string) {
		u.mu.Lock()
		u.toast = "" // a toast from an earlier step would cover the header in every picture
		u.mu.Unlock()
		b := u.Render()
		img, err := png.Decode(bytes.NewReader(b))
		if err != nil || img.Bounds() != image.Rect(0, 0, 1280, 800) {
			t.Fatalf("%s: bad frame %v", name, err)
		}
		if shots != "" {
			os.MkdirAll(shots, 0o755)
			os.WriteFile(filepath.Join(shots, name+".png"), b, 0o644)
		}
	}
	base := testdir.New(t)
	ssd := filepath.Join(base, "MPC-SSD")
	sd := filepath.Join(base, "SDCARD")
	internal := filepath.Join(base, "az01-internal")
	for _, d := range []string{ssd, sd, filepath.Join(internal, "MPC Documents", "Projects", "Night Drive"), filepath.Join(internal, "MPC Documents", "Samples")} {
		os.MkdirAll(d, 0o755)
	}
	os.WriteFile(filepath.Join(internal, "MPC Documents", "Projects", "Night Drive", "Night Drive.xpj"), []byte("p"), 0o644)
	os.MkdirAll(filepath.Join(ssd, "Projects", "Beat Tape"), 0o755)
	os.WriteFile(filepath.Join(ssd, "Projects", "Beat Tape", "Beat Tape.xpj"), []byte("p"), 0o644)
	device.SetDrivesHook(func() []device.Drive {
		return []device.Drive{
			{Path: ssd, Label: "MPC-SSD", FS: "exfat", Free: 412e9, Total: 480e9},
			{Path: sd, Label: "SDCARD", FS: "exfat", Free: 58e9, Total: 64e9},
			{Path: internal, Label: "Internal", FS: "ext4", Free: 9e9, Total: 16e9, Internal: true},
		}
	})
	defer func() { device.SetDrivesHook(nil) }()

	fg := fakegraph.New()
	fg.PendingPolls = 1000000 // approve by hand below
	fg.UserName, fg.UserEmail = "Demo User", "someone@outlook.com"
	fg.Start()
	defer fg.Close()
	for _, p := range []string{"Kick Deep.wav", "Snare Crack.wav", "Hat Closed.wav"} {
		fg.Put("/Samples/Drums/"+p, make([]byte, 50000))
	}
	fg.Put("/Samples/Loops/Amen 170.wav", make([]byte, 900000))
	fg.Mkdir("/Samples/Vocals")
	fg.Mkdir("/Kits")
	fg.Mkdir("/Documents")

	a, err := app.New(app.Options{Dir: filepath.Join(base, "addin"), ClientID: "shots", Authority: fg.URL(), Graph: fg.URL() + "/v1.0",
		PollEvery: 200 * time.Millisecond, NoMount: true, Logf: t.Logf, MountRoot: func(p string) string {
			for _, d := range []string{ssd, sd, internal} {
				if len(p) >= len(d) && p[:len(d)] == d {
					return d
				}
			}
			return "/"
		}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a.Start(ctx)
	u := New(a, "1.2.18")

	// first run: the drive question comes first
	u.Render()
	if topName(u) != "drive" {
		t.Fatalf("first screen: %s", topName(u))
	}
	save(u, "01-first-run-drive")
	{ // the first drive row
		u.Render()
		u.mu.Lock()
		var y int
		for _, h := range u.hits {
			if h.r.Dy() == 96 && y == 0 {
				y = h.r.Min.Y + 40
			}
		}
		u.mu.Unlock()
		tap(u, 640, y)
	}
	if topName(u) != "home" {
		t.Fatalf("after choosing a drive: %s", topName(u))
	}
	save(u, "02-welcome")
	// "Add an account"
	var signY int
	u.mu.Lock()
	for _, h := range u.hits {
		if h.r.Dx() == 440 {
			signY = h.r.Min.Y + 10
		}
	}
	u.mu.Unlock()
	tap(u, 640, signY)
	if topName(u) != "provider" {
		t.Fatalf("after the add-account button: %s", topName(u))
	}
	save(u, "02b-provider")
	tap(u, 300, 84+200) // the OneDrive card
	if topName(u) != "signin" {
		t.Fatalf("after choosing OneDrive: %s", topName(u))
	}
	waitUntil(t, "a code", func() bool { s := a.Snapshot(); return s.SignIn != nil && s.SignIn.Code != "" })
	save(u, "03-sign-in-qr")
	fg.Approve()
	waitUntil(t, "signed in", func() bool { s := a.Snapshot(); return s.SignIn != nil && s.SignIn.State == "done" })
	save(u, "04-signed-in")
	if topName(u) != "add" {
		t.Fatalf("after signing in: %s", topName(u))
	}
	acct := a.Snapshot().Accounts[0]

	u.mu.Lock()
	u.Home()
	u.Push(&remoteBrowseScreen{acct: acct.ID, label: acct.Label, path: "/"})
	u.mu.Unlock()
	waitUntil(t, "remote listing", func() bool {
		u.Render()
		u.mu.Lock()
		defer u.mu.Unlock()
		r := u.top().(*remoteBrowseScreen)
		return !r.loading && len(r.folders) == 3
	})
	tap(u, 400, 84+70+42) // Documents? the first folder row
	waitUntil(t, "into a folder", func() bool {
		u.Render()
		u.mu.Lock()
		defer u.mu.Unlock()
		r := u.top().(*remoteBrowseScreen)
		return r.path != "/" && !r.loading
	})
	u.mu.Lock()
	u.top().(*remoteBrowseScreen).path = "/Samples"
	u.mu.Unlock()
	waitUntil(t, "samples", func() bool {
		u.Render()
		u.mu.Lock()
		defer u.mu.Unlock()
		r := u.top().(*remoteBrowseScreen)
		return !r.loading && len(r.folders) == 3
	})
	save(u, "05-choose-cloud-folder")

	if err := a.AddCloudFolder(acct.ID, "/Samples", false); err != nil {
		t.Fatal(err)
	}
	if err := a.AddWorkingFolder(acct.ID, filepath.Join(internal, "MPC Documents", "Projects"), vault.KindCloudBacked); err == nil {
		t.Fatal("a folder on the internal drive was accepted")
	}
	os.MkdirAll(filepath.Join(sd, "Projects", "Night Drive"), 0o755)
	os.WriteFile(filepath.Join(sd, "Projects", "Night Drive", "Night Drive.xpj"), []byte("p"), 0o644)
	if err := a.AddWorkingFolder(acct.ID, filepath.Join(sd, "Projects"), vault.KindCloudBacked); err != nil {
		t.Fatal(err)
	}
	if err := a.AddWorkingFolder(acct.ID, filepath.Join(ssd, "Projects"), vault.KindBackup); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "uploads", func() bool {
		_, ok := fg.Get("/Documents/MPCCloudSync/" + a.Snapshot().DeviceName + "/Projects/Night Drive/Night Drive.xpj")
		return ok
	})
	u.mu.Lock()
	u.Home()
	u.mu.Unlock()
	time.Sleep(500 * time.Millisecond)
	save(u, "06-home")

	var cloudID string
	for _, r := range a.Snapshot().Roots {
		if r.Kind == "cloud" {
			cloudID = r.ID
		}
	}
	u.mu.Lock()
	u.Push(&folderScreen{id: cloudID})
	u.mu.Unlock()
	save(u, "07-folder")
	tap(u, 1280-58, 38)
	if topName(u) != "help" {
		t.Fatalf("folder help: %s", topName(u))
	}
	save(u, "07a-folder-help")
	tap(u, 40, 38)
	u.mu.Lock()
	u.Pop()
	u.Push(&localBrowseScreen{})
	u.mu.Unlock()
	save(u, "08-mpc-folders")
	u.mu.Lock()
	u.Pop()
	u.Push(&workModeScreen{local: filepath.Join(sd, "Samples"), acct: acct.ID, label: acct.Label, mode: vault.KindCloudBacked})
	u.mu.Unlock()
	save(u, "09-work-mode")
	u.mu.Lock()
	u.Home()
	u.mu.Unlock()
	tap(u, 1280-58, 38) // the gear
	if topName(u) != "settings" {
		t.Fatalf("gear: %s", topName(u))
	}
	save(u, "10-settings")

	// help: the header's "?" opens the screen's help page
	tap(u, 1280-58, 38)
	if topName(u) != "help" {
		t.Fatalf("help button: %s", topName(u))
	}
	save(u, "10a-settings-help")
	tap(u, 40, 38) // back to settings
	if topName(u) != "settings" {
		t.Fatalf("back from help: %s", topName(u))
	}
	tap(u, 40, 38)       // back
	tap(u, 1280-166, 38) // activity
	if topName(u) != "activity" {
		t.Fatalf("activity: %s", topName(u))
	}
	save(u, "11-activity")
	u.mu.Lock()
	u.Home()
	u.Confirm("Bring back to the MPC?", "Every file is downloaded, and Projects becomes a plain folder on the MPC again. The copy in OneDrive remains.", "Bring back", true, func() {})
	u.mu.Unlock()
	save(u, "12-confirm")
}
