package provider

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/ovh/go-ovh/ovh"

	"bulwarkcp/internal/dnszone"
)

// answers maps "GET /path?query" to a JSON answer; anything else is a 404. It returns what was written.
func answers(t *testing.T, known map[string]string) (string, *[]string) {
	t.Helper()
	var writes []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.Method != http.MethodGet {
			writes = append(writes, fmt.Sprintf("%s %s %s", r.Method, r.URL.RequestURI(), body))
			fmt.Fprint(w, "{}")
			return
		}
		answer, ok := known[r.URL.RequestURI()]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, "{}")
			return
		}
		fmt.Fprint(w, answer)
	}))
	t.Cleanup(server.Close)
	return server.URL, &writes
}

func TestProviders(t *testing.T) {
	const old, next = "203.0.113.4", "203.0.113.5"
	for name, c := range map[string]struct {
		known  map[string]string
		open   func(base string) dnszone.Provider
		writes []string
	}{
		"cloudflare": {
			known: map[string]string{
				"/zones?name=example.com": `{"result":[{"id":"z1","name":"example.com"}]}`, "/zones?name=example.org": `{"result":[]}`,
				"/zones/z1/dns_records?name=www.example.com&per_page=100&type=A":    `{"result":[{"id":"r1","type":"A","name":"www.example.com","content":"203.0.113.4","proxied":true}]}`,
				"/zones/z1/dns_records?name=www.example.com&per_page=100&type=AAAA": `{"result":[]}`,
			},
			open: func(base string) dnszone.Provider { return cloudflare{rest{newClient(), base, "secret"}} },
			writes: []string{
				`POST /zones/z1/dns_records {"type":"A","name":"new.example.com","content":"203.0.113.5","ttl":300}`,
				`PATCH /zones/z1/dns_records/r1 {"content":"203.0.113.5"}`,
			},
		},
		"digitalocean": {
			known: map[string]string{
				"/domains/example.com": `{"domain":{}}`,
				"/domains/example.com/records?name=www.example.com&per_page=200&type=A":    `{"domain_records":[{"id":7,"type":"A","name":"www","data":"203.0.113.4"}]}`,
				"/domains/example.com/records?name=www.example.com&per_page=200&type=AAAA": `{"domain_records":[]}`,
			},
			open: func(base string) dnszone.Provider { return digitalOcean{rest{newClient(), base, "secret"}} },
			writes: []string{
				`POST /domains/example.com/records {"type":"A","name":"new","data":"203.0.113.5","ttl":300}`,
				`PATCH /domains/example.com/records/7 {"type":"A","data":"203.0.113.5"}`,
			},
		},
		"hetzner": {
			known: map[string]string{
				"/zones/example.com": `{"zone":{}}`, "/zones/example.com/rrsets/www/A": `{"rrset":{"records":[{"value":"203.0.113.4","comment":"web"},{"value":"203.0.113.9"}]}}`,
			},
			open: func(base string) dnszone.Provider { return hetzner{rest{newClient(), base, "secret"}} },
			writes: []string{
				`POST /zones/example.com/rrsets {"name":"new","records":[{"value":"203.0.113.5"}],"ttl":300,"type":"A"}`,
				`POST /zones/example.com/rrsets/www/A/actions/set_records {"records":[{"value":"203.0.113.5","comment":"web"},{"value":"203.0.113.9"}]}`,
			},
		},
		"gandi": {
			known: map[string]string{
				"/domains/example.com": `{}`, "/domains/example.com/records/www/A": `{"rrset_values":["203.0.113.4"],"rrset_ttl":600}`,
			},
			open: func(base string) dnszone.Provider { return gandi{rest{newClient(), base, "secret"}} },
			writes: []string{
				`POST /domains/example.com/records/new/A {"rrset_values":["203.0.113.5"],"rrset_ttl":300}`,
				`PUT /domains/example.com/records/www/A {"rrset_values":["203.0.113.5"],"rrset_ttl":600}`,
			},
		},
		"ovh": {
			known: map[string]string{
				"/auth/time": `1`, "/domain/zone/example.com": `{"name":"example.com"}`,
				"/domain/zone/example.com/record?fieldType=A&subDomain=www":    `[3]`,
				"/domain/zone/example.com/record?fieldType=AAAA&subDomain=www": `[]`,
				"/domain/zone/example.com/record/3":                            `{"fieldType":"A","subDomain":"www","target":"203.0.113.4","ttl":60}`,
			},
			open: func(base string) dnszone.Provider {
				client, err := ovh.NewClient(base, "a", "b", "c")
				if err != nil {
					t.Fatal(err)
				}
				return ovhCloud{client}
			},
			writes: []string{
				`POST /domain/zone/example.com/record {"fieldType":"A","subDomain":"new","target":"203.0.113.5","ttl":300}`,
				`PUT /domain/zone/example.com/record/3 {"subDomain":"www","target":"203.0.113.5","ttl":60}`, `POST /domain/zone/example.com/refresh `,
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			base, writes := answers(t, c.known)
			p, ctx := c.open(base), t.Context()
			if has, err := p.Has(ctx, "example.com"); !has || err != nil {
				t.Fatalf("zone: %v, %v", has, err)
			}
			if has, err := p.Has(ctx, "example.org"); has || err != nil {
				t.Errorf("foreign zone: %v, %v", has, err)
			}
			if got, err := p.Values(ctx, "example.com", "www", "A"); err != nil || got[0] != old {
				t.Fatalf("A: %v, %v", got, err)
			}
			if got, err := p.Values(ctx, "example.com", "www", "AAAA"); err != nil || len(got) > 0 {
				t.Errorf("AAAA: %v, %v", got, err)
			}
			if err := p.Create(ctx, "example.com", "new", "A", next); err != nil {
				t.Error(err)
			}
			if err := p.Replace(ctx, "example.com", "www", "A", old, next); err != nil {
				t.Error(err)
			}
			if err := p.Replace(ctx, "example.com", "www", "A", "198.51.100.1", next); err == nil {
				t.Error("replaced what isn't there")
			}
			if publisher, ok := p.(dnszone.Publisher); ok {
				if err := publisher.Publish(ctx, "example.com"); err != nil {
					t.Error(err)
				}
			}
			if !slices.Equal(*writes, c.writes) {
				t.Errorf("wrote %s", strings.Join(*writes, "\n"))
			}
		})
	}
}

func TestRefusedKey(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_ = json.NewEncoder(w).Encode(map[string]string{"message": "no"})
	}))
	defer server.Close()
	if _, err := (hetzner{rest{newClient(), server.URL, "secret"}}).Has(t.Context(), "example.com"); !errors.Is(err, dnszone.ErrRefused) {
		t.Errorf("got %v", err)
	}
}
