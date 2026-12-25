package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"mpccloudsync.com/cloudsync/internal/fakegraph"
	"mpccloudsync.com/cloudsync/internal/testdir"
)

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{{"1.0.1", "1.0.0", true}, {"1.0.0", "1.0.1", false}, {"1.10.0", "1.9.9", true}, {"1.1", "1.0.9", true},
		{"1.0.0", "1.0.0", false}, {"v1.2.0", "1.1.9", true}, {"1.2.0-beta", "1.1.0", true}, {"1.0", "1.0.0", false}} {
		if got := newer(c.a, c.b); got != c.want {
			t.Errorf("newer(%q, %q) = %v", c.a, c.b, got)
		}
	}
}

// The check finds a newer version and the notices meant for this one, says nothing when up to date, and stops
// asking when turned off.
func TestUpdateCheck(t *testing.T) {
	var hits atomic.Int32
	body := atomic.Value{}
	body.Store(`{"version":"1.2.0","message":"Faster uploads.","notices":[{"text":"For 1.0.x","before":"1.1.0"},{"text":"For everyone"},{"text":"Old only","before":"1.0.0"}]}`)
	var agent atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		agent.Store(r.UserAgent())
		w.Write([]byte(body.Load().(string)))
	}))
	defer srv.Close()
	fg := fakegraph.New()
	fg.Start()
	defer fg.Close()
	a, err := New(Options{Dir: testdir.New(t), ClientID: "t", Authority: fg.URL(), Graph: fg.URL() + "/v1.0", NoMount: true, Logf: t.Logf,
		Version: "1.0.1", UpdateURL: srv.URL, StatsURL: "-", UpdateFirst: time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	if err := a.Start(ctx); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "first check", func() bool { return !a.Snapshot().Update.CheckedAt.IsZero() })
	u := a.Snapshot().Update
	if !u.On || u.Newer != "1.2.0" || u.Message != "Faster uploads." || u.Current != "1.0.1" {
		t.Fatalf("update: %+v", u)
	}
	if len(u.Notices) != 2 || u.Notices[0] != "For 1.0.x" || u.Notices[1] != "For everyone" {
		t.Fatalf("notices: %q", u.Notices)
	}
	if agent.Load() != "MPCCloudSync/1.0.1" {
		t.Fatalf("user agent %v", agent.Load())
	}

	// off: nothing shown, nothing asked, and it stays off after a restart
	if err := a.SetCheckUpdates(false); err != nil {
		t.Fatal(err)
	}
	if u := a.Snapshot().Update; u.On || u.Newer != "" {
		t.Fatalf("off: %+v", u)
	}
	b, err := New(Options{Dir: a.opt.Dir, NoMount: true, Logf: t.Logf, Version: "1.0.1", UpdateURL: srv.URL, StatsURL: "-", UpdateFirst: time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	if b.Snapshot().Update.On {
		t.Fatal("the setting didn't stick")
	}
	n := hits.Load()
	b.Start(ctx)
	time.Sleep(100 * time.Millisecond)
	if hits.Load() != n {
		t.Fatal("checked while off")
	}

	// back on: checks at once; up to date shows nothing
	body.Store(`{"version":"1.0.1"}`)
	if err := b.SetCheckUpdates(true); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "check after turning on", func() bool { return hits.Load() > n })
	waitFor(t, "result", func() bool { u := b.Snapshot().Update; return u.On && !u.CheckedAt.IsZero() })
	if u := b.Snapshot().Update; u.Newer != "" || len(u.Notices) != 0 {
		t.Fatalf("up to date: %+v", u)
	}
}

// The check-in posts a random ID (kept across restarts), the version and the CPU into the form's fields, once a
// day at most, and nothing while the update check is off.
func TestCheckIn(t *testing.T) {
	var mu sync.Mutex
	var got []url.Values
	stats := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/formResponse" || r.URL.RawQuery != "" {
			http.Error(w, "bad", http.StatusBadRequest)
			return
		}
		r.ParseForm()
		mu.Lock()
		got = append(got, r.PostForm)
		mu.Unlock()
		w.Write([]byte("Your response has been recorded."))
	}))
	defer stats.Close()
	latest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{"version":"1.2.0"}`)) }))
	defer latest.Close()
	count := func() int { mu.Lock(); defer mu.Unlock(); return len(got) }
	dir := testdir.New(t)
	start := func() *App {
		a, err := New(Options{Dir: dir, NoMount: true, Logf: t.Logf, Version: "1.2.0", UpdateURL: latest.URL,
			StatsURL: stats.URL + "/formResponse?entry.1={id}&entry.2={v}&entry.3={a}", UpdateFirst: time.Millisecond})
		if err != nil {
			t.Fatal(err)
		}
		a.Start(t.Context())
		return a
	}
	a := start()
	waitFor(t, "first check-in", func() bool { return count() == 1 })
	mu.Lock()
	q := got[0]
	mu.Unlock()
	id := q.Get("entry.1")
	if ok, _ := regexp.MatchString(`^[0-9a-f]{32}$`, id); !ok || q.Get("entry.2") != "1.2.0" || q.Get("entry.3") != runtime.GOARCH || len(q) != 3 {
		t.Fatalf("sent %v", q)
	}
	// a second check the same day doesn't count again
	a.updWake <- struct{}{}
	time.Sleep(200 * time.Millisecond)
	if count() != 1 {
		t.Fatalf("checked in %d times", count())
	}
	// a restart keeps the ID
	b := start()
	waitFor(t, "check-in after restart", func() bool { return count() == 2 })
	mu.Lock()
	if got[1].Get("entry.1") != id {
		t.Fatalf("new id after restart: %s vs %s", got[1].Get("entry.1"), id)
	}
	mu.Unlock()
	// off: nothing is sent
	b.SetCheckUpdates(false)
	start()
	time.Sleep(200 * time.Millisecond)
	if count() != 2 {
		t.Fatal("checked in while off")
	}
}

// An uninstall says once that this install is gone, as version 0. Nothing is sent if the update check is off or the
// install never checked in, and a form that doesn't answer can't hold up the uninstall.
func TestCheckInUninstalled(t *testing.T) {
	var mu sync.Mutex
	var got []url.Values
	stats := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		mu.Lock()
		got = append(got, r.PostForm)
		mu.Unlock()
	}))
	defer stats.Close()
	quiet := make(chan struct{})
	silent := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-quiet }))
	defer silent.Close()
	defer close(quiet)
	const id = "0123456789abcdef0123456789abcdef"
	for _, tc := range []struct {
		name, server, id string
		off              bool
		sent             int
	}{
		{"checked in", stats.URL, id, false, 1},
		{"never checked in", stats.URL, "", false, 0},
		{"turned off", stats.URL, id, true, 0},
		{"no answer", silent.URL, id, false, 0},
	} {
		a, err := New(Options{Dir: testdir.New(t), NoMount: true, Logf: t.Logf, Version: "1.2.0", UninstallCheckIn: 300 * time.Millisecond,
			StatsURL: tc.server + "/formResponse?entry.1={id}&entry.2={v}&entry.3={a}"})
		if err != nil {
			t.Fatal(err)
		}
		a.cfg.InstallID, a.cfg.NoUpdateCheck = tc.id, tc.off
		if tc.name == "checked in" {
			a.opt.UninstallCheckIn = 0 // the real limit
		}
		began := time.Now()
		done := a.CheckInUninstalled()
		if d := time.Since(began); d > 100*time.Millisecond {
			t.Errorf("%s: the uninstall waited %v", tc.name, d)
		}
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatalf("%s: never ends", tc.name)
		}
		mu.Lock()
		if len(got) != tc.sent {
			t.Errorf("%s: sent %v", tc.name, got)
		} else if tc.sent == 1 && (got[0].Get("entry.1") != id || got[0].Get("entry.2") != "0" || got[0].Get("entry.3") != runtime.GOARCH || len(got[0]) != 3) {
			t.Errorf("%s: sent %v", tc.name, got[0])
		}
		got = nil
		mu.Unlock()
	}
}

// The check-in can't hold up the update check, even when it doesn't answer.
func TestCheckInDoesNotHoldUpTheUpdateCheck(t *testing.T) {
	quiet := make(chan struct{})
	silent := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-quiet }))
	defer silent.Close()
	defer close(quiet)
	latest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{"version":"1.3.0"}`)) }))
	defer latest.Close()
	a, err := New(Options{Dir: testdir.New(t), NoMount: true, Logf: t.Logf, Version: "1.2.0", UpdateURL: latest.URL,
		StatsURL: silent.URL + "/formResponse?entry.1={id}", UpdateFirst: time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel() // ends the check-in that's waiting, before the server closes
	a.Start(ctx)
	began := time.Now()
	waitFor(t, "the update", func() bool { u := a.Snapshot().Update; return u != nil && u.Newer == "1.3.0" })
	if d := time.Since(began); d > 5*time.Second {
		t.Fatalf("the check took %v", d)
	}
}

// Check now checks right away instead of waiting for the daily check, and says when it couldn't.
func TestCheckNow(t *testing.T) {
	up := true
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		ok := up
		mu.Unlock()
		if !ok {
			http.Error(w, "down", 500)
			return
		}
		w.Write([]byte(`{"version":"1.0.0"}`))
	}))
	defer srv.Close()
	a, err := New(Options{Dir: testdir.New(t), NoMount: true, Logf: t.Logf, Version: "1.0.0", UpdateURL: srv.URL,
		StatsURL: "-", UpdateFirst: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	a.Start(t.Context())
	a.CheckUpdatesNow()
	waitFor(t, "check", func() bool { u := a.Snapshot().Update; return !u.CheckedAt.IsZero() && !u.Checking })
	if u := a.Snapshot().Update; u.Newer != "" || u.CheckErr != "" {
		t.Fatalf("%+v", u)
	}
	mu.Lock()
	up = false
	mu.Unlock()
	a.CheckUpdatesNow()
	waitFor(t, "failed check", func() bool { u := a.Snapshot().Update; return !u.Checking && u.CheckErr != "" })
}

// The first run of a new version knows it was updated (and from which), once.
func TestUpdatedFrom(t *testing.T) {
	dir := testdir.New(t)
	os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"last_version":"1.2.6","roots":[],"config_version":1}`), 0o600)
	a, err := New(Options{Dir: dir, NoMount: true, Logf: t.Logf, Version: "1.2.7", StatsURL: "-"})
	if err != nil {
		t.Fatal(err)
	}
	if f := a.Snapshot().UpdatedFrom; f != "1.2.6" {
		t.Fatalf("updated from %q", f)
	}
	a, _ = New(Options{Dir: dir, NoMount: true, Logf: t.Logf, Version: "1.2.7", StatsURL: "-"})
	if f := a.Snapshot().UpdatedFrom; f != "" {
		t.Fatalf("second run says updated from %q", f)
	}
	a, _ = New(Options{Dir: testdir.New(t), NoMount: true, Logf: t.Logf, Version: "1.2.7", StatsURL: "-"})
	if f := a.Snapshot().UpdatedFrom; f != "" {
		t.Fatalf("a new install says updated from %q", f)
	}
}
