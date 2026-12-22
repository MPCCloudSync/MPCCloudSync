//go:build linux

package main

import (
	"bytes"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// Drawing on a paused MPC's picture gives the same pixels as the framebuffer, whole and in part.
func TestShowOnPicture(t *testing.T) {
	file, mem := testFB(t, 40, 70), testFB(t, 40, 70)
	mem.f, mem.mem = nil, bytes.Repeat([]byte{7}, len(mem.buf))
	path := filepath.Join(t.TempDir(), "frame.raw")
	pix := make([]byte, 70*40*4)
	rand.New(rand.NewSource(2)).Read(pix)
	for i := 0; i < 3; i++ {
		writePic(t, path, 70, 40, pix)
		file.showFile(path, true, true)
		if !mem.showFile(path, true, true) {
			t.Fatal("a new picture wasn't shown")
		}
		if want, _ := os.ReadFile(file.f.Name()); !bytes.Equal(mem.mem, want) {
			t.Fatalf("picture %d differs", i)
		}
		pix[(20*70+30+i)*4] ^= 0xff // the next one differs in one pixel
	}
}

// A second tap on the tile doesn't open the screens twice: it would close MPC.
func TestOnlyOne(t *testing.T) {
	p := filepath.Join(t.TempDir(), "screen.lock")
	if !onlyOne(p) {
		t.Fatal("the first didn't get the lock")
	}
	first := lockFile
	if onlyOne(p) {
		t.Fatal("two at once")
	}
	first.Close()
	if !onlyOne(p) {
		t.Fatal("the lock outlived the first")
	}
	lockFile.Close()
}

// fakeSystemd stands in for systemctl and MPC's cgroup: freeze and thaw write what the kernel would say.
func fakeSystemd(t *testing.T, canFreeze string) (events, calls string) {
	dir := t.TempDir()
	events, calls = filepath.Join(dir, "cgroup.events"), filepath.Join(dir, "calls")
	os.WriteFile(events, []byte("populated 1\nfrozen 0\n"), 0o644)
	script := "#!/bin/sh\necho \"$*\" >> " + calls + `
case "$1" in
show) echo "CanFreeze=` + canFreeze + `"; echo "ControlGroup=/../../..` + dir + `" ;;
freeze) printf 'populated 1\nfrozen 1\n' > ` + events + ` ;;
thaw) printf 'populated 1\nfrozen 0\n' > ` + events + ` ;;
esac
`
	os.WriteFile(filepath.Join(dir, "systemctl"), []byte(script), 0o755)
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	return events, calls
}

// An MPC that systemd can't freeze is closed instead, and only that kind of failure leads there.
func TestCantFreeze(t *testing.T) {
	fakeSystemd(t, "no")
	if _, err := acvsCgroup(); err == nil || !isCantPause(err) {
		t.Fatalf("err %v", err)
	}
	fakeSystemd(t, "yes")
	if _, err := acvsCgroup(); err != nil {
		t.Fatal(err)
	}
}

// If the screens die without waking MPC, the guard wakes it, and only then.
func TestGuardWakesMPC(t *testing.T) {
	events, _ := fakeSystemd(t, "yes")
	pic := filepath.Join(t.TempDir(), "picture")
	os.WriteFile(pic, []byte("x"), 0o600)
	screens := exec.Command("sleep", "60")
	if err := screens.Start(); err != nil {
		t.Skip(err)
	}
	systemctl("freeze", "acvs")
	cg := filepath.Dir(events)
	done := make(chan struct{})
	go func() { guard(screens.Process.Pid, pic); close(done) }()
	time.Sleep(1200 * time.Millisecond)
	if !isFrozen(cg) {
		t.Fatal("woken while the screens were open")
	}
	screens.Process.Kill()
	screens.Wait()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the guard never ended")
	}
	if isFrozen(cg) {
		t.Fatal("MPC is still paused")
	}
	if _, err := os.Stat(pic); err == nil {
		t.Fatal("MPC's picture was left behind")
	}
}
