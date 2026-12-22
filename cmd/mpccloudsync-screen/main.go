//go:build linux

// mpccloudsync-screen shows Cloud Sync's screens full-screen when the Cloud Sync tile is tapped. A launcher gets no
// screen inside MPC, so it pauses the MPC application (the systemd service acvs), shows the service's page in MPC's
// place, and wakes MPC again when it ends (pause.go). MPC isn't closed: the project stays open. Syncing isn't affected:
// it runs in its own service the whole time.
//
// On an MPC that can't be paused, it stops MPC and starts it again instead, as the MPC SDK's launchers documentation
// describes (features/code/launchers/docs/launching.md). Unsaved changes are lost then.
//
// It is the page host for mpccloudsyncd: it sends "ask" (MPC is paused: ask about saving first), "size W H", "enter",
// "fullscreen", "down/drag/up X Y" and "leave" datagrams to <page-dir>/input.sock and shows <page-dir>/frame.raw
// (16-byte header "MCSF", width, height, 0; then RGBA). With MPC paused it draws into the picture MPC has on the panel
// (shown.go), and with MPC stopped on the kernel's framebuffer (/dev/fb0). Touches come from the touch screen's evdev
// device. The SDK documents none of these, so all are found and checked first.
//
// MPC comes back whatever happens: when the home screen's back arrow or Go back writes <page-dir>/exit, after -idle
// with no touch, when Cloud Sync is uninstalled (its program is gone), on a signal, on a panic, or through the guard
// (pause.go). When MPC had to be stopped, the graphics files it writes to /var/tmp/filmstrips at each start are removed
// before it starts (Akai's tmpfiles setting empties that folder only at power-on, and each start adds about 160 MB).
//
//	mpccloudsync-screen [-page-dir DIR] [-idle 10m] [-rotate ccw|cw] [-stop] [-no-stop]
//
// Exit status: 0 when it showed the screens; 2 when they couldn't be shown, in which case MPC kept running.
package main

