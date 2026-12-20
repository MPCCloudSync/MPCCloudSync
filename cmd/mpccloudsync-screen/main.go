//go:build linux

// mpccloudsync-screen shows Cloud Sync's screens full-screen when the Cloud Sync tile is tapped. A launcher gets no
// screen inside MPC, so, as the MPC SDK's launchers documentation describes (features/code/launchers/docs/
// launching.md), it stops the MPC application (the systemd service acvs), shows the service's page, and starts MPC
// again when it ends. Syncing isn't affected: it runs in its own service the whole time.
//
// It is the page host for mpccloudsyncd: it sends "size W H", "enter", "fullscreen", "down/drag/up X Y" and "leave"
// datagrams to <page-dir>/input.sock and shows <page-dir>/frame.png. Drawing uses the kernel's framebuffer
// (/dev/fb0) and touches come from the touch screen's evdev device. The SDK documents neither, so both are found and
// checked before MPC is stopped.
//
// MPC is started again whatever happens: when the home screen's back arrow writes <page-dir>/exit, after -idle with no
// touch, when Cloud Sync is uninstalled (its program is gone), on a signal, or on a panic. Before MPC starts, the
// graphics files MPC writes to /var/tmp/filmstrips at each start are removed (Akai's tmpfiles setting empties that
// folder only at power-on, and each start adds about 160 MB).
//
//	mpccloudsync-screen [-page-dir DIR] [-idle 10m] [-rotate ccw|cw] [-no-stop]
//
// Exit status: 0 when it showed the screens; 2 when Cloud Sync wasn't ready or the screen or touch screen couldn't be
// used, in which case MPC wasn't stopped.
package main

import (
	"bytes"
	"encoding/binary"
	"flag"
	"fmt"
	"image"
	"image/draw"
	"image/png"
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
	noStop := flag.Bool("no-stop", false, "don't stop or start MPC (for testing with MPC already stopped)")
	logTouch := flag.Bool("log-touch", false, "log every touch")
	flag.Parse()
	log.SetFlags(0)
	log.SetPrefix("mpccloudsync-screen: ")

	// Everything that could fail is checked while MPC still has the screen.
	if !ready(*pageDir, 15*time.Second) {
		log.Printf("Cloud Sync's service isn't ready (no %s), so MPC keeps the screen", filepath.Join(*pageDir, "input.sock"))
		os.Exit(2)
	}
	fb, err := openFB("/dev/fb0")
	if err != nil {
		send(*pageDir, "leave")
		log.Printf("framebuffer: %v, so MPC keeps the screen", err)
		os.Exit(2)
	}
	defer fb.f.Close()
	tp, err := openTouch()
	if err != nil {
		send(*pageDir, "leave")
		log.Printf("touch screen: %v, so MPC keeps the screen", err)
		os.Exit(2)
	}
	exitFile := filepath.Join(*pageDir, "exit")
	os.Remove(exitFile)

	var once sync.Once
	finish := func(why string) {
		once.Do(func() {
			log.Printf("back to MPC: %s", why)
			send(*pageDir, "leave")
			if !*noStop {
				startMPC()
			}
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

	if !*noStop {
		if !stopMPC() {
			finish("MPC didn't stop")
			return
		}
	}
	log.Printf("framebuffer %dx%d (virtual %dx%d, offset %d,%d) %d bpp, line %d bytes",
		fb.v.Xres, fb.v.Yres, fb.v.XresVirtual, fb.v.YresVirtual, fb.v.Xoffset, fb.v.Yoffset, fb.v.BitsPerPixel, fb.lineLen)
	fb.pan()
	ccw := *rotate == "ccw"
	portrait := fb.v.Yres > fb.v.Xres

	hello := func() {
		send(*pageDir, fmt.Sprintf("size %d %d", pageW, pageH))
		send(*pageDir, "fullscreen")
	}
	hello()
	send(*pageDir, "enter")
	go func() {
		// the service expects "size" every 2 s while its page is shown, and after it restarts (an update) it learns
		// again from "fullscreen" that it's shown here
		for range time.Tick(2 * time.Second) {
			hello()
		}
	}()

	var lastTouch atomic.Int64
	lastTouch.Store(time.Now().UnixNano())
	go tp.run(func(kind string, x, y int) {
		lastTouch.Store(time.Now().UnixNano())
		px, py := panelToPage(x, y, int(fb.v.Xres), int(fb.v.Yres), portrait, ccw)
		if *logTouch {
			log.Printf("touch %s panel %d,%d -> page %d,%d", kind, x, y, px, py)
		}
		send(*pageDir, fmt.Sprintf("%s %d %d", kind, px, py))
	}, int(fb.v.Xres), int(fb.v.Yres))

	// show frame.png whenever it changes; leave when asked, when idle, or when Cloud Sync is uninstalled
	frame := filepath.Join(*pageDir, "frame.png")
	var lastMod time.Time
	var lastSize int64
	gone := 0
	tick := time.NewTicker(40 * time.Millisecond)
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
		if n%25 == 0 { // once a second
			if _, err := os.Stat(*program); os.IsNotExist(err) {
				if gone++; gone >= 2 {
					finish("Cloud Sync was uninstalled")
					return
				}
			} else {
				gone = 0
			}
		}
		st, err := os.Stat(frame)
		if err != nil || (st.ModTime().Equal(lastMod) && st.Size() == lastSize) {
			continue
		}
		b, err := os.ReadFile(frame)
		if err != nil {
			continue
		}
		img, err := png.Decode(bytes.NewReader(b))
		if err != nil {
			continue
		}
		lastMod, lastSize = st.ModTime(), st.Size()
		fb.show(img, portrait, ccw)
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
	for i := 0; i < 50 && pidof("MPC") != ""; i++ {
		time.Sleep(200 * time.Millisecond)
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
	v       fbVar
	lineLen int
	buf     []byte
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

// show draws img (landscape) on the panel, turned when the panel is portrait. Pixels are XRGB8888, little-endian.
func (fb *framebuffer) show(img image.Image, portrait, ccw bool) {
	src, ok := img.(*image.RGBA)
	if !ok {
		r := image.NewRGBA(img.Bounds())
		draw.Draw(r, r.Bounds(), img, img.Bounds().Min, draw.Src)
		src = r
	}
	W, H := int(fb.v.Xres), int(fb.v.Yres)
	sw, sh := src.Bounds().Dx(), src.Bounds().Dy()
	for py := 0; py < H; py++ {
		row := fb.buf[py*fb.lineLen:]
		for px := 0; px < W; px++ {
			var sx, sy int
			if portrait {
				if ccw { // page top is at the panel's left
					sx, sy = H-1-py, px
				} else { // page top is at the panel's right
					sx, sy = py, W-1-px
				}
			} else {
				sx, sy = px, py
			}
			o := px * 4
			if sx < 0 || sy < 0 || sx >= sw || sy >= sh {
				row[o], row[o+1], row[o+2], row[o+3] = 0, 0, 0, 0
				continue
			}
			i := sy*src.Stride + sx*4
			row[o], row[o+1], row[o+2], row[o+3] = src.Pix[i+2], src.Pix[i+1], src.Pix[i], 0xff
		}
	}
	fb.f.WriteAt(fb.buf, 0)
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
