package app

import (
	"testing"
	"time"

	"mpccloudsync.com/cloudsync/internal/vault"
)

// The history is kept in a file, so a restart (an update restarts Cloud Sync) doesn't empty it, and it keeps the
// latest KeepActivity entries.
func TestHistorySurvivesARestart(t *testing.T) {
	dir := t.TempDir()
	a, err := New(Options{Dir: dir, ClientID: "c", NoMount: true})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < KeepActivity+5; i++ {
		a.emit(vault.Event{Time: time.Now(), Root: "r", Kind: "upload", Path: "f.wav", Text: "Uploaded", Bytes: int64(i)})
	}
	a.Stop() // saves it
	b, err := New(Options{Dir: dir, ClientID: "c", NoMount: true})
	if err != nil {
		t.Fatal(err)
	}
	ev := b.Snapshot().Activity
	if len(ev) != KeepActivity || ev[len(ev)-1].Bytes != KeepActivity+4 || ev[0].Bytes != 5 {
		t.Fatalf("after a restart: %d entries, first %d, last %d", len(ev), ev[0].Bytes, ev[len(ev)-1].Bytes)
	}
}
