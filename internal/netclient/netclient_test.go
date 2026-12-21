package netclient

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// A connection that stops being answered, as after the MPC gets a new network address, is replaced soon. The firewall
// drops one connection's packets; new connections work, as they do from the new address.
func TestDeadConnectionIsReplaced(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root for iptables")
	}
	if _, err := exec.LookPath("iptables"); err != nil {
		t.Skip("no iptables")
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok") }))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	t.Cleanup(srv.CloseClientConnections)
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(srv.URL, "https://"))

	// recovered says how long requests failed for, and whether one got through within limit
	recovered := func(t *testing.T, tr *http.Transport, limit time.Duration) (time.Duration, bool) {
		tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} // the test server's own certificate
		cl := &http.Client{Transport: tr, Timeout: time.Second}
		var local string
		get := func() error {
			ctx := httptrace.WithClientTrace(context.Background(), &httptrace.ClientTrace{GotConn: func(i httptrace.GotConnInfo) { local = i.Conn.LocalAddr().String() }})
			req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL, nil)
			resp, err := cl.Do(req)
			if err != nil {
				return err
			}
			defer resp.Body.Close()
			io.Copy(io.Discard, resp.Body)
			if resp.ProtoMajor != 2 {
				t.Fatalf("HTTP/%d, but the clouds use HTTP/2", resp.ProtoMajor)
			}
			return nil
		}
		if err := get(); err != nil {
			t.Fatal(err)
		}
		_, from, _ := net.SplitHostPort(local)
		rule := []string{"INPUT", "-p", "tcp", "--sport", from, "--dport", port, "-j", "DROP"}
		if out, err := exec.Command("iptables", append([]string{"-w", "-I"}, rule...)...).CombinedOutput(); err != nil {
			t.Skipf("iptables: %v %s", err, out)
		}
		defer exec.Command("iptables", append([]string{"-w", "-D"}, rule...)...).Run()
		for start := time.Now(); ; {
			err := get()
			if took := time.Since(start); err == nil || took > limit {
				return took, err == nil
			}
		}
	}
	t.Run("ours", func(t *testing.T) {
		took, ok := recovered(t, apiTransport(3*time.Second), 15*time.Second)
		if !ok {
			t.Fatalf("still using the dead connection after %v", took)
		}
		t.Logf("replaced after %v", took)
	})
	// the reason this package exists: if this ever recovers by itself, Go has changed and the fix may not be needed
	t.Run("without it", func(t *testing.T) {
		tr := http.DefaultTransport.(*http.Transport).Clone()
		if took, ok := recovered(t, tr, 15*time.Second); ok {
			t.Logf("a plain client recovered after %v", took)
		} else {
			t.Logf("a plain client still used the dead connection after %v", took)
		}
	})
}

// The real clients have the limit on, not just the test's.
func TestClientsUseTheDialer(t *testing.T) {
	for name, cl := range map[string]*http.Client{"API": API(time.Minute), "Bulk": Bulk()} {
		if tr, ok := cl.Transport.(*http.Transport); !ok || tr.DialContext == nil {
			t.Errorf("%s doesn't use the dialer that closes dead connections", name)
		}
	}
	if a, b := API(time.Minute), API(30*time.Second); a.Transport != b.Transport {
		t.Error("API clients don't share connections")
	}
}
