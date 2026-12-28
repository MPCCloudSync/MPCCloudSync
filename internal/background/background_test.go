//go:build linux

package background

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"mpccloudsync.com/cloudsync/internal/cloud"
	"mpccloudsync.com/cloudsync/internal/gdrive"
	"mpccloudsync.com/cloudsync/internal/lowio"
	"mpccloudsync.com/cloudsync/internal/onedrive"
)

// The helper is this test program, started again.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == Arg {
		Main()
		return
	}
	os.Exit(m.Run())
}

func helper(t *testing.T) *Helper {
	h := &Helper{Logf: t.Logf}
	t.Cleanup(h.Close)
	return h
}

func bigFile(t *testing.T, size int) (*os.File, []byte) {
	b := make([]byte, size)
	rand.New(rand.NewSource(int64(size))).Read(b)
	name := filepath.Join(t.TempDir(), "big.wav")
	if err := os.WriteFile(name, b, 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	return f, b
}

// prios are the priorities of each of a program's threads: "processor/drive".
func prios(t *testing.T, pid int) map[string]int {
	out := map[string]int{}
	tasks, _ := filepath.Glob(fmt.Sprintf("/proc/%d/task/*", pid))
	for _, task := range tasks {
		b, err := os.ReadFile(task + "/stat")
		if err != nil {
			continue // it just ended
		}
		f := strings.Fields(string(b[bytes.LastIndexByte(b, ')')+1:]))
		tid, _ := strconv.Atoi(filepath.Base(task))
		io, _, e := unix.Syscall(unix.SYS_IOPRIO_GET, lowio.Thread, uintptr(tid), 0)
		if e != 0 {
			continue
		}
		out[f[16]+"/"+strconv.Itoa(int(io)>>13)]++
	}
	if len(out) == 0 {
		t.Fatalf("no threads in %d", pid)
	}
	return out
}

func eventually(t *testing.T, what string, f func() bool) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if f() {
			return
		}
	}
	t.Fatalf("timed out: %s", what)
}

func TestChecksumIsTheSame(t *testing.T) {
	h := helper(t)
	f, b := bigFile(t, 5<<20+123)
	f.Seek(1000, io.SeekStart) // wherever the service is in it
	for kind, own := range map[string]cloud.Provider{"onedrive": &onedrive.Client{}, "gdrive": &gdrive.Client{}} {
		want, _ := own.HashFile(bytes.NewReader(b))
		got, err := h.Hash(context.Background(), kind, f)
		if err != nil || got != want {
			t.Errorf("%s: %q %v, want %q", kind, got, err, want)
		}
	}
	if at, _ := f.Seek(0, io.SeekCurrent); at != 1000 {
		t.Errorf("the file was moved to %d", at)
	}
	if _, err := h.Hash(context.Background(), "another", f); err == nil {
		t.Error("a checksum for a cloud that there isn't")
	}
}

// Every thread of the helper has the lowest priorities, and none of the service's. While MPC waits for a file, the helper's
// are normal.
func TestPriorities(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root to raise a priority")
	}
	h := helper(t)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
		w.(http.Flusher).Flush()
		<-release
		w.Write([]byte("end"))
	}))
	defer srv.Close()
	hurry := cloud.NewHurry(false)
	get := func(ctx context.Context) *http.Response {
		req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL, nil)
		resp, err := (&http.Client{Transport: h.Transport()}).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	a, b := get(cloud.WithHurry(context.Background(), hurry)), get(context.Background())
	pid := h.Pid()
	if p := prios(t, pid); len(p) != 1 || p["19/3"] < 3 {
		t.Fatalf("the helper's threads: %v", p)
	}
	hurry.Start()
	eventually(t, "normal priority", func() bool { p := prios(t, pid); return len(p) == 1 && p["0/2"] > 0 })
	close(release)
	io.Copy(io.Discard, a.Body)
	a.Body.Close()
	eventually(t, "low priority again", func() bool { p := prios(t, pid); return len(p) == 1 && p["19/3"] > 0 })
	io.Copy(io.Discard, b.Body)
	b.Body.Close()
	for p := range prios(t, os.Getpid()) {
		if strings.HasPrefix(p, "19/") || strings.HasSuffix(p, "/3") {
			t.Errorf("a thread of the service has priority %s", p)
		}
	}
	if h.Pid() != pid {
		t.Error("the helper was started again")
	}
}

