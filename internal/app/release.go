package app

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"mpccloudsync.com/cloudsync/internal/vault"
)

// NoteName is the file left in a cloud-backed folder, when it's released, listing what stayed in the cloud.
const NoteName = vault.NoteName

// RescueDir is where a released cloud folder's changes that never reached the cloud are put, under the drive.
const RescueDir = "MPC Cloud Sync - not uploaded"

// ReleaseAll stops syncing every folder without downloading anything, before an uninstall. Files in the cloud are
// safe there and may not even fit on the drive, so they remain in the cloud. Nothing on the MPC is hidden or lost:
//   - a Cloud Sync Folder (from an MPC folder or from OneDrive) becomes a plain folder in the same place in the Browser,
//     with every file that's on the MPC, plus a note listing the ones in the cloud only (and where they are);
//   - a Backup Folder was always a plain folder: it just stops being backed up.
//
// It tries one last upload first (a minute at most, all folders together) and needs no network otherwise. It returns
// a line per folder saying what happened.
func (a *App) ReleaseAll() ([]string, error) {
	if err := a.driveFirst(); err != nil { // before anything changes
		return nil, err
	}
	a.mu.Lock()
	var rts []*rootRT
	for _, rt := range a.roots {
		rts = append(rts, rt)
	}
	a.mu.Unlock()
	sort.Slice(rts, func(i, j int) bool { return rts[i].r.Spec.Label < rts[j].r.Spec.Label })

	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	pctx, cancel := context.WithTimeout(ctx, time.Minute)
	for _, rt := range rts {
		if pctx.Err() == nil {
			rt.r.Push(pctx)
		}
	}
	cancel()

	var lines []string
	drives := map[string]bool{}
	for _, rt := range rts {
		s := rt.r.SpecCopy()
		var line string
		var err error
		switch s.Kind {
		case vault.KindCloudBacked, vault.KindCloud:
			line, err = a.releaseCloudBacked(rt)
		default:
			n := len(rt.r.NotUploaded())
			a.stopRoot(rt)
			os.RemoveAll(s.StoreDir)
			line = s.Label + ": no longer syncing. The folder is unchanged."
			if n > 0 {
				line += " " + plural(n, "recent change wasn't", "recent changes weren't") + " uploaded and remain in the folder."
			}
		}
		if err != nil {
			return lines, fmt.Errorf("%s: %w", s.Label, err)
		}
		lines = append(lines, line)
		if s.Drive != "" {
			drives[s.Drive] = true
		}
		a.mu.Lock()
		delete(a.roots, s.ID)
		a.removeSpecLocked(s.ID)
		a.saveConfig()
		a.mu.Unlock()
	}
	// folders that couldn't start, with a damaged list for example: their files go back as they are
	a.mu.Lock()
	var broken []vault.Spec
	for _, f := range a.failed {
		broken = append(broken, f.spec)
	}
	a.mu.Unlock()
	for _, s := range broken {
		if err := a.removeFailed(s); err != nil {
			return lines, err
		}
		lines = append(lines, s.Label+": a plain folder in the same place in the Browser, with the files that were on the MPC.")
		if s.Drive != "" {
			drives[s.Drive] = true
		}
	}
	for d := range drives { // the add-in's own folders, once empty
		a.notePlaces(d)
		os.Remove(filepath.Join(d, ".mpccloudsync", "roots"))
		os.Remove(filepath.Join(d, ".mpccloudsync"))
	}
	a.Stop()
	return lines, nil
}

// browserPath is where a Cloud Sync Folder is in the Browser, and where it remains as a plain folder: the MPC folder
// it was made from, or its place in the drive's Cloud folder (one that started in the cloud).
func browserPath(s vault.Spec) string {
	if s.LocalPath != "" {
		return s.LocalPath
	}
	return s.MountPath
}

// releaseCloudBacked makes a Cloud Sync Folder a plain folder again, in the same place in the Browser, with every file
// that's on the MPC. The files in the cloud only remain there and are listed in a note in the folder.
func (a *App) releaseCloudBacked(rt *rootRT) (string, error) {
	s := rt.r.SpecCopy()
	cloud := rt.r.CloudOnlyFiles()
	where := a.cloudWhere(s)
	dest := browserPath(s)
	a.stopRoot(rt)
	if dest == "" { // nowhere in the Browser: nothing on the MPC to keep
		os.RemoveAll(s.StoreDir)
		return s.Label + ": no longer syncing.", nil
	}
	if s.MountPath != "" {
		if _, err := os.Stat(s.MountPath); err == nil {
			if _, err := a.takeStray(rt.r, s.MountPath); err != nil {
				return "", err
			}
			if err := os.Remove(s.MountPath); err != nil {
				return "", fmt.Errorf("Couldn't empty %s. Details: %w", s.MountPath, err)
			}
		}
	}
	os.MkdirAll(filepath.Dir(dest), 0o755)
	if err := os.Rename(rt.r.FilesDir(), dest); err != nil {
		return "", fmt.Errorf("Couldn't restore the folder. Its files are in %s. Details: %w", rt.r.FilesDir(), err)
	}
	line := s.Label + ": a plain folder in the same place in the Browser, with every file that was on the MPC."
	if len(cloud) > 0 {
		if err := os.WriteFile(filepath.Join(dest, NoteName), []byte(cloudNote(s.Label, where, cloud)), 0o644); err != nil {
			return "", fmt.Errorf("Couldn't write the list of cloud-only files. Details: %w", err)
		}
		line += fmt.Sprintf(" %s remain in %s only and are listed in \"%s\".", plural(len(cloud), "file", "files"), where, NoteName)
	}
	os.RemoveAll(s.StoreDir)
	return line, nil
}

