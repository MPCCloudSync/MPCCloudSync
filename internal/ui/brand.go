package ui

import (
	"bytes"
	_ "embed"
	"image"
	"image/draw"
	"image/png"
	"sync"
)

// The OneDrive and Google Drive icons, from Wikimedia Commons (public domain as artwork; trademarks of Microsoft
// and Google, shown only to say which service an account is). See NOTICE.md.
var (
	//go:embed assets/onedrive.png
	onedrivePNG []byte
	//go:embed assets/gdrive.png
	gdrivePNG []byte

	brandOnce  sync.Once
	brandImgs  map[string]*image.NRGBA
	brandMu    sync.Mutex
	brandCache = map[brandKey]*image.NRGBA{}
)

type brandKey struct {
	provider string
	w, h     int
}

func brandImage(provider string) *image.NRGBA {
	brandOnce.Do(func() {
		brandImgs = map[string]*image.NRGBA{}
		for k, b := range map[string][]byte{"onedrive": onedrivePNG, "gdrive": gdrivePNG} {
			im, err := png.Decode(bytes.NewReader(b))
			if err != nil {
				continue
			}
			n := image.NewNRGBA(im.Bounds())
			draw.Draw(n, n.Rect, im, im.Bounds().Min, draw.Src)
			brandImgs[k] = n
		}
	})
	return brandImgs[provider]
}

// brand draws a provider's icon as large as fits in an s×s box centred on (cx, cy), and reports whether it could.
func (c *Canvas) brand(provider string, cx, cy, s int) bool {
	src := brandImage(provider)
	if src == nil {
		return false
	}
	sw, sh := src.Rect.Dx(), src.Rect.Dy()
	w, h := s, s*sh/sw
	if h > s {
		h, w = s, s*sw/sh
	}
	at := image.Pt(cx-w/2+c.DX, cy-h/2+c.DY)
	draw.Draw(c.dst(), image.Rectangle{Min: at, Max: at.Add(image.Pt(w, h))}, scaledBrand(provider, src, w, h), image.Point{}, draw.Over)
	return true
}

// scaledBrand: the icon at w×h (area average, premultiplied so edges don't darken), once per size.
func scaledBrand(provider string, src *image.NRGBA, w, h int) *image.NRGBA {
	brandMu.Lock()
	defer brandMu.Unlock()
	k := brandKey{provider, w, h}
	if im, ok := brandCache[k]; ok {
		return im
	}
	sw, sh := src.Rect.Dx(), src.Rect.Dy()
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		y0, y1 := y*sh/h, max((y+1)*sh/h, y*sh/h+1)
		for x := 0; x < w; x++ {
			x0, x1 := x*sw/w, max((x+1)*sw/w, x*sw/w+1)
			var r, g, b, a, n int
			for yy := y0; yy < y1; yy++ {
				for xx := x0; xx < x1; xx++ {
					i := src.PixOffset(xx, yy)
					pa := int(src.Pix[i+3])
					r += int(src.Pix[i]) * pa
					g += int(src.Pix[i+1]) * pa
					b += int(src.Pix[i+2]) * pa
					a += pa
					n++
				}
			}
			o := out.PixOffset(x, y)
			if a > 0 {
				out.Pix[o], out.Pix[o+1], out.Pix[o+2] = uint8(r/a), uint8(g/a), uint8(b/a)
			}
			out.Pix[o+3] = uint8(a / n)
		}
	}
	brandCache[k] = out
	return out
}