func TestRequests(t *testing.T) {
	h := helper(t)
	f, content := bigFile(t, 3<<20)
	var from sync.Map
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		from.Store(r.RemoteAddr, true)
		switch r.URL.Path {
		case "/put":
			b, _ := io.ReadAll(r.Body)
			w.Header().Set("X-Same", strconv.FormatBool(bytes.Equal(b, content[1<<20:2<<20]) && r.ContentLength == 1<<20 &&
				r.Header.Get("Content-Range") == "bytes 1-2/3" && r.Header.Get("Authorization") == "Bearer abc"))
			w.WriteHeader(202)
			io.WriteString(w, `{"next":1}`)
		case "/small":
			b, _ := io.ReadAll(r.Body)
			w.Write(append([]byte("got "), b...))
		case "/empty":
			b, _ := io.ReadAll(r.Body)
			fmt.Fprint(w, len(b), r.ContentLength)
		case "/moved":
			http.Redirect(w, r, "/get", 302)
		case "/get":
			w.Header().Set("Content-Length", strconv.Itoa(len(content)))
			w.Write(content)
		case "/cut":
			w.Header().Set("Content-Length", strconv.Itoa(len(content)))
			w.Write(content[:2<<20])
			w.(http.Flusher).Flush()
			c, _, _ := w.(http.Hijacker).Hijack()
			c.Close()
		default:
			http.Error(w, "no such file", 404)
		}
	}))
	defer srv.Close()
	cl := &http.Client{Transport: h.Transport()}
	do := func(method, path string, body io.Reader, n int64) (*http.Response, []byte, error) {
		req, _ := http.NewRequest(method, srv.URL+path, body)
		req.Header.Set("Content-Range", "bytes 1-2/3")
		req.Header.Set("Authorization", "Bearer abc")
		if n >= 0 {
			req.ContentLength = n
		}
		resp, err := cl.Do(req)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		return resp, b, err
	}
	if resp, b, err := do("PUT", "/put", cloud.NewPart(f, 1<<20, 1<<20), 1<<20); err != nil || resp.StatusCode != 202 || resp.Header.Get("X-Same") != "true" || string(b) != `{"next":1}` {
		t.Errorf("a part of a file: %v %s %v", resp, b, err)
	}
	if _, b, err := do("POST", "/small", strings.NewReader("in memory"), -1); err != nil || string(b) != "got in memory" {
		t.Errorf("something in memory: %q %v", b, err)
	}
	if _, b, err := do("PUT", "/empty", cloud.NewPart(f, 0, 0), 0); err != nil || string(b) != "0 0" {
		t.Errorf("an empty file: %q %v", b, err)
	}
	for _, p := range []string{"/get", "/moved"} {
		if resp, b, err := do("GET", p, nil, -1); err != nil || !bytes.Equal(b, content) || resp.ContentLength != int64(len(content)) {
			t.Errorf("%s: %d bytes, length %d, %v", p, len(b), resp.ContentLength, err)
		}
	}
	if resp, b, _ := do("GET", "/none", nil, -1); resp.StatusCode != 404 || !strings.Contains(string(b), "no such file") {
		t.Errorf("an error from the cloud: %v %s", resp, b)
	}
	if _, b, err := do("GET", "/cut", nil, -1); err == nil || len(b) != 2<<20 || !bytes.Equal(b, content[:2<<20]) {
		t.Errorf("cut off: %d bytes, %v", len(b), err)
	}
	n := 0
	from.Range(func(any, any) bool { n++; return true })
	if n > 2 { // a second one after the one that was cut off
		t.Errorf("%d connections for requests one after the other", n)
	}
	srv.Close()
	req, _ := http.NewRequest("GET", srv.URL+"/get", nil)
	if _, err := cl.Do(req); err == nil || errors.Is(err, errHelper) {
		t.Errorf("without a server: %v", err)
	}
	if h.Pid() == 0 {
		t.Error("the helper ended because the cloud can't be reached")
	}
}

func TestManyAtOnce(t *testing.T) {
	h := helper(t)
	f, content := bigFile(t, 2<<20)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.Copy(w, r.Body) }))
	defer srv.Close()
	want, _ := (&gdrive.Client{}).HashFile(bytes.NewReader(content))
	cl := &http.Client{Transport: h.Transport()}
	var wg sync.WaitGroup
	for i := 0; i < 40; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if i%4 == 0 {
				if got, err := h.Hash(context.Background(), "gdrive", f); err != nil || got != want {
					t.Errorf("checksum: %q %v", got, err)
				}
				return
			}
			off := int64(i) << 10
			req, _ := http.NewRequest("PUT", srv.URL, cloud.NewPart(f, off, 1<<20))
			req.ContentLength = 1 << 20
			resp, err := cl.Do(req)
			if err != nil {
				t.Error(err)
				return
			}
			defer resp.Body.Close()
			if b, err := io.ReadAll(resp.Body); err != nil || !bytes.Equal(b, content[off:off+1<<20]) {
				t.Errorf("%d: %d bytes, %v", i, len(b), err)
			}
		}()
	}
	wg.Wait()
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.jobs != 0 || h.urgent != 0 {
		t.Errorf("%d jobs and %d urgent ones are left", h.jobs, h.urgent)
	}
}

