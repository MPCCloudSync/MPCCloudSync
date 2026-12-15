package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// An update replaces the program with a rename (never missing); an uninstall deletes it.
func TestWatchRemoved(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "mpccloudsyncd")
	os.WriteFile(exe, []byte("v1"), 0o755)
	gone := make(chan struct{})
	go watchRemoved(exe, 20*time.Millisecond, gone)

	for i := 0; i < 10; i++ { // updates, as install.sh does them: write .new, rename over
		os.WriteFile(exe+".new", []byte("v2"), 0o755)
		os.Rename(exe+".new", exe)
		time.Sleep(15 * time.Millisecond)
	}
	select {
	case <-gone:
		t.Fatal("an update looked like an uninstall")
	case <-time.After(100 * time.Millisecond):
	}

	os.Remove(exe)
	select {
	case <-gone:
	case <-time.After(2 * time.Second):
		t.Fatal("an uninstall went unnoticed")
	}
}

// What the plain uninstaller leaves goes: sign-ins, settings, the tile's files; the folder if nothing else is in it.
func TestRemoveLeftovers(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "mpccloudsync")
	page := filepath.Join(base, "page")
	os.MkdirAll(filepath.Join(dir, "accounts"), 0o700)
	os.WriteFile(filepath.Join(dir, "accounts", "od-1.json"), []byte("{}"), 0o600)
	os.WriteFile(filepath.Join(dir, "config.json"), []byte("{}"), 0o600)
	os.WriteFile(filepath.Join(dir, "config.json.tmp"), []byte("{}"), 0o600)
	os.MkdirAll(page, 0o755)
	os.WriteFile(filepath.Join(page, "frame.png"), []byte("x"), 0o644)
	removeLeftovers(dir, page)
	for _, p := range []string{dir, page} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("%s left behind", p)
		}
	}
}
