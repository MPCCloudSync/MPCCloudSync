package ui

import (
	"image"
	"image/png"
	"os"
	"strings"
	"testing"

	"mpccloudsync.com/cloudsync/internal/vault"
)

// The three folder type icons, large: ICONS=/tmp/icons.png go test -run TestKindIcons ./internal/ui/
func TestKindIcons(t *testing.T) {
	out := os.Getenv("ICONS")
	if out == "" {
		t.Skip("set ICONS to a file for the picture")
	}
	c := newCanvas(900, 220)
	c.Fill(c.Img.Rect, cBG)
	for i, k := range []struct{ kind, name string }{{string(vault.KindCloud), "Cloud Folder"}, {string(vault.KindCloudBacked), "Cloud Sync Folder"}, {string(vault.KindBackup), "Backup Folder"}} {
		r := image.Rect(20+i*290, 20, 20+i*290+270, 200)
		c.RoundRect(r, 18, cPanel)
		kindIcon(c, r.Min.X+135, r.Min.Y+70, k.kind)
		c.TextCenter(image.Rect(r.Min.X, r.Min.Y+120, r.Max.X, r.Min.Y+160), k.name, 24, true, cText)
	}
	f, err := os.Create(out)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	png.Encode(f, c.Img)
}

// The Cloud Sync Folder card says when files leave the MPC, from the default in Settings, and says so plainly when
// that default is Never.
func TestSyncCardSaysTheDefault(t *testing.T) {
	if s := syncCardText(365, false); !strings.Contains(s, "By default, files you haven't opened for 365 days are removed") {
		t.Fatalf("365: %q", s)
	}
	if s := syncCardText(0, false); !strings.Contains(s, "files remain on the MPC and are never removed") || strings.Contains(s, "Never days") {
		t.Fatalf("never: %q", s)
	}
	// Google Drive: it doesn't promise what Google doesn't allow
	if s := syncCardText(365, true); strings.Contains(s, "changes in the cloud come to the MPC") || !strings.Contains(s, "Files you add to Google Drive from a computer don't come") {
		t.Fatalf("Google Drive: %q", s)
	}
}
