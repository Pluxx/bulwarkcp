package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"bulwarkcp/internal/netguard"
)

const (
	rdapBootstrap     = "https://data.iana.org/rdap/dns.json"
	rdapTimeout       = 10 * time.Second
	rdapBootstrapSize = 1 << 20
	rdapAnswerSize    = 256 << 10
	rdapEndings       = 5000 // the list has about 1200
)

var errNoRDAP = errors.New("the registry offers no look-up of this kind")

// rdapClient asks registries. It keeps the list of their addresses for a day.
type rdapClient struct {
	mu     sync.Mutex
	bases  map[string]string // by ending
	loaded time.Time
	http   *http.Client // nil: the guarded one
}

func (c *rdapClient) client() *http.Client {
	if c.http != nil {
		return c.http
	}
	return netguard.Client(netguard.Dialer{Timeout: rdapTimeout, Ports: []uint16{443}}, 3)
}

// get reads an answer of at most limit bytes into out.
func (c *rdapClient) get(ctx context.Context, address string, limit int64, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/rdap+json, application/json")
	req.Header.Set("User-Agent", "BulwarkCP domain check")
	res, err := c.client().Do(req)
	if err != nil {
		return errors.New(netguard.Explain(err))
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("the answer has status %d", res.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return errors.New(netguard.Explain(err))
	}
	if int64(len(body)) > limit {
		return errors.New("the answer is too large")
	}
	return json.Unmarshal(body, out)
}

// base is the address of the registry of a domain, for the longest ending that the list knows.
func (c *rdapClient) base(ctx context.Context, domain string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if time.Since(c.loaded) > 24*time.Hour {
		var list struct {
			Services [][][]string `json:"services"`
		}
		if err := c.get(ctx, rdapBootstrap, rdapBootstrapSize, &list); err != nil {
			return "", fmt.Errorf("the list of registries: %w", err)
		}
		c.bases, c.loaded = readBootstrap(list.Services), time.Now()
	}
	for rest := domain; ; {
		var found bool
		if _, rest, found = strings.Cut(rest, "."); !found {
			return "", errNoRDAP
		}
		if base := c.bases[rest]; base != "" {
			return base, nil
		}
	}
}

// readBootstrap keeps only addresses with https.
func readBootstrap(services [][][]string) map[string]string {
	out := map[string]string{}
	for _, service := range services {
		if len(service) != 2 {
			continue
		}
		for _, address := range service[1] {
			u, err := url.Parse(address)
			if err != nil || u.Scheme != "https" || netguard.CheckURL(u) != nil || u.RawQuery != "" {
				continue
			}
			for _, ending := range service[0] {
				if len(out) < rdapEndings {
					out[strings.ToLower(ending)] = strings.TrimSuffix(u.String(), "/") + "/"
				}
			}
			break
		}
	}
	return out
}

func (c *rdapClient) expiry(ctx context.Context, domain string) (int64, error) {
	base, err := c.base(ctx, domain)
	if err != nil {
		return 0, err
	}
	var answer struct {
		LDHName string `json:"ldhName"`
		Events  []struct {
			Action string `json:"eventAction"`
			Date   string `json:"eventDate"`
		} `json:"events"`
	}
	if err := c.get(ctx, base+"domain/"+url.PathEscape(domain), rdapAnswerSize, &answer); err != nil {
		return 0, err
	}
	if answer.LDHName != "" && !strings.EqualFold(strings.TrimSuffix(answer.LDHName, "."), domain) {
		return 0, errors.New("the answer is about another domain")
	}
	for _, event := range answer.Events {
		if event.Action != "expiration" {
			continue
		}
		at, err := time.Parse(time.RFC3339, event.Date)
		if err != nil || at.Year() < 2000 || at.After(time.Now().AddDate(20, 0, 0)) {
			return 0, errors.New("the answer names no date that can be right")
		}
		return at.Unix(), nil
	}
	return 0, errors.New("the registry names no end of the registration")
}
