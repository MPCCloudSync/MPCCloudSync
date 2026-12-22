package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"syscall"

	"mpccloudsync.com/cloudsync/internal/vault"
)

// UninstallFolder is one synced folder as Uninstall leaves it: the files on the MPC remain where they are, and the
// files in the cloud only are downloaded first only if the person chooses that.
type UninstallFolder struct {
	ID, Label, Kind string
	Drive           string // the drive its files are on: folders on the same drive share its free space
	LocalFiles      int
	LocalBytes      int64
	CloudOnly       int
	CloudBytes      int64 // what downloading the files in the cloud only takes
	Free            int64 // free space on Drive (-1 when it can't be told)
}

// UninstallPlan lists every synced folder for the Uninstall screen, sorted by name.
func (a *App) UninstallPlan() []UninstallFolder {
	a.mu.Lock()
	var rts []*rootRT
	for _, rt := range a.roots {
		rts = append(rts, rt)
	}
	a.mu.Unlock()
	var out []UninstallFolder
	for _, rt := range rts {
		s := rt.r.SpecCopy()
		st := rt.r.Status()
		f := UninstallFolder{ID: s.ID, Label: s.Label, Kind: string(s.Kind), LocalFiles: st.LocalFiles, LocalBytes: st.LocalBytes, Free: -1}
		if s.Kind != vault.KindBackup {
			for _, c := range rt.r.CloudOnlyFiles() {
				f.CloudOnly++
				f.CloudBytes += c.Size
			}
		}
		var fs syscall.Statfs_t
		if err := syscall.Statfs(rt.r.FilesDir(), &fs); err == nil {
			f.Free = int64(fs.Bavail) * int64(fs.Bsize)
			f.Drive = fmt.Sprintf("%x", fs.Fsid) // the same file system, whatever the path
		}
		if f.Drive == "" {
			f.Drive = s.Drive
		}
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Label < out[j].Label })
	return out
}

// UninstallNeed checks that the folders chosen for downloading fit: what they need on each drive against its free
// space, with 64 MB to spare. It returns a message saying what doesn't fit, or "".
func UninstallNeed(plan []UninstallFolder, download map[string]bool) string {
	need, free, names := map[string]int64{}, map[string]int64{}, map[string][]string{}
	for _, f := range plan {
		if download[f.ID] && f.CloudOnly > 0 {
			need[f.Drive] += f.CloudBytes
			free[f.Drive] = f.Free
			names[f.Drive] = append(names[f.Drive], f.Label)
		}
	}
	for d, n := range need {
		if fr := free[d]; fr >= 0 && n+64<<20 > fr {
			return fmt.Sprintf("Downloading %s needs %s, but the drive has %s free. Download fewer folders, or free up space on the drive first.",
				joinNames(names[d]), sizeText(n), sizeText(fr))
		}
	}
	return ""
}

func joinNames(n []string) string {
	switch len(n) {
	case 0:
		return ""
	case 1:
		return n[0]
	case 2:
		return n[0] + " and " + n[1]
	}
	return fmt.Sprintf("%s and %s more", n[0], plural(len(n)-1, "folder", "folders"))
}

// UninstallScript is the uninstaller launch.sh installs: it stops the service, makes every folder a plain folder
// (ReleaseAll), and removes the service, the Cloud Sync tile and the program. MPC keeps running.
const UninstallScript = "uninstall-cloudsync.sh"

// Uninstall removes Cloud Sync from the MPC. It first downloads the files in the cloud only of the folders in
// download, then starts the uninstaller in its own unit, so it outlives this process: every folder stops syncing and
// becomes a plain folder with every file that's on the MPC (ReleaseAll), and Cloud Sync is removed. MPC keeps running.
// Nothing is deleted from the cloud. If a download fails, nothing is uninstalled.
func (a *App) Uninstall(download map[string]bool) error {
	script := filepath.Join(a.opt.Dir, UninstallScript)
	if _, err := os.Stat(script); err != nil {
		return errors.New("Couldn't find the uninstaller. To uninstall, run the command in the manual's Uninstall section.")
	}
	if err := a.driveFirst(); err != nil {
		return err
	}
	if msg := UninstallNeed(a.UninstallPlan(), download); msg != "" {
		return errors.New(msg)
	}
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	a.mu.Lock()
	var rts []*rootRT
	for id, rt := range a.roots {
		if download[id] {
			rts = append(rts, rt)
		}
	}
	a.mu.Unlock()
	sort.Slice(rts, func(i, j int) bool { return rts[i].r.Spec.Label < rts[j].r.Spec.Label })
	for _, rt := range rts {
		label := rt.r.SpecCopy().Label
		if p, err := a.fetchAll(ctx, rt, "Downloading "+label+" before uninstalling"); err != nil {
			return fmt.Errorf("Couldn't download %s, so nothing was uninstalled. Details: %w", p, err)
		}
	}
	a.setBusy("Uninstalling Cloud Sync.", 1)
	sh := filepath.Join(os.TempDir(), "mpccloudsync-uninstall.sh")
	if err := os.WriteFile(sh, []byte("#!/bin/sh\nexec sh '"+script+"' -y\n"), 0o755); err != nil {
		a.setBusy("", 0)
		return fmt.Errorf("Couldn't start the uninstaller. Details: %w", err)
	}
	run := a.opt.RunDetached
	if run == nil {
		run = runDetached
	}
	a.saveActivity()
	if err := run(sh); err != nil {
		a.setBusy("", 0)
		return fmt.Errorf("Couldn't start the uninstaller. Details: %w", err)
	}
	return nil
}
