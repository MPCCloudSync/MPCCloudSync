// mkassets writes the addin's MENU icon and still page: mkassets <out dir>
package main

import (
	"os"
	"path/filepath"

	"mpccloudsync.com/cloudsync/internal/ui"
)

func main() {
	dir := "."
	if len(os.Args) > 1 {
		dir = os.Args[1]
	}
	os.MkdirAll(dir, 0o755)
	must(os.WriteFile(filepath.Join(dir, "icon.png"), ui.RenderIcon(70), 0o644))
	must(os.WriteFile(filepath.Join(dir, "tile-page.png"), ui.RenderStill(1280, 800), 0o644))
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}
