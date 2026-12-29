package webui

import (
	"bytes"
	"compress/gzip"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

var dist = fstest.MapFS{
	".gitkeep":                      {},
	"index.html":                    {Data: []byte("<!doctype html>")},
	"index.html.br":                 {Data: []byte("html as brotli")},
	"theme.js":                      {Data: []byte("theme")},
	"_app/immutable/start.x1.js":    {Data: []byte("start")},
	"_app/immutable/start.x1.js.br": {Data: []byte("start as brotli")},
	"_app/immutable/start.x1.js.gz": {Data: []byte("start as gzip")},
	"_app/version.json":             {Data: []byte("{}")},
	"manifest.webmanifest":          {Data: []byte("{}")},
}

func packs(context.Context) []string { return []string{"de"} }

func request(t *testing.T, h http.Handler, method, path, encodings string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, path, nil)
	r.Header.Set("Accept-Encoding", encodings)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestHandler(t *testing.T) {
	const js, html, year = "text/javascript; charset=utf-8", "text/html; charset=utf-8", "public, max-age=31536000, immutable"
	tests := []struct {
		name, path, encodings string
		status                int
		body, kind, encoding  string
		cache                 string
	}{
		{"brotli first", "/_app/immutable/start.x1.js", "gzip, br", 200, "start as brotli", js, "br", year},
		{"gzip", "/_app/immutable/start.x1.js", "gzip", 200, "start as gzip", js, "gzip", year},
		{"brotli refused", "/_app/immutable/start.x1.js", "br;q=0, gzip;q=0.5", 200, "start as gzip", js, "gzip", year},
		{"uncompressed", "/_app/immutable/start.x1.js", "", 200, "start", js, "", year},
		{"app manifest", "/manifest.webmanifest", "", 200, "{}", "application/manifest+json", "", "no-cache"},
		{"no compressed file", "/theme.js", "br, gzip", 200, "theme", js, "", "no-cache"},
		{"root", "/", "", 200, "<!doctype html>", html, "", "no-cache"},
		{"route of the UI", "/sites/3", "br", 200, "html as brotli", html, "br", "no-cache"},
		{"route with a dot", "/sites/example.com", "", 200, "<!doctype html>", html, "", "no-cache"},
		{"compressed file by name", "/index.html.br", "", 200, "<!doctype html>", html, "", "no-cache"},
		{"file of an old version", "/_app/immutable/start.old.js", "", 404, "", "", "", ""},
		{"unknown API path", "/api/nothing", "", 404, "", "", "", ""},
		{"API path with dots", "/x/../api/nothing", "", 404, "", "", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := request(t, handler(dist, packs), http.MethodGet, tt.path, tt.encodings)
			if res.Code != tt.status {
				t.Fatalf("status %d, want %d", res.Code, tt.status)
			}
			if tt.status != http.StatusOK {
				return
			}
			got := []string{res.Body.String(), res.Header().Get("Content-Type"), res.Header().Get("Content-Encoding"), res.Header().Get("Cache-Control")}
			want := []string{tt.body, tt.kind, tt.encoding, tt.cache}
			for i := range want {
				if got[i] != want[i] {
					t.Errorf("got %q, want %q", got[i], want[i])
				}
			}
			if res.Header().Get("Vary") != "Accept-Encoding" {
				t.Error("Vary is missing: a cache could hand brotli to a client that cannot read it")
			}
		})
	}
}

func TestSecurityHeaders(t *testing.T) {
	for _, path := range []string{"/", "/theme.js", "/_app/gone.js"} {
		h := request(t, handler(dist, packs), http.MethodGet, path, "").Header()
		csp := h.Get("Content-Security-Policy")
		if strings.Contains(csp, "unsafe") || !strings.Contains(csp, "frame-ancestors 'none'") || h.Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s: weak headers %v", path, h)
		}
	}
}

func TestFormsGoToThePanelAndLDB(t *testing.T) {
	for host, want := range map[string]string{
		"panel.example.com":  "form-action 'self' http://127.0.0.1:8444 http://panel.example.com:8444 https://panel.example.com:844",
		"127.0.0.2:8443":     "form-action 'self' http://127.0.0.1:8444 http://127.0.0.2:8444 https://127.0.0.2:844",
		"[::1]:8443":         "form-action 'self' http://127.0.0.1:8444",
		"[2001:db8::5]":      "form-action 'self' http://127.0.0.1:8444",
		"x; script-src *":    "form-action 'self' http://127.0.0.1:8444",
		"evil.example *:443": "form-action 'self' http://127.0.0.1:8444",
	} {
		if got := policyFor(&http.Request{Host: host}); got != contentSecurityPolicy+"; "+want {
			t.Errorf("%s: %s", host, got)
		}
	}
}

func TestMethods(t *testing.T) {
	if res := request(t, handler(dist, packs), http.MethodPost, "/", ""); res.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST: status %d", res.Code)
	}
	res := request(t, handler(dist, packs), http.MethodHead, "/theme.js", "")
	if res.Code != http.StatusOK || res.Body.String() != "" || res.Header().Get("Content-Length") != "5" {
		t.Errorf("HEAD: status %d, length %s", res.Code, res.Header().Get("Content-Length"))
	}
}

// Without `pnpm build:embed` the binary still starts and says what is missing.
func TestWithoutBuild(t *testing.T) {
	if res := request(t, handler(fstest.MapFS{".gitkeep": {}}, packs), http.MethodGet, "/", ""); res.Code != http.StatusNotFound {
		t.Errorf("status %d", res.Code)
	}
}

func TestLanguagePacks(t *testing.T) {
	var packed bytes.Buffer
	w := gzip.NewWriter(&packed)
	_, _ = w.Write([]byte("{}"))
	_ = w.Close()
	const folder = "_app/immutable/assets/"
	h := handler(fstest.MapFS{folder + "de.x1.json.gz": {Data: packed.Bytes()}, folder + "fr.x1.json.gz": {Data: packed.Bytes()}}, packs)
	if res := request(t, h, http.MethodGet, "/"+folder+"de.x1.json", "gzip, br"); res.Code != 200 || res.Body.String() != packed.String() || res.Header().Get("Content-Encoding") != "gzip" {
		t.Errorf("packed: %d %v", res.Code, res.Header())
	}
	if res := request(t, h, http.MethodGet, "/"+folder+"de.x1.json", ""); res.Body.String() != "{}" || res.Header().Get("Content-Encoding") != "" {
		t.Errorf("unpacked: %q %v", res.Body, res.Header())
	}
	if res := request(t, h, http.MethodGet, "/"+folder+"fr.x1.json", "gzip"); res.Code != 404 || res.Header().Get("Cache-Control") != "" {
		t.Errorf("switched off: %d %v", res.Code, res.Header())
	}
}
