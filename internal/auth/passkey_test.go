package auth

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"

	"bulwarkcp/internal/store/db"
)

const (
	panelHost   = "panel.example.com"
	panelOrigin = "https://" + panelHost
	verified    = 0x05 // present and verified
)

// authenticator is a device with one passkey.
type authenticator struct {
	key  *ecdsa.PrivateKey
	user db.User
}

func newAuthenticator(t *testing.T, p *Passkeys, user db.User) authenticator {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	point, err := key.PublicKey.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	// COSE: kty EC2, alg ES256, crv P-256, x, y
	cose := append([]byte{0xa5, 1, 2, 3, 0x26, 0x20, 1, 0x21, 0x58, 32}, point[1:33]...)
	cose = append(append(cose, 0x22, 0x58, 32), point[33:]...)
	raw, err := json.Marshal(webauthn.Credential{ID: []byte("credential"), PublicKey: cose, Flags: webauthn.CredentialFlags{UserPresent: true, UserVerified: true}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.CreatePasskey(t.Context(), db.CreatePasskeyParams{UserID: user.ID, CredentialID: []byte("credential"), Credential: string(raw), Name: "key"}); err != nil {
		t.Fatal(err)
	}
	return authenticator{key, user}
}

func (a authenticator) sign(t *testing.T, challenge string, flags byte) []byte {
	t.Helper()
	client, _ := json.Marshal(map[string]any{"type": "webauthn.get", "challenge": challenge, "origin": panelOrigin, "crossOrigin": false})
	rp, hash := sha256.Sum256([]byte(panelHost)), sha256.Sum256(client)
	data := append(rp[:], flags, 0, 0, 0, 0)
	digest := sha256.Sum256(append(slices.Clip(data), hash[:]...))
	signature, err := ecdsa.SignASN1(rand.Reader, a.key, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	b64 := base64.RawURLEncoding.EncodeToString
	raw, _ := json.Marshal(map[string]any{"id": b64([]byte("credential")), "rawId": b64([]byte("credential")), "type": "public-key", "response": map[string]string{
		"clientDataJSON": b64(client), "authenticatorData": b64(data), "signature": b64(signature), "userHandle": b64([]byte(strconv.FormatInt(a.user.ID, 10)))}})
	return raw
}

func challengeOf(t *testing.T, p *Passkeys, session *db.Session) string {
	t.Helper()
	options, err := p.BeginLogin(session, panelHost, panelOrigin)
	if err != nil {
		t.Fatal(err)
	}
	return options.(*protocol.CredentialAssertion).Response.Challenge.String()
}

func TestPasskeySignIn(t *testing.T) {
	s, now := newService(t)
	p := &Passkeys{Service: s}
	u := newUser(t, s)
	device := newAuthenticator(t, p, u)
	finish := func(session *db.Session, host string, response []byte) error {
		got, err := p.FinishLogin(t.Context(), session, host, "https://"+host, response)
		if err == nil && got.ID != u.ID {
			t.Errorf("signed in as %d", got.ID)
		}
		return err
	}
	mine := challengeOf(t, p, nil)
	for range 5000 { // strangers who begin and never finish
		challengeOf(t, p, nil)
	}
	if len(p.challenges) != 0 {
		t.Errorf("%d challenges of strangers are kept", len(p.challenges))
	}
	if err := finish(nil, panelHost, device.sign(t, mine, 0x01)); err == nil {
		t.Error("signed in without PIN or fingerprint")
	}
	if err := finish(nil, "other.example.com", device.sign(t, mine, verified)); err == nil {
		t.Error("a challenge works under another name")
	}
	signed := device.sign(t, mine, verified)
	if err := finish(nil, panelHost, signed); err != nil {
		t.Fatal(err)
	}
	if err := finish(nil, panelHost, signed); err == nil {
		t.Error("the same answer works twice")
	}

	raw := p.signedChallenge(panelHost)[:challengeBody]
	mac := hmac.New(sha256.New, p.key)
	mac.Write(raw)
	mac.Write([]byte(panelHost))
	if err := finish(nil, panelHost, device.sign(t, base64.RawURLEncoding.EncodeToString(mac.Sum(raw)), verified)); err == nil {
		t.Error("a signature for something else works as a challenge")
	}
	forged := []byte(challengeOf(t, p, nil))
	forged[0] ^= 1
	late, restarted := challengeOf(t, p, nil), &Passkeys{Service: s}
	if _, err := restarted.FinishLogin(t.Context(), nil, panelHost, panelOrigin, device.sign(t, late, verified)); err == nil {
		t.Error("a challenge outlives the panel, which forgot whether it was used")
	}
	_, session, err := s.StartSession(t.Context(), u, StateFull, Client{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := finish(&session, panelHost, device.sign(t, late, verified)); err == nil {
		t.Error("a sign-in confirms a session")
	}
	confirm := challengeOf(t, p, &session)
	if err := finish(nil, panelHost, device.sign(t, confirm, verified)); err == nil {
		t.Error("a confirmation signs in")
	}
	if err := finish(&session, panelHost, device.sign(t, confirm, verified)); err != nil {
		t.Errorf("confirmation: %v", err)
	}
	*now = now.Add(challengeTime + time.Second)
	for name, value := range map[string]string{"expired": late, "changed": string(forged), "made up": base64.RawURLEncoding.EncodeToString(make([]byte, 56)), "short": "AAAA", "none": ""} {
		if err := finish(nil, panelHost, device.sign(t, value, verified)); err == nil {
			t.Errorf("%s challenge accepted", name)
		}
	}
}
