//go:build linux

package main

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/unix"
)

// shown is the picture MPC has on the panel, in memory. While MPC is paused it still holds the display, so /dev/fb0
// isn't seen, and Cloud Sync's screens go into this picture instead; MPC's own is put back before it wakes. This only
// looks the picture up and maps it: no display setting changes, and MPC keeps control of the display. The structures
// are byte buffers because Go and C align 64-bit fields differently on 32-bit ARM.
type shown struct {
	f                 *os.File
	card              string
	crtc, fb          uint32
	w, h, pitch, size int
	handle            uint32
	mem               []byte
}

var le = binary.LittleEndian

func drm(f *os.File, nr, size uint, b []byte) error {
	return ioctl(f.Fd(), uint(0xC0000000|size<<16|'d'<<8|nr), unsafe.Pointer(&b[0]))
}

// current is the crtc that's on, and the framebuffer it shows.
func current(f *os.File) (crtc, fb uint32, err error) {
	res := make([]byte, 64) // struct drm_mode_card_res
	if err := drm(f, 0xA0, 64, res); err != nil {
		return 0, 0, fmt.Errorf("GETRESOURCES: %w", err)
	}
	n := le.Uint32(res[36:])
	if n == 0 || n > 16 {
		return 0, 0, fmt.Errorf("%d crtcs", n)
	}
	ids := make([]uint32, n)
	res = make([]byte, 64)
	le.PutUint64(res[8:], uint64(uintptr(unsafe.Pointer(&ids[0]))))
	le.PutUint32(res[36:], n)
	if err := drm(f, 0xA0, 64, res); err != nil {
		return 0, 0, fmt.Errorf("GETRESOURCES: %w", err)
	}
	for _, id := range ids {
		c := make([]byte, 104) // struct drm_mode_crtc
		le.PutUint32(c[12:], id)
		if drm(f, 0xA1, 104, c) == nil && le.Uint32(c[32:]) != 0 && le.Uint32(c[16:]) != 0 {
			if x, y := le.Uint32(c[20:]), le.Uint32(c[24:]); x != 0 || y != 0 {
				return 0, 0, fmt.Errorf("the picture starts at %d,%d, not 0,0", x, y)
			}
			return id, le.Uint32(c[16:]), nil
		}
	}
	return 0, 0, fmt.Errorf("no display is on")
}

func openShown() (*shown, error) {
	cards, _ := filepath.Glob("/dev/dri/card*")
	last := fmt.Errorf("no display device")
	for _, card := range cards {
		f, err := os.OpenFile(card, os.O_RDWR|unix.O_CLOEXEC, 0)
		if err != nil {
			last = err
			continue
		}
		s := &shown{f: f, card: card}
		if err := s.open(); err != nil {
			last = fmt.Errorf("%s: %w", card, err)
			f.Close()
			continue
		}
		return s, nil
	}
	return nil, last
}

func (s *shown) open() (err error) {
	if s.crtc, s.fb, err = current(s.f); err != nil {
		return err
	}
	b := make([]byte, 104) // struct drm_mode_fb_cmd2
	le.PutUint32(b, s.fb)
	if err := drm(s.f, 0xCE, 104, b); err != nil {
		return fmt.Errorf("GETFB2: %w", err)
	}
	s.w, s.h = int(le.Uint32(b[4:])), int(le.Uint32(b[8:]))
	format, flags := string(b[12:16]), le.Uint32(b[16:])
	s.handle, s.pitch = le.Uint32(b[20:]), int(le.Uint32(b[36:]))
	offset, modifier := le.Uint32(b[52:]), le.Uint64(b[72:])
	if s.handle == 0 {
		return fmt.Errorf("no access to the picture")
	}
	if format != "XR24" || (flags&2 != 0 && modifier != 0) || offset != 0 || s.pitch < s.w*4 || min(s.w, s.h) != pageH || max(s.w, s.h) != pageW {
		s.close()
		return fmt.Errorf("unknown picture: %dx%d %s, line %d, offset %d, modifier %#x", s.w, s.h, format, s.pitch, offset, modifier)
	}
	m := make([]byte, 16) // struct drm_mode_map_dumb
	le.PutUint32(m, s.handle)
	if err := drm(s.f, 0xB3, 16, m); err != nil {
		s.close()
		return fmt.Errorf("MAP_DUMB: %w", err)
	}
	s.size = s.pitch * s.h
	if s.mem, err = unix.Mmap(int(s.f.Fd()), int64(le.Uint64(m[8:])), s.size, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED); err != nil {
		s.close()
		return fmt.Errorf("mmap: %w", err)
	}
	return nil
}

func (s *shown) close() {
	if s.mem != nil {
		unix.Munmap(s.mem)
		s.mem = nil
	}
	if s.handle != 0 {
		b := make([]byte, 8) // struct drm_gem_close
		le.PutUint32(b, s.handle)
		ioctl(s.f.Fd(), uint(0x40000000|8<<16|'d'<<8|0x09), unsafe.Pointer(&b[0]))
		s.handle = 0
	}
}
