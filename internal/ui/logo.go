package ui

import (
	"bytes"
	_ "embed"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"sync"
)

// The MPC Cloud Sync glyph (a cloud with sync arrows, made with Gemini), stored as a white-on-black 512×512 mask.
//
//go:embed assets/glyph.png
var glyphPNG []byte

var glyphOnce sync.Once
var glyphMask *image.Gray

func glyph() *image.Gray {
	glyphOnce.Do(func() {
		img, err := png.Decode(bytes.NewReader(glyphPNG))
		if err != nil {
			panic(err)
		}
		g := image.NewGray(img.Bounds())
		draw.Draw(g, g.Rect, img, img.Bounds().Min, draw.Src)
		// crop to the glyph itself
		bb := image.Rectangle{}
		for y := g.Rect.Min.Y; y < g.Rect.Max.Y; y++ {
			for x := g.Rect.Min.X; x < g.Rect.Max.X; x++ {
				if g.GrayAt(x, y).Y > 0 {
					bb = bb.Union(image.Rect(x, y, x+1, y+1))
				}
			}
		}
		glyphMask = g.SubImage(bb).(*image.Gray)
	})
	return glyphMask
}

// logo draws the glyph in col, as large as fits in r and centred in it.
func (c *Canvas) logo(r image.Rectangle, col color.RGBA) {
	g := glyph()
	gw, gh := g.Rect.Dx(), g.Rect.Dy()
	w, h := r.Dx(), r.Dx()*gh/gw
	if h > r.Dy() {
		h, w = r.Dy(), r.Dy()*gw/gh
	}
	at := image.Pt(r.Min.X+(r.Dx()-w)/2, r.Min.Y+(r.Dy()-h)/2)
	dst := image.Rectangle{Min: at, Max: at.Add(image.Pt(w, h))}
	draw.DrawMask(c.Img, dst, image.NewUniform(col), image.Point{}, logoMask(g, w, h), image.Point{}, draw.Over)
}

// logoMask scales the glyph to w×h once per size (the header draws it every frame).
func logoMask(g *image.Gray, w, h int) *image.Alpha {
	logoMu.Lock()
	defer logoMu.Unlock()
	k := image.Pt(w, h)
	if a, ok := logoCache[k]; ok {
		return a
	}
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
	logoCache[k] = a
	return a
}

var (
	logoMu    sync.Mutex
	logoCache = map[image.Point]*image.Alpha{}
)
