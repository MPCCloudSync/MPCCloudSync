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
	if !strings.Contains(files["setup.html"], `href="`+zip+`"`) || !strings.Contains(zip, version) {
		t.Errorf("the install page doesn't link to %s", zip)
	}
	for name, s := range files {
		if strings.Contains(s, "/releases/latest") {
			t.Errorf("%s links to GitHub's release page", name)
		}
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
