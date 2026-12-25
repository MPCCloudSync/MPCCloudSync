package vault

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// FileID is a file, whatever its name is and however the program that has it open sees the drive.
type FileID struct{ Dev, Ino uint64 }

func fileID(fi os.FileInfo) (FileID, bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return FileID{}, false
	}
	return FileID{uint64(st.Dev), uint64(st.Ino)}, true
}

// openForWriting goes through every open file of every other program, and returns those that are open for writing.
// Never call it with r.mu held: a file can be in one of Cloud Sync's own folders, which needs the lock to answer.
func openForWriting() map[FileID]bool {
	open := map[FileID]bool{}
	procs, _ := os.ReadDir("/proc")
	for _, proc := range procs {
		if pid, err := strconv.Atoi(proc.Name()); err != nil || pid == os.Getpid() {
			continue
		}
		dir := filepath.Join("/proc", proc.Name())
		fds, _ := os.ReadDir(filepath.Join(dir, "fd"))
		for _, fd := range fds {
			name := filepath.Join(dir, "fd", fd.Name())
			to, err := os.Readlink(name)
			if err != nil || !strings.HasPrefix(to, "/") || strings.HasPrefix(to, "/dev/") || strings.HasPrefix(to, "/proc/") ||
				strings.HasPrefix(to, "/sys/") {
				continue
			}
			if !writeFlags(filepath.Join(dir, "fdinfo", fd.Name())) {
				continue
			}
			if fi, err := os.Stat(name); err == nil && fi.Mode().IsRegular() {
				if id, ok := fileID(fi); ok {
					open[id] = true
				}
			}
		}
	}
	return open
}

// writeFlags reads how a file was opened ("flags:	0100001", in octal).
func writeFlags(fdinfo string) bool {
	b, err := os.ReadFile(fdinfo)
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(line, "flags:"); ok {
			n, err := strconv.ParseUint(strings.TrimSpace(v), 8, 64)
			return err == nil && n&(syscall.O_WRONLY|syscall.O_RDWR) != 0
		}
	}
	return false
}

func (r *Root) openFiles() map[FileID]bool {
	if r.env.OpenForWriting != nil {
		return r.env.OpenForWriting()
	}
	return openForWriting()
}

// findOpen looks for waiting files that a program already had open when Cloud Sync started to watch them.
func (r *Root) findOpen() {
	r.mu.Lock()
	closes := r.closes
	r.mu.Unlock()
	open := r.openFiles()
	if len(open) == 0 {
		return
	}
	var waiting []string
	r.mu.Lock()
	for p, e := range r.ix.Entries {
		if e.Dirty && !e.Dir {
			waiting = append(waiting, p)
		}
	}
	r.mu.Unlock()
	var found []string
	for _, p := range waiting {
		if fi, err := os.Lstat(r.local(p)); err == nil {
			if id, ok := fileID(fi); ok && open[id] {
				found = append(found, p)
			}
		}
	}
	r.mu.Lock()
	for _, p := range found {
		r.foundOpenLocked(p, closes)
	}
	r.mu.Unlock()
}

// foundOpenLocked: a search that began when r.closes was closes found p open for writing. Linux reports when it's
// closed. If that can't be relied on, because the folder isn't watched or because some file was closed since the search
// began (it may have been this one), it's looked up again when its turn comes.
func (r *Root) foundOpenLocked(p string, closes uint64) {
	if r.watching && r.closes == closes {
		r.writing[p] = true
	} else {
		r.check[p] = true
	}
}

// openElsewhere is asked just before an upload. It looks for a program that has the file open for writing, but only if
// the file was opened while it waited, or if Linux doesn't report on its folder. If there is one, the wait starts again.
func (r *Root) openElsewhere(p string, e *Entry, fi os.FileInfo) bool {
	r.mu.Lock()
	ask := r.check[p] || r.Spec.Kind == KindBackup && !r.watching
	delete(r.check, p)
	closes := r.closes
	r.mu.Unlock()
	if !ask {
		return false
	}
	id, ok := fileID(fi)
	if !ok || !r.openFiles()[id] {
		return false
	}
	r.mu.Lock()
	r.foundOpenLocked(p, closes)
	r.changedLocked(e, fi)
	r.mu.Unlock()
	return true
}
