package vault

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"syscall"
	"time"

	"github.com/hanwen/go-fuse/v2/fs"
	"github.com/hanwen/go-fuse/v2/fuse"

	"mpccloudsync.com/cloudsync/internal/cloud"
)

// FetchTimeout bounds a download started by an open() from MPC.
var FetchTimeout = 30 * time.Minute

type node struct {
	fs.Inode
	r *Root
}

var (
	_ fs.NodeLookuper  = (*node)(nil)
	_ fs.NodeGetattrer = (*node)(nil)
	_ fs.NodeReaddirer = (*node)(nil)
	_ fs.NodeOpener    = (*node)(nil)
	_ fs.NodeCreater   = (*node)(nil)
	_ fs.NodeMkdirer   = (*node)(nil)
	_ fs.NodeUnlinker  = (*node)(nil)
	_ fs.NodeRmdirer   = (*node)(nil)
	_ fs.NodeRenamer   = (*node)(nil)
	_ fs.NodeSetattrer = (*node)(nil)
	_ fs.NodeStatfser  = (*node)(nil)
)

func (n *node) rel() string { return n.Path(nil) }

func toErrno(err error) syscall.Errno {
	if err == nil {
		return 0
	}
	var en syscall.Errno
	switch {
	case errors.As(err, &en):
		return en
	case errors.Is(err, os.ErrNotExist):
		return syscall.ENOENT
	case errors.Is(err, os.ErrExist):
		return syscall.EEXIST
	case errors.Is(err, os.ErrPermission):
		return syscall.EACCES
	case errors.Is(err, context.Canceled):
		return syscall.EINTR
	}
	return syscall.EIO
}

func fillAttr(a Attr, out *fuse.Attr) {
	if a.Dir {
		out.Mode = syscall.S_IFDIR | 0o755
		out.Nlink = 2
		out.Size = 4096
	} else {
		out.Mode = syscall.S_IFREG | 0o644
		out.Nlink = 1
		out.Size = uint64(a.Size)
		out.Blocks = (uint64(a.Size) + 511) / 512
	}
	out.Ino = a.Ino
	t := a.MTime
	out.SetTimes(&t, &t, &t)
	out.Blksize = 128 << 10
}

func stableOf(a Attr) fs.StableAttr {
	mode := uint32(syscall.S_IFREG)
	if a.Dir {
		mode = syscall.S_IFDIR
	}
	return fs.StableAttr{Mode: mode, Ino: a.Ino}
}

func (n *node) child(ctx context.Context, a Attr, out *fuse.EntryOut) *fs.Inode {
	fillAttr(a, &out.Attr)
	return n.NewInode(ctx, &node{r: n.r}, stableOf(a))
}

func (n *node) Lookup(ctx context.Context, name string, out *fuse.EntryOut) (*fs.Inode, syscall.Errno) {
	a, ok := n.r.Stat(join(n.rel(), name))
	if !ok {
		return nil, syscall.ENOENT
	}
	return n.child(ctx, a, out), 0
}

func (n *node) Getattr(ctx context.Context, f fs.FileHandle, out *fuse.AttrOut) syscall.Errno {
	if h, ok := f.(*fileHandle); ok {
		var st syscall.Stat_t
		if err := syscall.Fstat(int(h.h.F.Fd()), &st); err == nil {
			out.FromStat(&st)
			a, _ := n.r.Stat(n.rel())
			out.Ino = a.Ino
			return 0
		}
	}
	a, ok := n.r.Stat(n.rel())
	if !ok {
		return syscall.ENOENT
	}
	fillAttr(a, &out.Attr)
	return 0
}

func (n *node) Readdir(ctx context.Context) (fs.DirStream, syscall.Errno) {
	list, ok := n.r.List(n.rel())
	if !ok {
		return nil, syscall.ENOENT
	}
	out := make([]fuse.DirEntry, 0, len(list))
	for _, d := range list {
		mode := uint32(syscall.S_IFREG)
		if d.Attr.Dir {
			mode = syscall.S_IFDIR
		}
		out = append(out, fuse.DirEntry{Name: d.Name, Mode: mode, Ino: d.Attr.Ino})
	}
	return fs.NewListDirStream(out), 0
}

func (n *node) Open(ctx context.Context, flags uint32) (fs.FileHandle, uint32, syscall.Errno) {
	fctx, cancel := context.WithTimeout(context.Background(), FetchTimeout)
	defer cancel()
	// O_APPEND is left to the kernel, which sends appends at the end of the file; WriteAt can't take it.
	h, err := n.r.OpenFile(fctx, n.rel(), int(flags)&^syscall.O_APPEND)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			n.r.emit("error", n.rel(), "Couldn't open the file. "+describe(err), 0)
		}
		return nil, 0, toErrno(err)
	}
	return &fileHandle{h: h}, 0, 0
}

func describe(err error) string {
	switch {
	case errors.Is(err, cloud.ErrOffline):
		return "The MPC isn't connected to the internet."
	case errors.Is(err, cloud.ErrAuth):
		return "Sign in to the account again."
	}
	return "Details: " + err.Error()
}

func (n *node) Create(ctx context.Context, name string, flags uint32, mode uint32, out *fuse.EntryOut) (*fs.Inode, fs.FileHandle, uint32, syscall.Errno) {
	p := join(n.rel(), name)
	h, err := n.r.Create(p, int(flags)&^syscall.O_APPEND)
	if err != nil {
		return nil, nil, 0, toErrno(err)
	}
	a, _ := n.r.Stat(p)
	return n.child(ctx, a, out), &fileHandle{h: h}, 0, 0
}

