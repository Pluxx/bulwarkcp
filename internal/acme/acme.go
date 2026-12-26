// Package acme holds what the API and the worker share about certificates: checks, dates and the contract with the CA.
// The ACME client itself is in acme/issuer, so that only the worker carries it.
package acme

import (
	"context"
	"errors"
	"net/netip"
	"os"
	"slices"
	"strings"
	"time"
)

const (
	HTTP01 = "http-01"
	DNS01  = "dns-01"

	production = "https://acme-v02.api.letsencrypt.org/directory"
	staging    = "https://acme-staging-v02.api.letsencrypt.org/directory"

	// ShortLived is the only profile with which Let's Encrypt certifies IP addresses. Such certificates last about 6 days.
	ShortLived = "shortlived"
)

// IsAddress reports whether a name of a certificate is an IP address (RFC 8738).
func IsAddress(name string) bool {
	_, err := netip.ParseAddr(name)
	return err == nil
}

// ChallengeDir is where nginx looks for the answers to HTTP-01.
const ChallengeDir = "/var/lib/bulwarkcp/acme-challenge"

// Directory is the address of the CA. The variable points a test installation to its own one.
func Directory(test bool) string {
	switch override := os.Getenv("BULWARKCP_ACME_DIRECTORY"); {
	case override != "":
		return override
	case test:
		return staging
	}
	return production
}

// Account is the registration at one CA. Key is a PEM private key, so the whole value is a secret.
type Account struct {
	Directory string `json:"directory"`
	Email     string `json:"email"`
	Key       string `json:"key"`
	URI       string `json:"uri"`
}

type Order struct {
	Domains     []string
	Challenge   string
	Provider    string
	Credentials map[string]string
	// Profile is one that the CA offers, or "" for its default.
	Profile string
	// Replaces is the chain of the certificate this order renews at the same CA, or "".
	Replaces string
}

type Issuer interface {
	Register(ctx context.Context, directory, email string) (Account, error)
	Obtain(ctx context.Context, account Account, order Order) (chainPEM, keyPEM string, err error)
	// RenewalWindow asks for the ACME Renewal Information of a certificate.
	RenewalWindow(ctx context.Context, directory, chainPEM string) (start, end time.Time, err error)
}

// ErrNoAccount means the CA doesn't know the account any more.
var ErrNoAccount = errors.New("the certificate authority doesn't know this server's account any more; the next attempt creates a new one")

// RateLimited means the CA refuses more requests until a time.
type RateLimited struct {
	Until  time.Time
	Detail string
}

func (e *RateLimited) Error() string {
	return "The certificate authority limits how many requests it takes: " + e.Detail
}

// ProviderFields names the credentials of each DNS provider the panel offers.
var ProviderFields = map[string][]string{
	"cloudflare":   {"token"},
	"hetzner":      {"token"},
	"digitalocean": {"token"},
	"gandi":        {"token"},
	"route53":      {"access_key_id", "secret_access_key"},
	"ovh":          {"endpoint", "application_key", "application_secret", "consumer_key"},
}

// OVHEndpoints is a closed list, because the client would take any address.
var OVHEndpoints = []string{"ovh-eu", "ovh-ca", "ovh-us"}

// Covers reports whether a certificate for names is valid for domain.
func Covers(names []string, domain string) bool {
	_, parent, _ := strings.Cut(domain, ".")
	return slices.Contains(names, domain) || (!strings.HasPrefix(domain, "*.") && slices.Contains(names, "*."+parent))
}

const (
	day = 24 * time.Hour
	// settle keeps a CA that always answers "renew now" from causing a loop.
	settle = day
	// brief is a lifetime with little time for a second attempt. Let's Encrypt draws the line there, too.
	brief = 10 * day
)

// RenewAt is two thirds into the lifetime, or half of a brief one, for a CA without renewal information.
func RenewAt(notBefore, notAfter time.Time) time.Time {
	lifetime := notAfter.Sub(notBefore)
	if lifetime < brief {
		return notBefore.Add(lifetime / 2)
	}
	return notBefore.Add(lifetime * 2 / 3)
}

// RenewInWindow follows RFC 9773: a random time in the suggested window, kept as long as the window contains it.
// random returns a number in [0, n).
func RenewInWindow(current, start, end, notBefore, notAfter time.Time, random func(n int64) int64) time.Time {
	if !end.After(start) || start.After(notAfter) {
		return RenewAt(notBefore, notAfter)
	}
	if current.Before(start) || current.After(end) {
		current = start.Add(time.Duration(random(int64(end.Sub(start)))))
	}
	if earliest := notBefore.Add(settle); current.Before(earliest) {
		return earliest
	}
	// Let's Encrypt suggests half of a brief lifetime, too. Later would leave too few attempts.
	if lifetime := notAfter.Sub(notBefore); lifetime < brief && current.After(notBefore.Add(lifetime*6/10)) {
		return RenewAt(notBefore, notAfter)
	}
	return current
}

// privateEndings are top-level names that no public authority signs. ".test" is one as well, but authorities of one's own are tried with it.
var privateEndings = []string{"local", "localhost", "localdomain", "internal", "lan", "home", "corp", "intranet", "private", "invalid", "example", "onion"}

// PrivateName returns the first name that exists only in private networks, or "".
func PrivateName(domains []string) string {
	for _, name := range domains {
		ending := name[strings.LastIndexByte(name, '.')+1:]
		if !IsAddress(name) && (ending == name || slices.Contains(privateEndings, ending) || strings.HasSuffix(name, ".home.arpa")) {
			return name
		}
	}
	return ""
}
