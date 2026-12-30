package ui

import (
	"image"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mpccloudsync.com/cloudsync/internal/app"
	"mpccloudsync.com/cloudsync/internal/testdir"
	"mpccloudsync.com/cloudsync/internal/vault"
)

// The folder screen in each state, with ordinary and very long names: everything tappable is on the screen, and no two
// buttons overlap. To see the pictures: the pictures file of the Tests run on GitHub (stress)
func TestFolderScreen(t *testing.T) {
	a, err := app.New(app.Options{Dir: testdir.New(t), ClientID: "c", NoMount: true})
	if err != nil {
		t.Fatal(err)
	}
	u := New(a, "1.4.0")
	u.Touch("fullscreen", 0, 0)
	const viewer = "MPC-Remote-Screen-Viewer-2026-11-Windows-x64"
	long := "A Very Extremely Long Sample Library Folder Name With Every Pack From 2019 To 2026 And More"
	base := func(kind vault.Kind, name, remote, where string) app.RootView {
		return app.RootView{ID: "r", Kind: string(kind), Label: name, Account: "od-1", AccountLabel: "OneDrive - Studio", RemotePath: remote, Where: where, FreeUpDays: -1,
			Status: vault.Status{State: "ok", Files: 3, AllBytes: 6100000, CloudOnly: 3, LastSync: time.Now().Add(-24 * time.Second)}}
	}
	cloud := base(vault.KindCloud, viewer, "/Desktop/"+viewer, "MPC ONE SD › Cloud › OneDrive - Studio › "+viewer)
	projects := base(vault.KindCloudBacked, "Projects", "/Documents/MPCCloudSync/MPC One/Projects", "MPC ONE SD › Projects")
	projects.Status.Files, projects.Status.LocalFiles, projects.Status.CloudOnly = 7961, 7485, 476
	projects.Status.AllBytes, projects.Status.LocalBytes = 4233531816, 3912000000
	with := func(rv app.RootView, f func(*app.RootView)) app.RootView { f(&rv); return rv }
	views := map[string]app.RootView{
		"cloud": cloud, "projects": projects,
		"uploading": with(projects, func(r *app.RootView) {
			r.Status.Pending, r.Status.BatchDone, r.Status.BatchTotal = 1248, 1420000000, 4233531816
			r.Status.Transfers = []vault.Progress{{Path: "a.wav", Done: 1, Total: 9, Up: true}, {Path: "b.wav", Done: 1, Total: 9, Up: true}}
		}),
		"backup": with(base(vault.KindBackup, "Samples", "/Documents/MPCCloudSync/MPC One/Samples", "MPC ONE SD › Samples"), func(r *app.RootView) {
			r.Status.Files, r.Status.AllBytes = 2316, 38e9
		}),
		"error": with(cloud, func(r *app.RootView) {
			r.Status.State, r.Status.Tech = "error", "not found: HTTP 404 notFound: File not found"
			r.Status.Detail = "Can't find this folder in the cloud. Nothing was uploaded. Cloud Sync tries again in a minute, or tap Sync now."
		}),
		"driveout": with(projects, func(r *app.RootView) {
			r.Problem, r.Status = "The drive MPC ONE SD isn't connected.", vault.Status{State: "waiting"}
		}),
		"cantshow": with(projects, func(r *app.RootView) {
			r.Problem, r.ProblemTech = "The MPC can't show this folder. Your files aren't lost. To try again, restart the MPC.", "mount: transport endpoint is not connected"
		}),
		"cantstart": with(projects, func(r *app.RootView) {
			r.Problem, r.ProblemTech, r.Status = app.CouldntStart, "unexpected end of JSON input", vault.Status{State: "error"}
		}),
		"notsyncing": with(projects, func(r *app.RootView) { r.Status.Left, r.Status.Pending = 12, 2 }),
		"longest": with(base(vault.KindCloudBacked, long+" "+long, "/Documents/MPCCloudSync/MPC Live III Studio B Main Unit/"+long+"/"+long, "MPC ONE SD › Projects › "+long+" › "+long), func(r *app.RootView) {
			r.Status.Files, r.Status.LocalFiles, r.Status.CloudOnly, r.Status.Pending, r.Status.Left = 1234567, 1234000, 567, 7948, 9876
			r.Status.AllBytes, r.Status.LocalBytes = 5e12, 4e12
		}),
	}
	for name, rv := range views {
		s := &app.Snapshot{ClientIDSet: true, FreeUpDays: 365, Roots: []app.RootView{rv},
			Accounts: []app.AccountView{{ID: "od-1", Label: "OneDrive - Studio", Provider: "onedrive", State: "ok"}}}
		u.mu.Lock()
		u.Home()
		u.Push(&folderScreen{id: "r"})
		pic := u.renderLocked(s)
		var big []image.Rectangle // the bottom row
		for _, h := range u.hits {
			if !h.r.Empty() && !h.r.In(image.Rect(0, 0, u.w, u.h)) {
				t.Errorf("%s: something tappable at %v is outside the screen", name, h.r)
			}
			if h.r.Min.Y >= u.h-28-76 && h.r.Max.Y <= u.h {
				big = append(big, h.r)
			}
		}
		for i := range big {
			for j := range big[:i] {
				if big[i].Overlaps(big[j]) {
					t.Errorf("%s: buttons overlap: %v %v", name, big[i], big[j])
				}
			}
		}
		u.mu.Unlock()
		if out := os.Getenv("STRESS"); out != "" {
			os.WriteFile(filepath.Join(out, "folder-"+name+"-new.png"), pic, 0o644)
		}
	}
	// the words on the tiles fit even with five side by side (184 px)
	for _, w := range []string{"In this folder", "Open without internet", "Download when opened", "No changes waiting", "Changes not synced yet", "On the MPC only", "Copied to the cloud"} {
		if TextWidth(w, 15, false) > 184 {
			t.Errorf("too long for a tile: %q", w)
		}
	}
	// a name like the viewer's, and its whole path, is never shortened
	for _, p := range []string{viewer, cloud.Where, strings.ReplaceAll(cloud.RemotePath, "/", " › ")} {
		if ls, _ := pathLines(p, 916, 22, 20); strings.Contains(strings.Join(ls, " "), "…") {
			t.Errorf("shortened: %q", ls)
		}
	}
}
