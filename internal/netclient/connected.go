package netclient

import (
	"context"
	"io"
	"net"
	"net/http"
	"time"
)

// Connected reports whether this device is on a network: a cable or Wi-Fi is connected and has an address. It doesn't say
// whether the internet can be reached.
func Connected() bool {
	ifs, err := net.Interfaces()
	if err != nil {
		return true // not known, so requests find out
	}
	for _, i := range ifs {
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagRunning == 0 || i.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := i.Addrs()
		if err != nil {
			return true
		}
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && n.IP.IsGlobalUnicast() {
				return true
			}
		}
	}
	return false
}

// Do sends req. If within isn't 0, the answer has to start in that time. Reading the rest of it has no limit.
func Do(cl *http.Client, req *http.Request, within time.Duration) (*http.Response, error) {
	if within == 0 {
		return cl.Do(req)
	}
	ctx, cancel := context.WithCancel(req.Context())
	t := time.AfterFunc(within, cancel)
	resp, err := cl.Do(req.WithContext(ctx))
	if !t.Stop() && err == nil { // the answer came just as the time was up
		resp.Body.Close()
		err = context.DeadlineExceeded
	}
	if err != nil {
		cancel()
		return nil, err
	}
	resp.Body = &body{resp.Body, cancel}
	return resp, nil
}

type body struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b *body) Close() error {
	err := b.ReadCloser.Close()
	b.cancel()
	return err
}
