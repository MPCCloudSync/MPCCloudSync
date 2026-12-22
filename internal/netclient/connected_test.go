package netclient

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestDoLimitsOnlyTheStart(t *testing.T) {
	stop := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/never" {
			<-stop
			return
		}
		w.WriteHeader(200)
		w.(http.Flusher).Flush()
		time.Sleep(600 * time.Millisecond)
		io.WriteString(w, "late")
	}))
	defer srv.Close()
	defer close(stop)
	get := func(p string) (*http.Response, error) {
		req, _ := http.NewRequest("GET", srv.URL+p, nil)
		return Do(http.DefaultClient, req, 300*time.Millisecond)
	}
	began := time.Now()
	if _, err := get("/never"); err == nil || time.Since(began) > 5*time.Second {
		t.Errorf("no answer: %v after %v", err, time.Since(began))
	}
	resp, err := get("/slow")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if b, err := io.ReadAll(resp.Body); err != nil || string(b) != "late" {
		t.Errorf("a slow body: %q %v", b, err)
	}
}
