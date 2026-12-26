package issuer

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	lego "github.com/go-acme/lego/v4/acme"

	"bulwarkcp/internal/acme"
)

func TestExplain(t *testing.T) {
	refused := &lego.ProblemDetails{Type: problemPrefix + "dns", Detail: "no A record", URL: "https://ca.test/order/1"}
	if got := explain(fmt.Errorf("a.test: %w", errors.Join(refused, refused))).Error(); !strings.HasSuffix(got, "refused: no A record") {
		t.Errorf("%q", got)
	}
	if err := explain(&lego.ProblemDetails{Type: problemPrefix + "accountDoesNotExist"}); !errors.Is(err, acme.ErrNoAccount) {
		t.Errorf("%v", err)
	}
	var limited *acme.RateLimited
	if err := explain(&lego.RateLimitedError{ProblemDetails: refused, RetryAfter: "7200"}); !errors.As(err, &limited) || time.Until(limited.Until) < 119*time.Minute {
		t.Errorf("%v", err)
	}
	plain := errors.New("no route to host")
	if explain(plain) != plain { //nolint:errorlint // the same value
		t.Error("other errors change")
	}
}

func TestDNSProviders(t *testing.T) {
	for name, fields := range acme.ProviderFields {
		credentials := map[string]string{}
		for _, f := range fields {
			credentials[f] = "value"
		}
		if name == "ovh" {
			credentials["endpoint"] = acme.OVHEndpoints[0]
		}
		if _, err := dnsProvider(name, credentials); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		delete(credentials, fields[0])
		if _, err := dnsProvider(name, credentials); err == nil {
			t.Errorf("%s works without %s", name, fields[0])
		}
	}
}

// TestPebble needs Let's Encrypt's test server; test/pebble.sh starts it.
func TestPebble(t *testing.T) {
	if os.Getenv("BULWARKCP_PEBBLE") == "" {
		t.Skip("run test/pebble.sh")
	}
	dir, directory := t.TempDir(), acme.Directory(false)
	issuer := Issuer{ChallengeDir: dir}
	account, err := issuer.Register(t.Context(), directory, "admin@example.com")
	if err != nil || account.URI == "" {
		t.Fatal(account.URI, err)
	}
	order := acme.Order{Domains: []string{"shop.test", "www.shop.test"}, Challenge: acme.HTTP01}
	if _, _, err := issuer.Obtain(t.Context(), account, order); err == nil {
		t.Fatal("nobody answers the challenge, but there is a certificate")
	}

	listener, err := net.Listen("tcp", ":5002") // IPv4 and IPv6
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		_ = http.Serve(listener, http.StripPrefix("/.well-known/acme-challenge/", http.FileServer(http.Dir(dir))))
	}()
	chain, key, err := issuer.Obtain(t.Context(), account, order)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := acme.ParseChain(chain)
	if err != nil || leaf.VerifyHostname("www.shop.test") != nil || !strings.Contains(key, "PRIVATE KEY") {
		t.Fatal(leaf, err)
	}
	if strings.Count(chain, "BEGIN CERTIFICATE") < 2 {
		t.Error("the chain has no intermediate")
	}
	start, end, err := issuer.RenewalWindow(t.Context(), directory, chain)
	if err != nil || !end.After(start) {
		t.Fatal(start, end, err)
	}
	order.Replaces = chain
	for range 2 { // the second order replaces a certificate that was replaced already
		if _, _, err := issuer.Obtain(t.Context(), account, order); err != nil {
			t.Fatal(err)
		}
	}
	left, err := os.ReadDir(dir)
	if err != nil || len(left) != 0 {
		t.Fatalf("answers stay behind: %v %v", left, err)
	}
	for _, address := range []string{"127.0.0.1", "::1"} {
		chain, _, err := issuer.Obtain(t.Context(), account, acme.Order{Domains: []string{address}, Challenge: acme.HTTP01, Profile: acme.ShortLived})
		if err != nil {
			t.Fatal(address, err)
		}
		leaf, err := acme.ParseChain(chain)
		if err != nil || leaf.VerifyHostname(address) != nil || len(leaf.DNSNames) != 0 || leaf.Subject.CommonName != "" || leaf.NotAfter.Sub(leaf.NotBefore) > 7*24*time.Hour {
			t.Fatalf("%s: %v %+v", address, err, leaf)
		}
	}
	if _, _, err := issuer.Obtain(t.Context(), account, acme.Order{Domains: []string{"shop.test"}, Challenge: acme.HTTP01, Profile: "unknown"}); err == nil {
		t.Error("the profile isn't sent")
	}
	account.URI += "0"
	if _, _, err := issuer.Obtain(t.Context(), account, order); !errors.Is(err, acme.ErrNoAccount) {
		t.Errorf("unknown account: %v", err)
	}
}
