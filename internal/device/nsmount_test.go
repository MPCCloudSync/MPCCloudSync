package device_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/hanwen/go-fuse/v2/fs"
	"github.com/hanwen/go-fuse/v2/fuse"

	"mpccloudsync.com/cloudsync/internal/device"
)

type hello struct{ fs.Inode }

func (h *hello) OnAdd(ctx context.Context) {
	f := h.NewPersistentInode(ctx, &fs.MemRegularFile{Data: []byte("hi from the cloud")}, fs.StableAttr{})
	h.AddChild("hello.txt", f, false)
}

// An "MPC" in its own private mount namespace can't see our mounts; the helper mounts inside its namespace.
func TestNSMount(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("root only")
	}
	helper, _ := filepath.Abs("../../helper/mpccloudsync-nsmount-amd64")
	if _, err := os.Stat(helper); err != nil {
		t.Skip("helper not built")
	}
	if _, err := exec.LookPath("unshare"); err != nil {
		t.Skip("no unshare")
	}
	tmp := t.TempDir()
	mpc := filepath.Join(tmp, "MPC")
	sleep, _ := exec.LookPath("sleep")
	b, _ := os.ReadFile(sleep)
	os.WriteFile(mpc, b, 0o755)
	cmd := exec.Command("unshare", "-m", "--propagation", "private", mpc, "30")
	if err := cmd.Start(); err != nil {
		t.Skip(err)
	}
	defer func() { cmd.Process.Kill(); cmd.Wait() }()
	var pid int
	for i := 0; i < 50 && pid == 0; i++ {
		time.Sleep(50 * time.Millisecond)
		pid = device.MPCPid()
	}
	if pid == 0 {
		t.Fatal("no MPC process")
	}
	if same, ok := device.SameMountNamespace(); !ok || same {
		t.Fatalf("namespace check: same=%v ok=%v", same, ok)
	}
	dir := filepath.Join(tmp, "Cloud")
	os.Mkdir(dir, 0o755)

	fd, err := device.NSMount(helper, pid, dir)
	if err != nil {
		t.Fatal(err)
	}
	sec := time.Second
	srv, err := fs.Mount(fmt.Sprintf("/dev/fd/%d", fd), &hello{}, &fs.Options{EntryTimeout: &sec, MountOptions: fuse.MountOptions{Name: "mpccloudsync"}})
	if err != nil {
		t.Fatal(err)
	}
	if vis, ok := device.VisibleToMPC(dir); !ok || !vis {
		t.Fatalf("not visible to MPC: %v %v", vis, ok)
	}
	if device.IsMountPoint(dir) {
		t.Fatal("the mount leaked into our namespace")
	}
	out, err := exec.Command("nsenter", "-t", fmt.Sprint(pid), "-m", "cat", filepath.Join(dir, "hello.txt")).CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "hi from the cloud" {
		t.Fatalf("read inside MPC's namespace: %q %v", out, err)
	}
	if err := device.NSUnmount(helper, pid, dir); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { srv.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("server didn't end after the unmount")
	}
	if vis, _ := device.VisibleToMPC(dir); vis {
		t.Fatal("still mounted")
	}
	_ = syscall.Getpid
}
