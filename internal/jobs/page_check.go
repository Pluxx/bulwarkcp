package jobs

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/lazyre"
	"bulwarkcp/internal/netguard"
	"bulwarkcp/internal/siteconf"
	"bulwarkcp/internal/store/db"
)

const (
	pageCheckTimeout   = 15 * time.Second // of one request
	pageCheckRedirects = 3
	pageCheckBody      = 64 << 10
)

// Replaced in tests.
var (
	pageCheckRetries = 5 * time.Second // PHP or the app may just be starting
	pageCheckPause   = time.Second
	pageCheckHost    = "127.0.0.1"
	pageCheckPorts   = map[string]string{"http": "80", "https": "443"}
)

// phpStopped matches what PHP itself prints. A page that quotes it has it escaped or within a line.
var phpStopped = lazyre.New(`(?m)<b>(?:Fatal|Parse) error</b>:|^(?:PHP )?(?:Fatal|Parse) error: `)

// checkPage opens a page of a site through nginx of this server, wherever its domain points to. It returns nil when the site answers, also
// when it asks for its password, and for a site that is offline on purpose. A page that somebody named must exist; "" and "/" may be
// anything. The errors hold nothing that the site wrote.
func checkPage(ctx context.Context, d *Deps, siteID int64, path string) error {
	site, err := d.Store.GetSite(ctx, siteID)
	if err != nil {
		return fmt.Errorf("load the site for the page check: %w", err)
	}
	c, err := siteconf.Parse(site)
	if err != nil {
		return fmt.Errorf("read the settings of the site for the page check: %w", err)
	}
	if site.State == "suspended" || site.State == "trashed" || c.Maintenance {
		return nil
	}
	secure, err := servesHTTPS(ctx, d, site)
	if err != nil {
		return fmt.Errorf("load the certificate for the page check: %w", err)
	}
	address, err := pageAddress(c, path, secure)
	if err != nil {
		return err
	}
	lastStart := time.Now().Add(pageCheckRetries)
	for {
		err = openPage(ctx, address, secure)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err == nil || time.Now().Add(pageCheckPause).After(lastStart) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(pageCheckPause):
		}
	}
}

// servesHTTPS is false until the first certificate is there: nginx has no HTTPS for the site before (see siteconf.Build).
func servesHTTPS(ctx context.Context, d *Deps, site db.Site) (bool, error) {
	if site.CertificateID == nil {
		return false, nil
	}
	cert, err := d.Store.GetCertificate(ctx, *site.CertificateID)
	return cert.NotAfter > 0, err
}

func pageAddress(c apigen.SiteConfig, path string, secure bool) (*url.URL, error) {
	if path == "" {
		path = "/"
	}
	u, err := url.ParseRequestURI(path)
	if err != nil || !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") || strings.ContainsAny(path, "\\#") {
		return nil, errors.New("the page to check has to be a path such as /en/start")
	}
	u.Scheme = "http"
	if secure {
		u.Scheme = "https"
	}
	for _, domain := range c.Domains {
		if !strings.HasPrefix(domain, "*") {
			u.Host = domain
			return u, nil
		}
	}
	return nil, errors.New("the page check needs a domain without *")
}

func openPage(ctx context.Context, address *url.URL, secure bool) error {
	ctx, cancel := context.WithTimeout(ctx, pageCheckTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address.String(), nil)
	if err != nil {
		return errors.New("the address of the page to check isn't valid")
	}
	req.Header.Set("User-Agent", "BulwarkCP page monitor")
	req.Header.Set("Accept", "text/html,*/*;q=0.8")
	req.Header.Set("Cookie", "bulwarkcp_check=1") // an unknown cookie keeps the page cache out of it
	res, err := pageClient(address.Host, secure).Do(req)
	if err != nil {
		return fmt.Errorf("the site doesn't answer: %s", netguard.Explain(err))
	}
	defer res.Body.Close()
	missing := res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusGone
	if res.StatusCode >= 500 || missing && address.RequestURI() != "/" {
		return fmt.Errorf("the page %s answers with error %d", address.EscapedPath(), res.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, pageCheckBody))
	if phpStopped.FindSubmatch(body) != nil {
		return fmt.Errorf("the page %s stops with a fatal error of PHP", address.EscapedPath())
	}
	if err != nil {
		return fmt.Errorf("the page %s breaks off: %s", address.EscapedPath(), netguard.Explain(err))
	}
	return nil
}

// pageClient connects to nginx of this server only, whatever the address says. Any other redirect is an answer, too, so it ends there.
func pageClient(host string, secure bool) *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			DisableKeepAlives: true, MaxResponseHeaderBytes: 64 << 10,
			// The connection never leaves the server, and a certificate for the CDN in front of it is enough here.
			TLSClientConfig: &tls.Config{ServerName: host, InsecureSkipVerify: true}, //nolint:gosec // see above
			DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
				scheme := "http"
				if strings.HasSuffix(address, ":443") {
					scheme = "https"
				}
				return new(net.Dialer).DialContext(ctx, network, net.JoinHostPort(pageCheckHost, pageCheckPorts[scheme]))
			},
		},
		CheckRedirect: func(r *http.Request, via []*http.Request) error {
			known := r.URL.Scheme == "http" || r.URL.Scheme == "https" && secure
			if len(via) > pageCheckRedirects || !known || !strings.EqualFold(r.URL.Host, host) {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}
}
