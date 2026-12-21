//go:build !linux

package netclient

import (
	"syscall"
	"time"
)

func closeWhenDead(time.Duration) func(network, address string, c syscall.RawConn) error { return nil }
