package tokenbox

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestKey(t *testing.T) {
	p := filepath.Join(t.TempDir(), "sub", "token.key")
	if _, err := LoadKey(p); !errors.Is(err, ErrNoKey) {
		t.Fatalf("no key yet: %v", err)
	}
	k1, err := LoadOrCreateKey(p)
	if err != nil || len(k1) != 32 {
		t.Fatalf("made: %v %d", err, len(k1))
	}
	k2, err := LoadOrCreateKey(p)
	if err != nil || !bytes.Equal(k1, k2) {
		t.Fatal("a second call made another key")
	}
	if _, err := os.Stat(p + ".new"); err == nil {
		t.Fatal("left the temporary file")
	}
	os.WriteFile(p, []byte("short"), 0o600)
	if _, err := LoadKey(p); err == nil {
		t.Fatal("a damaged key was used")
	}
}

func TestSealOpen(t *testing.T) {
	k1, _ := LoadOrCreateKey(filepath.Join(t.TempDir(), "k"))
	k2, _ := LoadOrCreateKey(filepath.Join(t.TempDir(), "k"))
	b1, err := New(k1)
	if err != nil {
		t.Fatal(err)
	}
	b2, _ := New(k2)
	if b1.ID() == b2.ID() || len(b1.ID()) != 12 {
		t.Fatalf("ids %q %q", b1.ID(), b2.ID())
	}
	secret := []byte(`{"refresh_token":"r-123"}`)
	s, err := b1.Seal("od-1", secret)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(s, []byte("r-123")) {
		t.Fatal("the token is readable in the sealed file")
	}
	if p, err := b1.Open("od-1", s); err != nil || !bytes.Equal(p, secret) {
		t.Fatalf("open: %v %q", err, p)
	}
	if s2, _ := b1.Seal("od-1", secret); bytes.Equal(s, s2) {
		t.Fatal("two seals of the same tokens are the same bytes")
	}
	for name, f := range map[string]func() ([]byte, error){
		"another MPC's key": func() ([]byte, error) { return b2.Open("od-1", s) },
		"another account":   func() ([]byte, error) { return b1.Open("od-2", s) },
		"a changed byte":    func() ([]byte, error) { c := bytes.Clone(s); c[len(c)-1] ^= 1; return b1.Open("od-1", c) },
		"a cut-off file":    func() ([]byte, error) { return b1.Open("od-1", s[:10]) },
		"a plain-text file": func() ([]byte, error) { return b1.Open("od-1", secret) },
	} {
		if _, err := f(); !errors.Is(err, ErrOpen) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := New([]byte("short")); err == nil {
		t.Fatal("a short key was taken")
	}
}
