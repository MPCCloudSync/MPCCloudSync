package ui

import (
	_ "embed"
	"image"
	"image/color"
	"image/draw"
	"math"
	"strings"
	"sync"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/vector"
	"rsc.io/qr"
)

//go:embed fonts/TitilliumWeb-SemiBold.ttf
var fontSemi []byte

//go:embed fonts/TitilliumWeb-Bold.ttf
var fontBold []byte

// Palette: dark, like MPC's own screens, with OneDrive's blue as the accent.
var (
	cBG      = rgb(0x12, 0x12, 0x14)
	cPanel   = rgb(0x1d, 0x1e, 0x22)
	cPanel2  = rgb(0x27, 0x29, 0x2e)
	cLine    = rgb(0x34, 0x36, 0x3c)
	cText    = rgb(0xf2, 0xf2, 0xf4)
	cDim     = rgb(0x9a, 0x9d, 0xa6)
	cFaint   = rgb(0x66, 0x69, 0x72)
	cAccent  = rgb(0x1e, 0x90, 0xff)
	cAccentD = rgb(0x12, 0x4e, 0x8c)
	cGood    = rgb(0x3d, 0xd6, 0x8c)
	cWarn    = rgb(0xff, 0xb3, 0x3b)
	cBad     = rgb(0xff, 0x5a, 0x5f)
	cPress   = rgb(0x33, 0x55, 0x7a)
	cWhite   = rgb(0xff, 0xff, 0xff)
	cBlack   = rgb(0, 0, 0)
)

func rgb(r, g, b uint8) color.RGBA { return color.RGBA{r, g, b, 0xff} }

type faceKey struct {
	bold bool
	size float64
}

var (
	fontOnce  sync.Once
	semiFont  *opentype.Font
	boldFont  *opentype.Font
	faceMu    sync.Mutex
	faceCache = map[faceKey]font.Face{}
)

func loadFonts() {
	fontOnce.Do(func() {
		var err error
		if semiFont, err = opentype.Parse(fontSemi); err != nil {
			panic(err)
		}
		if boldFont, err = opentype.Parse(fontBold); err != nil {
			panic(err)
		}
	})
}

func face(size float64, bold bool) font.Face {
	loadFonts()
	faceMu.Lock()
	defer faceMu.Unlock()
	k := faceKey{bold, size}
	if f := faceCache[k]; f != nil {
		return f
	}
	src := semiFont
	if bold {
		src = boldFont
	}
	f, err := opentype.NewFace(src, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingFull})
	if err != nil {
		panic(err)
	}
	faceCache[k] = f
	return f
}

// hasGlyph reports whether the font can draw r (else we substitute).
func hasGlyph(r rune) bool {
	loadFonts()
	var b sfnt.Buffer
	i, err := semiFont.GlyphIndex(&b, r)
	return err == nil && i != 0
}

var subst = map[rune]string{'›': ">", '•': "·", '…': "...", '→': "->", '–': "-", '—': "-", '↑': "^", '↓': "v"}

func fixText(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r < 0x80 || hasGlyph(r) {
			b.WriteRune(r)
		} else if t, ok := subst[r]; ok {
			b.WriteString(t)
		} else {
			b.WriteRune('?')
		}
	}
	return b.String()
}

// Canvas draws into an RGBA image, clipped to Clip.
type Canvas struct {
	Img  *image.RGBA
	Clip image.Rectangle
	DX   int // offset applied to everything (scrolling lists)
	DY   int
}

func newCanvas(w, h int) *Canvas {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	return &Canvas{Img: img, Clip: img.Rect}
}

func (c *Canvas) clipped(r image.Rectangle) *Canvas {
	return &Canvas{Img: c.Img, Clip: c.Clip.Intersect(r.Add(image.Pt(c.DX, c.DY))), DX: c.DX, DY: c.DY}
}

func (c *Canvas) shifted(dx, dy int) *Canvas {
	return &Canvas{Img: c.Img, Clip: c.Clip, DX: c.DX + dx, DY: c.DY + dy}
}

