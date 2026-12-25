// Package secrets seals values at rest with XChaCha20-Poly1305. The key comes from a systemd credential.
package secrets

import (
	"bytes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/crypto/chacha20poly1305"
)

const version = 1

// Box seals and opens values. The label binds a value to its place, so it can't be moved to another column or row.
type Box struct {
	aead cipher.AEAD
	key  []byte
}

func New(key []byte) (*Box, error) {
	aead, err := chacha20poly1305.NewX(key)
	if err != nil {
		return nil, err
	}
	return &Box{aead, bytes.Clone(key)}, nil
}

// Load reads the base64 key from the systemd credential "panel-key", or from path when it isn't empty.
func Load(path string) (*Box, error) {
	if path == "" {
		dir := os.Getenv("CREDENTIALS_DIRECTORY")
		if dir == "" {
			return nil, errors.New("no key: CREDENTIALS_DIRECTORY is not set")
		}
		path = filepath.Join(dir, "panel-key")
	}
	raw, err := os.ReadFile(path) //nolint:gosec // from systemd or root's command line
	if err != nil {
		return nil, err
	}
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil {
		return nil, fmt.Errorf("panel key: %w", err)
	}
	return New(key)
}

// Derive returns a key of its own for another purpose, the same one each time.
func (b *Box) Derive(label string) ([]byte, error) {
	return hkdf.Key(sha256.New, b.key, nil, label, sha256.Size)
}

func (b *Box) Seal(label string, plain []byte) []byte {
	nonce := make([]byte, chacha20poly1305.NonceSizeX, 1+chacha20poly1305.NonceSizeX+len(plain)+chacha20poly1305.Overhead)
	_, _ = rand.Read(nonce) // never fails since Go 1.24
	return append([]byte{version}, b.aead.Seal(nonce, nonce, plain, []byte(label))...)
}

func (b *Box) Open(label string, sealed []byte) ([]byte, error) {
	if len(sealed) < 1+chacha20poly1305.NonceSizeX || sealed[0] != version {
		return nil, errors.New("sealed value is damaged")
	}
	nonce, body := sealed[1:1+chacha20poly1305.NonceSizeX], sealed[1+chacha20poly1305.NonceSizeX:]
	plain, err := b.aead.Open(nil, nonce, body, []byte(label))
	if err != nil {
		return nil, errors.New("sealed value cannot be opened with this key")
	}
	return plain, nil
}

func (b *Box) SealJSON(label string, v any) ([]byte, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return b.Seal(label, raw), nil
}

// OpenJSON leaves v untouched for an empty value.
func (b *Box) OpenJSON(label string, sealed []byte, v any) error {
	if len(sealed) == 0 {
		return nil
	}
	raw, err := b.Open(label, sealed)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, v)
}

// Token returns 256 random bits as text.
func Token() string {
	raw := make([]byte, 32)
	_, _ = rand.Read(raw)
	return base64.RawURLEncoding.EncodeToString(raw)
}
