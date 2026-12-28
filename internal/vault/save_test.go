package vault

import (
	"bytes"
	"crypto/rand"
	"os"
	"path/filepath"
	"testing"

	"mpccloudsync.com/cloudsync/internal/lowio"
)

// The index is the same file whether it's written gently or in one piece, and the one before it is kept.
func TestSaveIndexGently(t *testing.T) {
	file := filepath.Join(t.TempDir(), "index.json")
	var before []byte
	for _, n := range []int{3*lowio.WritePiece + 5, 10, lowio.WritePiece, 2 * lowio.WritePiece, 0} {
		b := make([]byte, n)
		rand.Read(b)
		if err := saveIndexFile(file, bytes.Clone(b), true); err != nil {
			t.Fatal(err)
		}
		if got, err := os.ReadFile(file); err != nil || !bytes.Equal(got, b) {
			t.Fatalf("%d bytes: the file has %d, %v", n, len(got), err)
		}
		if before != nil {
			if got, err := os.ReadFile(file + ".bak"); err != nil || !bytes.Equal(got, before) {
				t.Fatalf("%d bytes: the one before has %d, %v", n, len(got), err)
			}
		}
		before = b
	}
}
