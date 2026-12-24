package app

import (
	"os"
	"testing"
	"time"

	"mpccloudsync.com/cloudsync/internal/vault"
)

// Files wait before they upload (vault.QuietPeriod). These tests aren't about that, so the wait is short.
func TestMain(m *testing.M) {
	vault.QuietPeriod = time.Second
	os.Exit(m.Run())
}
