// Package provider talks to the DNS providers of the panel. Only the worker carries it, like acme/issuer.
package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"bulwarkcp/internal/dnszone"
)

const ttl = 300 // seconds, so that a new address gets around soon

var errMissing = errors.New("not found")

func fullName(zone, name string) string {
	if name == "@" {
		return zone
	}
	return name + "." + zone
}

// rest is the JSON API of a provider.
type rest struct {
	client *http.Client
	base   string
	token  string
}

func (r rest) call(ctx context.Context, method string, path []string, query url.Values, body, out any) error {
	at, err := url.Parse(r.base)
	if err != nil {
		return err
	}
	for _, part := range path {
		at = at.JoinPath(url.PathEscape(part))
	}
	at.RawQuery = query.Encode()
	var content io.Reader
	if body != nil {
		text, err := json.Marshal(body)
		if err != nil {
			return err
		}
		content = bytes.NewReader(text)
	}
	req, err := http.NewRequestWithContext(ctx, method, at.String(), content)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+r.token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "bulwarkcp")
	res, err := r.client.Do(req)
	if err != nil {
		return fmt.Errorf("the DNS provider can't be reached: %w", err)
	}
	defer res.Body.Close()
	answer, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	switch {
	case err != nil:
		return err
	case res.StatusCode == http.StatusNotFound:
		return errMissing
	case res.StatusCode == http.StatusUnauthorized, res.StatusCode == http.StatusForbidden:
		return dnszone.ErrRefused
	case res.StatusCode/100 != 2:
		return fmt.Errorf("the DNS provider answers with status %d: %.300s", res.StatusCode, strings.ToValidUTF8(string(answer), ""))
	case out == nil:
		return nil
	}
	if err := json.Unmarshal(answer, out); err != nil {
		return fmt.Errorf("the DNS provider sent an answer that can't be read: %w", err)
	}
	return nil
}

func found(err error) (bool, error) {
	if errors.Is(err, errMissing) {
		return false, nil
	}
	return err == nil, err
}

func newClient() *http.Client {
	return &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// Open takes the credentials of a DNS account as acme.ProviderFields names them.
func Open(provider string, c map[string]string) (dnszone.Provider, error) {
	api := func(base string) rest { return rest{client: newClient(), base: base, token: c["token"]} }
	switch provider {
	case "cloudflare":
		return cloudflare{api("https://api.cloudflare.com/client/v4")}, nil
	case "hetzner":
		return hetzner{api("https://api.hetzner.cloud/v1")}, nil
	case "digitalocean":
		return digitalOcean{api("https://api.digitalocean.com/v2")}, nil
	case "gandi":
		return gandi{api("https://api.gandi.net/v5/livedns")}, nil
	case "route53":
		return newRoute53(c), nil
	case "ovh":
		return newOVH(c)
	}
	return nil, fmt.Errorf("unknown DNS provider %q", provider)
}
