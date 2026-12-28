//go:build linux

// Package background does work that nobody is waiting for in a second program, the helper, at the lowest priority for the
// processor and for the drive: uploads, downloads and checksums. Whatever else the MPC does goes first, and when it does
// nothing, the helper runs at full speed.
//
// It's a program and not a thread because Go stops all threads now and then to clean up memory. A low-priority thread that
// doesn't get its turn would hold up all the others, and with them any file that MPC opens. Encryption, which is most of
// the work of a transfer, also runs on threads that a Go program can't choose.
//
// The service decides everything: what's sent, when to try again, and where to carry on. The helper gets single jobs,
// which are one HTTP request or one checksum. A job that the helper can't do is done by the service itself.
//
// For each job, the service makes a pair of connected sockets. It keeps one, and passes the other to the helper with the
// file, already open. The request, with its sign-in, goes through that socket, so it never shows in a list of
// programs. Closing the socket cancels the job, and when the helper ends, the service sees it at once.
package background

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"mpccloudsync.com/cloudsync/internal/cloud"
	"mpccloudsync.com/cloudsync/internal/netclient"
)

// Arg is the first argument of the helper. A program that uses this package calls Main at once when it's started with it.
const Arg = "background-work"

const (
	lowest   = 19 // processor priority ("nice"), from -20 (first) to 19 (last)
	normal   = 0
	ioNormal = 2<<13 | 4 // drive priority: the usual class, in the middle
	ioIdle   = 3 << 13   // only when no other program uses the drive

	keepFor     = 2 * time.Minute // how long the helper is kept without work, because it uses memory
	startWithin = 30 * time.Second
	restFor     = time.Minute // after the helper failed, how long the service does the work itself
)

// errHelper: the helper couldn't start, or ended before it answered. It says nothing about the cloud or the file.
var errHelper = errors.New("the background program ended")

// Helper starts the second program when there's work, and ends it when there hasn't been any for a while. It ends by itself
// when the service does.
type Helper struct {
	Logf func(string, ...any)

	mu     sync.Mutex
	ctl    *net.UnixConn // nil: not running
	pid    int
	jobs   int
	urgent int // jobs that MPC is waiting for
	idle   *time.Timer
	rest   time.Time // don't use it before then
}

type request struct {
	Kind   string // "http" or "hash"
	Cloud  string `json:",omitempty"` // hash: which cloud's checksum
	Method string `json:",omitempty"`
	URL    string `json:",omitempty"`
	Host   string `json:",omitempty"`
	Header http.Header
	Off, N int64 // the part of the file to send
	Body   bool
}

type answer struct {
	Err    string // the request failed, or the file couldn't be read
	Hash   string
	Status int
	Proto  string
	Header http.Header
	Length int64
}

func (h *Helper) logf(f string, v ...any) {
	if h.Logf != nil {
		h.Logf(f, v...)
	}
}

// Transport sends requests through the helper. A request that MPC is waiting for (cloud.WithHurry) goes out from the service.
func (h *Helper) Transport() http.RoundTripper {
	return &transport{h: h, direct: netclient.Bulk().Transport}
}

type transport struct {
	h      *Helper
	direct http.RoundTripper
}

func (t *transport) CloseIdleConnections() {
	if c, ok := t.direct.(interface{ CloseIdleConnections() }); ok {
		c.CloseIdleConnections()
	}
}