// cloudWhere says where a folder is in the cloud, the way a person would find it: "OneDrive › MPCCloudSync › …".
func (a *App) cloudWhere(s vault.Spec) string {
	a.mu.Lock()
	label := "the cloud"
	if ac := a.accounts[s.Account]; ac != nil && ac.file.Label != "" {
		label = ac.file.Label
	}
	a.mu.Unlock()
	parts := []string{label}
	for _, p := range strings.Split(strings.Trim(s.RemotePath, "/"), "/") {
		if p != "" {
			parts = append(parts, p)
		}
	}
	return strings.Join(parts, " › ")
}

// noteFor starts the list; dropOldNote knows the file by it.
const noteFor = "\" no longer syncs with MPC Cloud Sync. It's a plain folder again"

// dropOldNote removes the list left in dir when it stopped syncing, now that it syncs with that same place in the cloud
// again: every file it names is back. A file that isn't Cloud Sync's list, or is about another place, is left alone.
func (a *App) dropOldNote(dir string, s vault.Spec) {
	p := filepath.Join(dir, NoteName)
	fi, err := os.Lstat(p)
	if err != nil || !fi.Mode().IsRegular() {
		return
	}
	f, err := os.Open(p)
	if err != nil {
		return
	}
	head, _ := io.ReadAll(io.LimitReader(f, 4096))
	f.Close()
	first, rest, _ := strings.Cut(string(head), "\n")
	if !strings.HasPrefix(first, "\"") || !strings.Contains(first, noteFor) || !strings.Contains(rest, "\n    "+a.cloudWhere(s)+"\n") {
		return
	}
	if err := os.Remove(p); err != nil {
		a.logf("removing the old list %s: %v", p, err)
	}
}

func cloudNote(label, where string, files []vault.CloudFile) string {
	var b strings.Builder
	fmt.Fprintf(&b, "\"%s\" no longer syncs with MPC Cloud Sync. It's a plain folder again, with every file that was\n", label)
	b.WriteString("on the MPC. These files are in the cloud only and weren't downloaded:\n\n")
	fmt.Fprintf(&b, "    %s\n\n", where)
	var stale []vault.CloudFile
	for _, f := range files {
		if f.Stale {
			stale = append(stale, f)
			continue
		}
		fmt.Fprintf(&b, "%s  (%s)\n", f.Path, sizeText(f.Size))
	}
	if len(stale) > 0 {
		b.WriteString("\nThese files are newer in the cloud. This folder has an older copy of each:\n\n")
		for _, f := range stale {
			fmt.Fprintf(&b, "%s  (%s)\n", f.Path, sizeText(f.Size))
		}
	}
	b.WriteString("\nTo use them, open them on a computer or phone, or copy them back to this folder.\n")
	return b.String()
}

// sizeText writes a size the way the MPC's screens do (1 GB = 1,000,000,000 bytes), so a message and the screen beside
// it never disagree.
func sizeText(n int64) string {
	switch {
	case n < 1000:
		return fmt.Sprintf("%d bytes", n)
	case n < 1e6:
		return fmt.Sprintf("%.0f KB", float64(n)/1e3)
	case n < 1e9:
		return fmt.Sprintf("%.1f MB", float64(n)/1e6)
	case n < 1e12:
		return fmt.Sprintf("%.1f GB", float64(n)/1e9)
	}
	return fmt.Sprintf("%.1f TB", float64(n)/1e12)
}

// roomFor checks that a cloud-backed folder's cloud-only files fit on its drive before "Bring back to the MPC"
// downloads them (with 64 MB to spare).
func roomFor(rt *rootRT) error {
	var need int64
	for _, f := range rt.r.CloudOnlyFiles() {
		need += f.Size
	}
	if need == 0 {
		return nil
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs(rt.r.FilesDir(), &st); err != nil {
		return nil // can't tell: try, and let a full drive stop it
	}
	free := int64(st.Bavail) * int64(st.Bsize)
	if need+64<<20 > free {
		return fmt.Errorf("Downloading %s needs %s, but its drive has %s free. Free up space on the drive first, or leave the "+
			"files in the cloud.", rt.r.Spec.Label, sizeText(need), sizeText(free))
	}
	return nil
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return commas(n) + " " + many
}

// commas writes a count with thousands separators: 7,948.
func commas(n int) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0 && s[i-1] != '-'; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
