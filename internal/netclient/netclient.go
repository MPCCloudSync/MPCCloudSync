// Package netclient makes the HTTP clients that talk to the clouds. Their connections close soon after the other side
// stops answering, so a new network address (a new DHCP lease, or Wi-Fi to cable) holds syncing up for under a minute.
// Without that, a dead connection is used again for each request until the kernel gives up on it, about 15 minutes.
package netclient

import (
	"net"
	"net/http"
	"sync"
	"time"
)

// DeadAfter is how long sent data, or a check on a quiet connection, may go without an answer before the connection
// closes. It limits silence, not how long a transfer takes.
const DeadAfter = 30 * time.Second

func dialer(deadAfter time.Duration) *net.Dialer {
	return &net.Dialer{
		Timeout:         20 * time.Second,
		KeepAliveConfig: net.KeepAliveConfig{Enable: true, Idle: deadAfter / 2, Interval: deadAfter / 3, Count: 3},
		Control:         closeWhenDead(deadAfter),
	}
}

func apiTransport(deadAfter time.Duration) *http.Transport {
	return &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           dialer(deadAfter).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: time.Second,
		IdleConnTimeout:       90 * time.Second,
	}
}

var shared = sync.OnceValue(func() *http.Transport { return apiTransport(DeadAfter) })

// API is a client for short requests. All of them share their connections.
func API(timeout time.Duration) *http.Client {
	return &http.Client{Transport: shared(), Timeout: timeout}
}

// Bulk is a client for downloads and upload fragments, which have no overall timeout.
func Bulk() *http.Client {
	return &http.Client{Transport: &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           dialer(DeadAfter).DialContext,
		TLSHandshakeTimeout:   20 * time.Second,
		ResponseHeaderTimeout: 60 * time.Second,
		IdleConnTimeout:       90 * time.Second,
		MaxIdleConnsPerHost:   16, // Go keeps only two, so each of several small uploads would need a new connection
	}}
}
