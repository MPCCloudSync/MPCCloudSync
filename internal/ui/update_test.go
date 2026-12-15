package ui

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mpccloudsync.com/cloudsync/internal/app"
	"mpccloudsync.com/cloudsync/internal/device"
)

// A newer version shows once, on the home screen, only while the page is on screen; Settings says so too.
func TestUpdateNotice(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"version":"1.2.0","message":"Uploads resume after a power cut.","notices":[{"text":"1.0.x: if a cloud-backed folder shows as waiting, open Cloud Sync once.","before":"1.1.0"}]}`))
	}))
	defer srv.Close()
	ssd := filepath.Join(t.TempDir(), "MPC-SSD")
	os.MkdirAll(ssd, 0o755)
	device.DrivesHook = func() []device.Drive {
		return []device.Drive{{Path: ssd, Label: "MPC-SSD", FS: "exfat", Free: 4e11, Total: 5e11}}
	}
	defer func() { device.DrivesHook = nil }()
	a, err := app.New(app.Options{Dir: t.TempDir(), ClientID: "t", NoMount: true, Logf: t.Logf, Version: "1.0.1",
		UpdateURL: srv.URL, StatsURL: "-", UpdateFirst: time.Millisecond, MountRoot: func(string) string { return ssd }})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.SetStorageDrive(ssd); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a.Start(ctx)
	waitUntil(t, "update check", func() bool { return a.Snapshot().Update.Newer != "" })
	u := New(a, "1.0.1")
	modal := func() *modal { u.mu.Lock(); defer u.mu.Unlock(); return u.modal }

	u.Render()
	if modal() != nil {
		t.Fatal("notice while nobody is looking")
	}
	u.mu.Lock()
	u.shown = true
	u.mu.Unlock()
	u.Render()
	m := modal()
	if m == nil || m.title != "Update available" || !strings.Contains(m.text, "1.2.0") || !strings.Contains(m.text, "power cut") ||
		!strings.Contains(m.text, "1.0.x:") || !strings.Contains(m.text, "Settings") {
		t.Fatalf("notice: %+v", m)
	}
	if s := os.Getenv("SHOTS"); s != "" {
		os.MkdirAll(s, 0o755)
		os.WriteFile(filepath.Join(s, "13-update-notice.png"), u.Render(), 0o644)
	}
	tap(u, 640, 400) // anywhere closes it... or the button does
	u.mu.Lock()
	u.modal = nil
	u.mu.Unlock()
	u.Render()
	if modal() != nil {
		t.Fatal("shown twice")
	}
	tap(u, 1280-60, 38) // settings
	if topName(u) != "settings" {
		t.Fatalf("settings: %s", topName(u))
	}
	b := u.Render()
	if s := os.Getenv("SHOTS"); s != "" {
		os.WriteFile(filepath.Join(s, "14-settings-update.png"), b, 0o644)
	}
	// the switch turns it off and the notice text goes
	tap(u, 600, 84+24+108*2+48)
	waitUntil(t, "turned off", func() bool { return !a.Snapshot().Update.On })
	if a.Snapshot().Update.Newer != "" {
		t.Fatal("still says there's an update while off")
	}
}

// Update now: the notice offers it, the screen downloads and checks the new version, asks, then hands the install
// off; with a new tile shim it warns that MPC restarts.
func TestUpdateNowScreen(t *testing.T) {
	var zb bytes.Buffer
	z := zip.NewWriter(&zb)
	for name, body := range map[string]string{"install.sh": "", "mpccloudsyncd": "#!/bin/sh\necho supported\n", "modeslot.so": "new shim"} {
		w, _ := z.Create("MPCCloudSync-1.2.0/" + name)
		w.Write([]byte(body))
	}
	z.Close()
	sum := sha256.Sum256(zb.Bytes())
	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/r.zip" {
			w.Write(zb.Bytes())
			return
		}
		fmt.Fprintf(w, `{"version":"1.2.0","message":"Uploads resume after a power cut.","downloads":{"armv7":{"url":"%s/r.zip","sha256":"%s"}}}`,
			srvURL, hex.EncodeToString(sum[:]))
	}))
	srvURL = srv.URL
	defer srv.Close()
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "modeslot.so"), []byte("old shim"), 0o644)
	ran := make(chan string, 1)
	ssd := filepath.Join(t.TempDir(), "MPC-SSD")
	os.MkdirAll(ssd, 0o755)
	device.DrivesHook = func() []device.Drive {
		return []device.Drive{{Path: ssd, Label: "MPC-SSD", FS: "exfat", Free: 4e11, Total: 5e11}}
	}
	defer func() { device.DrivesHook = nil }()
	a, err := app.New(app.Options{Dir: dir, ClientID: "t", NoMount: true, Logf: t.Logf, Version: "1.1.0",
		UpdateURL: srv.URL + "/latest.json", StatsURL: "-", UpdateFirst: time.Millisecond, UpdateTmp: t.TempDir(), Arch: "armv7",
		MountRoot: func(string) string { return ssd }, RunDetached: func(script string) error { ran <- script; return nil }})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.SetStorageDrive(ssd); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a.Start(ctx)
	waitUntil(t, "update check", func() bool { return a.Snapshot().Update.CanUpdate })
	u := New(a, "1.1.0")
	u.mu.Lock()
	u.shown = true
	u.mu.Unlock()
	u.Render()
	u.mu.Lock()
	m := u.modal
	u.mu.Unlock()
	if m == nil || m.yes != "Update now" || m.no != "Later" || !strings.Contains(m.text, "Tap Update now") {
		t.Fatalf("notice: %+v", m)
	}
	u.mu.Lock()
	u.modal = nil
	m.onYes()
	u.mu.Unlock()
	if topName(u) != "update" {
		t.Fatalf("screen: %s", topName(u))
	}
	shot := func(name string) {
		b := u.Render()
		if s := os.Getenv("SHOTS"); s != "" {
			os.MkdirAll(s, 0o755)
			os.WriteFile(filepath.Join(s, name+".png"), b, 0o644)
		}
	}
	shot("15-update-now")
	tap(u, 80+150, 800-90) // Update now
	waitUntil(t, "ready", func() bool { i := a.Snapshot().Update.Install; return i != nil && i.State == "ready" })
	if !a.Snapshot().Update.Install.RestartsMPC {
		t.Fatal("a new shim should restart MPC")
	}
	shot("16-update-ready")
	tap(u, 80+150, 800-90) // Install
	select {
	case s := <-ran:
		if b, _ := os.ReadFile(s); !strings.Contains(string(b), "sh ./install.sh -y\n") {
			t.Fatalf("script:\n%s", b)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the installer wasn't started")
	}
	waitUntil(t, "installing", func() bool { i := a.Snapshot().Update.Install; return i != nil && i.State == "installing" })
	shot("17-update-installing")
}
