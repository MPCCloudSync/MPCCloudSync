package app

import (
	"os"
	"testing"
	"time"

	"mpccloudsync.com/cloudsync/internal/background"
	"mpccloudsync.com/cloudsync/internal/vault"
)

// Files wait before they upload (vault.QuietPeriod). These tests aren't about that, so the wait is short.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == background.Arg {
		background.Main() // these tests send files through the low-priority program, as the service does
		return
	}
	vault.QuietPeriod = time.Second
	os.Exit(m.Run())
}
