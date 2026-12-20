// Package tokenbox seals sign-in tokens with a key that's kept apart from them. MPC Cloud Sync keeps the key on the
// MPC and the sealed tokens on the drive for cloud files, so neither the MPC without that drive nor the drive without
// that MPC has a usable sign-in. It doesn't protect against a program running as root on the MPC while the drive is
// in: such a program can read both (DECISIONS.md).
//
// The key is 32 random bytes. Each file is "MCS1", a 12-byte nonce, then AES-256-GCM ciphertext, with a label (the
// account's ID) as additional data, so a file can't be passed off as another account's.
package tokenbox

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

const (
	keySize = 32
	magic   = "MCS1"
)

// ErrNoKey: there's no key yet, so nothing sealed can be opened.
var ErrNoKey = errors.New("no token key")

// ErrOpen: the file wasn't sealed with this key for this label, or it's damaged.
var ErrOpen = errors.New("the sealed tokens can't be opened with this MPC's key")

// Box seals and opens with one key.
type Box struct {
	aead cipher.AEAD
	id   string
}

// LoadKey reads the key file; ErrNoKey when there's none.
func LoadKey(path string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNoKey
	}
	if err != nil {
		return nil, err
	}
	if len(b) != keySize {
		return nil, fmt.Errorf("the token key %s is damaged (%d bytes)", path, len(b))
	}
	return b, nil
}

// LoadOrCreateKey reads the key file, or makes one (readable by its owner only) when there's none.
func LoadOrCreateKey(path string) ([]byte, error) {
	if k, err := LoadKey(path); !errors.Is(err, ErrNoKey) {
		return k, err
	}
	k := make([]byte, keySize)
	if _, err := rand.Read(k); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	tmp := path + ".new"
	if err := os.WriteFile(tmp, k, 0o600); err != nil {
		return nil, err
	}
	// a link, not a rename: if another caller made one meanwhile, theirs wins and both use it
	if err := os.Link(tmp, path); err != nil && !errors.Is(err, os.ErrExist) {
		os.Remove(tmp)
		return nil, err
	}
	os.Remove(tmp)
	return LoadKey(path)
}

// New makes a Box for a key.
func New(key []byte) (*Box, error) {
	if len(key) != keySize {
		return nil, fmt.Errorf("a token key is %d bytes, not %d", keySize, len(key))
	}
	c, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	g, err := cipher.NewGCM(c)
	if err != nil {
		return nil, err
	}
	h := sha256.Sum256(append([]byte("mpccloudsync token key id\x00"), key...))
	return &Box{aead: g, id: hex.EncodeToString(h[:6])}, nil
}

// ID names the key without giving it away, so files sealed by different MPCs on one drive don't mix.
func (b *Box) ID() string { return b.id }

// Seal encrypts plain for label.
func (b *Box) Seal(label string, plain []byte) ([]byte, error) {
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	out := append([]byte(magic), nonce...)
	return b.aead.Seal(out, nonce, plain, []byte(label)), nil
}

// Open decrypts what Seal made for label; ErrOpen if it's another key's, another label's, or damaged.
func (b *Box) Open(label string, sealed []byte) ([]byte, error) {
	n := b.aead.NonceSize()
	if len(sealed) < len(magic)+n+b.aead.Overhead() || !bytes.HasPrefix(sealed, []byte(magic)) {
		return nil, ErrOpen
	}
	nonce := sealed[len(magic) : len(magic)+n]
	plain, err := b.aead.Open(nil, nonce, sealed[len(magic)+n:], []byte(label))
	if err != nil {
		return nil, ErrOpen
	}
	return plain, nil
}
