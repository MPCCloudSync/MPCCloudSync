// mkassets writes the Cloud Sync tile's button.png (70 x 70, the size of MPC's own mode icons): mkassets <out dir>
package main

import (
	"os"
	"path/filepath"

	"mpccloudsync.com/cloudsync/internal/glyph"
)

func main() {
	dir := "."
	if len(os.Args) > 1 {
		dir = os.Args[1]
	}
	os.MkdirAll(dir, 0o755)
	must(os.WriteFile(filepath.Join(dir, "button.png"), glyph.Icon(70), 0o644))
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}
