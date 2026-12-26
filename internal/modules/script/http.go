package script

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"syscall"
	"time"

	"go.starlark.net/starlark"

	"bulwarkcp/internal/modules"
	"bulwarkcp/internal/netguard"
)

const (
	maxRequests = 20       // of one call, redirects included
	maxBody     = 4 << 20  // of one answer
	maxBodies   = 16 << 20 // of all
	maxAddress  = 8 << 10
	patience    = 15 * time.Second // for one answer
)

var (
	errTooMany  = errors.New("too many requests")
	errTooLarge = errors.New("too large")
	errForeign  = errors.New("the address is not https, or its host is not in the header")
	errClosed   = errors.New("not an address on the internet")
)

// fetcher is http_get for one call.
type fetcher struct {
	ctx      context.Context //nolint:containedctx // it lives as long as the call
	hosts    []string
	agent    string
	client   *http.Client
	open     bool // false while the file is loaded
	requests int
	bytes    int64
}

func (r Runner) newFetcher(ctx context.Context, hosts []string) *fetcher {
	f := &fetcher{ctx: ctx, hosts: hosts, agent: "bulwarkcp-script/" + r.Version}
	transport := r.transport
	if transport == nil {
		transport = &http.Transport{ // no proxy from the environment
			DialContext:            (&net.Dialer{Timeout: 10 * time.Second, Control: publicOnly}).DialContext,
			TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12},
			TLSHandshakeTimeout:    10 * time.Second,
			ForceAttemptHTTP2:      true,
			DisableCompression:     true, // so that the limits count what really arrives
			MaxResponseHeaderBytes: 64 << 10,
			MaxIdleConns:           4,
		}
	}
	f.client = &http.Client{Transport: transport, CheckRedirect: f.redirect}
	return f
}

// publicOnly is a second lock behind the unit.
func publicOnly(_, address string, _ syscall.RawConn) error {
	at, err := netip.ParseAddrPort(address)
	if err != nil {
		return errClosed
	}
	if !netguard.Public(at.Addr()) {
		return errClosed
	}
	return nil
}

// allow counts a request and looks where it goes.
func (f *fetcher) allow(u *url.URL) error {
	if u.Scheme != "https" || u.User != nil || u.Opaque != "" || !slices.Contains(f.hosts, u.Host) { // a port is part of u.Host
		return errForeign
	}
	if f.requests++; f.requests > maxRequests {
		return errTooMany
	}
	return nil
}

func (f *fetcher) redirect(next *http.Request, _ []*http.Request) error {
	next.Header.Del("Referer")
	return f.allow(next.URL)
}

// get is http_get(url, params={}, default=…). It returns the decoded JSON, and the default when there is no such page (404).
func (f *fetcher) get(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var address string
	var params *starlark.Dict
	var missing starlark.Value
	if err := starlark.UnpackArgs("http_get", args, kwargs, "url", &address, "params?", &params, "default?", &missing); err != nil {
		return nil, err
	}
	if !f.open {
		return nil, errors.New("http_get: only page and action can use the network, and not while the file is loaded")
	}
	target, err := withParams(address, params)
	if err != nil {
		return nil, fmt.Errorf("http_get: %w", err)
	}
	if err := f.allow(target); err != nil {
		return nil, f.explain(target.Hostname(), err)
	}
	ctx, cancel := context.WithTimeout(f.ctx, patience)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, errors.New("http_get: not an address")
	}
	req.Header.Set("User-Agent", f.agent)
	req.Header.Set("Accept", "application/json")
	res, err := f.client.Do(req)
	if err != nil {
		return nil, f.explain(target.Host, err)
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound && missing != nil {
		return missing, nil
	}
	if err := refusal(target.Host, res); err != nil {
		return nil, err
	}
	v, err := decodeJSON(&limited{f: f, r: res.Body, left: maxBody})
	if err != nil {
		return nil, f.explain(target.Host, err)
	}
	return v, nil
}

func withParams(address string, params *starlark.Dict) (*url.URL, error) {
	target, err := url.Parse(address)
	if err != nil {
		return nil, errors.New("not an address")
	}
	query := target.Query()
	if params != nil {
		for _, item := range params.Items() {
			name, ok := starlark.AsString(item[0])
			if !ok {
				return nil, errors.New("params: names must be strings")
			}
			switch v := item[1].(type) {
			case starlark.String:
				query.Set(name, string(v))
			case starlark.Int:
				query.Set(name, v.String())
			case starlark.Bool:
				query.Set(name, strconv.FormatBool(bool(v)))
			default:
				return nil, fmt.Errorf("params: %s must be a string, a number or a bool; use json.encode for lists", name)
			}
		}
	}
	target.RawQuery, target.Fragment, target.RawFragment = query.Encode(), "", ""
	if len(target.String()) > maxAddress {
		return nil, errors.New("the address is too long")
	}
	return target, nil
}

func refusal(host string, res *http.Response) error {
	code := res.StatusCode
	switch {
	case code == http.StatusOK && res.Header.Get("Content-Encoding") != "" && res.Header.Get("Content-Encoding") != "identity":
		return network("%s sent an answer in a form that nobody asked for.", host)
	case code == http.StatusOK:
		return nil
	case code == http.StatusTooManyRequests:
		if seconds, err := strconv.Atoi(res.Header.Get("Retry-After")); err == nil && seconds > 0 && seconds < 3600 {
			return network("%s gets too many requests from this server. Try again in %d seconds.", host, seconds)
		}
		return network("%s gets too many requests from this server. Try again in a minute.", host)
	case code >= http.StatusInternalServerError:
		return network("%s has a problem right now (%d). Try again later.", host, code)
	case code == http.StatusNotFound:
		return fmt.Errorf("http_get: %s has no such page (404)", host)
	}
	return fmt.Errorf("http_get: %s did not accept the request (%d)", host, code)
}

func network(format string, values ...any) *modules.Failure {
	return &modules.Failure{Code: "network", Message: fmt.Sprintf(format, values...)}
}

// explain drops the words of the network library, which name addresses and ports.
func (f *fetcher) explain(host string, err error) error {
	switch {
	case errors.Is(err, errTooMany):
		return &modules.Failure{Code: "limit", Message: fmt.Sprintf("The module sent more than %d requests at once.", maxRequests)}
	case errors.Is(err, errTooLarge), errors.Is(err, errParts):
		return &modules.Failure{Code: "limit", Message: "The answer of " + host + " is too large."}
	case errors.Is(err, errForeign):
		return fmt.Errorf("http_get: %w", errForeign)
	case errors.Is(err, errBadJSON):
		return network("%s sent an answer that is no JSON.", host)
	case errors.Is(err, errClosed):
		return network("%s leads to an address that modules can't reach.", host)
	}
	if name, ok := errors.AsType[*net.DNSError](err); ok && name.IsNotFound {
		return network("%s was not found.", host)
	}
	if wait, ok := errors.AsType[net.Error](err); ok && wait.Timeout() {
		return network("%s took too long to answer.", host)
	}
	return network("%s can't be reached.", host)
}

type limited struct {
	f    *fetcher
	r    io.Reader
	left int64
}

func (l *limited) Read(p []byte) (int, error) {
	if l.left <= 0 || l.f.bytes >= maxBodies {
		return 0, errTooLarge
	}
	n, err := l.r.Read(p[:min(int64(len(p)), l.left)])
	l.left -= int64(n)
	l.f.bytes += int64(n)
	return n, err
}
