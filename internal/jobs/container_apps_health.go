package jobs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"bulwarkcp/internal/siteconf"
	"bulwarkcp/internal/store/db"
)

const (
	appCheckTimeout = 5 * time.Second
	appCheckBody    = 64 << 10
)

var appCheckClient = &http.Client{
	Transport:     &http.Transport{DisableKeepAlives: true, MaxResponseHeaderBytes: 64 << 10, DialContext: (&net.Dialer{Timeout: 2 * time.Second}).DialContext},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// AppHealthy asks the app itself through the port on this server. Its answer is never followed elsewhere, and errors hold nothing of it.
func AppHealthy(ctx context.Context, site db.Site, port int, health string) error {
	c, err := siteconf.Parse(site)
	if err != nil {
		return fmt.Errorf("read the settings of the site: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, appCheckTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:"+strconv.Itoa(port), nil)
	if err != nil {
		return err
	}
	if req.URL.Path, err = url.PathUnescape(health); err != nil {
		return fmt.Errorf("the health path can't be used: %w", err)
	}
	req.URL.RawPath = health
	req.Header.Set("User-Agent", "BulwarkCP health check")
	for _, name := range c.Domains {
		if !strings.HasPrefix(name, "*.") {
			req.Host = name
			break
		}
	}
	res, err := appCheckClient.Do(req)
	if err != nil {
		return errors.New("the app doesn't answer")
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, appCheckBody))
	if res.StatusCode < 200 || res.StatusCode > 399 {
		return fmt.Errorf("the app answers with status %d", res.StatusCode)
	}
	return nil
}

// waitUntilHealthy gives a new container time to start.
func (w *appWork) waitUntilHealthy(ctx context.Context, slot int64, health string) error {
	w.Printf("Waiting for the health check")
	deadline := time.Now().Add(appHealthWait)
	for {
		err := AppHealthy(ctx, w.site, w.ports[slot], health)
		if err == nil || ctx.Err() != nil {
			return ctx.Err()
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the health check failed: %w", err)
		}
		if err := pause(ctx, appPause); err != nil {
			return err
		}
	}
}