func (n *node) Mkdir(ctx context.Context, name string, mode uint32, out *fuse.EntryOut) (*fs.Inode, syscall.Errno) {
	p := join(n.rel(), name)
	if err := n.r.Mkdir(p); err != nil {
		return nil, toErrno(err)
	}
	a, _ := n.r.Stat(p)
	return n.child(ctx, a, out), 0
}

func (n *node) Unlink(ctx context.Context, name string) syscall.Errno {
	return toErrno(n.r.Remove(join(n.rel(), name)))
}

func (n *node) Rmdir(ctx context.Context, name string) syscall.Errno {
	return toErrno(n.r.Rmdir(join(n.rel(), name)))
}

const renameNoReplace = 1 // RENAME_NOREPLACE

func (n *node) Rename(ctx context.Context, name string, newParent fs.InodeEmbedder, newName string, flags uint32) syscall.Errno {
	if flags&^renameNoReplace != 0 {
		return syscall.EINVAL // RENAME_EXCHANGE and others are not supported
	}
	to := join(newParent.EmbeddedInode().Path(nil), newName)
	return toErrno(n.r.Rename(join(n.rel(), name), to, flags&renameNoReplace != 0))
}

func (n *node) Setattr(ctx context.Context, f fs.FileHandle, in *fuse.SetAttrIn, out *fuse.AttrOut) syscall.Errno {
	p := n.rel()
	if sz, ok := in.GetSize(); ok {
		if h, ok := f.(*fileHandle); ok {
			if err := h.h.F.Truncate(int64(sz)); err != nil {
				return toErrno(err)
			}
			h.h.Wrote()
		} else {
			fctx, cancel := context.WithTimeout(context.Background(), FetchTimeout)
			err := n.r.Truncate(fctx, p, int64(sz))
			cancel()
			if err != nil {
				return toErrno(err)
			}
		}
	}
	if mt, ok := in.GetMTime(); ok {
		if err := n.r.SetMTime(p, mt); err != nil {
			return toErrno(err)
		}
	}
	return n.Getattr(ctx, f, out)
}

func (n *node) Statfs(ctx context.Context, out *fuse.StatfsOut) syscall.Errno {
	st, err := n.r.Statfs()
	if err != nil {
		return toErrno(err)
	}
	out.FromStatfsT(&st)
	return 0
}

// fileHandle passes reads and writes straight to the local copy.
type fileHandle struct {
	h    *Handle
	mu   sync.Mutex
	done bool
}

var (
	_ fs.FileReader   = (*fileHandle)(nil)
	_ fs.FileWriter   = (*fileHandle)(nil)
	_ fs.FileFlusher  = (*fileHandle)(nil)
	_ fs.FileReleaser = (*fileHandle)(nil)
	_ fs.FileFsyncer  = (*fileHandle)(nil)
	_ fs.FileLseeker  = (*fileHandle)(nil)
)

func (f *fileHandle) Read(ctx context.Context, dest []byte, off int64) (fuse.ReadResult, syscall.Errno) {
	n, err := f.h.F.ReadAt(dest, off)
	if err != nil && err != io.EOF {
		return nil, toErrno(err)
	}
	return fuse.ReadResultData(dest[:n]), 0
}

func (f *fileHandle) Write(ctx context.Context, data []byte, off int64) (uint32, syscall.Errno) {
	n, err := f.h.F.WriteAt(data, off)
	if n > 0 {
		f.h.Wrote()
	}
	if err != nil {
		return uint32(n), toErrno(err)
	}
	return uint32(n), 0
}

func (f *fileHandle) Flush(ctx context.Context) syscall.Errno { return 0 }

func (f *fileHandle) Fsync(ctx context.Context, flags uint32) syscall.Errno {
	return toErrno(f.h.F.Sync())
}

func (f *fileHandle) Lseek(ctx context.Context, off uint64, whence uint32) (uint64, syscall.Errno) {
	n, err := f.h.F.Seek(int64(off), int(whence))
	return uint64(n), toErrno(err)
}

func (f *fileHandle) Release(ctx context.Context) syscall.Errno {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.done {
		return 0
	}
	f.done = true
	return toErrno(f.h.Close())
}

// MountFD serves the root on a /dev/fuse descriptor that is already mounted (by the namespace helper). Unmount it
// with the helper; the server then ends by itself.
func (r *Root) MountFD(fd int) (*fuse.Server, error) {
	opts := r.mountOptions()
	opts.MountOptions.DirectMount = false
	return fs.Mount(fmt.Sprintf("/dev/fd/%d", fd), &node{r: r}, opts)
}

// Mount serves the root at dir (the folder must exist and be empty). The returned server is unmounted with Unmount.
func (r *Root) Mount(dir string) (*fuse.Server, error) {
	return fs.Mount(dir, &node{r: r}, r.mountOptions())
}

func (r *Root) mountOptions() *fs.Options {
	sec := time.Second
	zero := time.Duration(0)
	opts := &fs.Options{
		EntryTimeout:    &sec,
		AttrTimeout:     &sec,
		NegativeTimeout: &zero,
		MountOptions: fuse.MountOptions{
			AllowOther:    true,
			FsName:        "mpccloudsync",
			Name:          "mpccloudsync",
			DirectMount:   true,
			MaxWrite:      128 << 10,
			DisableXAttrs: true,
		},
	}
	return opts
}
