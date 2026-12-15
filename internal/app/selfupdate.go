package app

// Update now: download the newer version named in latest.json, check it against the SHA-256 there (both over HTTPS,
// with the certificate checked), check it supports this MPC's firmware, then hand the install to a job outside this
// process: the installer replaces this program and restarts it. MPC itself restarts only when the tile shim changed.

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// InstallView is Update now's progress.
type InstallView struct {
	State       string // "downloading", "ready" (asks before installing), "installing", "error"
	Version     string
	Done, Total int64 // download progress
	RestartsMPC bool  // the tile shim changed, so MPC restarts too
	Err         string
}

// ErrUpdateBusy: Update now is already running.
var ErrUpdateBusy = errors.New("An update is already in progress.")

// arch is this MPC's chip as latest.json names it.
func (a *App) arch() string {
	if a.opt.Arch != "" {
		return a.opt.Arch
	}
	switch runtime.GOARCH {
	case "arm":
		return "armv7"
	case "arm64":
		return "aarch64"
	}
	return runtime.GOARCH
}

// PrepareUpdate downloads and checks the newer version; the UI asks before ApplyUpdate installs it.
func (a *App) PrepareUpdate() error {
	a.mu.Lock()
	l := a.latest
	if a.inst != nil && a.inst.State != "error" {
		a.mu.Unlock()
		return ErrUpdateBusy
	}
	if l == nil || !newer(l.Version, a.opt.Version) {
		a.mu.Unlock()
		return errors.New("No newer version is available.")
	}
	d, ok := l.Downloads[a.arch()]
	if !ok || d.URL == "" || len(d.SHA256) != 64 {
		a.mu.Unlock()
		return errors.New("Version " + l.Version + " has no download for this MPC. Run the install command instead.")
	}
	a.dropUpdateLocked()
	a.inst = &InstallView{State: "downloading", Version: l.Version}
	a.mu.Unlock()
	a.notify()
	go func() {
		restarts, err := a.fetchUpdate(l.Version, d)
		a.mu.Lock()
		if a.inst != nil && a.inst.State == "downloading" {
			if err != nil {
				a.logf("update %s: %v", l.Version, err)
				a.inst.State, a.inst.Err = "error", err.Error()
			} else {
				a.inst.State, a.inst.RestartsMPC = "ready", restarts
			}
		}
		a.mu.Unlock()
		a.notify()
	}()
	return nil
}

// CancelUpdate drops a prepared or failed update.
func (a *App) CancelUpdate() {
	a.mu.Lock()
	if a.inst == nil || a.inst.State != "installing" {
		a.dropUpdateLocked()
		a.inst = nil
	}
	a.mu.Unlock()
	a.notify()
}

func (a *App) dropUpdateLocked() {
	if a.instDir != "" {
		os.RemoveAll(a.instDir)
		a.instDir = ""
	}
}

// fetchUpdate downloads, checks and unpacks the version into a.instDir; it says whether MPC must restart.
func (a *App) fetchUpdate(version string, d Download) (bool, error) {
	tmp := a.opt.UpdateTmp
	if tmp == "" {
		tmp = os.TempDir()
	}
	dir, err := os.MkdirTemp(tmp, "mpccloudsync-update-")
	if err != nil {
		return false, err
	}
	a.mu.Lock()
	a.instDir = dir
	a.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.URL, nil)
	if err != nil {
		return false, err
	}
	req.Header.Set("User-Agent", "MPCCloudSync/"+a.opt.Version)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return false, fmt.Errorf("Couldn't download %s. Check that the MPC is connected to the internet. Details: %v", version, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false, fmt.Errorf("Couldn't download %s. Details: %s", version, resp.Status)
	}
	const most = 64 << 20
	a.mu.Lock()
	if a.inst != nil {
		a.inst.Total = resp.ContentLength
	}
	a.mu.Unlock()
	h := sha256.New()
	var buf bytes.Buffer
	pr := &progressReader{r: io.LimitReader(resp.Body, most+1), f: func(n int64) {
		a.mu.Lock()
		if a.inst != nil {
			a.inst.Done = n
		}
		a.mu.Unlock()
		a.notify()
	}}
	if _, err := io.Copy(io.MultiWriter(h, &buf), pr); err != nil {
		return false, fmt.Errorf("Couldn't download %s. Details: %v", version, err)
	}
	if buf.Len() > most {
		return false, errors.New("The download is much larger than expected. Nothing was changed.")
	}
	if !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), d.SHA256) {
		return false, errors.New("The download doesn't match its checksum. Nothing was changed.")
	}
	pkg, err := unpack(buf.Bytes(), dir, "MPCCloudSync-"+version)
	if err != nil {
		return false, err
	}
	for _, f := range []string{"install.sh", "mpccloudsyncd", "modeslot.so"} {
		if _, err := os.Stat(filepath.Join(pkg, f)); err != nil {
			return false, fmt.Errorf("The download is missing %s. Nothing was changed.", f)
		}
	}
	// the new version must support this MPC too
	fctx, fcancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer fcancel()
	out, err := exec.CommandContext(fctx, filepath.Join(pkg, "mpccloudsyncd"), "--check-firmware").CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return false, fmt.Errorf("Version %s doesn't run on this MPC. Details: %s", version, firstLine(msg))
	}
	same := sameFile(filepath.Join(pkg, "modeslot.so"), filepath.Join(a.opt.Dir, "modeslot.so"))
	return !same, nil
}