func (c *Canvas) dst() draw.Image { return c.Img.SubImage(c.Clip).(*image.RGBA) }

// Fill paints a rectangle.
func (c *Canvas) Fill(r image.Rectangle, col color.Color) {
	r = r.Add(image.Pt(c.DX, c.DY)).Intersect(c.Clip)
	if r.Empty() {
		return
	}
	draw.Draw(c.Img, r, image.NewUniform(col), image.Point{}, draw.Over)
}

// RoundRect paints an antialiased rounded rectangle.
func (c *Canvas) RoundRect(r image.Rectangle, rad float64, col color.Color) {
	r = r.Add(image.Pt(c.DX, c.DY))
	if r.Intersect(c.Clip).Empty() {
		return
	}
	w, h := float32(r.Dx()), float32(r.Dy())
	rd := float32(math.Min(rad, math.Min(float64(w), float64(h))/2))
	z := vector.NewRasterizer(r.Dx(), r.Dy())
	k := rd * 0.5523 // circle approximation
	z.MoveTo(rd, 0)
	z.LineTo(w-rd, 0)
	z.CubeTo(w-rd+k, 0, w, rd-k, w, rd)
	z.LineTo(w, h-rd)
	z.CubeTo(w, h-rd+k, w-rd+k, h, w-rd, h)
	z.LineTo(rd, h)
	z.CubeTo(rd-k, h, 0, h-rd+k, 0, h-rd)
	z.LineTo(0, rd)
	z.CubeTo(0, rd-k, rd-k, 0, rd, 0)
	z.ClosePath()
	c.rasterize(z, r.Min, col)
}

func (c *Canvas) rasterize(z *vector.Rasterizer, at image.Point, col color.Color) {
	mask := image.NewAlpha(image.Rect(0, 0, z.Size().X, z.Size().Y))
	z.Draw(mask, mask.Bounds(), image.Opaque, image.Point{})
	dr := image.Rectangle{Min: at, Max: at.Add(z.Size())}
	clip := dr.Intersect(c.Clip)
	if clip.Empty() {
		return
	}
	draw.DrawMask(c.Img, clip, image.NewUniform(col), image.Point{}, mask, clip.Min.Sub(at), draw.Over)
}

// Circle paints a filled circle.
func (c *Canvas) Circle(cx, cy, rad int, col color.Color) {
	c.RoundRect(image.Rect(cx-rad, cy-rad, cx+rad, cy+rad), float64(rad), col)
}

// Stroke draws a polyline of the given width (antialiased).
func (c *Canvas) Stroke(pts []image.Point, width float64, col color.Color) {
	if len(pts) < 2 {
		return
	}
	minX, minY, maxX, maxY := pts[0].X, pts[0].Y, pts[0].X, pts[0].Y
	for _, p := range pts {
		minX, minY = min(minX, p.X), min(minY, p.Y)
		maxX, maxY = max(maxX, p.X), max(maxY, p.Y)
	}
	pad := int(width) + 2
	at := image.Pt(minX-pad+c.DX, minY-pad+c.DY)
	z := vector.NewRasterizer(maxX-minX+2*pad, maxY-minY+2*pad)
	hw := float32(width / 2)
	// Every piece is added with the same (positive) winding, so overlaps add up instead of cancelling.
	for i := 0; i+1 < len(pts); i++ {
		ax, ay := float32(pts[i].X-minX+pad), float32(pts[i].Y-minY+pad)
		bx, by := float32(pts[i+1].X-minX+pad), float32(pts[i+1].Y-minY+pad)
		dx, dy := bx-ax, by-ay
		l := float32(math.Hypot(float64(dx), float64(dy)))
		if l == 0 {
			continue
		}
		nx, ny := -dy/l*hw, dx/l*hw
		q := [4][2]float32{{ax + nx, ay + ny}, {bx + nx, by + ny}, {bx - nx, by - ny}, {ax - nx, ay - ny}}
		area := float32(0)
		for k := 0; k < 4; k++ {
			p0, p1 := q[k], q[(k+1)%4]
			area += p0[0]*p1[1] - p1[0]*p0[1]
		}
		if area < 0 {
			q[1], q[3] = q[3], q[1]
		}
		z.MoveTo(q[0][0], q[0][1])
		z.LineTo(q[1][0], q[1][1])
		z.LineTo(q[2][0], q[2][1])
		z.LineTo(q[3][0], q[3][1])
		z.ClosePath()
		if i+2 < len(pts) {
			addDisc(z, bx, by, hw) // round joint
		}
	}
	c.rasterize(z, at, col)
}

