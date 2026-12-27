// Package testnet gives tests a connection to a test cloud that they can cut and connect again.
package testnet

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
)

// Line is a connection. While Down is set, no request gets an answer. While Status is set, the cloud answers every
// request with that status, as when it's busy.
type Line struct {
	Down   atomic.Bool
	Status atomic.Int32
	// Before, if set, is called with each request before it's sent.
	Before func(*http.Request)
}

// Client sends its requests over the connection.
func (l *Line) Client() *http.Client { return &http.Client{Transport: l} }

func (l *Line) RoundTrip(req *http.Request) (*http.Response, error) {
	if l.Before != nil {
		l.Before(req)
	}
	status := int(l.Status.Load())
	if down := l.Down.Load(); down || status != 0 {
		if req.Body != nil {
			req.Body.Close()
		}
		if down {
			return nil, errors.New("network is unreachable")
		}
		return &http.Response{StatusCode: status, Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1, Header: http.Header{},
			Body: io.NopCloser(strings.NewReader("")), Request: req}, nil
	}
	return http.DefaultTransport.RoundTrip(req)
}
