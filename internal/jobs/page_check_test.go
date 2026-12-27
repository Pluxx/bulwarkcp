package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"bulwarkcp/internal/acme"
	"bulwarkcp/internal/siteconf"
	"bulwarkcp/internal/store/db"
)

// answerPages plays nginx for the page check.
func answerPages(t *testing.T, handler http.HandlerFunc) {
	t.Helper()
	plain, secure := httptest.NewServer(handler), httptest.NewTLSServer(handler)
	t.Cleanup(plain.Close)
	t.Cleanup(secure.Close)
	ports, pause, retries := pageCheckPorts, pageCheckPause, pageCheckRetries
	t.Cleanup(func() { pageCheckPorts, pageCheckPause, pageCheckRetries = ports, pause, retries })
	port := func(s *httptest.Server) string {
		return s.Listener.Addr().(*net.TCPAddr).AddrPort().String()[len("127.0.0.1:"):]
	}
	pageCheckPorts, pageCheckPause = map[string]string{"http": port(plain), "https": port(secure)}, time.Millisecond
	pageCheckRetries = 200 * time.Millisecond
}

func TestCheckPage(t *testing.T) {
	d := newDeps(t)
	c := siteconf.Default()
	c.Domains = []string{"*.shop.test", "shop.test"}
	raw, _ := json.Marshal(c)
	site, err := d.Store.CreateSite(t.Context(), db.CreateSiteParams{Name: "shop", Config: string(raw)})
	if err != nil {
		t.Fatal(err)
	}
	starts := 0
	answerPages(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "shop.test" {
			t.Errorf("asked %s", r.Host)
		}
		switch r.URL.Path {
		case "/starting":
			if starts++; starts < 3 {
				w.WriteHeader(http.StatusBadGateway)
			}
		case "/broken":
			w.WriteHeader(http.StatusInternalServerError)
		case "/password":
			w.WriteHeader(http.StatusUnauthorized)
		case "/gone":
			w.WriteHeader(http.StatusNotFound)
		case "/cut":
			panic(http.ErrAbortHandler)
		case "/fatal":
			_, _ = w.Write([]byte("<h1>Shop</h1><br />\n<b>Fatal error</b>:  Uncaught Error"))
		case "/fatal-text":
			_, _ = w.Write([]byte("Shop\nPHP Fatal error:  Uncaught Error"))
		case "/article":
			_, _ = w.Write([]byte("<p>What Fatal error: Uncaught means, or &lt;b&gt;Fatal error&lt;/b&gt;:</p>"))
		case "/away":
			http.Redirect(w, r, "https://bank.test/broken", http.StatusFound)
		case "/inside":
			http.Redirect(w, r, "/broken", http.StatusFound)
		case "/loop":
			http.Redirect(w, r, "/loop", http.StatusFound)
		case "/secure":
			http.Redirect(w, r, "https://shop.test/broken", http.StatusFound)
		}
	})
	for path, want := range map[string]string{
		"": "", "/": "", "/starting": "", "/password": "", "/article": "", "/away": "", "/loop": "",
		"/secure": "", // the site has no certificate here, so something in front of the server answers that
		"/broken": "error 500", "/inside": "error 500", "/gone": "error 404", "/cut": "doesn't answer", "/fatal": "fatal error", "/fatal-text": "fatal error",
		"broken": "has to be a path", "//bank.test/": "has to be a path", "https://bank.test/": "has to be a path", "/a\nb": "has to be a path", `/\bank.test`: "has to be a path",
	} {
		deadline := pageCheckPause
		if want != "" {
			pageCheckPause = pageCheckRetries // once is enough
		}
		err := checkPage(t.Context(), d, site.ID, path)
		pageCheckPause = deadline
		if (err == nil) != (want == "") || err != nil && !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v", path, err)
		}
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := checkPage(ctx, d, site.ID, "/broken"); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled: %v", err)
	}
	if err := d.Store.SetSiteState(t.Context(), db.SetSiteStateParams{State: "suspended", ID: site.ID}); err != nil {
		t.Fatal(err)
	}
	if err := checkPage(t.Context(), d, site.ID, "/broken"); err != nil {
		t.Errorf("a suspended site: %v", err)
	}
}

// nginx has no HTTPS for a site whose first certificate is still on its way.
func TestCheckPageBeforeTheFirstCertificate(t *testing.T) {
	d := newDeps(t)
	site := staticSite(t, d, "shop")
	cert, err := NewACMECertificate(t.Context(), d.Store.Queries, []string{"shop.test"}, acme.HTTP01, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Store.SetSiteCertificate(t.Context(), db.SetSiteCertificateParams{CertificateID: &cert.ID, ID: site.ID}); err != nil {
		t.Fatal(err)
	}
	secure := false
	answerPages(t, func(_ http.ResponseWriter, r *http.Request) { secure = r.TLS != nil })
	for _, ends := range []int64{0, time.Now().Add(time.Hour).Unix()} {
		if _, err := d.Store.DB.ExecContext(t.Context(), "UPDATE certificates SET not_after = ?", ends); err != nil {
			t.Fatal(err)
		}
		if err := checkPage(t.Context(), d, site.ID, "/"); err != nil || secure != (ends > 0) {
			t.Errorf("certificate until %d: over HTTPS %v, %v", ends, secure, err)
		}
	}
}
