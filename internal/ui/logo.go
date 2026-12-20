package ui

import (
	"image"
	"image/color"

	"mpccloudsync.com/cloudsync/internal/glyph"
)

// logo draws the MPC Cloud Sync glyph in col, as large as fits in r and centred in it.
func (c *Canvas) logo(r image.Rectangle, col color.RGBA) {
	glyph.Draw(c.Img, r, col)
}
