package ldb

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var testSecret = []byte(strings.Repeat("0123456789abcdef", 4))

// The vector was made with PHP's openssl_encrypt and opened with LDB's own Ldb\Auth\Sso::decrypt.
func TestSealMatchesLDB(t *testing.T) {
	const want = "AQABAgMEBQYHCAkKC6n2hmXEYUQcxSM0imZQfyOIJi5D5u5AypfN7uf06DMklScIbhWtvP30ABhTZvhXV4dsF5udxeAPOnOmwu4hiUkL9XfjwsoPbxNmAH80GTlQO36D4LpX5-wmqg_5x11pVYDe7a5BA6ptfE3t6uAfjlRTxr2nYbkGp1y39ChNIPwSBLGdZlHweSmPO85yWpVMBfn-XnYBrBgE-hD7GfCeltVVoeFcert0GA"
	plain, err := json.Marshal(claims{
		Login: Login{Preset: "mariadb", User: "shop", Password: "p4ss-W0rd_p4ss-W0rd", Database: "shop"}, IssuedAt: 1700000000, Expires: 1700000060, Nonce: "AAECAwQFBgcICQoLDA0ODw",
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := seal(testSecret, []byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11}, plain)
	if err != nil || got != want {
		t.Fatalf("%s %v", got, err)
	}
}

func TestToken(t *testing.T) {
	now := time.Unix(1700000000, 0)
	seen := map[string]bool{}
	for range 2 {
		token, err := Token(testSecret, Login{Preset: "postgresql", User: "u", Password: "secret", Database: "d"}, now)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := base64.RawURLEncoding.DecodeString(token)
		if err != nil {
			t.Fatal(err)
		}
		aead, err := newAEAD(testSecret)
		if err != nil {
			t.Fatal(err)
		}
		plain, err := aead.Open(nil, raw[1:13], raw[13:], raw[:1])
		if err != nil {
			t.Fatal(err)
		}
		var c claims
		if err := json.Unmarshal(plain, &c); err != nil {
			t.Fatal(err)
		}
		nonce, err := base64.RawURLEncoding.DecodeString(c.Nonce)
		if err != nil || len(nonce) != 16 || c.IssuedAt != now.Unix() || c.Expires != now.Unix()+60 || c.Password != "secret" {
			t.Fatalf("claims %+v: %v", c, err)
		}
		seen[c.Nonce] = true
	}
	if len(seen) != 2 {
		t.Fatal("a nonce was used twice")
	}
}

func TestReadSecret(t *testing.T) {
	file := filepath.Join(t.TempDir(), "secret")
	if _, err := ReadSecret(file); !errors.Is(err, ErrNotSetUp) {
		t.Fatalf("missing file: %v", err)
	}
	for content, ok := range map[string]bool{"short\n": false, string(testSecret) + "\n": true} {
		if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if got, err := ReadSecret(file); (err == nil) != ok || (ok && string(got) != string(testSecret)) {
			t.Errorf("%q: %q %v", content, got, err)
		}
	}
}
