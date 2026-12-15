package firmware

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The list here and the shim's profiles must name the same builds.
func TestKnownMatchesShim(t *testing.T) {
	files, _ := filepath.Glob("../../shim/profiles_*.h")
	if len(files) == 0 {
		t.Fatal("no shim profiles")
	}
	re := regexp.MustCompile(`\.build_id = \{([^}]*)\}`)
	got := map[string]bool{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range re.FindAllStringSubmatch(string(b), -1) {
			var h strings.Builder
			for _, x := range strings.Split(m[1], ",") {
				if x = strings.TrimSpace(x); x != "" {
					h.WriteString(strings.TrimPrefix(x, "0x"))
				}
			}
			got[h.String()] = true
		}
	}
	for id := range got {
		if _, ok := Known[id]; !ok {
			t.Errorf("shim supports %s, firmware.Known doesn't list it", id)
		}
	}
	for id := range Known {
		if !got[id] {
			t.Errorf("firmware.Known lists %s, the shim has no profile for it", id)
		}
	}
}

// BuildID agrees with readelf on a system binary.
func TestBuildID(t *testing.T) {
	re, err := exec.LookPath("readelf")
	if err != nil {
		t.Skip("no readelf")
	}
	bin := "/bin/sh"
	if p, err := filepath.EvalSymlinks(bin); err == nil {
		bin = p
	}
	out, err := exec.Command(re, "-n", bin).Output()
	if err != nil {
		t.Skip(err)
	}
	m := regexp.MustCompile(`Build ID: ([0-9a-f]+)`).FindSubmatch(out)
	if m == nil {
		t.Skip("no build-id on " + bin)
	}
	id, err := BuildID(bin)
	if err != nil || id != string(m[1]) {
		t.Fatalf("BuildID(%s) = %q, %v; readelf says %s", bin, id, err, m[1])
	}
	if _, err := BuildID("firmware.go"); err == nil {
		t.Fatal("a text file has a build-id?")
	}
}
