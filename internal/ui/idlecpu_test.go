package ui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime/pprof"
	"testing"
	"time"

	"mpccloudsync.com/cloudsync/internal/app"
	"mpccloudsync.com/cloudsync/internal/device"
	"mpccloudsync.com/cloudsync/internal/fakegraph"
	"mpccloudsync.com/cloudsync/internal/netclient"
	"mpccloudsync.com/cloudsync/internal/testdir"
)

// BenchmarkIdle is what the service does in a second when a folder of 8,000 files is up to date and nobody sees the
// screens: before they were ever opened, and after a page host went away without saying so. Each round is one second.
// With IDLE=<folder>, it saves a CPU profile of each case there:
//
//	IDLE=/tmp GOFLAGS=-mod=vendor go test -run xxx -bench Idle -benchtime 20x ./internal/ui/
func BenchmarkIdle(b *testing.B) {
	for _, c := range []struct {
		name string
		sent []string
	}{
		{"never-opened", nil},
		{"host-gone-after-tap", []string{"down", "up"}},
		{"host-gone-after-size", []string{"size"}},
	} {
		b.Run(c.name, func(b *testing.B) {
			u := bigIdle(b, 8000)
			for _, k := range c.sent {
				u.Touch(k, 1280, 800)
			}
			u.mu.Lock()
			u.hostAt = time.Now().Add(-hostGone - time.Second) // it was last heard of a while ago
			u.mu.Unlock()
			time.Sleep(1500 * time.Millisecond)
			if dir := os.Getenv("IDLE"); dir != "" {
				f, err := os.Create(filepath.Join(dir, fmt.Sprintf("idle-%s-%d.pprof", c.name, b.N)))
				if err != nil {
					b.Fatal(err)
				}
				defer f.Close()
				if err := pprof.StartCPUProfile(f); err != nil {
					b.Fatal(err)
				}
				defer pprof.StopCPUProfile()
			}
			_, v := u.Frame()
			b.ResetTimer()
			for range b.N {
				time.Sleep(time.Second)
			}
			_, now := u.Frame()
			b.ReportMetric(float64(now-v)/float64(b.N), "frames/s")
		})
	}
}

// bigIdle is a running service with one folder of n files from the cloud, all of it up to date.
func bigIdle(t testing.TB, n int) *UI {
	fg := fakegraph.New()
	fg.Start()
	t.Cleanup(fg.Close)
	for i := range n {
		fg.Put(fmt.Sprintf("/Samples/Kit %03d/Sample %05d.wav", i/100, i), []byte("x"))
	}
	drive := testdir.New(t)
	device.SetDrivesHook(func() []device.Drive {
		return []device.Drive{{Path: drive, Label: "SD", FS: "exfat", Free: 1e10, Total: 2e10}}
	})
	t.Cleanup(func() { device.SetDrivesHook(nil) })
	a, err := app.New(app.Options{Dir: testdir.New(t), ClientID: "c", Authority: fg.URL(), Graph: fg.URL() + "/v1.0", NoMount: true,
		Logf: t.Logf, StatsURL: "-", Connected: netclient.Connected, MountRoot: func(string) string { return drive }})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	a.Start(ctx)
	a.SetStorageDrive(drive)
	a.StartSignIn("onedrive")
	wait := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(time.Minute); !ok(); time.Sleep(50 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("timed out: %s", what)
			}
		}
	}
	wait("sign-in", func() bool { s := a.Snapshot(); return s.SignIn != nil && s.SignIn.State == "done" })
	acct := a.Snapshot().Accounts[0].ID
	a.CancelSignIn()
	if err := a.AddCloudFolder(acct, "/Samples", false); err != nil {
		t.Fatal(err)
	}
	wait("the files", func() bool {
		r := a.Snapshot().Roots
		return len(r) == 1 && r[0].Status.Files == n && r[0].Status.State == "ok" && r[0].Status.Pending == 0
	})
	u := New(a, "1.0")
	stop := make(chan struct{})
	t.Cleanup(func() { close(stop) })
	go u.Run(testdir.New(t), stop)
	wait("the first frame", func() bool { _, v := u.Frame(); return v > 0 })
	time.Sleep(3 * time.Second) // the list is saved 2 s after its last change
	return u
}
