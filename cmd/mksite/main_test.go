package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const docs = "../../docs"

func pagesOf(t *testing.T) map[string]string {
	t.Helper()
	files, err := build(docs)
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// The pages are what their sources and latest.json make. Otherwise, the download could be an old version's.
func TestPagesAreUpToDate(t *testing.T) {
	for name, want := range pagesOf(t) {
		b, err := os.ReadFile(filepath.Join(docs, name))
		if err != nil {
			t.Error(err)
		} else if strings.ReplaceAll(string(b), "\r\n", "\n") != want {
			t.Errorf("docs/%s isn't what its source makes: run go run ./cmd/mksite, and commit the result", name)
		}
	}
}

// The download is the zip itself, never a page on GitHub.
func TestDownloadIsTheZip(t *testing.T) {
	version, zip, err := latest(docs)
	if err != nil {
		t.Fatal(err)
	}
	files := pagesOf(t)
	if !strings.Contains(files["manual.html"], `href="`+zip+`"`) || !strings.Contains(zip, version) {
		t.Errorf("the manual doesn't link to %s", zip)
	}
	for name, s := range files {
		if strings.Contains(s, "/releases/latest") {
			t.Errorf("%s links to GitHub's release page", name)
		}
	}
}

// The install page's address, and every place on it, still lead somewhere: installed versions show setup.html.
func TestOldInstallPage(t *testing.T) {
	files := pagesOf(t)
	for old, now := range oldPlaces {
		if !strings.Contains(files["manual.html"], ` id="`+now+`"`) {
			t.Errorf("setup.html#%s goes to manual.html#%s, which isn't there", old, now)
		}
	}
	if s := files["setup.html"]; !strings.Contains(s, "url=manual.html#install") || !strings.Contains(s, `"rescue":"restore"`) {
		t.Error("setup.html doesn't go to the manual")
	}
}

// The manual is read from top to bottom: install, connect a cloud, use, update or uninstall, and get help.
func TestManualIsInOrder(t *testing.T) {
	s, at := pagesOf(t)["manual.html"], 0
	for _, id := range []string{"install", "install-steps", "sd-card", "internet", "open", "connect", "onedrive", "google-drive",
		"folder-types", "compare-folder-types", "home", "folder", "settings", "update", "remove", "trouble", "rescue", "restore"} {
		i := strings.Index(s, ` id="`+id+`"`)
		if i < at {
			t.Errorf("%s isn't in its place", id)
		}
		at = max(at, i)
	}
}

// The home page only gets people started. Setting up, uninstalling and restoring files are in the manual.
func TestHomePageIsShort(t *testing.T) {
	s := pagesOf(t)["index.html"]
	for _, no := range []string{"#remove", "#rescue", "#restore", "ninstall", "Set up OneDrive"} {
		if strings.Contains(s, no) {
			t.Errorf("the home page has %q", no)
		}
	}
	if r, i := strings.Index(s, `id="requirements"`), strings.Index(s, `id="install"`); r < 0 || i < r {
		t.Error("the requirements aren't before the installation")
	}
}

// Every link inside the website goes somewhere, and every picture is there.
func TestLinks(t *testing.T) {
	files := pagesOf(t)
	link := regexp.MustCompile(`(?:href|src)="([^"]*)"`)
	id := regexp.MustCompile(`\sid="([^"]*)"`)
	ids := map[string]bool{}
	for name, s := range files {
		for _, m := range id.FindAllStringSubmatch(s, -1) {
			if ids[name+"#"+m[1]] {
				t.Errorf("%s has two places named %s", name, m[1])
			}
			ids[name+"#"+m[1]] = true
		}
	}
	for name, s := range files {
		for _, m := range link.FindAllStringSubmatch(s, -1) {
			to := m[1]
			if strings.HasPrefix(to, "https://") || strings.HasPrefix(to, "mailto:") {
				continue
			}
			file, place, hash := strings.Cut(strings.TrimPrefix(to, "/"), "#")
			if file == "" {
				file = name
			}
			if _, err := os.Stat(filepath.Join(docs, filepath.FromSlash(file))); err != nil {
				t.Errorf("%s: %s isn't there", name, to)
			}
			if hash && !ids[file+"#"+place] {
				t.Errorf("%s: %s goes nowhere", name, to)
			}
		}
	}
}

// STYLE.md replaces these words on the website.
func TestWords(t *testing.T) {
	no := regexp.MustCompile(`(?i)\b(any more|top left|top right|top-left|top-right|setup guide|firmware update|power-on|mode menu|please|click|three times)\b`)
	for name, s := range pagesOf(t) {
		if w := no.FindString(s); w != "" {
			t.Errorf("%s has %q", name, w)
		}
	}
}
