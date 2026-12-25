package ui

import (
	"strings"
	"testing"

	"mpccloudsync.com/cloudsync/internal/app"
	"mpccloudsync.com/cloudsync/internal/vault"
)

func TestOneFileInTheCloudOnly(t *testing.T) {
	for n, want := range map[int]string{
		1: "1 file in the cloud only remains there and is listed in a file in the folder.",
		2: "2 files in the cloud only remain there and are listed in a file in the folder.",
	} {
		if s := uninstallLine(app.UninstallFolder{Kind: string(vault.KindCloudBacked), LocalFiles: 3, CloudOnly: n}, false); !strings.Contains(s, want) {
			t.Errorf("%d: %q", n, s)
		}
	}
}
