package acme

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

var tokenPattern = regexp.MustCompile(`\A[A-Za-z0-9_-]{16,200}\z`)

func challengePath(dir, token string) (string, error) {
	if !tokenPattern.MatchString(token) { // it comes from the CA and becomes a file name
		return "", errors.New("the certificate authority sent an unusable token")
	}
	return filepath.Join(dir, token), nil
}

// WriteChallenge puts an answer where nginx serves it. The mode matters: it limits what the folder's ACL gives to nginx.
func WriteChallenge(dir, token, answer string) error {
	path, err := challengePath(dir, token)
	if err != nil {
		return err
	}
	return os.WriteFile(path, []byte(answer), 0o644)
}

func RemoveChallenge(dir, token string) error {
	path, err := challengePath(dir, token)
	if err != nil {
		return err
	}
	return os.Remove(path)
}

// ReachesUs fetches a test file from a name that doesn't point here directly, which proves a proxy that passes requests on.
func ReachesUs(ctx context.Context, dir, domain string, at netip.Addr) (bool, error) {
	token, answer := "bulwarkcp-"+rand.Text(), rand.Text()
	if err := WriteChallenge(dir, token, answer); err != nil {
		return false, err
	}
	defer func() { _ = RemoveChallenge(dir, token) }()

	client := &http.Client{
		Timeout:       10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		// The checked address, not a second lookup that could answer with an internal one.
		Transport: &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, netip.AddrPortFrom(at, 80).String())
		}},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://%s/.well-known/acme-challenge/%s", domain, token), nil)
	if err != nil {
		return false, err
	}
	res, err := client.Do(req)
	if err != nil {
		return false, nil //nolint:nilerr // not reachable is an answer
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 100))
	return res.StatusCode == http.StatusOK && string(body) == answer, nil
}
