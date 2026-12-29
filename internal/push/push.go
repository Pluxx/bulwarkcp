// Package push sends notifications to browsers that asked for them: RFC 8030, 8291 and 8292. The push service of the browser's vendor
// delivers them and can't read them.
package push

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	recordSize = 4096
	maxText    = 3000
	contact    = "https://github.com/Pluxx/bulwarkcp" // whom a push service may write to; Apple insists on one
)

// ErrGone is for a browser that takes no more notifications.
var ErrGone = errors.New("the browser has ended its subscription")

var b64 = base64.RawURLEncoding

// Target is one browser, as its subscription describes it.
type Target struct {
	Endpoint string
	Key      string // its public key
	Auth     string
}

// Check lets only the push services of browsers through, so that nobody can make the panel call other addresses.
func (t Target) Check() error {
	u, err := url.Parse(t.Endpoint)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" || !pushHost(u.Hostname()) || len(t.Endpoint) > 1000 {
		return errors.New("this is not the address of a known push service")
	}
	_, _, err = t.keys()
	return err
}

func pushHost(host string) bool {
	if host == "fcm.googleapis.com" {
		return true
	}
	for _, end := range []string{".push.services.mozilla.com", ".push.apple.com", ".notify.windows.com"} {
		if strings.HasSuffix(host, end) {
			return true
		}
	}
	return false
}

func (t Target) keys() (*ecdh.PublicKey, []byte, error) {
	raw, err1 := b64.DecodeString(t.Key)
	auth, err2 := b64.DecodeString(t.Auth)
	key, err3 := ecdh.P256().NewPublicKey(raw)
	if errors.Join(err1, err2, err3) != nil || len(auth) != 16 {
		return nil, nil, errors.New("the keys of the browser are damaged")
	}
	return key, auth, nil
}

// NewKey makes the key by which push services know this panel. Subscriptions belong to it.
func NewKey() ([]byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	return key.Bytes()
}

// PublicKey is what a browser subscribes with.
func PublicKey(private []byte) (string, error) {
	key, err := ecdh.P256().NewPrivateKey(private)
	if err != nil {
		return "", err
	}
	return b64.EncodeToString(key.PublicKey().Bytes()), nil
}

// Sender sends as one panel.
type Sender struct {
	Private []byte
	Client  *http.Client
}

func NewSender(private []byte) Sender {
	return Sender{Private: private, Client: &http.Client{
		Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// Send returns ErrGone when the browser should be forgotten. A message that can't be delivered within ttl is dropped.
func (s Sender) Send(ctx context.Context, t Target, text []byte, ttl time.Duration) error {
	if err := t.Check(); err != nil {
		return err
	}
	own, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	salt := make([]byte, 16)
	_, _ = rand.Read(salt) // never fails
	body, err := encrypt(t, text, own, salt)
	if err != nil {
		return err
	}
	signed, err := s.identify(t.Endpoint, time.Now())
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.Endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", signed)
	req.Header.Set("Content-Encoding", "aes128gcm")
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("TTL", strconv.Itoa(int(ttl.Seconds())))
	req.Header.Set("Urgency", "high")
	res, err := s.Client.Do(req)
	if err != nil {
		return errors.New("the push service could not be reached") // the error names the address, which is a secret
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
	switch {
	case res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusGone:
		return ErrGone
	case res.StatusCode/100 != 2:
		return fmt.Errorf("the push service answered with %d", res.StatusCode)
	}
	return nil
}

// encrypt follows RFC 8291, section 3.
func encrypt(t Target, text []byte, own *ecdh.PrivateKey, salt []byte) ([]byte, error) {
	if len(text) > maxText {
		return nil, errors.New("the message is too long")
	}
	key, auth, err := t.keys()
	if err != nil {
		return nil, err
	}
	shared, err := own.ECDH(key)
	if err != nil {
		return nil, err
	}
	public := own.PublicKey().Bytes()
	combined, err1 := hkdf.Key(sha256.New, shared, auth, "WebPush: info\x00"+string(key.Bytes())+string(public), 32)
	contentKey, err2 := hkdf.Key(sha256.New, combined, salt, "Content-Encoding: aes128gcm\x00", 16)
	nonce, err3 := hkdf.Key(sha256.New, combined, salt, "Content-Encoding: nonce\x00", 12)
	if err := errors.Join(err1, err2, err3); err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(contentKey)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	out := binary.BigEndian.AppendUint32(bytes.Clone(salt), recordSize)
	out = append(append(out, byte(len(public))), public...)
	last := append(bytes.Clone(text), 2) // marks the last record
	return gcm.Seal(out, nonce, last, nil), nil
}

// identify signs for one push service, RFC 8292.
func (s Sender) identify(endpoint string, now time.Time) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return "", err
	}
	key, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), s.Private)
	if err != nil {
		return "", err
	}
	claims, err := json.Marshal(map[string]any{"aud": u.Scheme + "://" + u.Host, "exp": now.Add(12 * time.Hour).Unix(), "sub": contact})
	if err != nil {
		return "", err
	}
	token := b64.EncodeToString([]byte(`{"typ":"JWT","alg":"ES256"}`)) + "." + b64.EncodeToString(claims)
	digest := sha256.Sum256([]byte(token))
	r, v, err := ecdsa.Sign(rand.Reader, key, digest[:])
	if err != nil {
		return "", err
	}
	signature := make([]byte, 64)
	r.FillBytes(signature[:32])
	v.FillBytes(signature[32:])
	public, err := PublicKey(s.Private)
	return "vapid t=" + token + "." + b64.EncodeToString(signature) + ", k=" + public, err
}
