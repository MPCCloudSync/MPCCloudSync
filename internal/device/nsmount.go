package device

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// NSMount mounts a FUSE file system at dir inside process pid's mount namespace, with the helper program, and
// returns the /dev/fuse descriptor to serve it on.
func NSMount(helper string, pid int, dir string) (int, error) {
	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return -1, err
	}
	child := os.NewFile(uintptr(pair[1]), "nsmount-sock")
	cmd := exec.Command(helper, strconv.Itoa(pid), dir, "3")
	cmd.ExtraFiles = []*os.File{child}
	out, err := cmd.CombinedOutput()
	child.Close()
	if err != nil {
		unix.Close(pair[0])
		return -1, fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	buf := make([]byte, 1)
	oob := make([]byte, unix.CmsgSpace(4))
	_, oobn, _, _, err := unix.Recvmsg(pair[0], buf, oob, unix.MSG_CMSG_CLOEXEC) // no program that Cloud Sync starts gets it
	unix.Close(pair[0])
	if err != nil {
		return -1, err
	}
	msgs, err := unix.ParseSocketControlMessage(oob[:oobn])
	if err != nil || len(msgs) == 0 {
		return -1, fmt.Errorf("no descriptor from the helper")
	}
	fds, err := unix.ParseUnixRights(&msgs[0])
	if err != nil || len(fds) == 0 {
		return -1, fmt.Errorf("no descriptor from the helper")
	}
	return fds[0], nil
}

// NSUnmount lazily unmounts dir inside process pid's mount namespace.
func NSUnmount(helper string, pid int, dir string) error {
	out, err := exec.Command(helper, "-u", strconv.Itoa(pid), dir).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}