// The helper ends unexpectedly: the service sends the request itself, and does the work for a while.
func TestHelperEnds(t *testing.T) {
	h := helper(t)
	f, content := bigFile(t, 1<<20)
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if n.Add(1) == 1 {
			unix.Kill(h.Pid(), unix.SIGKILL)
			time.Sleep(200 * time.Millisecond)
		}
		fmt.Fprint(w, bytes.Equal(b, content))
	}))
	defer srv.Close()
	cl := &http.Client{Transport: h.Transport()}
	put := func() {
		t.Helper()
		req, _ := http.NewRequest("PUT", srv.URL, cloud.NewPart(f, 0, 1<<20))
		req.ContentLength = 1 << 20
		resp, err := cl.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if b, _ := io.ReadAll(resp.Body); string(b) != "true" {
			t.Fatalf("the server got something else: %s", b)
		}
	}
	put()
	if n.Load() != 2 || h.Pid() != 0 {
		t.Fatalf("%d requests, helper %d", n.Load(), h.Pid())
	}
	put()
	if h.Pid() != 0 {
		t.Error("started again at once")
	}
	if _, err := h.Hash(context.Background(), "gdrive", f); !errors.Is(err, errHelper) {
		t.Errorf("checksum: %v", err)
	}
	h.mu.Lock()
	h.rest = time.Time{}
	h.mu.Unlock()
	put()
	if h.Pid() == 0 {
		t.Error("not started again later")
	}
}

// It ends while a file downloads: that's an error after what arrived, so the download carries on from there.
func TestHelperEndsDuringDownload(t *testing.T) {
	h := helper(t)
	stop := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("first"))
		w.(http.Flusher).Flush()
		<-stop
	}))
	defer srv.Close()
	defer close(stop)
	resp, err := (&http.Client{Transport: h.Transport()}).Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b := make([]byte, 5)
	if _, err := io.ReadFull(resp.Body, b); err != nil || string(b) != "first" {
		t.Fatalf("%q %v", b, err)
	}
	unix.Kill(h.Pid(), unix.SIGKILL)
	if n, err := resp.Body.Read(b); err == nil || err == io.EOF {
		t.Fatalf("%d bytes, %v", n, err)
	}
}

func TestCancel(t *testing.T) {
	h := helper(t)
	seen, gone := make(chan bool, 1), make(chan bool, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/body" {
			w.WriteHeader(200)
			w.(http.Flusher).Flush()
		}
		seen <- true
		<-r.Context().Done()
		gone <- true
	}))
	defer srv.Close()
	for _, p := range []string{"/answer", "/body"} {
		ctx, cancel := context.WithCancel(context.Background())
		go func() { <-seen; cancel() }()
		req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+p, nil)
		resp, err := (&http.Client{Transport: h.Transport()}).Do(req)
		if err == nil {
			_, err = io.ReadAll(resp.Body)
			resp.Body.Close()
		}
		if !errors.Is(err, context.Canceled) {
			t.Errorf("%s: %v", p, err)
		}
		select {
		case <-gone:
		case <-time.After(10 * time.Second):
			t.Errorf("%s: the request goes on in the helper", p)
		}
	}
	if h.Pid() == 0 {
		t.Error("the helper ended")
	}
}

// The helper ends when the service does, and not before: Linux tells both to stop at once.
func TestEndsWithTheService(t *testing.T) {
	h := helper(t)
	f, _ := bigFile(t, 1000)
	if _, err := h.Hash(context.Background(), "gdrive", f); err != nil {
		t.Fatal(err)
	}
	pid := h.Pid()
	unix.Kill(pid, unix.SIGTERM)
	time.Sleep(200 * time.Millisecond)
	if _, err := h.Hash(context.Background(), "gdrive", f); err != nil || h.Pid() != pid {
		t.Fatalf("after SIGTERM: %v", err)
	}
	h.Close()
	eventually(t, "the helper ends", func() bool { return unix.Kill(pid, 0) == unix.ESRCH })
}

// The helper doesn't get what else is open in the service, such as a folder's connection to Linux.
func TestNothingElseIsOpen(t *testing.T) {
	f, _ := bigFile(t, 1000)
	other, err := unix.Dup(int(f.Fd())) // a copy that programs inherit
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(other)
	h := helper(t)
	g, _ := bigFile(t, 1000)
	if _, err := h.Hash(context.Background(), "gdrive", g); err != nil {
		t.Fatal(err)
	}
	fds, _ := filepath.Glob(fmt.Sprintf("/proc/%d/fd/*", h.Pid()))
	if len(fds) == 0 {
		t.Fatal("no open files at all")
	}
	for _, fd := range fds {
		if to, _ := os.Readlink(fd); to == f.Name() {
			t.Errorf("the helper has %s open", to)
		}
	}
}

// What MPC waits for doesn't go through the helper at all.
func TestHurryGoesDirect(t *testing.T) {
	h := helper(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok") }))
	defer srv.Close()
	req, _ := http.NewRequestWithContext(cloud.WithHurry(context.Background(), cloud.NewHurry(true)), "GET", srv.URL, nil)
	resp, err := (&http.Client{Transport: h.Transport()}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if h.Pid() != 0 {
		t.Error("the helper was started")
	}
}
