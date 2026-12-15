package ui

import (
	"image"
	"image/png"
	"os"
	"testing"
)

// The sign-in code is never cut short: Google's 11-character codes and Microsoft's 9-character ones both fit the box.
func TestCodeFits(t *testing.T) {
	for _, code := range []string{"KNM-CYD-MQW", "WWWW-WWWW-WWW", "F7K2LQ9XD", "ABCD-EFGH"} {
		for _, w := range []int{580} {
			s, size := codeFit(code, w)
			if got := TextWidth(s, size, true); got > w {
				t.Fatalf("%q at %v is %d px in a %d px box", s, size, got, w)
			}
			if size < 30 {
				t.Fatalf("%q shrank to %v in %d px", code, size, w)
			}
		}
	}
	if c := commas(8700); c != "8,700" {
		t.Fatal(c)
	}
	if c := commas(1234567); c != "1,234,567" {
		t.Fatal(c)
	}
	if c := commas(999); c != "999" {
		t.Fatal(c)
	}
	if dir := os.Getenv("SHOTS"); dir != "" {
		c := newCanvas(640, 130)
		box := image.Rect(10, 10, 630, 120)
		c.RoundRect(box, 18, cPanel2)
		txt, size := codeFit("KNM-CYD-MQW", box.Dx()-40)
		c.TextCenter(box, txt, size, true, cWhite)
		f, _ := os.Create(dir + "/code.png")
		png.Encode(f, c.Img)
		f.Close()
	}
}
