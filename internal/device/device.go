// Package device knows the MPC side: which drives MPC's browser shows, where MPC is running, whether a mount we made
// is visible to it, and FUSE.
package device

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
)

// Drive is a storage device MPC's browser lists.
type Drive struct {
	Path     string // mount point
	Label    string // what the MPC shows
	FS       string
	Free     uint64
	Total    uint64
	Internal bool
	ReadOnly bool
	NoExec   bool
}

// Paths for testing: a fake /proc and a fake root.
var (
	ProcDir  = "/proc"
	MediaDir = "/media"
)

func unescape(s string) string {
	// /proc/mounts escapes space, tab, newline and backslash as \ooo
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if v, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(v))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// Mount is one line of /proc/mounts.
type Mount struct {
	Dev, Dir, FS string
	Opts         []string
}

func (m Mount) Has(opt string) bool {
	for _, o := range m.Opts {
		if o == opt {
			return true
		}
	}
	return false
}

// Mounts reads the mount table of a process ("self" or a pid).
func Mounts(pid string) ([]Mount, error) {
	b, err := os.ReadFile(filepath.Join(ProcDir, pid, "mounts"))
	if err != nil {
		return nil, err
	}
	return ParseMounts(b), nil
}

func ParseMounts(b []byte) []Mount {
	var out []Mount
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 4 {
			continue
		}
		out = append(out, Mount{Dev: f[0], Dir: unescape(f[1]), FS: f[2], Opts: strings.Split(f[3], ",")})
	}
	return out
}

// isSystemMount: Akai's own partitions under /media that the browser does not list as drives (except internal storage).
func isSystemMount(dir string) bool {
	base := filepath.Base(dir)
	return (strings.HasPrefix(base, "az01-") || strings.HasPrefix(base, "acvs-")) && !strings.HasPrefix(base, "az01-internal")
}

var drivesHook atomic.Pointer[func() []Drive]

// SetDrivesHook replaces Drives in tests and screenshots, until it's set to nil. An app that is still stopping may be
// calling Drives at that moment, so the change is atomic.
func SetDrivesHook(f func() []Drive) {
	if f == nil {
		drivesHook.Store(nil)
		return
	}
	drivesHook.Store(&f)
}

// Drives lists the drives MPC shows: removable drives under /media, the internal storage and (Gen2) the internal NVMe.
func Drives() []Drive {
	if f := drivesHook.Load(); f != nil {
		return (*f)()
	}
	ms, err := Mounts("self")
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	var out []Drive
	for _, m := range ms {
		dir := m.Dir
		internal := false
		switch {
		case strings.HasPrefix(dir, MediaDir+"/") && !strings.Contains(strings.TrimPrefix(dir, MediaDir+"/"), "/"):
			if isSystemMount(dir) {
				continue
			}
			internal = strings.HasPrefix(filepath.Base(dir), "az01-internal")
		case dir == "/nvme" || dir == "/sdcard":
			internal = true
		default:
			continue
		}
		if strings.HasPrefix(m.FS, "fuse") || m.FS == "tmpfs" {
			continue
		}
		var st syscall.Statfs_t
		if syscall.Statfs(dir, &st) != nil {
			continue
		}
		id := fmt.Sprintf("%d:%d", st.Fsid.X__val[0], st.Fsid.X__val[1])
		if seen[id] && id != "0:0" {
			continue
		}
		seen[id] = true
		label := filepath.Base(dir)
		if internal {
			label = "Internal"
			if dir == "/nvme" {
				label = "Internal SSD"
			}
		}
		out = append(out, Drive{Path: dir, Label: label, FS: m.FS, Free: st.Bavail * uint64(st.Bsize),
			Total: st.Blocks * uint64(st.Bsize), Internal: internal, ReadOnly: m.Has("ro"), NoExec: m.Has("noexec")})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Internal != out[j].Internal {
			return !out[i].Internal
		}
		return out[i].Total > out[j].Total
	})
	return out
}

// IsSystemPath reports paths on the MPC's own storage, by where it is mounted: Akai's partitions under /media (internal
// storage included), the Gen2 NVMe, /sdcard and /data. Version 1 keeps cloud files and synced folders off all of them.
func IsSystemPath(p string) bool {
	p = filepath.Clean(p)
	for _, pre := range []string{"/nvme", "/sdcard", "/data"} {
		if p == pre || strings.HasPrefix(p, pre+"/") {
			return true
		}
	}
	if rest, ok := strings.CutPrefix(p, MediaDir+"/"); ok {
		top, _, _ := strings.Cut(rest, "/")
		return strings.HasPrefix(top, "az01-") || strings.HasPrefix(top, "acvs-")
	}
	return false
}

