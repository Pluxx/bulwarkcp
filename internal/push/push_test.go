package push

import (
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"errors"
	"io"
	"math/big"
	"net/http"
	"strings"
	"testing"
	"time"
)

const (
	browserKey  = "BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4"
	browserAuth = "BTBZMqHH6r4Tts7J_aSIgg"
)

// The example of RFC 8291, section 5.
func TestEncryptAsInTheStandard(t *testing.T) {
	private, _ := b64.DecodeString("yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw")
	salt, _ := b64.DecodeString("DGv6ra1nlYgDCS1FRnbzlw")
	own, err := ecdh.P256().NewPrivateKey(private)
	if err != nil {
		t.Fatal(err)
	}
	got, err := encrypt(Target{Key: browserKey, Auth: browserAuth}, []byte("When I grow up, I want to be a watermelon"), own, salt)
	want := "DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A_yl95bQpu6cVPTpK4Mqgkf1CXztLVBSt2Ks3oZwbuwXPXLWyouBWLVWGNWQexSgSxsj_Qulcy4a-fN"
	if err != nil || b64.EncodeToString(got) != want {
		t.Errorf("%v\n%s", err, b64.EncodeToString(got))
	}
}

func TestOnlyPushServices(t *testing.T) {
	for address, good := range map[string]bool{
		"https://fcm.googleapis.com/fcm/send/x": true, "https://updates.push.services.mozilla.com/wpush/v2/x": true, "https://web.push.apple.com/x": true,
		"http://fcm.googleapis.com/x": false, "https://127.0.0.1/x": false, "https://fcm.googleapis.com.evil.example/x": false, "https://evilpush.apple.com.example/": false,
		"https://fcm.googleapis.com:8443/x": false, "https://a@fcm.googleapis.com/x": false, "https://xpush.apple.com/": false,
	} {
		if err := (Target{Endpoint: address, Key: browserKey, Auth: browserAuth}).Check(); (err == nil) != good {
			t.Errorf("%s: %v", address, err)
		}
	}
	if (Target{Endpoint: "https://fcm.googleapis.com/x", Key: "AAAA", Auth: browserAuth}).Check() == nil {
		t.Error("a damaged key")
	}
}

type answer struct {
	status int
	seen   *http.Request
}

func (a *answer) RoundTrip(r *http.Request) (*http.Response, error) {
	a.seen = r
	return &http.Response{StatusCode: a.status, Body: io.NopCloser(strings.NewReader("")), Header: http.Header{}}, nil
}

func TestSend(t *testing.T) {
	private, err := NewKey()
	if err != nil {
		t.Fatal(err)
	}
	service := &answer{status: 201}
	s := NewSender(private)
	s.Client.Transport = service
	to := Target{Endpoint: "https://fcm.googleapis.com/fcm/send/x", Key: browserKey, Auth: browserAuth}
	if err := s.Send(t.Context(), to, []byte("{}"), time.Hour); err != nil {
		t.Fatal(err)
	}
	if service.seen.Header.Get("TTL") != "3600" || service.seen.Header.Get("Content-Encoding") != "aes128gcm" {
		t.Error(service.seen.Header)
	}
	token, public, _ := strings.Cut(strings.TrimPrefix(service.seen.Header.Get("Authorization"), "vapid t="), ", k=")
	raw, _ := b64.DecodeString(public)
	key, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), raw)
	if err != nil {
		t.Fatal(err)
	}
	at := strings.LastIndex(token, ".")
	signature, _ := b64.DecodeString(token[at+1:])
	digest := sha256.Sum256([]byte(token[:at]))
	if len(signature) != 64 || !ecdsa.Verify(key, digest[:], new(big.Int).SetBytes(signature[:32]), new(big.Int).SetBytes(signature[32:])) {
		t.Error("the signature is wrong")
	}
	service.status = 410
	if err := s.Send(t.Context(), to, []byte("{}"), time.Hour); !errors.Is(err, ErrGone) {
		t.Error(err)
	}
}
