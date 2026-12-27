// Package entrance keeps the secret address of the panel. Without it, strangers get the answer of an empty web server. It hides the
// sign-in and does not replace it.
package entrance

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"net/http"
	"net/url"
	"path"
	"strings"

	"bulwarkcp/internal/secrets"
	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
)

const (
	setting    = "entrance"
	cookieName = "__Host-bcp-entrance"
	length     = 20                 // of 32 characters each: 100 bits
	lifetime   = 400 * 24 * 60 * 60 // seconds; browsers keep no cookie for longer
)

// Load returns the secret, "" while the entrance is off.
func Load(ctx context.Context, st *store.Store, box *secrets.Box) (string, error) {
	text, err := st.Setting(ctx, setting)
	if err != nil || text == "" {
		return "", err
	}
	sealed, err := base64.RawStdEncoding.DecodeString(text)
	if err != nil {
		return "", err
	}
	plain, err := box.Open(setting, sealed)
	return string(plain), err
}

// Renew makes up a new secret, which ends the old one in all browsers.
func Renew(ctx context.Context, st *store.Store, box *secrets.Box) (string, error) {
	secret := strings.ToLower(rand.Text()[:length])
	return secret, st.SetSetting(ctx, db.SetSettingParams{Key: setting, Value: base64.RawStdEncoding.EncodeToString(box.Seal(setting, []byte(secret)))})
}

// Close switches the entrance off: everybody whose address is allowed sees the sign-in again.
func Close(ctx context.Context, st *store.Store) error {
	return st.SetSetting(ctx, db.SetSettingParams{Key: setting})
}

// Address puts the secret behind the address of the panel. Without a secret it is only that.
func Address(base, secret string) string {
	if secret == "" {
		return base
	}
	return base + "/" + secret
}

// Inside returns the page that somebody with the secret wants to see.
func Inside(r *http.Request, secret string) (page string, ok bool) {
	first, rest, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	if (r.Method != http.MethodGet && r.Method != http.MethodHead) || subtle.ConstantTimeCompare([]byte(first), []byte(secret)) != 1 {
		return "", false
	}
	// Clean and escaped, so that "//elsewhere.example" stays a page of the panel.
	return (&url.URL{Path: path.Clean("/" + rest)}).EscapedPath(), true
}

// proof is what a browser keeps. It says nothing about the address.
func proof(secret string) string {
	sum := sha256.Sum256([]byte("entrance:" + secret))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// Cookie lets a browser in. Lax, because apps and Google Drive send people back to pages of the panel.
func Cookie(secret string) *http.Cookie {
	return &http.Cookie{Name: cookieName, Value: proof(secret), Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode, MaxAge: lifetime}
}

// Known says whether this browser has used the entrance.
func Known(r *http.Request, secret string) bool {
	for _, c := range r.CookiesNamed(cookieName) {
		if subtle.ConstantTimeCompare([]byte(c.Value), []byte(proof(secret))) == 1 {
			return true
		}
	}
	return false
}
