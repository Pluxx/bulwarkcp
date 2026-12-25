// Package ldb signs people in to LDB, the database tool, with a short-lived one-time token (LDB: docs/sso.md).
package ldb

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"time"
)

const (
	// SecretFile is shared by the panel and LDB. White space around the secret doesn't count.
	SecretFile = "/etc/bulwarkcp/ldb/sso_secret" //nolint:gosec // a path
	Port       = "844"
	// TunnelPort is the near end of an SSH tunnel: people can't open ports below 1024 on their own computer either.
	TunnelPort = "8444"

	lifetime  = time.Minute
	minSecret = 32
	version   = 1
	keyInfo   = "ldb-sso v1 aes-256-gcm"
)

// ErrNotSetUp means that LDB was never installed on this server.
var ErrNotSetUp = errors.New("LDB is not set up")

// Login names a database and its own user. Preset is the ID of a server in LDB's config: "mariadb" or "postgresql".
type Login struct {
	Preset   string `json:"preset"`
	User     string `json:"user"`
	Password string `json:"password"`
	Database string `json:"database"`
}

type claims struct {
	Login
	IssuedAt int64  `json:"iat"`
	Expires  int64  `json:"exp"`
	Nonce    string `json:"nonce"`
}

func ReadSecret(path string) ([]byte, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNotSetUp
	}
	if err != nil {
		return nil, err
	}
	secret := strings.TrimSpace(string(raw))
	if len(secret) < minSecret {
		return nil, fmt.Errorf("the secret in %s is too short", path)
	}
	return []byte(secret), nil
}

// Token is meant for the form field "token" of LDB's sso.php. It holds the password, so it must never be part of a URL.
func Token(secret []byte, login Login, now time.Time) (string, error) {
	random := make([]byte, 16+12)
	_, _ = rand.Read(random) // never fails since Go 1.24
	plain, err := json.Marshal(claims{
		Login: login, IssuedAt: now.Unix(), Expires: now.Add(lifetime).Unix(), Nonce: base64.RawURLEncoding.EncodeToString(random[:16]),
	})
	if err != nil {
		return "", err
	}
	return seal(secret, random[16:], plain)
}

func seal(secret, iv, plain []byte) (string, error) {
	aead, err := newAEAD(secret)
	if err != nil {
		return "", err
	}
	token := append([]byte{version}, iv...)
	return base64.RawURLEncoding.EncodeToString(aead.Seal(token, iv, plain, []byte{version})), nil
}

func newAEAD(secret []byte) (cipher.AEAD, error) {
	if len(secret) < minSecret {
		return nil, errors.New("the secret is too short")
	}
	key, err := hkdf.Key(sha256.New, secret, nil, keyInfo, 32)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}
