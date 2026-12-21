// Package testdir makes temporary folders for tests that run the whole app.
package testdir

import (
	"os"
	"testing"
	"time"
)

// New is like t.TempDir, for an app that may still be saving its last files when the test ends: the folder is deleted
// again until that works. t.TempDir tries once, and fails the test.
func New(t testing.TB) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "cloudsync-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		var err error
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
			if err = os.RemoveAll(dir); err == nil {
				return
			}
		}
		t.Errorf("couldn't delete the test's folder: %v", err)
	})
	return dir
}