import (
	"bytes"
	"encoding/binary"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

const (
	pageW, pageH = 1280, 800 // MPC's landscape screen, as the service draws it
)

func main() {
	pageDir := flag.String("page-dir", "/run/mpccloudsync/page", "the service's page folder (frame.png, input.sock)")
	program := flag.String("program", "/data/mpc-addins/mpccloudsync/mpccloudsyncd", "the service's program: when it's gone, Cloud Sync was uninstalled, so MPC gets the screen back")
	idle := flag.Duration("idle", 10*time.Minute, "give the screen back to MPC after this long without a touch (0 = never)")
	rotate := flag.String("rotate", "ccw", "how the landscape page is turned onto a portrait panel: ccw (checked on a first-generation MPC One) or cw")
	stop := flag.Bool("stop", false, "stop MPC even if it can be paused (for testing)")
	noStop := flag.Bool("no-stop", false, "don't pause, stop or start MPC (for testing with MPC already stopped)")
	guardPid := flag.Int("guard", 0, "wake MPC when this process has ended (started by this program itself)")
	picture := flag.String("picture", "/run/mpccloudsync/mpc-picture", "where MPC's picture is kept while it's paused")
	logTouch := flag.Bool("log-touch", false, "log every touch")
	flag.Parse()
	log.SetFlags(0)
	log.SetPrefix("mpccloudsync-screen: ")
	if *guardPid > 0 {
		guard(*guardPid, *picture)
		return
	}

	// Everything that could fail is checked while MPC still runs.
	if !ready(*pageDir, 15*time.Second) {
		log.Printf("Cloud Sync's service isn't ready (no %s), so MPC keeps the screen", filepath.Join(*pageDir, "input.sock"))
		os.Exit(2)
	}
	// Each tap on the tile starts a new copy. A second one would find the touch screen taken, and close MPC.
	if !onlyOne(filepath.Join(filepath.Dir(*picture), "screen.lock")) {
		log.Printf("the screens are already open")
		os.Exit(2)
	}
	tp, err := openTouch()
	if err != nil {
		send(*pageDir, "leave")
		log.Printf("touch screen: %v, so MPC keeps the screen", err)
		os.Exit(2)
	}
	var ps *pause // set when MPC is paused, not stopped
	if !*noStop && !*stop {
		if ps, err = canPause(tp, *picture); err != nil && !isCantPause(err) {
			send(*pageDir, "leave")
			log.Printf("%v, so MPC keeps the screen", err)
			os.Exit(2)
		} else if err != nil {
			log.Printf("%v: it's stopped and started again instead", err)
		}
	}
	exitFile := filepath.Join(*pageDir, "exit")
	frame := filepath.Join(*pageDir, "frame.raw")
	os.Remove(exitFile)
	os.Remove(frame) // the last visit's final picture
	var fb *framebuffer
	if ps != nil {
		if fb, err = ps.begin(); err != nil && !isCantPause(err) {
			send(*pageDir, "leave")
			log.Printf("%v, so MPC keeps the screen", err)
			os.Exit(2)
		} else if err != nil {
			log.Printf("%v: it's stopped and started again instead", err)
			ps = nil
		}
	}
	if ps == nil {
		if fb, err = openFB("/dev/fb0"); err != nil {
			send(*pageDir, "leave")
			log.Printf("framebuffer: %v, so MPC keeps the screen", err)
			os.Exit(2)
		}
		defer fb.f.Close()
	}
	portrait, ccw := fb.v.Yres > fb.v.Xres, *rotate == "ccw"

	stopped := false // MPC has given up the screen, so it's ours to draw on
	var once sync.Once
	finish := func(why string) {
		once.Do(func() {
			log.Printf("back to MPC: %s", why)
			if ps != nil { // it's back at once, so there's nothing to say meanwhile
				ps.end()
				send(*pageDir, "leave")
				return
			}
			started := make(chan struct{})
			go func() { // MPC takes seconds to draw, so it starts while the message is put up
				defer close(started)
				if !*noStop {
					startMPC()
				}
			}()
			if stopped {
				sayLeaving(*pageDir, frame, fb, portrait, ccw)
			}
			send(*pageDir, "leave")
			<-started
		})
	}
	defer finish("ended")
	defer func() {
		if r := recover(); r != nil {
			finish(fmt.Sprint("panic: ", r))
			panic(r)
		}
	}()
	done := make(chan string, 4)
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	go func() { s := <-sig; done <- "signal " + s.String() }()

	hello := func() {
		send(*pageDir, fmt.Sprintf("size %d %d", pageW, pageH))
		send(*pageDir, "fullscreen")
	}
	if ps != nil {
		send(*pageDir, "ask") // before anything that makes the service draw, so no other screen shows first
	}
	hello()
	send(*pageDir, "enter")
	// the service draws its first picture while MPC stops
	if ps == nil && !*noStop {
		if !stopMPC() {
			finish("MPC didn't stop")
			return
		}
	}
	stopped = ps == nil
	log.Printf("framebuffer %dx%d (virtual %dx%d, offset %d,%d) %d bpp, line %d bytes",
		fb.v.Xres, fb.v.Yres, fb.v.XresVirtual, fb.v.YresVirtual, fb.v.Xoffset, fb.v.Yoffset, fb.v.BitsPerPixel, fb.lineLen)
	if ps != nil {
		log.Printf("MPC is paused")
	} else {
		fb.pan()
	}
	go func() {
		// the service expects "size" every 2 s while its page is shown, and after it restarts (an update) it learns
		// again from "fullscreen" that it's shown here
		for range time.Tick(2 * time.Second) {
			hello()
		}
	}()

	var lastTouch atomic.Int64
	var seen atomic.Bool // a picture of ours is on the panel: a tap before that was meant for MPC
	lastTouch.Store(time.Now().UnixNano())
	go tp.run(func(kind string, x, y int) {
		if ps != nil && !seen.Load() {
			return
		}
		lastTouch.Store(time.Now().UnixNano())
		px, py := panelToPage(x, y, int(fb.v.Xres), int(fb.v.Yres), portrait, ccw)
		if *logTouch {
			log.Printf("touch %s panel %d,%d -> page %d,%d", kind, x, y, px, py)
		}
		send(*pageDir, fmt.Sprintf("%s %d %d", kind, px, py))
	}, int(fb.v.Xres), int(fb.v.Yres))

	// show the picture whenever it changes; leave when asked, when idle, or when Cloud Sync is uninstalled
	gone := 0
	tick := time.NewTicker(12 * time.Millisecond)
	defer tick.Stop()
	for n := 0; ; n++ {
		select {
		case why := <-done:
			finish(why)
			return
		case <-tick.C:
		}
		if _, err := os.Stat(exitFile); err == nil {
			os.Remove(exitFile)
			finish("the back arrow")
			return
		}
		if *idle > 0 && time.Since(time.Unix(0, lastTouch.Load())) > *idle {
			finish(fmt.Sprintf("no touch for %v", *idle))
			return
		}
		if ps != nil && n%8 == 0 && !isFrozen(ps.cgroup) {
			finish("something else woke or restarted MPC")
			return
		}
		if n%80 == 0 { // about once a second
			if _, err := os.Stat(*program); os.IsNotExist(err) {
				if gone++; gone >= 2 {
					finish("Cloud Sync was uninstalled")
					return
				}
			} else {
				gone = 0
			}
		}
		if fb.showFile(frame, portrait, ccw) {
			seen.Store(true)
		}
	}
}

// onlyOne holds the lock until this process ends, and says whether it got it.
func onlyOne(path string) bool {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|syscall.O_CLOEXEC, 0o600)
	if err != nil {
		log.Printf("%v", err)
		return true
	}
	if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		f.Close()
		return false
	}
	lockFile = f // kept open, or the lock goes
	return true
}

