package ui

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mpccloudsync.com/cloudsync/internal/app"
	"mpccloudsync.com/cloudsync/internal/device"
	"mpccloudsync.com/cloudsync/internal/testdir"
	"mpccloudsync.com/cloudsync/internal/vault"
)

// The website's pictures, drawn by the app itself from made-up accounts and folders, so that they always match it.
// To draw them again after a change to a screen: the pictures file of the Tests run on GitHub (site)
func TestSitePictures(t *testing.T) {
	a, err := app.New(app.Options{Dir: testdir.New(t), ClientID: "c", NoMount: true})
	if err != nil {
		t.Fatal(err)
	}
	u := New(a, "1.4.1")
	u.Touch("fullscreen", 0, 0)
	out := os.Getenv("SITE")
	save := func(name string, b []byte) {
		if _, err := png.Decode(bytes.NewReader(b)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if out != "" {
			if err := os.WriteFile(filepath.Join(out, filepath.FromSlash(name)), b, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	accts := []app.AccountView{
		{ID: "od", Label: "OneDrive", Email: "someone@outlook.com", Provider: "onedrive", State: "ok", Used: 212e9, Total: 1e12, Folders: 2},
		{ID: "gd", Label: "Google Drive", Email: "someone@gmail.com", Provider: "gdrive", State: "ok", Used: 6.2e9, Total: 15e9, Folders: 1},
	}
	folder := func(id string, kind vault.Kind, label, acct, acctLabel, remote, where string, files, local int, all, on int64) app.RootView {
		return app.RootView{ID: id, Kind: string(kind), Label: label, Account: acct, AccountLabel: acctLabel, RemotePath: remote, Where: where, FreeUpDays: -1,
			Status: vault.Status{State: "ok", Files: files, LocalFiles: local, CloudOnly: files - local, AllBytes: all, LocalBytes: on, LastSync: time.Now().Add(-24 * time.Second)}}
	}
	projects := folder("p", vault.KindCloudBacked, "Projects", "od", "OneDrive", "/Documents/MPCCloudSync/MPC One/Projects", "MPC SD › Projects", 1482, 1482, 9.4e9, 9.4e9)
	library := folder("l", vault.KindCloud, "Sample Library", "od", "OneDrive", "/Music/Sample Library", "MPC SD › Cloud › OneDrive › Sample Library", 12640, 318, 84.6e9, 2.1e9)
	recordings := folder("r", vault.KindBackup, "Recordings", "gd", "Google Drive", "/MPCCloudSync/MPC One/Recordings", "MPC SD › Recordings", 264, 264, 5.8e9, 5.8e9)
	s := &app.Snapshot{ClientIDSet: true, FreeUpDays: 365, DeviceName: "MPC One", Accounts: accts, Roots: []app.RootView{projects, library, recordings},
		Storage: &device.Drive{Path: "/media/MPC SD", Label: "MPC SD", FS: "exfat", Free: 86e9, Total: 128e9},
		Update:  &app.UpdateView{On: true, Current: "1.4.1", CheckedAt: time.Now()},
		SignIn:  &app.SignInView{Code: "MPC4SYNC", URL: "https://www.microsoft.com/link", Provider: "onedrive", State: "waiting", ExpiresIn: 15 * time.Minute}}
	// the steps of a first installation: before any account, and with only a Google account
	first, google := *s, *s
	first.Accounts, first.Roots = nil, nil
	google.Accounts, google.Roots = []app.AccountView{accts[1]}, nil
	google.Accounts[0].Folders = 0
	google.SignIn = &app.SignInView{Code: "MPC-4SY-NCS", URL: "https://www.google.com/device", Provider: "gdrive", State: "waiting", ExpiresIn: 30 * time.Minute}
	one := *s
	one.Accounts, one.Roots = []app.AccountView{accts[0]}, nil
	one.Accounts[0].Folders = 0
	var onSD []app.LocalFolder
	for _, n := range []string{"Afterglow_[ProjectData]", "Night Drive_[ProjectData]", "Old Idea_[ProjectData]"} {
		onSD = append(onSD, app.LocalFolder{Name: n, Path: "/media/MPC SD/Projects/" + n})
	}
	var inCloud []app.RemoteFolder
	for _, n := range []string{"Bass", "Drums", "Keys", "Vocals"} {
		inCloud = append(inCloud, app.RemoteFolder{Name: n, Path: "/Music/Sample Library/" + n})
	}
	plan := []app.UninstallFolder{
		{ID: "p", Label: "Projects", Kind: string(vault.KindCloudBacked), Drive: "MPC SD", LocalFiles: 1482, LocalBytes: 9.4e9, Free: 86e9},
		{ID: "r", Label: "Recordings", Kind: string(vault.KindBackup), Drive: "MPC SD", LocalFiles: 264, LocalBytes: 5.8e9, Free: 86e9},
		{ID: "l", Label: "Sample Library", Kind: string(vault.KindCloud), Drive: "MPC SD", LocalFiles: 318, LocalBytes: 2.1e9, CloudOnly: 12322, CloudBytes: 82.5e9, Free: 86e9},
	}
	// changes that haven't synced yet, when Uninstall is tapped
	unsynced := *s
	unsynced.Roots = append([]app.RootView(nil), s.Roots...)
	unsynced.Roots[0].Status.Pending = 3
	unsynced.Roots[0].Waiting = []vault.WaitingChange{
		{Path: "Night Drive_[ProjectData]/Vocals.wav", Kind: "upload", Size: 31 << 20, Now: true, Done: 12 << 20, Total: 31 << 20, Why: "Uploading now."},
		{Path: "Night Drive.xpj", Kind: "upload", Size: 84000, Why: "Waiting to upload."},
		{Path: "Old Idea.xpj", Kind: "delete", Why: "Deleted on the MPC. Waiting to delete it in the cloud."}}
	for _, p := range []struct {
		name string
		sc   Screen
		s    *app.Snapshot
	}{
		{"home", nil, s}, {"folder", &folderScreen{id: "l"}, s}, {"provider", &providerScreen{}, s}, {"signin", &signInScreen{provider: "onedrive", started: true}, s},
		{"mode", &workModeScreen{local: "/media/MPC SD/Projects", acct: "od", mode: vault.KindCloudBacked}, s}, {"settings", &settingsScreen{}, s},
		{"welcome", nil, &first}, {"signin-google", &signInScreen{provider: "gdrive", started: true}, &google},
		{"accounts", &accountPickScreen{}, s}, {"add", &addFolderScreen{acct: "od"}, &one}, {"add-google", &addFolderScreen{acct: "gd"}, &google},
		{"pick-mpc", &localBrowseScreen{path: "/media/MPC SD/Projects", loadedFor: "/media/MPC SD/Projects", loaded: true, folders: onSD}, s},
		{"pick-cloud", &remoteBrowseScreen{acct: "od", label: "OneDrive", path: "/Music/Sample Library", loadedFor: "/Music/Sample Library", folders: inCloud, files: 12}, s},
		{"mode-google", &workModeScreen{local: "/media/MPC SD/Projects", acct: "gd", mode: vault.KindCloudBacked}, &google},
		{"uninstall", &uninstallScreen{measured: true, plan: plan, download: map[string]bool{}}, s}, {"uninstall-unsynced", &unsyncedScreen{}, &unsynced},
	} {
		u.mu.Lock()
		u.Home()
		if p.sc != nil {
			u.Push(p.sc)
		}
		b := bytes.Clone(u.renderLocked(p.s))
		u.mu.Unlock()
		save("shots/"+p.name+".png", b)
	}
	cs := conflictSnapshot()
	u.mu.Lock()
	u.Home()
	u.Push(&resolveScreen{root: "p", copy: cs.Roots[0].Conflicts[0].Copy})
	b := bytes.Clone(u.renderLocked(&cs))
	u.mu.Unlock()
	save("shots/conflict.png", b)
	c := newCanvas(u.w, u.h)
	c.Fill(image.Rect(0, 0, u.w, u.h), cBG)
	u.mu.Lock()
	u.drawAsk(c)
	u.mu.Unlock()
	save("shots/ask.png", encode(t, c))

	// what Facebook, Discord and others show beside a link to the site: 1200x630
	c = newCanvas(1200, 630)
	c.Fill(image.Rect(0, 0, 1200, 630), cBG)
	c.logo(image.Rect(480, 80, 720, 250), cAccent)
	c.TextCenter(image.Rect(0, 280, 1200, 370), "MPC Cloud Sync", 78, true, cText)
	c.TextCenter(image.Rect(0, 385, 1200, 435), "OneDrive and Google Drive on your Akai MPC", 38, false, cText)
	c.TextCenter(image.Rect(0, 500, 1200, 545), "Free and open source · mpccloudsync.com", 28, false, cDim)
	save("share.png", encode(t, c))
}

func encode(t *testing.T, c *Canvas) []byte {
	var b bytes.Buffer
	if err := png.Encode(&b, c.Img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}