// ApplyUpdate installs the prepared version. Cloud Sync restarts (and MPC, when RestartsMPC), so this returns
// before that happens.
func (a *App) ApplyUpdate() error {
	a.mu.Lock()
	if a.inst == nil || a.inst.State != "ready" || a.instDir == "" {
		a.mu.Unlock()
		return errors.New("The update isn't ready to install.")
	}
	v, dir, restarts := a.inst.Version, a.instDir, a.inst.RestartsMPC
	a.mu.Unlock()
	pkg := filepath.Join(dir, "MPCCloudSync-"+v)
	for _, p := range []string{pkg, dir, a.opt.Dir} {
		if strings.ContainsAny(p, "'\n") {
			return fmt.Errorf("Can't install from %q.", p)
		}
	}
	// MPC restarts when the shim changed, and starts the new version itself; otherwise only Cloud Sync restarts
	install := "sh ./install.sh -y"
	if !restarts {
		install += " -n && sh '" + filepath.Join(a.opt.Dir, "mpccloudsync-start.sh") + "'"
	}
	script := "#!/bin/sh\n# MPC Cloud Sync: Update now, to " + v + "\n" +
		"cd '" + pkg + "' || exit 1\n" + install + "\n" +
		"cd / && rm -rf '" + dir + "'\n"
	sp := filepath.Join(dir, "update.sh")
	if err := os.WriteFile(sp, []byte(script), 0o755); err != nil {
		return err
	}
	a.mu.Lock()
	a.inst.State = "installing"
	a.instDir = "" // the job removes it
	a.mu.Unlock()
	a.notify()
	run := a.opt.RunDetached
	if run == nil {
		run = runDetached
	}
	a.logf("update: installing %s (MPC restarts: %v)", v, restarts)
	if err := run(sp); err != nil {
		a.mu.Lock()
		a.instDir = dir
		a.inst.State, a.inst.Err = "error", "couldn't start the installer: "+err.Error()
		a.mu.Unlock()
		a.notify()
		return err
	}
	return nil
}

// runDetached starts script in its own systemd unit, so it outlives this process (the installer restarts it).
func runDetached(script string) error {
	if p, err := exec.LookPath("systemd-run"); err == nil {
		unit := fmt.Sprintf("mpccloudsync-update-%d", time.Now().Unix())
		out, err := exec.Command(p, "--unit", unit, "--collect", "--quiet", "sh", script).CombinedOutput()
		if err != nil {
			return fmt.Errorf("%v: %s", err, firstLine(strings.TrimSpace(string(out))))
		}
		return nil
	}
	return exec.Command("setsid", "sh", script).Start()
}

// unpack extracts the zip into dir and returns dir/top; every entry must be under top/.
func unpack(data []byte, dir, top string) (string, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", fmt.Errorf("The download isn't a zip file. Details: %v", err)
	}
	for _, f := range zr.File {
		name := filepath.Clean(f.Name)
		if name != top && !strings.HasPrefix(name, top+string(filepath.Separator)) || strings.Contains(f.Name, "..") {
			return "", fmt.Errorf("The download contains an unexpected file, %q. Nothing was changed.", f.Name)
		}
		dst := filepath.Join(dir, name)
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(dst, 0o755); err != nil {
				return "", err
			}
			continue
		}
		if !f.Mode().IsRegular() {
			return "", fmt.Errorf("The download contains an unexpected entry, %q. Nothing was changed.", f.Name)
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return "", err
		}
		rc, err := f.Open()
		if err != nil {
			return "", err
		}
		mode := os.FileMode(0o644)
		if f.Mode()&0o111 != 0 || filepath.Base(name) == "mpccloudsyncd" || filepath.Base(name) == "mpccloudsync-nsmount" {
			mode = 0o755
		}
		w, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
		if err == nil {
			_, err = io.Copy(w, io.LimitReader(rc, 64<<20))
			if cerr := w.Close(); err == nil {
				err = cerr
			}
		}
		rc.Close()
		if err != nil {
			return "", err
		}
	}
	return filepath.Join(dir, top), nil
}

func sameFile(a, b string) bool {
	x, err1 := os.ReadFile(a)
	y, err2 := os.ReadFile(b)
	return err1 == nil && err2 == nil && bytes.Equal(x, y)
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

type progressReader struct {
	r    io.Reader
	n    int64
	last time.Time
	f    func(int64)
}

func (p *progressReader) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	p.n += int64(n)
	if time.Since(p.last) > 250*time.Millisecond || err != nil {
		p.last = time.Now()
		p.f(p.n)
	}
	return n, err
}
