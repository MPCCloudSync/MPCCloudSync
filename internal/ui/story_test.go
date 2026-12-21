package ui

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mpccloudsync.com/cloudsync/internal/app"
	"mpccloudsync.com/cloudsync/internal/device"
	"mpccloudsync.com/cloudsync/internal/fakegraph"
	"mpccloudsync.com/cloudsync/internal/testdir"
	"mpccloudsync.com/cloudsync/internal/vault"
)

// TestStory renders the screens of a session in use (STORY=<dir>; needs root and FUSE): real-looking drives under
// /media, a slow fake OneDrive so transfers are caught in flight, and a conflict.
func TestStory(t *testing.T) {
	out := os.Getenv("STORY")
	if out == "" || os.Geteuid() != 0 {
		t.Skip("STORY=<dir> as root")
	}
	os.MkdirAll(out, 0o755)
	ssd, sd := "/media/MPC-SSD", "/media/SDCARD"
	internal := "/media/az01-internal"
	for _, d := range []string{ssd, sd, internal} {
		os.RemoveAll(d)
	}
	defer func() {
		for _, d := range []string{ssd, sd, internal} {
			os.RemoveAll(d)
		}
	}()
	big := func(n int) []byte { return bytes.Repeat([]byte{0x55}, n) }
	for _, f := range []struct {
		p string
		n int
	}{
		{"Projects/Night Drive/Night Drive.xpj", 40000}, {"Projects/Night Drive/Night Drive_[ProjectData]/Vox Lead.wav", 24 << 20},
		{"Projects/Night Drive/Night Drive_[ProjectData]/Bass Bounce.wav", 900000}, {"Projects/Beat Tape 4/Beat Tape 4.xpj", 30000},
		{"Samples/Field/Rain Porch.wav", 2 << 20},
	} {
		p := filepath.Join(sd, f.p)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, big(f.n), 0o644)
	}
	os.MkdirAll(filepath.Join(sd, "Expansions", "Lo-Fi Keys"), 0o755)
	os.WriteFile(filepath.Join(sd, "Expansions", "Lo-Fi Keys", "Keys.xpm"), big(20000), 0o644)
	os.MkdirAll(ssd, 0o755)
	device.SetDrivesHook(func() []device.Drive {
		return []device.Drive{
			{Path: ssd, Label: "MPC-SSD", FS: "exfat", Free: 412e9, Total: 480e9},
			{Path: sd, Label: "SDCARD", FS: "exfat", Free: 58e9, Total: 64e9},
			{Path: internal, Label: "Internal", FS: "ext4", Free: 9e9, Total: 16e9, Internal: true},
		}
	})
	defer func() { device.SetDrivesHook(nil) }()

	fg := fakegraph.New()
	fg.PendingPolls = 1000000
	fg.UserName, fg.UserEmail = "Demo User", "demo@outlook.com"
	fg.Start()
	defer fg.Close()
	for _, p := range []string{"Kick Deep.wav", "Kick Punch.wav", "Snare Crack.wav", "Snare Rim.wav", "Hat Closed.wav", "Hat Open.wav", "Clap Wide.wav", "Perc Shaker.wav"} {
		fg.Put("/Samples/Drums/"+p, big(180000+len(p)*900))
	}
	for _, p := range []string{"Amen 170.wav", "Think Break 96.wav", "Pad Wash Cm.wav", "Tape Hiss Bed.wav"} {
		fg.Put("/Samples/Loops/"+p, big(3<<20))
	}
	fg.Put("/Samples/Vocals/Hook Take 3.wav", big(2<<20))
	fg.Put("/Samples/Vocals/Adlibs.wav", big(1<<20))
	fg.Mkdir("/Kits")
	fg.Mkdir("/Documents")
	fg.Mkdir("/Pictures")

	dir := filepath.Join(testdir.New(t), "addin")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"device_name":"MPC Live III","free_up_days":30}`), 0o600)
	mr := func(p string) string {
		for _, d := range []string{ssd, sd, internal} {
			if p == d || strings.HasPrefix(p, d+"/") {
				return d
			}
		}
		return "/"
	}
	a, err := app.New(app.Options{Dir: dir, ClientID: "demo", Authority: fg.URL(), Graph: fg.URL() + "/v1.0",
		PollEvery: time.Second, Logf: t.Logf, MountRoot: mr})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer func() { cancel(); time.Sleep(300 * time.Millisecond) }()
	a.Start(ctx)
	u := New(a, "1.2.18")
	shot := func(name string) {
		u.mu.Lock()
		u.toast = ""
		u.mu.Unlock()
		os.WriteFile(filepath.Join(out, name+".png"), u.Render(), 0o644)
	}
	push := func(s Screen) { u.mu.Lock(); u.Push(s); u.mu.Unlock() }
	home := func() { u.mu.Lock(); u.Home(); u.mu.Unlock() }

	u.Render()
	shot("01-drive")
	a.SetStorageDrive(ssd)
	home()
	shot("02-welcome")
	push(&signInScreen{})
	waitUntil(t, "code", func() bool { u.Render(); s := a.Snapshot(); return s.SignIn != nil && s.SignIn.Code != "" })
	shot("03-qr")
	fg.Approve()
	waitUntil(t, "signed in", func() bool { s := a.Snapshot(); return s.SignIn != nil && s.SignIn.State == "done" })
	shot("04-signed-in")
	acct := a.Snapshot().Accounts[0]
	a.CancelSignIn()
	home()
	push(&remoteBrowseScreen{acct: acct.ID, label: acct.Label, path: "/Samples"})
	waitUntil(t, "listing", func() bool {
		u.Render()
		u.mu.Lock()
		defer u.mu.Unlock()
		r, ok := u.top().(*remoteBrowseScreen)
		return ok && !r.loading && len(r.folders) == 3
	})
	shot("05-choose")
	if err := a.AddCloudFolder(acct.ID, "/Samples", false); err != nil {
		t.Fatal(err)
	}
	home()
	push(&localBrowseScreen{path: sd})
	shot("06-mpc-folders")
	push(&workModeScreen{local: filepath.Join(sd, "Projects"), acct: acct.ID, label: acct.Label, mode: vault.KindCloudBacked})
	shot("07-mode")
	if err := a.AddWorkingFolder(acct.ID, filepath.Join(sd, "Projects"), vault.KindCloudBacked); err != nil {
		t.Fatal(err)
	}
	if err := a.AddWorkingFolder(acct.ID, filepath.Join(sd, "Expansions"), vault.KindBackup); err != nil {
		t.Fatal(err)
	}
	mp := filepath.Join(ssd, "Cloud", "OneDrive", "Samples")
	waitUntil(t, "cloud folder mounted", func() bool { _, err := os.Stat(filepath.Join(mp, "Loops", "Amen 170.wav")); return err == nil })
	// MPC opens a few drums (they download), then a loop that is still coming down while the vocal uploads
	for _, d := range []string{"Kick Deep.wav", "Snare Crack.wav", "Hat Closed.wav"} {
		os.ReadFile(filepath.Join(mp, "Drums", d))
	}
	fg.SetThrottle(25 * time.Millisecond)
	home()
	transfer := func(up bool) bool {
		for _, r := range a.Snapshot().Roots {
			for _, tr := range r.Status.Transfers {
				if tr.Up == up && tr.Total > 0 && tr.Done > tr.Total/5 {
					return true
				}
			}
		}
		return false
	}
	for i := 0; i < 900 && !transfer(true); i++ { // the big vocal's first 10 MB fragment
		time.Sleep(50 * time.Millisecond)
	}
	go os.ReadFile(filepath.Join(mp, "Loops", "Amen 170.wav"))
	waitUntil(t, "a download in flight", func() bool { return transfer(false) })
	if !transfer(true) {
		t.Fatal("upload no longer in flight")
	}
	shot("08-home-busy")
	var projID, cloudID string
	for _, r := range a.Snapshot().Roots {
		switch r.Kind {
		case "cloudbacked":
			projID = r.ID
		case "cloud":
			cloudID = r.ID
		}
	}
	push(&folderScreen{id: projID})
	shot("09-project-uploading")
	home()
	fg.SetThrottle(0)
	for i := 0; i < 1200; i++ { // the fragment in flight was already slowed down
		busy := false
		for _, r := range a.Snapshot().Roots {
			busy = busy || len(r.Status.Transfers) > 0 || r.Status.Pending > 0
		}
		if !busy {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	// a conflict: the same drum edited on the MPC and from a laptop
	os.WriteFile(filepath.Join(mp, "Drums", "Kick Deep.wav"), big(190000), 0o644)
	fg.Put("/Samples/Drums/Kick Deep.wav", big(185000))
	waitUntil(t, "conflict", func() bool {
		for _, e := range a.Snapshot().Activity {
			if e.Kind == "conflict" {
				return true
			}
		}
		return false
	})
	for i := 0; i < 400; i++ { // the conflict copy goes up
		pending := 0
		for _, r := range a.Snapshot().Roots {
			pending += r.Status.Pending + len(r.Status.Transfers)
		}
		if pending == 0 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	home()
	shot("10-home")
	push(&folderScreen{id: cloudID})
	shot("11-samples")
	push(&activityScreen{root: cloudID, label: "Samples"})
	shot("11b-samples-history")
	home()
	push(&activityScreen{})
	shot("12-activity")
	home()
	push(&settingsScreen{})
	shot("13-settings")
	home()
	u.mu.Lock()
	u.Confirm("Bring back to the MPC?", "Every file is downloaded, and Projects becomes a plain folder on the MPC again. The copy in OneDrive remains.", "Bring back", true, func() {})
	u.mu.Unlock()
	shot("14-confirm")
}
