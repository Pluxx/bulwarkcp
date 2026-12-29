// Package webui serves the built web interface out of the binary.
package webui

import (
	"bytes"
	"compress/gzip"
	"context"
	"embed"
	"io"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"bulwarkcp/internal/ldb"
)

// `pnpm build:embed` fills dist. Without a build it holds only .gitkeep.
//
//go:embed all:dist
var embedded embed.FS

// The UI has no inline code and loads nothing from elsewhere. Forms go to the panel and to LDB only, see
// policyFor. web/scripts/serve.ts uses the same headers for the browser tests.
// Trusted Types: only Svelte's templates, the event worker (web/src/lib/events/stream.ts) and the one for notifications (features/coding/push.ts) may turn text into markup or code.
const contentSecurityPolicy = "default-src 'self'; script-src 'self'; style-src 'self'; manifest-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; require-trusted-types-for 'script'; trusted-types svelte-trusted-html bcp-worker bcp-push"

var plainHost = regexp.MustCompile(`^[a-z0-9.-]+$`) // anything else could add rules of its own

// policyFor allows forms to LDB, which signs people in with a one-time token on its own port. A policy can't name an
// IPv6 address, so there this doesn't work, and OpenLdb says so.
func policyFor(r *http.Request) string {
	host := strings.ToLower(r.Host)
	if name, _, err := net.SplitHostPort(host); err == nil {
		host = name
	}
	policy := contentSecurityPolicy + "; form-action 'self' http://127.0.0.1:" + ldb.TunnelPort
	if plainHost.MatchString(host) {
		policy += " http://" + host + ":" + ldb.TunnelPort + " https://" + host + ":" + ldb.Port
	}
	return policy
}

// The system's MIME table may be missing or odd, so the types of our own files are fixed.
var contentTypes = map[string]string{
	".css":         "text/css; charset=utf-8",
	".html":        "text/html; charset=utf-8",
	".ico":         "image/x-icon",
	".js":          "text/javascript; charset=utf-8",
	".json":        "application/json",
	".png":         "image/png",
	".svg":         "image/svg+xml",
	".txt":         "text/plain; charset=utf-8",
	".webmanifest": "application/manifest+json",
	".woff2":       "font/woff2",
}

// Language packs are embedded only as gzip, which every browser reads.
var languagePack = regexp.MustCompile(`^_app/immutable/assets/([a-z]{2})\.[^/]+\.json$`)

// Handler serves the UI. Paths without a file get index.html, because the UI does its own routing. languages returns the
// packs that are switched on; the others don't exist for a browser.
func Handler(languages func(context.Context) []string) http.Handler {
	dist, err := fs.Sub(embedded, "dist")
	if err != nil {
		panic(err) // the directory is part of the binary
	}
	return handler(dist, languages)
}

func handler(dist fs.FS, languages func(context.Context) []string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", policyFor(r))
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "strict-origin") // LDB checks that its sign-in comes from here; links leave it out
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")

		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			h.Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if name == "api" || strings.HasPrefix(name, "api/") {
			http.NotFound(w, r)
			return
		}
		if !isFile(dist, name) {
			// An old page asking for a file of a former version must see that it is gone, not get HTML as a script.
			if strings.HasPrefix(name, "_app/") {
				http.NotFound(w, r)
				return
			}
			name = "index.html"
		}
		if pack := languagePack.FindStringSubmatch(name); pack != nil && !slices.Contains(languages(r.Context()), pack[1]) {
			http.NotFound(w, r)
			return
		}
		if strings.HasPrefix(name, "_app/immutable/") {
			h.Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			h.Set("Cache-Control", "no-cache")
		}
		serve(w, r, dist, name)
	})
}

func isFile(dist fs.FS, name string) bool {
	switch path.Ext(name) {
	case "", ".br", ".gz", ".gitkeep":
		return false
	}
	info, err := fs.Stat(dist, name)
	if err != nil {
		info, err = fs.Stat(dist, name+".gz")
	}
	return err == nil && info.Mode().IsRegular()
}

func serve(w http.ResponseWriter, r *http.Request, dist fs.FS, name string) {
	h := w.Header()
	h.Add("Vary", "Accept-Encoding")
	var content []byte
	err := fs.ErrNotExist
	for _, encoding := range []struct{ name, suffix string }{{"br", ".br"}, {"gzip", ".gz"}} {
		if !accepts(r.Header.Get("Accept-Encoding"), encoding.name) {
			continue
		}
		if content, err = fs.ReadFile(dist, name+encoding.suffix); err == nil {
			h.Set("Content-Encoding", encoding.name)
			break
		}
	}
	if err != nil {
		content, err = plain(dist, name)
	}
	if err != nil {
		http.Error(w, "The web interface is not part of this build.", http.StatusNotFound)
		return
	}
	contentType, known := contentTypes[path.Ext(name)]
	if !known {
		if contentType = mime.TypeByExtension(path.Ext(name)); contentType == "" {
			contentType = "application/octet-stream"
		}
	}
	h.Set("Content-Type", contentType)
	h.Set("Content-Length", strconv.Itoa(len(content)))
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(content) //nolint:gosec // files of this binary, never input
}

// plain also unpacks what is there only as gzip, for a client that asked for no compression.
func plain(dist fs.FS, name string) ([]byte, error) {
	content, err := fs.ReadFile(dist, name)
	if err == nil {
		return content, nil
	}
	packed, gzErr := fs.ReadFile(dist, name+".gz")
	if gzErr != nil {
		return nil, err
	}
	unpacked, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		return nil, err
	}
	return io.ReadAll(unpacked)
}

// accepts reports whether an Accept-Encoding header allows the encoding: "br;q=0" forbids it.
func accepts(header, encoding string) bool {
	for item := range strings.SplitSeq(header, ",") {
		name, params, _ := strings.Cut(item, ";")
		if !strings.EqualFold(strings.TrimSpace(name), encoding) {
			continue
		}
		weight, found := strings.CutPrefix(strings.ReplaceAll(params, " ", ""), "q=")
		if !found {
			return true
		}
		q, err := strconv.ParseFloat(weight, 64)
		return err == nil && q > 0
	}
	return false
}