func addDisc(z *vector.Rasterizer, cx, cy, r float32) {
	k := r * 0.5523
	z.MoveTo(cx+r, cy)
	z.CubeTo(cx+r, cy+k, cx+k, cy+r, cx, cy+r)
	z.CubeTo(cx-k, cy+r, cx-r, cy+k, cx-r, cy)
	z.CubeTo(cx-r, cy-k, cx-k, cy-r, cx, cy-r)
	z.CubeTo(cx+k, cy-r, cx+r, cy-k, cx+r, cy)
	z.ClosePath()
}

// TextWidth measures s.
func TextWidth(s string, size float64, bold bool) int {
	return font.MeasureString(face(size, bold), fixText(s)).Ceil()
}

// Text draws s with its baseline at y; returns the width.
func (c *Canvas) Text(x, y int, s string, size float64, bold bool, col color.Color) int {
	s = fixText(s)
	d := font.Drawer{Dst: c.dst(), Src: image.NewUniform(col), Face: face(size, bold),
		Dot: fixed.P(x+c.DX, y+c.DY)}
	d.DrawString(s)
	return (d.Dot.X - fixed.I(x+c.DX)).Ceil()
}

// TextIn draws s left-aligned in r (vertically centred), cut with "..." to fit.
func (c *Canvas) TextIn(r image.Rectangle, s string, size float64, bold bool, col color.Color) {
	s = Ellipsize(s, r.Dx(), size, bold)
	m := face(size, bold).Metrics()
	y := r.Min.Y + (r.Dy()+m.Ascent.Ceil()-m.Descent.Ceil())/2
	c.Text(r.Min.X, y, s, size, bold, col)
}

// TextCenter draws s centred in r.
func (c *Canvas) TextCenter(r image.Rectangle, s string, size float64, bold bool, col color.Color) {
	s = Ellipsize(s, r.Dx(), size, bold)
	w := TextWidth(s, size, bold)
	m := face(size, bold).Metrics()
	y := r.Min.Y + (r.Dy()+m.Ascent.Ceil()-m.Descent.Ceil())/2
	c.Text(r.Min.X+(r.Dx()-w)/2, y, s, size, bold, col)
}

// TextRight draws s right-aligned in r.
func (c *Canvas) TextRight(r image.Rectangle, s string, size float64, bold bool, col color.Color) {
	s = Ellipsize(s, r.Dx(), size, bold)
	w := TextWidth(s, size, bold)
	m := face(size, bold).Metrics()
	y := r.Min.Y + (r.Dy()+m.Ascent.Ceil()-m.Descent.Ceil())/2
	c.Text(r.Max.X-w, y, s, size, bold, col)
}