func (t *transport) RoundTrip(req *http.Request) (*http.Response, error) {
	if cloud.HurryOf(req.Context()).Is() {
		return t.direct.RoundTrip(req)
	}
	r := request{Kind: "http", Method: req.Method, URL: req.URL.String(), Host: req.Host, Header: req.Header}
	var file *os.File
	if req.Body != nil && req.Body != http.NoBody {
		defer req.Body.Close()
		f, off, own, err := fileOf(req)
		if err != nil {
			return nil, err
		}
		if own {
			defer f.Close()
		}
		file, r.Body, r.Off, r.N = f, true, off, req.ContentLength
	}
	j, a, err := t.h.start(req.Context(), r, file)
	if errors.Is(err, errHelper) {
		again := req.Clone(req.Context())
		if file != nil {
			again.Body = io.NopCloser(io.NewSectionReader(file, r.Off, r.N))
		}
		return t.direct.RoundTrip(again)
	}
	if err != nil {
		return nil, err
	}
	if a.Err != "" {
		j.end()
		return nil, errors.New(a.Err)
	}
	return &http.Response{Status: fmt.Sprintf("%d %s", a.Status, http.StatusText(a.Status)), StatusCode: a.Status, Proto: a.Proto,
		ProtoMajor: 1, ProtoMinor: 1, Header: a.Header, ContentLength: a.Length, Body: &body{j: j}, Request: req}, nil
}

// fileOf is the file that a request sends, and where in it the request's part starts. A body that isn't part of a file is
// put in one that's only in memory (own).
func fileOf(req *http.Request) (f *os.File, off int64, own bool, err error) {
	if p, ok := req.Body.(*cloud.Part); ok {
		if r, off, _ := p.Outer(); r != nil {
			if f, ok := r.(*os.File); ok {
				return f, off, false, nil
			}
		}
	}
	fd, err := unix.MemfdCreate("request", unix.MFD_CLOEXEC)
	if err != nil {
		return nil, 0, false, err
	}
	f = os.NewFile(uintptr(fd), "request")
	n, err := io.Copy(f, req.Body)
	if err == nil && req.ContentLength >= 0 && n != req.ContentLength {
		err = fmt.Errorf("the request has %d bytes instead of %d", n, req.ContentLength)
	}
	if err != nil {
		f.Close()
		return nil, 0, false, err
	}
	req.ContentLength = n
	return f, 0, true, nil
}

// Hash works out f's checksum in the form that a cloud ("onedrive", "gdrive") uses. If it fails and ctx hasn't ended, the
// caller works it out itself.
func (h *Helper) Hash(ctx context.Context, kind string, f *os.File) (string, error) {
	j, a, err := h.start(ctx, request{Kind: "hash", Cloud: kind}, f)
	if err != nil {
		return "", err
	}
	j.end()
	if a.Err != "" {
		return "", errors.New(a.Err)
	}
	return a.Hash, nil
}

// job is one piece of work at the helper.
type job struct {
	h    *Helper
	conn *net.UnixConn
	ctx  context.Context
	done chan struct{}
	once sync.Once
}

func (j *job) end() {
	j.once.Do(func() {
		close(j.done)
		j.conn.Close()
		j.h.finished()
	})
}

// start hands a job to the helper and waits for its answer.
func (h *Helper) start(ctx context.Context, r request, f *os.File) (*job, answer, error) {
	var a answer
	if err := ctx.Err(); err != nil {
		return nil, a, err
	}
	ours, theirs, err := pair(unix.SOCK_STREAM)
	if err != nil {
		return nil, a, fmt.Errorf("%w: %v", errHelper, err)
	}
	conn, err := unixConn(ours)
	if err != nil {
		theirs.Close()
		return nil, a, fmt.Errorf("%w: %v", errHelper, err)
	}
	err = h.give(theirs, f)
	theirs.Close()
	if err != nil {
		conn.Close()
		return nil, a, fmt.Errorf("%w: %v", errHelper, err)
	}
	j := &job{h: h, conn: conn, ctx: ctx, done: make(chan struct{})}
	go j.watch(cloud.HurryOf(ctx))
	if err = send(conn, r); err == nil {
		err = receive(conn, &a)
	}
	if err != nil {
		j.end()
		if ctx.Err() != nil {
			return nil, a, ctx.Err()
		}
		h.failed(err)
		return nil, a, fmt.Errorf("%w: %v", errHelper, err)
	}
	return j, a, nil
}

