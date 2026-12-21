package app

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"mpccloudsync.com/cloudsync/internal/testdir"
)

// a release zip like build.sh makes: the Cloud Sync tile's folder. launch.sh records how it was run; the program
// prints its version, or fails like a program built for another chip.
func fakeRelease(t *testing.T, version string, runs bool) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	top := "MPCCloudSync-" + version + "/"
	prog := "#!/bin/sh\necho " + version + "\n"
	if !runs {
		prog = "#!/bin/sh\necho \"cannot execute binary file: Exec format error\" >&2\nexit 126\n"
	}
	for name, body := range map[string]string{
		"launcher.json":       `{"name": "Cloud Sync", "file32": "launch32.sh", "file64": "launch64.sh"}`,
		"launch.sh":           "echo \"launch.sh " + version + " $*\" >> \"$LOG\"\n",
		"VERSION":             version + "\n",
		"armv7/mpccloudsyncd": prog,
	} {
		w, err := z.CreateHeader(&zip.FileHeader{Name: top + name, Method: zip.Deflate})
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(body))
	}
	z.Close()
	return b.Bytes()
}

func sum(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

// Update now: downloads the newer version, checks its SHA-256 and that its program runs here, then, outside the app,
// copies it over the Cloud Sync tile's folder and runs the tile's launch.sh (or the download's, with no tile folder).
func TestUpdateNow(t *testing.T) {
	dir, tmp := testdir.New(t), testdir.New(t)
	log := filepath.Join(testdir.New(t), "install.log")
	t.Setenv("LOG", log)
	tile := filepath.Join(testdir.New(t), "Launchers", "Cloud Sync")
	os.MkdirAll(tile, 0o755)
	os.WriteFile(filepath.Join(tile, "launcher.json"), []byte(`{"name": "Cloud Sync"}`), 0o644)
	os.WriteFile(filepath.Join(tile, "launch.sh"), []byte("echo old >> \"$LOG\"\n"), 0o644)
	os.WriteFile(filepath.Join(tile, "VERSION"), []byte("1.0.0\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "launcher-dir"), []byte(tile+"\n"), 0o644)

	var mu sync.Mutex
	zips := map[string][]byte{}
	var latest atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/latest.json" {
			w.Write([]byte(latest.Load().(string)))
			return
		}
		mu.Lock()
		z, ok := zips[r.URL.Path]
		mu.Unlock()
		if ok {
			w.Write(z)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	publish := func(version string, z []byte, sha string) {
		mu.Lock()
		zips["/"+version+".zip"] = z
		mu.Unlock()
		latest.Store(fmt.Sprintf(`{"version":%q,"downloads":{"armv7":{"url":%q,"sha256":%q}}}`, version, srv.URL+"/"+version+".zip", sha))
	}
	var ran atomic.Value
	a, err := New(Options{Dir: dir, NoMount: true, Logf: t.Logf, Version: "1.0.0", UpdateURL: srv.URL + "/latest.json",
		StatsURL: "-", UpdateFirst: time.Millisecond, UpdateTmp: tmp, Arch: "armv7",
		RunDetached: func(script string) error {
			ran.Store(script)
			out, err := exec.Command("sh", script).CombinedOutput()
			if err != nil {
				t.Errorf("script: %v %s", err, out)
			}
			return nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	recheck := func() {
		a.mu.Lock()
		a.checkedAt = time.Time{}
		a.mu.Unlock()
		a.updWake <- struct{}{}
		waitFor(t, "update check", func() bool { return !a.Snapshot().Update.CheckedAt.IsZero() })
	}
	settle := func() *InstallView {
		waitFor(t, "download", func() bool {
			i := a.Snapshot().Update.Install
			return i != nil && i.State != "downloading"
		})
		return a.Snapshot().Update.Install
	}

	// a wrong checksum: refused, nothing installed, nothing left behind
	z := fakeRelease(t, "1.1.0", true)
	publish("1.1.0", z, strings.Repeat("0", 64))
	if err := a.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "first check", func() bool { return a.Snapshot().Update.CanUpdate })
	if err := a.PrepareUpdate(); err != nil {
		t.Fatal(err)
	}
	if i := settle(); i.State != "error" || !strings.Contains(i.Err, "checksum") {
		t.Fatalf("bad checksum: %+v", i)
	}
	a.CancelUpdate()
	if e, _ := os.ReadDir(tmp); len(e) != 0 || a.Snapshot().Update.Install != nil {
		t.Fatalf("left behind: %v", e)
	}

	// a program that doesn't run on this MPC: refused
	z = fakeRelease(t, "1.1.0", false)
	publish("1.1.0", z, sum(z))
	recheck()
	a.PrepareUpdate()
	if i := settle(); i.State != "error" || !strings.Contains(i.Err, "doesn't run on this MPC") || !strings.Contains(i.Err, "Exec format error") {
		t.Fatalf("doesn't run: %+v", i)
	}
	a.CancelUpdate()

	// it runs: copied over the tile's folder, whose launch.sh then installs it; MPC isn't restarted
	z = fakeRelease(t, "1.1.0", true)
	publish("1.1.0", z, sum(z))
	recheck()
	a.PrepareUpdate()
	if i := settle(); i.State != "ready" || i.Version != "1.1.0" || i.Done != int64(len(z)) {
		t.Fatalf("ready: %+v", i)
	}
	if err := a.ApplyUpdate(); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(log); string(b) != "launch.sh 1.1.0 armv7\n" {
		t.Fatalf("launch.sh ran as %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(tile, "VERSION")); string(b) != "1.1.0\n" {
		t.Fatalf("the tile's folder has %q", b)
	}
	if _, err := os.Stat(filepath.Join(tile, "armv7", "mpccloudsyncd")); err != nil {
		t.Fatal(err)
	}
	if i := a.Snapshot().Update.Install; i == nil || i.State != "installing" {
		t.Fatalf("installing: %+v", i)
	}
	if e, _ := os.ReadDir(tmp); len(e) != 0 {
		t.Fatalf("the job left %v", e)
	}

	// the tile's folder is gone: the download's own launch.sh installs it
	os.Remove(log)
	os.RemoveAll(tile)
	a.mu.Lock()
	a.inst = nil // this process would have been restarted
	a.mu.Unlock()
	z = fakeRelease(t, "1.2.0", true)
	publish("1.2.0", z, sum(z))
	recheck()
	a.PrepareUpdate()
	if i := settle(); i.State != "ready" {
		t.Fatalf("1.2.0: %+v", i)
	}
	a.ApplyUpdate()
	if b, _ := os.ReadFile(log); string(b) != "launch.sh 1.2.0 armv7\n" {
		t.Fatalf("launch.sh ran as %q", b)
	}
	if _, err := os.Stat(tile); err == nil {
		t.Fatal("made a tile folder")
	}

	// no download for this chip: Update now isn't offered
	a.mu.Lock()
	a.inst = nil
	a.mu.Unlock()
	latest.Store(`{"version":"1.3.0","downloads":{"aarch64":{"url":"x","sha256":"` + strings.Repeat("a", 64) + `"}}}`)
	recheck()
	if u := a.Snapshot().Update; u.Newer != "1.3.0" || u.CanUpdate || a.PrepareUpdate() == nil {
		t.Fatalf("other chip: %+v", u)
	}
}

// A zip whose files would land outside its own folder is refused.
func TestUnpackRefusesEscapes(t *testing.T) {
	for _, name := range []string{"MPCCloudSync-1.0.0/../../evil.sh", "elsewhere/install.sh", "/etc/x"} {
		var b bytes.Buffer
		z := zip.NewWriter(&b)
		w, _ := z.Create(name)
		w.Write([]byte("x"))
		z.Close()
		dir := testdir.New(t)
		if _, err := unpack(b.Bytes(), dir, "MPCCloudSync-1.0.0"); err == nil {
			t.Fatalf("%q was unpacked", name)
		}
	}
}

// latest.json as build.sh writes it names the release's one zip, which serves both chips.
func TestLatestTemplate(t *testing.T) {
	b, err := os.ReadFile("../../packaging/latest.json.in")
	if err != nil {
		t.Fatal(err)
	}
	s := strings.NewReplacer("@VERSION@", "9.8.7", "@SHA@", strings.Repeat("a", 64)).Replace(string(b))
	var l Latest
	if err := json.Unmarshal([]byte(s), &l); err != nil {
		t.Fatal(err)
	}
	for _, arch := range []string{"armv7", "aarch64"} {
		d := l.Downloads[arch]
		if d.URL != "https://github.com/MPCCloudSync/MPCCloudSync/releases/download/v9.8.7/MPCCloudSync-9.8.7.zip" ||
			d.SHA256 != strings.Repeat("a", 64) {
			t.Fatalf("%s: %+v", arch, d)
		}
	}
}