// Ellipsize shortens s to fit width.
func Ellipsize(s string, width int, size float64, bold bool) string {
	if TextWidth(s, size, bold) <= width {
		return s
	}
	rs := []rune(s)
	lo, hi := 0, len(rs)
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if TextWidth(string(rs[:mid])+"…", size, bold) <= width {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return string(rs[:lo]) + "…"
}

// Wrap breaks s into lines no wider than width.
func Wrap(s string, width int, size float64, bold bool) []string {
	var lines []string
	for _, para := range strings.Split(s, "\n") {
		var words []string
		for _, w := range strings.Fields(para) {
			words = append(words, splitLong(w, width, size, bold)...)
		}
		cur := ""
		for _, w := range words {
			try := w
			if cur != "" {
				try = cur + " " + w
			}
			if TextWidth(try, size, bold) <= width || cur == "" {
				cur = try
			} else {
				lines = append(lines, cur)
				cur = w
			}
		}
		lines = append(lines, cur)
	}
	return lines
}

// splitLong cuts a word wider than width (a long path or file name) into pieces that fit, after a / or - where it
// can.
func splitLong(w string, width int, size float64, bold bool) []string {
	var out []string
	for TextWidth(w, size, bold) > width {
		rs := []rune(w)
		n := len(rs) - 1
		for n > 1 && TextWidth(string(rs[:n]), size, bold) > width {
			n--
		}
		cut := n
		for i := n; i > n/2; i-- {
			if rs[i-1] == '/' || rs[i-1] == '-' || rs[i-1] == '_' || rs[i-1] == '.' {
				cut = i
				break
			}
		}
		out = append(out, string(rs[:cut]))
		w = string(rs[cut:])
	}
	return append(out, w)
}

// Paragraph draws wrapped text from (x, y baseline); returns the y after it.
func (c *Canvas) Paragraph(x, y, width int, s string, size float64, bold bool, col color.Color, lineH int) int {
	for _, l := range Wrap(s, width, size, bold) {
		c.Text(x, y, l, size, bold, col)
		y += lineH
	}
	return y
}

// ParagraphMax is Paragraph with at most most lines; the last one ends in "..." when the text goes on.
func (c *Canvas) ParagraphMax(x, y, width int, s string, size float64, bold bool, col color.Color, lineH, most int) int {
	ls := Wrap(s, width, size, bold)
	if most > 0 && len(ls) > most {
		ls = append(ls[:most-1], Ellipsize(strings.Join(ls[most-1:], " "), width, size, bold))
	}
	for _, l := range ls {
		c.Text(x, y, l, size, bold, col)
		y += lineH
	}
	return y
}

// QR draws a QR code for data, size px square (with a white quiet zone).
func (c *Canvas) QR(x, y, size int, data string) {
	code, err := qr.Encode(data, qr.M)
	if err != nil {
		return
	}
	n := code.Size + 8 // quiet zone of 4 modules
	cell := size / n
	if cell < 1 {
		cell = 1
	}
	total := cell * n
	ox, oy := x+(size-total)/2, y+(size-total)/2
	c.RoundRect(image.Rect(x, y, x+size, y+size), 12, cWhite)
	for i := 0; i < code.Size; i++ {
		for j := 0; j < code.Size; j++ {
			if code.Black(i, j) {
				px, py := ox+(i+4)*cell, oy+(j+4)*cell
				c.Fill(image.Rect(px, py, px+cell, py+cell), cBlack)
			}
		}
	}
}

// ---- icons (drawn, so they scale and need no files) ----

func (c *Canvas) iconCloud(cx, cy, s int, col color.Color) {
	r := s / 4
	c.Circle(cx-r, cy+r/3, r, col)
	c.Circle(cx+r/2, cy-r/3, r+r/3, col)
	c.Circle(cx+r+r/2, cy+r/2, r-r/4, col)
	c.RoundRect(image.Rect(cx-r-r, cy+r/3, cx+r*2+r/4, cy+r+r/3+2), float64(r), col)
}

func (c *Canvas) iconFolder(cx, cy, s int, col color.Color) {
	w, h := s, s*3/4
	x, y := cx-w/2, cy-h/2
	c.RoundRect(image.Rect(x, y, x+w*2/5, y+h/4+4), 4, col)
	c.RoundRect(image.Rect(x, y+h/6, x+w, y+h), 5, col)
}

func (c *Canvas) iconChevron(cx, cy, s int, left bool, col color.Color) {
	d := s / 3
	if left {
		c.Stroke([]image.Point{{cx + d/2, cy - d}, {cx - d/2, cy}, {cx + d/2, cy + d}}, 4, col)
	} else {
		c.Stroke([]image.Point{{cx - d/2, cy - d}, {cx + d/2, cy}, {cx - d/2, cy + d}}, 4, col)
	}
}

func (c *Canvas) iconPlus(cx, cy, s int, col color.Color) {
	d := s / 2
	c.Stroke([]image.Point{{cx - d, cy}, {cx + d, cy}}, 4, col)
	c.Stroke([]image.Point{{cx, cy - d}, {cx, cy + d}}, 4, col)
}

func (c *Canvas) iconCheck(cx, cy, s int, col color.Color) {
	d := s / 3
	c.Stroke([]image.Point{{cx - d, cy}, {cx - d/3, cy + d*2/3}, {cx + d, cy - d*2/3}}, 4, col)
}

func (c *Canvas) iconGear(cx, cy, s int, col, bg color.Color) {
	r := s / 2
	for i := 0; i < 8; i++ {
		a := float64(i) * math.Pi / 4
		x, y := cx+int(float64(r-3)*math.Cos(a)), cy+int(float64(r-3)*math.Sin(a))
		c.Circle(x, y, s/8+1, col)
	}
	c.Circle(cx, cy, r-4, col)
	c.Circle(cx, cy, s/6, bg)
}

func (c *Canvas) iconList(cx, cy, s int, col color.Color) {
	d := s / 2
	for i := -1; i <= 1; i++ {
		y := cy + i*s/3
		c.Circle(cx-d+2, y, 3, col)
		c.Stroke([]image.Point{{cx - d + 12, y}, {cx + d, y}}, 3, col)
	}
}

func (c *Canvas) iconArrowUp(cx, cy, s int, col color.Color) {
	d := s / 2
	c.Stroke([]image.Point{{cx, cy + d}, {cx, cy - d}}, 3, col)
	c.Stroke([]image.Point{{cx - d/2, cy - d/2}, {cx, cy - d}, {cx + d/2, cy - d/2}}, 3, col)
}

func (c *Canvas) iconArrowDown(cx, cy, s int, col color.Color) {
	d := s / 2
	c.Stroke([]image.Point{{cx, cy - d}, {cx, cy + d}}, 3, col)
	c.Stroke([]image.Point{{cx - d/2, cy + d/2}, {cx, cy + d}, {cx + d/2, cy + d/2}}, 3, col)
}

// iconSyncArrows: an up arrow and a down arrow side by side (both ways).
func (c *Canvas) iconSyncArrows(cx, cy, s int, col color.Color) {
	d, g := s/2, s/4
	c.Stroke([]image.Point{{cx - g, cy + d}, {cx - g, cy - d}}, 2.5, col)
	c.Stroke([]image.Point{{cx - g - 4, cy - d + 4}, {cx - g, cy - d}, {cx - g + 4, cy - d + 4}}, 2.5, col)
	c.Stroke([]image.Point{{cx + g, cy - d}, {cx + g, cy + d}}, 2.5, col)
	c.Stroke([]image.Point{{cx + g - 4, cy + d - 4}, {cx + g, cy + d}, {cx + g + 4, cy + d - 4}}, 2.5, col)
}

// iconCross: an X.
func (c *Canvas) iconCross(cx, cy, s int, col color.Color) {
	d := s / 2
	c.Stroke([]image.Point{{cx - d, cy - d}, {cx + d, cy + d}}, 3, col)
	c.Stroke([]image.Point{{cx - d, cy + d}, {cx + d, cy - d}}, 3, col)
}

// iconBang: an exclamation mark.
func (c *Canvas) iconBang(cx, cy, s int, col color.Color) {
	d := s / 2
	c.Stroke([]image.Point{{cx, cy - d}, {cx, cy + d/3}}, 4, col)
	c.Circle(cx, cy+d-2, 3, col)
}

func (c *Canvas) iconMPC(cx, cy, s int, col, bg color.Color) {
	w, h := s, s*3/4
	x, y := cx-w/2, cy-h/2
	c.RoundRect(image.Rect(x, y, x+w, y+h), 5, col)
	c.Fill(image.Rect(x+4, y+4, x+w/2, y+h/2-2), bg)
	for i := 0; i < 2; i++ {
		for j := 0; j < 2; j++ {
			px, py := x+w/2+4+i*(w/4-2), y+h/2+2+j*(h/4-2)
			c.Fill(image.Rect(px, py, px+w/4-6, py+h/4-6), bg)
		}
	}
}
