package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mpccloudsync.com/cloudsync/internal/testdir"
	"mpccloudsync.com/cloudsync/internal/vault"
)

// placesApp is an app with one Cloud Sync Folder, Projects, whose files are in Cloud Sync's folder on the card.
func placesApp(t *testing.T, connected bool, index string) (*App, string, vault.Spec) {
	t.Helper()
	base := testdir.New(t)
	dir, card := filepath.Join(base, "addin"), filepath.Join(base, "SDCARD")
	s := vault.Spec{ID: "w-1", Kind: vault.KindCloudBacked, Account: "nobody", Label: "Projects", RemotePath: "/x/Projects",
		LocalPath: filepath.Join(card, "Projects"), MountPath: filepath.Join(card, "Projects"),
		StoreDir: filepath.Join(card, ".mpccloudsync", "roots", "w-1"), Drive: card}
	os.MkdirAll(dir, 0o755)
	os.MkdirAll(s.LocalPath, 0o755)
	os.MkdirAll(filepath.Join(s.StoreDir, "files"), 0o755)
	os.WriteFile(filepath.Join(s.StoreDir, "files", "Song.xpj"), []byte("song"), 0o644)
	if index != "" {
		os.WriteFile(filepath.Join(s.StoreDir, "index.json"), []byte(index), 0o644)
		os.WriteFile(filepath.Join(s.StoreDir, "index.json.bak"), []byte(index), 0o644)
	}
	cfg := defaultConfig()
	cfg.StorageDrive, cfg.Roots = card, []vault.Spec{s}
	saveJSON(filepath.Join(dir, "config.json"), cfg, 0o600)
	a, err := New(Options{Dir: dir, ClientID: "t", NoMount: true, Logf: t.Logf, StatsURL: "-", MountRoot: func(p string) string {
		if connected && strings.HasPrefix(p, card) {
			return card
		}
		return base
	}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { cancel(); a.Stop() })
	a.Start(ctx)
	return a, card, s
}

// The card itself says which files belong to which folder, for the rescue command and for a person with a computer.
func TestPlacesAreOnTheCard(t *testing.T) {
	a, card, s := placesApp(t, true, "")
	if b, _ := os.ReadFile(filepath.Join(s.StoreDir, "folder.txt")); string(b) != "Projects\n" {
		t.Fatalf("folder.txt: %q", b)
	}
	note := filepath.Join(card, ".mpccloudsync", "Where your files are.txt")
	if b, _ := os.ReadFile(note); !strings.Contains(string(b), "The folder:  Projects\nIts files:   .mpccloudsync/roots/w-1/files\n") {
		t.Fatalf("the note: %q", b)
	}
	// an uninstall puts the files back, and leaves none of it behind
	if _, err := a.ReleaseAll(); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(card, "Projects", "Song.xpj")); string(b) != "song" {
		t.Fatalf("Song.xpj: %q", b)
	}
	if _, err := os.Stat(note); !os.IsNotExist(err) {
		t.Fatal("the note is still there")
	}
}

// Uninstalling while the card is out would leave its files in Cloud Sync's folder with nothing to show them: it asks for
// the card instead, and changes nothing.
func TestUninstallWaitsForTheCard(t *testing.T) {
	a, _, s := placesApp(t, false, "")
	os.WriteFile(filepath.Join(a.opt.Dir, UninstallScript), nil, 0o644)
	a.opt.RunDetached = func(string) error { t.Error("the uninstaller was started"); return nil }
	if err := a.Uninstall(nil); err == nil || !strings.Contains(err.Error(), "Connect the drive for Projects on SDCARD first") {
		t.Fatalf("Uninstall: %v", err)
	}
	if _, err := a.ReleaseAll(); err == nil {
		t.Fatal("ReleaseAll didn't wait for the card")
	}
	if len(a.cfg.Roots) != 1 {
		t.Fatal("the folder was forgotten")
	}
	if _, err := os.Stat(filepath.Join(s.StoreDir, "files", "Song.xpj")); err != nil {
		t.Fatal(err)
	}
}

// A folder that can't start has its files put back too.
func TestUninstallPutsBackAFolderThatCantStart(t *testing.T) {
	a, card, s := placesApp(t, true, "")
	a.mu.Lock()
	rt := a.roots[s.ID]
	a.mu.Unlock()
	a.stopRoot(rt)
	a.mu.Lock()
	delete(a.roots, s.ID)
	a.failed[s.ID] = failedRoot{spec: s, err: "damaged"}
	a.mu.Unlock()
	if _, err := a.ReleaseAll(); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(card, "Projects", "Song.xpj")); string(b) != "song" {
		t.Fatalf("Song.xpj: %q", b)
	}
}

// After an uninstall, no list remains on the card: not the folder's own, even if a transfer ends later, and none of a folder
// that stopped before. Whatever isn't only a list stays, and so do all the lists if another MPC uses the card.
func TestUninstallLeavesNoLists(t *testing.T) {
	for _, shared := range []bool{false, true} {
		a, card, s := placesApp(t, true, "")
		roots := filepath.Join(card, ".mpccloudsync", "roots")
		put := func(p ...string) {
			t.Helper()
			f := filepath.Join(append([]string{roots}, p...)...)
			os.MkdirAll(filepath.Dir(f), 0o755)
			if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		put("b-old", "index.json")
		put("b-old", "index.json.bak")
		put("b-old", "partial", "123")
		put("w-files", "index.json")
		put("w-files", "files", "Take.wav")
		put("w-other", "something")
		if shared {
			os.MkdirAll(filepath.Join(card, ".mpccloudsync", "mpc-0123456789ab"), 0o755)
		}
		a.mu.Lock()
		rt := a.roots[s.ID]
		a.mu.Unlock()
		if _, err := a.ReleaseAll(); err != nil {
			t.Fatal(err)
		}
		rt.r.ApplyChanges(nil, time.Now()) // as when something ends late
		if err := rt.r.Save(); err != nil {
			t.Error(err)
		}
		for p, want := range map[string]bool{s.ID: false, "b-old": shared, "w-files/files/Take.wav": true, "w-other/something": true} {
			if _, err := os.Stat(filepath.Join(roots, p)); (err == nil) != want {
				t.Errorf("shared %v: %s is there: %v, want %v", shared, p, err == nil, want)
			}
		}
	}
}