// watch cancels the job when its context ends. When MPC opens the file that the job is for, the helper gets normal priority
// until the job is done.
func (j *job) watch(hurry *cloud.Hurry) {
	select {
	case <-j.done:
		return
	case <-j.ctx.Done():
		j.conn.SetDeadline(time.Unix(1, 0))
		j.conn.CloseWrite()
		return
	case <-hurry.C():
	}
	j.h.raise(1)
	defer j.h.raise(-1)
	select {
	case <-j.done:
	case <-j.ctx.Done():
		j.conn.SetDeadline(time.Unix(1, 0))
		j.conn.CloseWrite()
	}
}

// give passes a job's socket and file to the helper, which it starts if necessary.
func (h *Helper) give(s, f *os.File) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if time.Now().Before(h.rest) {
		return errors.New("it failed a moment ago")
	}
	if h.ctl == nil {
		if err := h.launch(); err != nil {
			h.rest = time.Now().Add(restFor)
			h.logf("the background program can't start, so the service does its work for now: %v", err)
			return err
		}
	}
	fds := []int{int(s.Fd())}
	if f != nil {
		fds = append(fds, int(f.Fd()))
	}
	if _, _, err := h.ctl.WriteMsgUnix([]byte{1}, unix.UnixRights(fds...), nil); err != nil {
		h.closeLocked()
		return err
	}
	if h.idle != nil {
		h.idle.Stop()
	}
	h.jobs++
	return nil
}

func (h *Helper) finished() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.jobs--
	if h.jobs == 0 && h.ctl != nil {
		ctl := h.ctl
		h.idle = time.AfterFunc(keepFor, func() {
			h.mu.Lock()
			defer h.mu.Unlock()
			if h.jobs == 0 && h.ctl == ctl {
				h.closeLocked()
			}
		})
	}
}

// failed: the helper ended during a job, or gave no answer that makes sense.
func (h *Helper) failed(err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.ctl != nil {
		h.logf("the background program ended, so the service does its work for now: %v", err)
		h.rest = time.Now().Add(restFor)
		h.closeLocked()
	}
}

func (h *Helper) closeLocked() {
	if h.ctl != nil {
		h.ctl.Close() // the helper ends when it sees this
		h.ctl, h.pid = nil, 0
	}
}

// Close ends the helper.
func (h *Helper) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closeLocked()
}

// Pid is the helper's process, or 0 while it isn't running.
func (h *Helper) Pid() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.pid
}

// raise adds n to the number of jobs that MPC is waiting for, and gives the helper normal priority while there are any. The
// helper is a process group of its own, so Linux changes all its threads at once.
func (h *Helper) raise(n int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	before := h.urgent > 0
	h.urgent += n
	if now := h.urgent > 0; now != before && h.pid != 0 {
		h.priorityLocked(now)
	}
}

func (h *Helper) priorityLocked(high bool) {
	nice, io := lowest, ioIdle
	if high {
		nice, io = normal, ioNormal
	}
	err := unix.Setpriority(unix.PRIO_PGRP, h.pid, nice)
	if e := setIOPriority(ioprioGroup, h.pid, io); err == nil {
		err = e
	}
	if err != nil && err != unix.ESRCH {
		h.logf("the background program's priority can't be changed: %v", err)
	}
}

func (h *Helper) launch() error {
	ours, theirs, err := pair(unix.SOCK_SEQPACKET)
	if err != nil {
		return err
	}
	defer theirs.Close()
	// /proc/self/exe is this very program, also after an update replaced the file. The first argument is the name in a list
	// of programs, and what the restore command looks for.
	cmd := exec.Command("/proc/self/exe", Arg)
	cmd.Args[0] = os.Args[0]
	cmd.Dir = "/"
	cmd.Stderr = os.Stderr
	cmd.ExtraFiles = []*os.File{theirs} // number 3
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		ours.Close()
		return err
	}
	go cmd.Wait()
	if h.ctl, err = unixConn(ours); err != nil {
		cmd.Process.Kill()
		return err
	}
	// it says when it's ready: before that, it would still change its own priority
	h.ctl.SetReadDeadline(time.Now().Add(startWithin))
	if _, err := h.ctl.Read(make([]byte, 1)); err != nil {
		h.closeLocked()
		cmd.Process.Kill()
		return fmt.Errorf("it didn't get ready: %w", err)
	}
	h.pid = cmd.Process.Pid
	if h.urgent > 0 {
		h.priorityLocked(true)
	}
	return nil
}