var lockFile *os.File

// sayLeaving has the service draw "Returning to MPC" and shows it: it stays on the screen while MPC starts.
func sayLeaving(pageDir, frame string, fb *framebuffer, portrait, ccw bool) {
	if send(pageDir, "leaving") != nil {
		return // the service is gone (uninstalled)
	}

	for end := time.Now().Add(400 * time.Millisecond); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		fb.showFile(frame, portrait, ccw)
	}
}

// ready waits until the service's touch socket takes a datagram.
func ready(pageDir string, wait time.Duration) bool {
	for end := time.Now().Add(wait); ; {
		if send(pageDir, fmt.Sprintf("size %d %d", pageW, pageH)) == nil {
			return true
		}
		if time.Now().After(end) {
			return false
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// ---- MPC ----

// stopMPC stops the MPC application as the SDK describes (sync, then systemctl stop acvs) and says whether it stopped.
func stopMPC() bool {
	log.Printf("stopping MPC (systemctl stop acvs)")
	exec.Command("sync").Run()
	if out, err := exec.Command("systemctl", "stop", "acvs").CombinedOutput(); err != nil {
		log.Printf("systemctl stop acvs: %v %s", err, out)
	}
	for i := 0; i < 200 && pidof("MPC") != ""; i++ {
		time.Sleep(50 * time.Millisecond)
	}
	if p := pidof("MPC"); p != "" {
		log.Printf("MPC is still running (process %s)", p)
		return false
	}
	return true
}

func startMPC() {
	clearFilmstrips()
	log.Printf("starting MPC (systemctl start acvs)")
	if out, err := exec.Command("systemctl", "start", "acvs").CombinedOutput(); err != nil {
		log.Printf("systemctl start acvs: %v %s", err, out)
	}
}

// clearFilmstrips removes the graphics files MPC wrote at its last start, while MPC isn't running. MPC writes new
// ones, under new names, each time it starts, and the folder is emptied only at power-on
// (/usr/lib/tmpfiles.d/acvs-filmstrips.conf), so without this each visit would leave about 160 MB on /data.
func clearFilmstrips() {
	if pidof("MPC") != "" {
		return
	}
	files, _ := filepath.Glob("/var/tmp/filmstrips/temp_*.img")
	var n int
	var size int64
	for _, f := range files {
		if st, err := os.Lstat(f); err == nil && st.Mode().IsRegular() && os.Remove(f) == nil {
			n++
			size += st.Size()
		}
	}
	if n > 0 {
		log.Printf("removed %d of MPC's graphics files (%d MB) from /var/tmp/filmstrips", n, size>>20)
	}
}

func pidof(name string) string {
	out, _ := exec.Command("pidof", name).Output()
	return strings.TrimSpace(string(out))
}

func send(pageDir, msg string) error {
	c, err := net.DialUnix("unixgram", nil, &net.UnixAddr{Name: filepath.Join(pageDir, "input.sock"), Net: "unixgram"})
	if err != nil {
		return err
	}
	defer c.Close()
	_, err = c.Write([]byte(msg))
	return err
}

// ---- framebuffer ----

type fbVar struct { // struct fb_var_screeninfo (only the leading fields are used)
	Xres, Yres, XresVirtual, YresVirtual, Xoffset, Yoffset, BitsPerPixel, Grayscale uint32
	Red, Green, Blue, Transp                                                        [3]uint32
	Nonstd, Activate, Height, Width, AccelFlags                                     uint32
	Pixclock, LeftMargin, RightMargin, UpperMargin, LowerMargin, HsyncLen, VsyncLen uint32
	Sync, Vmode, Rotate, Colorspace                                                 uint32
	Reserved                                                                        [4]uint32
}

type framebuffer struct {
	f       *os.File
	mem     []byte // the picture a paused MPC has on the panel, drawn on instead of f
	v       fbVar
	lineLen int
	buf     []byte // what the panel shows

	ino      uint64 // the picture file last shown (each new picture is a new file)
	pic, was []byte // the picture, and the one before it
	w, h     int    // their size
}

const (
	fbioGetVscreeninfo = 0x4600
	fbioGetFscreeninfo = 0x4602
	fbioPanDisplay     = 0x4606
)

func openFB(path string) (*framebuffer, error) {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	fb := &framebuffer{f: f}
	if err := ioctl(f.Fd(), fbioGetVscreeninfo, unsafe.Pointer(&fb.v)); err != nil {
		f.Close()
		return nil, fmt.Errorf("FBIOGET_VSCREENINFO: %w", err)
	}
	// struct fb_fix_screeninfo: id[16], smem_start (unsigned long), smem_len u32, type, type_aux, visual u32,
	// xpanstep, ypanstep, ywrapstep u16, line_length u32, ...
	fix := make([]byte, 128)
	if err := ioctl(f.Fd(), fbioGetFscreeninfo, unsafe.Pointer(&fix[0])); err != nil {
		f.Close()
		return nil, fmt.Errorf("FBIOGET_FSCREENINFO: %w", err)
	}
	ul := int(unsafe.Sizeof(uintptr(0)))
	off := 16 + ul + 4 + 4*3 + 2*3
	off = (off + 3) &^ 3
	fb.lineLen = int(binary.LittleEndian.Uint32(fix[off:]))
	if fb.v.BitsPerPixel != 32 {
		f.Close()
		return nil, fmt.Errorf("%d bits per pixel: only 32 is supported", fb.v.BitsPerPixel)
	}
	if fb.lineLen < int(fb.v.Xres)*4 {
		fb.lineLen = int(fb.v.Xres) * 4
	}
	fb.buf = make([]byte, fb.lineLen*int(fb.v.Yres))
	return fb, nil
}

// pan shows the first buffer, which is where show draws. Only once MPC has stopped: MPC may be showing another.
func (fb *framebuffer) pan() {
	if fb.v.Yoffset == 0 && fb.v.Xoffset == 0 {
		return
	}
	v := fb.v
	v.Xoffset, v.Yoffset = 0, 0
	if err := ioctl(fb.f.Fd(), fbioPanDisplay, unsafe.Pointer(&v)); err != nil {
		log.Printf("FBIOPAN_DISPLAY: %v", err)
	} else {
		fb.v = v
	}
}

// showFile shows the service's picture if it's a new one. Each picture is a new file (written aside, then renamed).
func (fb *framebuffer) showFile(path string, portrait, ccw bool) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return false
	}
	ino := st.Sys().(*syscall.Stat_t).Ino
	if ino == fb.ino {
		return false
	}
	var head [16]byte
	if _, err := io.ReadFull(f, head[:]); err != nil || string(head[:4]) != "MCSF" {
		return false
	}
	w, h := int(binary.LittleEndian.Uint32(head[4:])), int(binary.LittleEndian.Uint32(head[8:]))
	if w <= 0 || h <= 0 || w > 4096 || h > 4096 {
		return false
	}
	next := fb.was
	if len(next) != w*h*4 {
		next = make([]byte, w*h*4)
	}
	if _, err := io.ReadFull(f, next); err != nil {
		return false
	}
	fb.ino = ino
	same := w == fb.w && h == fb.h
	fb.was, fb.pic, fb.w, fb.h = fb.pic, next, w, h
	x0, y0, x1, y1 := 0, 0, w, h
	if same {
		if x0, y0, x1, y1 = changed(fb.was, fb.pic, w, h); x0 >= x1 {
			return true
		}
	}
	lo, hi := fb.turn(x0, y0, x1, y1, portrait, ccw)
	if !same {
		lo, hi = 0, int(fb.v.Yres) // the first picture: everything MPC left on the panel goes
	}
	if part := fb.buf[lo*fb.lineLen : hi*fb.lineLen]; fb.mem != nil {
		copy(fb.mem[lo*fb.lineLen:], part)
	} else {
		fb.f.WriteAt(part, int64(lo*fb.lineLen))
	}
	return true
}

// changed is the smallest rectangle that holds every difference between two pictures (x0 >= x1 when there's none).
func changed(a, b []byte, w, h int) (x0, y0, x1, y1 int) {
	x0, y0 = w, h
	line := w * 4
	for y := 0; y < h; y++ {
		p, q := a[y*line:(y+1)*line], b[y*line:(y+1)*line]
		if bytes.Equal(p, q) {
			continue
		}
		y0, y1 = min(y0, y), y+1
		l, r := 0, line
		for l < x0*4 && p[l] == q[l] {
			l++
		}
		for r > x1*4 && p[r-1] == q[r-1] {
			r--
		}
		x0, x1 = min(x0, l/4), max(x1, (r+3)/4)
	}
	return
}

// turn copies the picture's rectangle x0,y0..x1,y1 (landscape) to the panel's buffer, turned when the panel is
// portrait, and returns the panel rows it touched. Pixels go from RGBA to XRGB8888, little-endian. It works in small
// squares: turned, neighbours on one side are far apart in memory on the other, and squares keep both sides cached.
func (fb *framebuffer) turn(x0, y0, x1, y1 int, portrait, ccw bool) (lo, hi int) {
	W, H := int(fb.v.Xres), int(fb.v.Yres)
	if portrait { // the picture's x runs along the panel's height
		x1, y1 = min(x1, H), min(y1, W)
	} else {
		x1, y1 = min(x1, W), min(y1, H)
	}
	if x0 >= x1 || y0 >= y1 {
		return 0, 0
	}
	src := unsafe.Slice((*uint32)(unsafe.Pointer(&fb.pic[0])), len(fb.pic)/4)
	dst := unsafe.Slice((*uint32)(unsafe.Pointer(&fb.buf[0])), len(fb.buf)/4)
	line := fb.lineLen / 4
	const n = 16
	for by := y0; by < y1; by += n {
		for bx := x0; bx < x1; bx += n {
			ex, ey := min(bx+n, x1), min(by+n, y1)
			for y := by; y < ey; y++ {
				row := src[y*fb.w:]
				var o, step int
				switch {
				case !portrait:
					o, step = y*line+bx, 1
				case ccw: // the picture's top is at the panel's left
					o, step = (H-1-bx)*line+y, -line
				default: // the picture's top is at the panel's right
					o, step = bx*line+W-1-y, line
				}
				for x := bx; x < ex; x++ {
					v := row[x]
					dst[o] = 0xff000000 | v&0xff<<16 | v&0xff00 | v>>16&0xff
					o += step
				}
			}
		}
	}
	switch {
	case !portrait:
		return y0, y1
	case ccw:
		return H - x1, H - x0
	}
	return x0, x1
}

// panelToPage turns a panel position into the landscape page's, the inverse of show.
func panelToPage(x, y, W, H int, portrait, ccw bool) (int, int) {
	if !portrait {
		return x, y
	}
	if ccw {
		return H - 1 - y, x
	}
	return y, W - 1 - x
}

func ioctl(fd uintptr, req uint, arg unsafe.Pointer) error {
	if _, _, e := unix.Syscall(unix.SYS_IOCTL, fd, uintptr(req), uintptr(arg)); e != 0 {
		return e
	}
	return nil
}

// ---- touch ----

type absInfo struct{ Value, Min, Max, Fuzz, Flat, Res int32 }

type touch struct {
	f            *os.File
	ax, ay       absInfo // ranges of the axes used
	codeX, codeY uint16
}

const (
	evSyn, evKey, evAbs = 0, 1, 3
	btnTouch            = 0x14a
	absX, absY          = 0x00, 0x01
	absMTX, absMTY      = 0x35, 0x36
	absMTTracking       = 0x39
)

// openTouch finds the touch screen: an evdev device with a name containing "touch" and absolute X/Y.
func openTouch() (*touch, error) {
	names, _ := filepath.Glob("/sys/class/input/event*/device/name")
	for _, n := range names {
		b, _ := os.ReadFile(n)
		if !strings.Contains(strings.ToLower(string(b)), "touch") {
			continue
		}
		ev := filepath.Base(filepath.Dir(filepath.Dir(n)))
		f, err := os.Open("/dev/input/" + ev)
		if err != nil {
			return nil, err
		}
		t := &touch{f: f, codeX: absMTX, codeY: absMTY}
		if t.abs(absMTX, &t.ax) != nil || t.abs(absMTY, &t.ay) != nil || t.ax.Max == 0 {
			t.codeX, t.codeY = absX, absY
			if err := t.abs(absX, &t.ax); err != nil {
				f.Close()
				return nil, err
			}
			t.abs(absY, &t.ay)
		}
		log.Printf("touch: %s (%s) x %d..%d y %d..%d (codes %#x %#x)", ev, strings.TrimSpace(string(b)),
			t.ax.Min, t.ax.Max, t.ay.Min, t.ay.Max, t.codeX, t.codeY)
		return t, nil
	}
	return nil, fmt.Errorf("no touch screen found")
}

func (t *touch) abs(code uint, out *absInfo) error {
	req := uint(0x80000000 | (uint(unsafe.Sizeof(*out)) << 16) | ('E' << 8) | (0x40 + code)) // EVIOCGABS(code)
	return ioctl(t.f.Fd(), req, unsafe.Pointer(out))
}

// run reports "down", "drag" and "up" in panel pixels (W x H) for the first finger.
func (t *touch) run(emit func(kind string, x, y int), W, H int) {
	size := 16 // struct input_event: timeval (2 longs), type u16, code u16, value s32
	if strconv.IntSize == 64 {
		size = 24
	}
	buf := make([]byte, size*64)
	var x, y int32
	down, wasDown, moved := false, false, false
	scale := func(v int32, a absInfo, n int) int {
		if a.Max <= a.Min {
			return int(v)
		}
		return int(int64(v-a.Min) * int64(n-1) / int64(a.Max-a.Min))
	}
	for {
		n, err := t.f.Read(buf)
		if err != nil {
			log.Printf("touch: %v", err)
			return
		}
		for o := 0; o+size <= n; o += size {
			e := buf[o+size-8:]
			typ, code := binary.LittleEndian.Uint16(e), binary.LittleEndian.Uint16(e[2:])
			val := int32(binary.LittleEndian.Uint32(e[4:]))
			switch {
			case typ == evAbs && code == t.codeX:
				x, moved = val, true
			case typ == evAbs && code == t.codeY:
				y, moved = val, true
			case typ == evKey && code == btnTouch:
				down = val != 0
			case typ == evAbs && code == absMTTracking && t.codeX == absMTX:
				down = val >= 0
			case typ == evSyn && code == 0:
				px, py := scale(x, t.ax, W), scale(y, t.ay, H)
				switch {
				case down && !wasDown:
					emit("down", px, py)
				case down && wasDown && moved:
					emit("drag", px, py)
				case !down && wasDown:
					emit("up", px, py)
				}
				wasDown, moved = down, false
			}
		}
	}
}
