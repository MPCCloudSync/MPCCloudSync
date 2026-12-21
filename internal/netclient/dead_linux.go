package netclient

import (
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// closeWhenDead sets TCP_USER_TIMEOUT: the kernel closes the connection once sent data or keep-alive checks have gone
// unanswered for this long.
func closeWhenDead(after time.Duration) func(network, address string, c syscall.RawConn) error {
	return func(_, _ string, c syscall.RawConn) error {
		// a kernel without the option only means slower recovery, so a failure isn't an error
		return c.Control(func(fd uintptr) {
			unix.SetsockoptInt(int(fd), unix.IPPROTO_TCP, unix.TCP_USER_TIMEOUT, int(after.Milliseconds()))
		})
	}
}
