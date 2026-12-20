// Package glyph is the MPC Cloud Sync glyph (a cloud with sync arrows, made with Gemini): the logo in Cloud Sync's
// screens and the Cloud Sync tile's button.png. It needs nothing but the standard library, so the build can draw the
// tile's icon on any computer.
package glyph

import (
	"bytes"
	_ "embed"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"sync"
)

// stored as a white-on-black 512×512 mask
//
//go:embed glyph.png
var glyphPNG []byte

var (
	once sync.Once
	mask *image.Gray
)

// Gray is the glyph's mask, cropped to the glyph itself.
func Gray() *image.Gray {
	once.Do(func() {
		img, err := png.Decode(bytes.NewReader(glyphPNG))
		if err != nil {
			panic(err)
		}
		g := image.NewGray(img.Bounds())
		draw.Draw(g, g.Rect, img, img.Bounds().Min, draw.Src)
		bb := image.Rectangle{}
		for y := g.Rect.Min.Y; y < g.Rect.Max.Y; y++ {
			for x := g.Rect.Min.X; x < g.Rect.Max.X; x++ {
				if g.GrayAt(x, y).Y > 0 {
					bb = bb.Union(image.Rect(x, y, x+1, y+1))
				}
			}
		}
		mask = g.SubImage(bb).(*image.Gray)
	})
	return mask
}

// Fit is where the glyph goes in r: as large as fits, centred.
func Fit(r image.Rectangle) image.Rectangle {
	g := Gray()
	gw, gh := g.Rect.Dx(), g.Rect.Dy()
	w, h := r.Dx(), r.Dx()*gh/gw
	if h > r.Dy() {
		h, w = r.Dy(), r.Dy()*gw/gh
	}
	at := image.Pt(r.Min.X+(r.Dx()-w)/2, r.Min.Y+(r.Dy()-h)/2)
	return image.Rectangle{Min: at, Max: at.Add(image.Pt(w, h))}
}

// Draw draws the glyph in col into dst, as large as fits in r and centred in it.
func Draw(dst draw.Image, r image.Rectangle, col color.RGBA) {
	f := Fit(r)
	draw.DrawMask(dst, f, image.NewUniform(col), image.Point{}, Mask(f.Dx(), f.Dy()), image.Point{}, draw.Over)
}

// Mask scales the glyph to w×h, once per size (the header draws it every frame).
func Mask(w, h int) *image.Alpha {
	mu.Lock()
	defer mu.Unlock()
	k := image.Pt(w, h)
	if a, ok := cache[k]; ok {
		return a
	}
	g := Gray()
	gw, gh := g.Rect.Dx(), g.Rect.Dy()
	a := image.NewAlpha(image.Rect(0, 0, w, h))
	// area average: each output pixel is the mean of the source pixels it covers
	for y := 0; y < h; y++ {
		y0, y1 := g.Rect.Min.Y+y*gh/h, g.Rect.Min.Y+(y+1)*gh/h
		y1 = max(y1, y0+1)
		for x := 0; x < w; x++ {
			x0, x1 := g.Rect.Min.X+x*gw/w, g.Rect.Min.X+(x+1)*gw/w
			x1 = max(x1, x0+1)
			sum, n := 0, 0
			for yy := y0; yy < y1; yy++ {
				for xx := x0; xx < x1; xx++ {
					sum += int(g.GrayAt(xx, yy).Y)
					n++
				}
			}
			a.SetAlpha(x, y, color.Alpha{uint8(sum / n)})
		}
	}
	cache[k] = a
	return a
}

var (
	mu    sync.Mutex
	cache = map[image.Point]*image.Alpha{}
)

// Accent is Cloud Sync's accent colour, the glyph's colour on the tile.
var Accent = color.RGBA{0x1e, 0x90, 0xff, 0xff}

// Icon is the Cloud Sync tile's button.png: the glyph in the accent colour on a transparent size×size square (MPC's
// own mode icons are 70 × 70).
func Icon(size int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	Draw(img, image.Rect(size/16, size/16, size-size/16, size-size/16), Accent)
	var buf bytes.Buffer
	png.Encode(&buf, img)
	return buf.Bytes()
}
