// mkzip zips a release folder the same way on any computer: mkzip <out.zip> <parent dir> <folder>. Every entry is
// under <folder>/, with forward slashes. Scripts and programs are marked executable (Windows file systems don't keep
// that), and every entry gets the same time, so the same files always make the same zip.
package main

import (
	"archive/zip"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

var stamp = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func executable(name string) bool {
	base := path.Base(name)
	return strings.HasSuffix(base, ".sh") || base == "mpccloudsyncd" || base == "mpccloudsync-nsmount" || base == "mpccloudsync-screen"
}

func main() {
	if len(os.Args) != 4 {
		fmt.Fprintln(os.Stderr, "usage: mkzip <out.zip> <parent dir> <folder>")
		os.Exit(2)
	}
	out, parent, top := os.Args[1], os.Args[2], os.Args[3]
	f, err := os.Create(out)
	must(err)
	z := zip.NewWriter(f)
	must(filepath.WalkDir(filepath.Join(parent, top), func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(parent, p)
		if err != nil {
			return err
		}
		name := filepath.ToSlash(rel)
		if d.IsDir() {
			h := &zip.FileHeader{Name: name + "/", Modified: stamp}
			h.SetMode(fs.ModeDir | 0o755)
			_, err := z.CreateHeader(h)
			return err
		}
		// links and special files aren't packaged; OneDrive marks the files it syncs on Windows as "irregular", which are fine
		if d.Type()&(fs.ModeSymlink|fs.ModeNamedPipe|fs.ModeSocket|fs.ModeDevice|fs.ModeCharDevice) != 0 {
			return fmt.Errorf("%s is a link or a special file", p)
		}
		h := &zip.FileHeader{Name: name, Method: zip.Deflate, Modified: stamp}
		h.SetMode(0o644)
		if executable(name) {
			h.SetMode(0o755)
		}
		w, err := z.CreateHeader(h)
		if err != nil {
			return err
		}
		r, err := os.Open(p)
		if err != nil {
			return err
		}
		defer r.Close()
		_, err = io.Copy(w, r)
		return err
	}))
	must(z.Close())
	must(f.Close())
}

func must(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "mkzip:", err)
		os.Exit(1)
	}
}
