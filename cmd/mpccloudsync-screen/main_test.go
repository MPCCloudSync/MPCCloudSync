//go:build linux

package main

import (
	"encoding/binary"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
)

func testFB(tb testing.TB, W, H int) *framebuffer {
	f, err := os.Create(filepath.Join(tb.TempDir(), "fb"))
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { f.Close() })
	fb := &framebuffer{f: f, lineLen: W*4 + 64}
	fb.v.Xres, fb.v.Yres = uint32(W), uint32(H)
	fb.buf = make([]byte, fb.lineLen*H)
	return fb
}

func writePic(tb testing.TB, path string, w, h int, pix []byte) {
	b := make([]byte, 16, 16+len(pix))
	copy(b, "MCSF")
	binary.LittleEndian.PutUint32(b[4:], uint32(w))
	binary.LittleEndian.PutUint32(b[8:], uint32(h))
	if err := os.WriteFile(path+".new", append(b, pix...), 0o644); err != nil {
		tb.Fatal(err)
	}
	os.Rename(path+".new", path)
}

// Every pixel lands where a touch there maps back to it, for each way the panel can be mounted, in the first picture
// and in later ones, of which only the changed part is copied. What's on the panel is what's in the buffer.
func TestShowFile(t *testing.T) {
	for _, c := range []struct {
		name          string
		W, H          int
		portrait, ccw bool
	}{{"ccw", 40, 70, true, true}, {"cw", 40, 70, true, false}, {"landscape", 70, 40, false, false}} {
		w, h := 70, 40
		fb := testFB(t, c.W, c.H)
		path := filepath.Join(t.TempDir(), "frame.raw")
		pix := make([]byte, w*h*4)
		rand.New(rand.NewSource(1)).Read(pix)
		check := func(when string) {
			t.Helper()
			panel, _ := os.ReadFile(fb.f.Name())
			for y := 0; y < c.H; y++ {
				for x := 0; x < c.W; x++ {
					px, py := panelToPage(x, y, c.W, c.H, c.portrait, c.ccw)
					s, d := pix[(py*w+px)*4:], panel[y*fb.lineLen+x*4:]
					if d[0] != s[2] || d[1] != s[1] || d[2] != s[0] || d[3] != 0xff {
						t.Fatalf("%s, %s: panel %d,%d isn't page %d,%d", c.name, when, x, y, px, py)
					}
				}
			}
		}
		writePic(t, path, w, h, pix)
		if !fb.showFile(path, c.portrait, c.ccw) {
			t.Fatal("the first picture wasn't shown")
		}
		check("first picture")
		if fb.showFile(path, c.portrait, c.ccw) {
			t.Fatal("the same picture was shown twice")
		}
		for i := 0; i < 20; i++ {
			for n := i % 4; n >= 0; n-- {
				pix[rand.Intn(w*h)*4+rand.Intn(3)] ^= 0x55
			}
			writePic(t, path, w, h, pix)
			fb.showFile(path, c.portrait, c.ccw)
			check("a changed picture")
		}
	}
}

func benchmarkShow(b *testing.B, rows int) {
	fb := testFB(b, 800, 1280)
	path := filepath.Join(b.TempDir(), "frame.raw")
	pix := make([]byte, 1280*800*4)
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		for y := 100; y < 100+rows; y++ {
			for x := 28; x < 1252; x++ {
				pix[(y*1280+x)*4]++
			}
		}
		writePic(b, path, 1280, 800, pix)
		b.StartTimer()
		fb.showFile(path, true, true)
	}
}
func BenchmarkShowButton(b *testing.B) { benchmarkShow(b, 90) }
func BenchmarkShowAll(b *testing.B)    { benchmarkShow(b, 650) }
