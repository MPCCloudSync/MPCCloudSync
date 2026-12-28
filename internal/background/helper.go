//go:build linux

package background

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"runtime/debug"
	"syscall"

	"golang.org/x/sys/unix"

	"mpccloudsync.com/cloudsync/internal/cloud"
	"mpccloudsync.com/cloudsync/internal/gdrive"
	"mpccloudsync.com/cloudsync/internal/lowio"
	"mpccloudsync.com/cloudsync/internal/netclient"
	"mpccloudsync.com/cloudsync/internal/onedrive"
)

// ready is set once the helper has its low priority.
const ready = "MPCCLOUDSYNC_BACKGROUND"

// Main is the helper. It returns when the service ends or doesn't need it anymore.
func Main() {
	if os.Getenv(ready) == "" {
		// Linux keeps a priority for each thread, and several are running by now. So this sets it for one of them and starts
		// the program again there: that thread is the only one left, and all the new ones get its priority.
		runtime.LockOSThread()
		if err := unix.Setpriority(unix.PRIO_PROCESS, 0, lowest); err != nil {
			fmt.Fprintln(os.Stderr, "mpccloudsync: background program: processor priority:", err)
		}
		if err := lowio.Set(lowio.Thread, 0, lowio.Idle); err != nil {
			fmt.Fprintln(os.Stderr, "mpccloudsync: background program: drive priority:", err)
		}
		// Whatever else was open in the service without the setting that closes it here. A folder's connection to Linux would
		// keep that folder waiting if the service crashed.
		unix.CloseRange(4, 1<<32-1, unix.CLOSE_RANGE_CLOEXEC)
		err := syscall.Exec("/proc/self/exe", os.Args, append(os.Environ(), ready+"=1"))
		fmt.Fprintln(os.Stderr, "mpccloudsync: background program:", err)
		os.Exit(1)
	}
	// Linux tells the helper to stop at the same time as the service. The service may have to finish something first, so the
	// helper waits for it: it ends when the service's side of the socket closes.
	signal.Ignore(syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	debug.SetGCPercent(50) // it has little in memory, and should remain small
	unix.CloseOnExec(3)
	ctl, err := unixConn(os.NewFile(3, "control"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "mpccloudsync: background program:", err)
		os.Exit(1)
	}
	if _, err := ctl.Write([]byte{1}); err != nil { // ready
		return
	}
	w := worker{transport: netclient.Bulk().Transport}
	msg, oob := make([]byte, 16), make([]byte, unix.CmsgSpace(4*4))
	for {
		n, on, _, _, err := ctl.ReadMsgUnix(msg, oob)
		if err != nil || n == 0 {
			return
		}
		var files []*os.File
		if cm, err := unix.ParseSocketControlMessage(oob[:on]); err == nil {
			for _, m := range cm {
				fds, _ := unix.ParseUnixRights(&m)
				for _, fd := range fds {
					unix.CloseOnExec(fd)
					files = append(files, os.NewFile(uintptr(fd), "file"))
				}
			}
		}
		go w.job(files)
	}
}

type worker struct{ transport http.RoundTripper }

func (w worker) job(files []*os.File) {
	if len(files) == 0 {
		return
	}
	var f *lowio.Reader
	if len(files) > 1 {
		f = lowio.NewReader(files[1])
		defer f.Close()
	}
	conn, err := unixConn(files[0])
	if err != nil {
		return
	}
	defer conn.Close()
	var r request
	if receive(conn, &r) != nil {
		return
	}
	// the service sends nothing more, so anything that arrives is the end of the job
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		conn.Read(make([]byte, 1))
		cancel()
	}()
	if r.Kind == "hash" {
		var a answer
		if a.Hash, err = checksum(ctx, r.Cloud, f); err != nil {
			a.Err = err.Error()
		}
		send(conn, a)
		return
	}
	w.request(ctx, conn, r, f)
}

func (w worker) request(ctx context.Context, conn io.Writer, r request, f *lowio.Reader) {
	req := (&http.Request{Method: r.Method, URL: parseURL(r.URL), Host: r.Host, Header: r.Header, Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1}).WithContext(ctx)
	if req.Header == nil {
		req.Header = http.Header{}
	}
	if r.Body && f != nil {
		// GetBody lets the request be sent again when a connection that was kept turns out to be closed
		req.GetBody = func() (io.ReadCloser, error) { return cloud.NewPart(f, r.Off, r.N), nil }
		req.Body, _ = req.GetBody()
		if req.ContentLength = r.N; r.N == 0 {
			req.Body = http.NoBody
		}
	}
	resp, err := w.transport.RoundTrip(req)
	if err != nil {
		send(conn, answer{Err: err.Error()})
		return
	}
	defer resp.Body.Close()
	if send(conn, answer{Status: resp.StatusCode, Proto: resp.Proto, Header: resp.Header, Length: resp.ContentLength}) != nil {
		return
	}
	buf := make([]byte, 4+64<<10)
	for {
		n, err := resp.Body.Read(buf[4:])
		if n > 0 {
			binary.LittleEndian.PutUint32(buf, uint32(n))
			if _, err := conn.Write(buf[:4+n]); err != nil {
				return
			}
		}
		if err == io.EOF {
			binary.LittleEndian.PutUint32(buf, 0)
			conn.Write(buf[:4])
			return
		}
		if err != nil {
			binary.LittleEndian.PutUint32(buf, cutOff)
			conn.Write(buf[:4])
			send(conn, answer{Err: err.Error()})
			return
		}
	}
}

// checksum reads f from its start, wherever the service is in it.
func checksum(ctx context.Context, kind string, f *lowio.Reader) (string, error) {
	if f == nil {
		return "", fmt.Errorf("no file")
	}
	r := &stoppable{ctx, io.NewSectionReader(f, 0, 1<<62)}
	switch kind {
	case "onedrive":
		return (&onedrive.Client{}).HashFile(r)
	case "gdrive":
		return (&gdrive.Client{}).HashFile(r)
	}
	return "", fmt.Errorf("unknown cloud %q", kind)
}

type stoppable struct {
	ctx context.Context
	r   io.Reader
}

func (s *stoppable) Read(p []byte) (int, error) {
	if err := s.ctx.Err(); err != nil {
		return 0, err
	}
	return s.r.Read(p)
}