// body is a response's content, which arrives in pieces: a length and that many bytes. A length of 0 is the end, and
// cutOff is followed by why it stopped too early.
type body struct {
	j    *job
	left uint32
	err  error
}

const cutOff = 1<<32 - 1

func (b *body) Read(p []byte) (int, error) {
	if b.err != nil {
		return 0, b.err
	}
	if len(p) == 0 {
		return 0, nil
	}
	if b.left == 0 {
		var n [4]byte
		if _, err := io.ReadFull(b.j.conn, n[:]); err != nil {
			return 0, b.fail(err)
		}
		switch b.left = binary.LittleEndian.Uint32(n[:]); b.left {
		case 0:
			b.err = io.EOF
			b.j.end()
			return 0, io.EOF
		case cutOff:
			var a answer
			if err := receive(b.j.conn, &a); err != nil {
				return 0, b.fail(err)
			}
			b.left = 0
			return 0, b.fail(errors.New(a.Err))
		}
	}
	n, err := b.j.conn.Read(p[:min(len(p), int(min(b.left, 1<<30)))])
	b.left -= uint32(n)
	if err != nil {
		return n, b.fail(err)
	}
	return n, nil
}

func (b *body) fail(err error) error {
	if b.j.ctx.Err() != nil {
		err = b.j.ctx.Err()
	} else if err == io.EOF {
		err = io.ErrUnexpectedEOF
	}
	b.err = err
	b.j.end()
	return err
}

func (b *body) Close() error {
	if b.err == nil {
		b.err = errors.New("read after close")
	}
	b.j.end()
	return nil
}

// ---- both ends ----

// send writes v as JSON after its length, and receive reads it.
func send(w io.Writer, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = w.Write(append(binary.LittleEndian.AppendUint32(nil, uint32(len(b))), b...))
	return err
}

func receive(r io.Reader, v any) error {
	var n [4]byte
	if _, err := io.ReadFull(r, n[:]); err != nil {
		return err
	}
	size := binary.LittleEndian.Uint32(n[:])
	if size > 4<<20 {
		return errors.New("a message that's too long")
	}
	b := make([]byte, size)
	if _, err := io.ReadFull(r, b); err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

func pair(kind int) (a, b *os.File, err error) {
	fd, err := unix.Socketpair(unix.AF_UNIX, kind|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return nil, nil, err
	}
	return os.NewFile(uintptr(fd[0]), "job"), os.NewFile(uintptr(fd[1]), "job"), nil
}

// unixConn takes f over.
func unixConn(f *os.File) (*net.UnixConn, error) {
	defer f.Close()
	c, err := net.FileConn(f)
	if err != nil {
		return nil, err
	}
	u, ok := c.(*net.UnixConn)
	if !ok {
		c.Close()
		return nil, errors.New("not a Unix socket")
	}
	return u, nil
}

const (
	ioprioThread = 1 // or a process's first thread
	ioprioGroup  = 2
)

func setIOPriority(which, who, prio int) error {
	if _, _, e := unix.Syscall(unix.SYS_IOPRIO_SET, uintptr(which), uintptr(who), uintptr(prio)); e != 0 {
		return e
	}
	return nil
}

func parseURL(s string) *url.URL {
	u, err := url.Parse(s)
	if err != nil {
		return &url.URL{}
	}
	return u
}