// DocumentsDir is where MPC's browser starts on a drive: "<drive>/MPC Documents" (or "Force Documents") on internal
// storage when it exists, else the drive itself.
func DocumentsDir(d Drive) string {
	if d.Internal {
		for _, n := range []string{"MPC Documents", "Force Documents"} {
			if fi, err := os.Stat(filepath.Join(d.Path, n)); err == nil && fi.IsDir() {
				return filepath.Join(d.Path, n)
			}
		}
	}
	return d.Path
}

// MountRoot returns the mount point of the file system holding p.
func MountRoot(p string) string {
	ms, err := Mounts("self")
	if err != nil {
		return "/"
	}
	best := "/"
	for _, m := range ms {
		if (p == m.Dir || strings.HasPrefix(p, strings.TrimSuffix(m.Dir, "/")+"/")) && len(m.Dir) > len(best) {
			best = m.Dir
		}
	}
	return best
}

// MPCPid finds the running MPC (or Force) app.
func MPCPid() int {
	ents, _ := os.ReadDir(ProcDir)
	for _, e := range ents {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		b, err := os.ReadFile(filepath.Join(ProcDir, e.Name(), "comm"))
		if err != nil {
			continue
		}
		if c := strings.TrimSpace(string(b)); c == "MPC" {
			// not a zombie (an MPC that just exited and hasn't been reaped yet)
			if st, err := os.ReadFile(filepath.Join(ProcDir, e.Name(), "stat")); err == nil {
				if i := strings.LastIndexByte(string(st), ')'); i > 0 && i+2 < len(st) && st[i+2] == 'Z' {
					continue
				}
			}
			return pid
		}
	}
	return 0
}

// VisibleToMPC reports whether MPC's mount table has a mount at dir. ok is false when MPC isn't running.
func VisibleToMPC(dir string) (visible, ok bool) {
	pid := MPCPid()
	if pid == 0 {
		return false, false
	}
	ms, err := Mounts(strconv.Itoa(pid))
	if err != nil {
		return false, false
	}
	for _, m := range ms {
		if m.Dir == dir {
			return true, true
		}
	}
	return false, true
}

// SameMountNamespace reports whether we see the same mounts as MPC.
func SameMountNamespace() (same, ok bool) {
	pid := MPCPid()
	if pid == 0 {
		return false, false
	}
	a, err1 := os.Readlink(filepath.Join(ProcDir, "self", "ns", "mnt"))
	b, err2 := os.Readlink(filepath.Join(ProcDir, strconv.Itoa(pid), "ns", "mnt"))
	if err1 != nil || err2 != nil {
		return false, false
	}
	return a == b, true
}

// FUSE checks that FUSE can be used, loading the module if needed.
func FUSE() error {
	if _, err := os.Stat("/dev/fuse"); err == nil {
		return nil
	}
	exec.Command("modprobe", "fuse").Run()
	if _, err := os.Stat("/dev/fuse"); err == nil {
		return nil
	}
	return fmt.Errorf("this MPC has no FUSE (/dev/fuse is missing)")
}

// Unmount lazily removes a mount at dir (also a dead FUSE mount from a crashed run).
func Unmount(dir string) error {
	return syscall.Unmount(dir, syscall.MNT_DETACH)
}

// IsMountPoint reports whether dir is a mount point in our table.
func IsMountPoint(dir string) bool {
	ms, _ := Mounts("self")
	for _, m := range ms {
		if m.Dir == dir {
			return true
		}
	}
	return false
}

// Name is the device's name for the cloud folder ("MPC Live III"), from the device tree or the host name.
func Name() string {
	if b, err := os.ReadFile("/proc/device-tree/model"); err == nil {
		m := strings.TrimRight(string(b), "\x00\n ")
		for _, key := range []string{"MPC", "Force"} {
			if i := strings.Index(m, key); i >= 0 {
				return sanitize(m[i:])
			}
		}
	}
	if h, err := os.Hostname(); err == nil && h != "" && h != "localhost" {
		return sanitize(h)
	}
	return "MPC"
}

func sanitize(s string) string {
	s = strings.Map(func(r rune) rune {
		if strings.ContainsRune("\"*:<>?/\\|", r) || r < 32 {
			return '-'
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if len(s) > 40 {
		s = s[:40]
	}
	if s == "" {
		return "MPC"
	}
	return s
}
