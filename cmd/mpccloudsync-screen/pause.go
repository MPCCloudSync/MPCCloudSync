//go:build linux

package main

import (
	"bytes"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Pausing MPC: systemd freezes the acvs service (systemctl freeze), so MPC stops where it is, with the project open,
// and carries on from there when it's thawed. MPC isn't closed or started again. The MPC SDK doesn't describe this.
//
// Touches: a paused MPC would get every tap when it wakes, so the touch screen is taken for ourselves (EVIOCGRAB), and
// taken and given back only while no finger is on it, so MPC never sees half a tap.
//
// Waking: a second copy of this program (-guard), in a systemd unit of its own, watches this one. If this one dies in
// any way, the guard puts MPC's picture back and wakes MPC.

// errCantPause: this MPC can't be paused at all, so it's closed instead. Any other error leaves MPC running.
var errCantPause = errors.New("this MPC can't be paused")

type pause struct {
	t      *touch
	s      *shown
	cgroup string // the acvs service's cgroup folder
	pic    string // where MPC's picture is kept, for the guard
	mine   []byte // MPC's picture
	guard  string // the guard's unit
	taken  bool   // the touch screen is ours
	frozen bool
}

func systemctl(args ...string) (string, error) {
	out, err := exec.Command("systemctl", args...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// acvsCgroup is MPC's cgroup folder, or an error when systemd can't freeze it.
func acvsCgroup() (string, error) {
	out, _ := systemctl("show", "-p", "CanFreeze", "-p", "ControlGroup", "acvs")
	v := map[string]string{}
	for _, l := range strings.Split(out, "\n") {
		k, x, _ := strings.Cut(strings.TrimSpace(l), "=")
		v[k] = x
	}
	dir := filepath.Join("/sys/fs/cgroup", v["ControlGroup"])
	if v["CanFreeze"] != "yes" || v["ControlGroup"] == "" {
		return "", fmt.Errorf("%w: systemd can't freeze it", errCantPause)
	}
	if _, err := os.Stat(filepath.Join(dir, "cgroup.events")); err != nil {
		return "", fmt.Errorf("%w: %v", errCantPause, err)
	}
	return dir, nil
}

// isFrozen reads the kernel's own answer; it costs nothing, so it can be asked often.
func isFrozen(cgroup string) bool {
	b, _ := os.ReadFile(filepath.Join(cgroup, "cgroup.events"))
	return strings.Contains(string(b), "frozen 1")
}

// thaw wakes MPC, and doesn't give up easily.
func thaw(cgroup string) bool {
	for i := 0; i < 5; i++ {
		if out, err := systemctl("thaw", "acvs"); err != nil {
			log.Printf("systemctl thaw acvs: %v %s", err, out)
		}
		for j := 0; j < 20; j++ {
			if !isFrozen(cgroup) {
				return true
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	return false
}

// canPause checks everything a pause needs, without changing anything.
func canPause(t *touch, pic string) (*pause, error) {
	cg, err := acvsCgroup()
	if err != nil {
		return nil, err
	}
	if isFrozen(cg) {
		return nil, errors.New("MPC is already paused")
	}
	s, err := openShown()
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errCantPause, err)
	}
	return &pause{t: t, s: s, cgroup: cg, pic: pic}, nil
}

// begin pauses MPC and returns its picture's buffer to draw in. After an error MPC is running, as it was.
func (p *pause) begin() (fb *framebuffer, err error) {
	defer func() {
		if err != nil {
			p.end()
		}
	}()
	if !p.t.fingerUp(5 * time.Second) { // the finger that tapped the tile
		return nil, errors.New("a finger is still on the screen")
	}
	if err := p.t.take(true); err != nil {
		return nil, fmt.Errorf("%w: the touch screen can't be taken over: %v", errCantPause, err)
	}
	p.taken = true
	os.Remove(p.pic)
	if err := p.startGuard(); err != nil {
		return nil, err
	}
	p.frozen = true // from here on, waking it is always right
	if out, err := systemctl("freeze", "acvs"); err != nil || !isFrozen(p.cgroup) {
		return nil, fmt.Errorf("MPC didn't pause: %v %s", err, out)
	}
	silence()
	// MPC may have changed pictures just before it paused, and the panel follows a moment later
	p.s.close()
	for i, was := 0, uint32(0); i < 20; i++ {
		time.Sleep(20 * time.Millisecond)
		_, now, err := current(p.s.f)
		if err != nil {
			return nil, err
		}
		if now == was {
			break
		}
		was = now
	}
	if err := p.s.open(); err != nil {
		return nil, err
	}
	p.mine = bytes.Clone(p.s.mem)
	if err := os.WriteFile(p.pic+".new", p.mine, 0o600); err != nil {
		return nil, err
	}
	if err := os.Rename(p.pic+".new", p.pic); err != nil {
		return nil, err
	}
	fb = &framebuffer{mem: p.s.mem, lineLen: p.s.pitch, buf: make([]byte, p.s.size)}
	fb.v.Xres, fb.v.Yres, fb.v.BitsPerPixel = uint32(p.s.w), uint32(p.s.h), 32
	return fb, nil
}

// end puts MPC's picture back, wakes MPC and gives the touch screen back. It's safe at any point of begin.
func (p *pause) end() {
	if p.taken {
		p.t.fingerUp(3 * time.Second) // the finger that tapped the way back
	}
	if p.frozen {
		if p.mine != nil && isFrozen(p.cgroup) {
			copy(p.s.mem, p.mine)
		}
		if isFrozen(p.cgroup) {
			dropNotes(p.cgroup)
		}
		if thaw(p.cgroup) {
			log.Printf("MPC is awake")
		} else {
			log.Printf("MPC didn't wake")
		}
		p.frozen = false
	}
	if p.taken {
		time.Sleep(200 * time.Millisecond)
		p.t.fingerUp(3 * time.Second)
		p.t.take(false)
		p.taken = false
	}
	if p.guard != "" {
		systemctl("stop", p.guard)
		p.guard = ""
	}
	os.Remove(p.pic)
	p.s.close()
}

func (p *pause) startGuard() error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	pid := strconv.Itoa(os.Getpid())
	unit := "mpccloudsync-guard-" + pid
	if out, err := exec.Command("systemd-run", "--quiet", "--collect", "--unit="+unit, self, "-guard", pid, "-picture", p.pic).CombinedOutput(); err != nil {
		return fmt.Errorf("the guard didn't start: %v %s", err, bytes.TrimSpace(out))
	}
	p.guard = unit
	return nil
}

// guard waits until the process ends. If MPC is still paused then, it puts MPC's picture back and wakes MPC.
func guard(pid int, pic string) {
	for syscall.Kill(pid, 0) == nil {
		time.Sleep(500 * time.Millisecond)
	}
	cg, err := acvsCgroup()
	if err != nil {
		systemctl("thaw", "acvs")
		return
	}
	if isFrozen(cg) {
		log.Printf("the screens ended without waking MPC: waking it")
		if b, err := os.ReadFile(pic); err == nil {
			if s, err := openShown(); err == nil && len(b) == s.size {
				copy(s.mem, b)
			}
		}
		thaw(cg)
	}
	os.Remove(pic)
}

// ---- the touch screen ----

const (
	eviocgkey = 0x80000000 | 96<<16 | 'E'<<8 | 0x18 // EVIOCGKEY(96)
	eviocgrab = 0x40000000 | 4<<16 | 'E'<<8 | 0x90
)

// take makes the touch screen ours alone, or gives it back.
func (t *touch) take(on bool) error {
	var v uintptr
	if on {
		v = 1
	}
	if _, _, e := unix.Syscall(unix.SYS_IOCTL, t.f.Fd(), eviocgrab, v); e != 0 {
		return e
	}
	return nil
}

// fingerUp waits until nothing touches the screen.
func (t *touch) fingerUp(wait time.Duration) bool {
	for end := time.Now().Add(wait); ; time.Sleep(15 * time.Millisecond) {
		var keys [96]byte
		if ioctl(t.f.Fd(), eviocgkey, unsafe.Pointer(&keys[0])) == nil && keys[btnTouch/8]&(1<<(btnTouch%8)) == 0 {
			return true
		}
		if time.Now().After(end) {
			return false
		}
	}
}

func isCantPause(err error) bool { return errors.Is(err, errCantPause) }
