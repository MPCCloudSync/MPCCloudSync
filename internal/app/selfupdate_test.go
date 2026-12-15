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
)

// a release zip like build.sh makes: install.sh records how it was run, mpccloudsyncd answers --check-firmware
func fakeRelease(t *testing.T, version, shim string, firmwareOK bool) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	top := "MPCCloudSync-" + version + "/"
	fw := "echo supported: test\n"
	if !firmwareOK {
		fw = "echo \"This MPC's firmware isn't one MPC Cloud Sync supports yet.\" >&2\nexit 3\n"
	}
	for name, body := range map[string]string{
		"install.sh":            "echo \"install.sh $*\" >> \"$LOG\"\n",
		"mpccloudsyncd":         "#!/bin/sh\n" + fw,
		"modeslot.so":           shim,
		"mpccloudsync-start.sh": "",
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

// Update now: downloads the newer version, checks its SHA-256 and firmware support, and runs the installer outside
// the app: with -n and a Cloud Sync restart when the tile shim is unchanged, letting MPC restart when it changed.
func TestUpdateNow(t *testing.T) {
	dir, tmp := t.TempDir(), t.TempDir()
	log := filepath.Join(t.TempDir(), "install.log")
	t.Setenv("LOG", log)
	os.WriteFile(filepath.Join(dir, "modeslot.so"), []byte("shim v1"), 0o644)
	os.WriteFile(filepath.Join(dir, "mpccloudsync-start.sh"), []byte("echo \"start.sh\" >> \"$LOG\"\n"), 0o755)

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
	z := fakeRelease(t, "1.1.0", "shim v1", true)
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

	// a version that doesn't support this MPC's firmware: refused
	z = fakeRelease(t, "1.1.0", "shim v1", false)
	publish("1.1.0", z, sum(z))
	recheck()
	a.PrepareUpdate()
	if i := settle(); i.State != "error" || !strings.Contains(i.Err, "doesn't run on this MPC") || !strings.Contains(i.Err, "isn't one MPC Cloud Sync supports") {
		t.Fatalf("firmware: %+v", i)
	}
	a.CancelUpdate()

	// the same shim: installed with -n, then only Cloud Sync restarts
	z = fakeRelease(t, "1.1.0", "shim v1", true)
	publish("1.1.0", z, sum(z))
	recheck()
	a.PrepareUpdate()
	if i := settle(); i.State != "ready" || i.RestartsMPC || i.Version != "1.1.0" || i.Done != int64(len(z)) {
		t.Fatalf("ready: %+v", i)
	}
	if err := a.ApplyUpdate(); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(log); string(b) != "install.sh -y -n\nstart.sh\n" {
		t.Fatalf("installer ran as %q", b)
	}
	if i := a.Snapshot().Update.Install; i == nil || i.State != "installing" {
		t.Fatalf("installing: %+v", i)
	}
	if e, _ := os.ReadDir(tmp); len(e) != 0 {
		t.Fatalf("the job left %v", e)
	}

	// a new shim: MPC restarts (no -n), and starts Cloud Sync itself
	os.Remove(log)
	a.mu.Lock()
	a.inst = nil // this process would have been restarted
	a.mu.Unlock()
	z = fakeRelease(t, "1.2.0", "shim v2", true)
	publish("1.2.0", z, sum(z))
	recheck()
	a.PrepareUpdate()
	if i := settle(); i.State != "ready" || !i.RestartsMPC {
		t.Fatalf("new shim: %+v", i)
	}
	a.ApplyUpdate()
	if b, _ := os.ReadFile(log); string(b) != "install.sh -y\n" {
		t.Fatalf("installer ran as %q", b)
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
		dir := t.TempDir()
		if _, err := unpack(b.Bytes(), dir, "MPCCloudSync-1.0.0"); err == nil {
			t.Fatalf("%q was unpacked", name)
		}
	}
}

// latest.json as build.sh writes it names a download for each chip, at the release's address.
func TestLatestTemplate(t *testing.T) {
	b, err := os.ReadFile("../../packaging/latest.json.in")
	if err != nil {
		t.Fatal(err)
	}
	s := strings.NewReplacer("@VERSION@", "9.8.7", "@SHA_armv7@", strings.Repeat("a", 64), "@SHA_aarch64@", strings.Repeat("b", 64)).Replace(string(b))
	var l Latest
	if err := json.Unmarshal([]byte(s), &l); err != nil {
		t.Fatal(err)
	}
	for arch, sha := range map[string]string{"armv7": "a", "aarch64": "b"} {
		d := l.Downloads[arch]
		if d.URL != "https://github.com/MPCCloudSync/MPCCloudSync/releases/download/v9.8.7/MPCCloudSync-9.8.7-mpc-"+arch+".zip" ||
			d.SHA256 != strings.Repeat(sha, 64) {
			t.Fatalf("%s: %+v", arch, d)
		}
	}
}
