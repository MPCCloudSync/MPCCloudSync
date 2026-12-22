package app

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"mpccloudsync.com/cloudsync/internal/vault"
)

// A Cloud Sync Folder's files are in Cloud Sync's own folder on the drive. What's here says on the drive itself which
// folder they belong to, so they can be put back without Cloud Sync or its settings: placeFile, for the rescue command
// (launcher/rescue.sh), and placesNote, for a person with the drive in a computer.
const (
	placeFile  = "folder.txt"
	placesNote = "Where your files are.txt"
)

// place is where a Cloud Sync Folder is on its drive ("Projects"), or "" for one that has nothing to put back.
func place(s vault.Spec) string {
	if s.Kind == vault.KindBackup || s.Drive == "" || s.StoreDir == "" {
		return ""
	}
	rel, err := filepath.Rel(s.Drive, browserPath(s))
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return ""
	}
	return filepath.ToSlash(rel)
}

// notePlaces brings the notes on a drive up to date with the folders that sync there.
func (a *App) notePlaces(drive string) {
	if drive == "" {
		return
	}
	a.mu.Lock()
	specs := append([]vault.Spec(nil), a.cfg.Roots...)
	a.mu.Unlock()
	sort.Slice(specs, func(i, j int) bool { return specs[i].Label < specs[j].Label })
	var list strings.Builder
	for _, s := range specs {
		p := place(s)
		if s.Drive != drive || p == "" {
			continue
		}
		if _, err := os.Stat(s.StoreDir); err != nil {
			continue
		}
		a.writeNote(filepath.Join(s.StoreDir, placeFile), p+"\n")
		rel, _ := filepath.Rel(drive, filepath.Join(s.StoreDir, "files"))
		fmt.Fprintf(&list, "\nThe folder:  %s\nIts files:   %s\n", p, filepath.ToSlash(rel))
	}
	note := filepath.Join(drive, ".mpccloudsync", placesNote)
	if list.Len() == 0 {
		os.Remove(note)
		return
	}
	a.writeNote(note, "MPC Cloud Sync keeps the files of your Cloud Sync Folders here. While it runs on the MPC, they appear in their usual\n"+
		"folders. Without it, those folders look empty, but your files aren't lost.\n\n"+
		"To put them back, see \"If something goes wrong\" at https://mpccloudsync.com/manual.html#rescue\n"+list.String())
}

// writeNote writes a small file, only when it isn't already the same.
func (a *App) writeNote(path, text string) {
	if b, err := os.ReadFile(path); err == nil && bytes.Equal(b, []byte(text)) {
		return
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		a.logf("%s: %v", path, err)
	}
}

// driveFirst is why nothing can be uninstalled yet, or nil: a Cloud Sync Folder's files can't go back to it while its
// drive isn't connected.
func (a *App) driveFirst() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	var n []string
	for _, s := range a.waiting {
		if place(s) != "" {
			n = append(n, s.Label+" on "+filepath.Base(s.Drive))
		}
	}
	if len(n) == 0 {
		return nil
	}
	sort.Strings(n)
	return fmt.Errorf("Connect the drive for %s first, so its files can be put back. "+
		"If you don't have the drive any more, see If something goes wrong in the manual at mpccloudsync.com.", joinNames(n))
}
