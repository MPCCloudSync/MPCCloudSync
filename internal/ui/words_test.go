package ui

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"mpccloudsync.com/cloudsync/internal/app"
	"mpccloudsync.com/cloudsync/internal/vault"
)

func TestOneFileInTheCloudOnly(t *testing.T) {
	for n, want := range map[int]string{
		1: "1 file in the cloud only remains there and is listed in a file in the folder.",
		2: "2 files in the cloud only remain there and are listed in a file in the folder.",
	} {
		if s := uninstallLine(app.UninstallFolder{Kind: string(vault.KindCloudBacked), LocalFiles: 3, CloudOnly: n}, false); !strings.Contains(s, want) {
			t.Errorf("%d: %q", n, s)
		}
	}
}

// STYLE.md replaces these words. They're looked for in every text in the programs' code, where the screens and messages are.
func TestStyle(t *testing.T) {
	text := regexp.MustCompile(`"(?:[^"\\\n]|\\.)*"`)
	comment := regexp.MustCompile(`(?m)^\s*//.*$`)
	no := regexp.MustCompile(`(?i)\b(any more|top left|top right|setup guide|firmware|power-on|mode menu|please|click|run the install|three times|cancelled)\b|\w\.\.\.`)
	if _, err := os.Stat("ui.go"); err != nil {
		t.Skip("the code isn't here: this is an MPC")
	}
	n := 0
	for _, dir := range []string{".", "../app", "../vault"} {
		files, _ := filepath.Glob(filepath.Join(dir, "*.go"))
		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") {
				continue
			}
			b, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			for _, s := range text.FindAllString(comment.ReplaceAllString(string(b), ""), -1) {
				n++
				if w := no.FindString(s); w != "" {
					t.Errorf("%s: %q in %s", f, w, s)
				}
			}
		}
	}
	if n < 500 {
		t.Errorf("only %d texts found", n)
	}
}

// Stop syncing says what happens to the files, which depends on why the folder has a problem.
func TestStopText(t *testing.T) {
	for _, c := range []struct {
		rv   app.RootView
		want string
	}{
		{app.RootView{Kind: string(vault.KindBackup)}, "Changes are no longer copied."},
		{app.RootView{Kind: string(vault.KindCloudBacked), Problem: "The MPC can't show this folder."}, "Downloads the files that are only in the cloud."},
		{app.RootView{Kind: string(vault.KindCloudBacked), Problem: app.CouldntStart}, "Nothing is downloaded. The files on the MPC go back to the folder."},
		{app.RootView{Kind: string(vault.KindCloud), Problem: "The drive SD isn't connected.", Status: vault.Status{State: "waiting"}}, "The folder is no longer synced."},
	} {
		if s := stopText(&c.rv); !strings.HasPrefix(s, c.want) {
			t.Errorf("%s, %q: %q", c.rv.Kind, c.rv.Problem, s)
		}
	}
}

func TestCantSyncHint(t *testing.T) {
	for n, want := range map[int]string{1: "stop syncing it or", 2: "stop syncing them or"} {
		if s := cantSyncHint(n); !strings.Contains(s, want) {
			t.Errorf("%d: %q", n, s)
		}
	}
}
