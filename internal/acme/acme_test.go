package acme

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"net/netip"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestRenewInWindow(t *testing.T) {
	from := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	at := func(days int) time.Time { return from.Add(time.Duration(days) * day) }
	middle := func(n int64) int64 { return n / 2 }
	for name, c := range map[string]struct{ current, start, end, want time.Time }{
		"no date yet":                   {at(0), at(60), at(62), at(61)},
		"keeps a date in the window":    {at(60).Add(time.Hour), at(60), at(62), at(60).Add(time.Hour)},
		"follows an earlier window":     {at(61), at(10), at(12), at(11)},
		"a window in the past renews":   {at(61), at(2), at(4), at(3)},
		"never right after the issuing": {at(60), at(-4), at(-2), at(1)},
		"a window turned around":        {at(61), at(62), at(60), at(60)},
		"a window after the end":        {at(61), at(95), at(99), at(60)},
	} {
		if got := RenewInWindow(c.current, c.start, c.end, from, at(90), middle); !got.Equal(c.want) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}

func TestBriefCertificateRenewsHalfway(t *testing.T) {
	from := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	at := func(hours int) time.Time { return from.Add(time.Duration(hours) * time.Hour) }
	first := func(int64) int64 { return 0 }
	for name, c := range map[string]struct{ start, end, want time.Time }{
		"no information":    {time.Time{}, time.Time{}, at(80)},
		"what the CA says":  {at(82), at(84), at(82)},
		"a window too late": {at(100), at(104), at(80)},
		"renew now":         {at(-9), at(-8), at(24)},
	} {
		if got := RenewInWindow(RenewAt(from, at(160)), c.start, c.end, from, at(160), first); !got.Equal(c.want) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}

func TestPrivateName(t *testing.T) {
	for name, private := range map[string]bool{
		"shop.example.com": false, "xn--bcher-kva.de": false, "203.0.113.5": false, "2001:db8::5": false, "local.example.org": false, "shop.app": false,
		"test.local": true, "nas": true, "db.internal": true, "a.home.arpa": true, "www.shop.lan": true,
	} {
		if got := PrivateName([]string{"fine.example.com", name}); (got == name) != private {
			t.Errorf("%s: %q", name, got)
		}
	}
}

func TestCovers(t *testing.T) {
	names := []string{"example.com", "*.example.com"}
	for domain, want := range map[string]bool{"example.com": true, "www.example.com": true, "a.b.example.com": false, "*.example.com": true, "*.b.example.com": false, "example.org": false} {
		if Covers(names, domain) != want {
			t.Errorf("%s: want %v", domain, want)
		}
	}
}

type fakeDNS map[string][]string

func (f fakeDNS) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	if host == "broken.test." {
		return nil, &net.DNSError{Err: "server misbehaving", IsTemporary: true}
	}
	texts, ok := f[strings.TrimSuffix(host, ".")]
	if !ok {
		return nil, &net.DNSError{Err: "no such host", IsNotFound: true}
	}
	var out []netip.Addr
	for _, a := range texts {
		out = append(out, netip.MustParseAddr(a))
	}
	return out, nil
}

func TestDNSCheck(t *testing.T) {
	dns := fakeDNS{
		"here.test": {"::ffff:203.0.113.5", "2001:db8::5"}, "away.test": {"198.51.100.1"}, "half.test": {"203.0.113.5", "2001:db8::bad"},
		"private.test": {"10.9.9.9"}, "metadata.test": {"169.254.169.254"}, "hosts.test": {"127.0.1.1"},
	}
	public := []string{"127.0.0.1", "10.0.0.2", "203.0.113.5", "2001:db8::5"}
	for name, c := range map[string]struct {
		domain string
		local  []string
		want   DNSStatus
		says   string
	}{
		"points here":            {"here.test", public, DNSHere, "points to this server"},
		"elsewhere":              {"away.test", public, DNSElsewhere, "203.0.113.5"},
		"wrong IPv6":             {"half.test", public, DNSElsewhere, "2001:db8::bad"},
		"missing":                {"missing.test", public, DNSBroken, "an A record with 203.0.113.5"},
		"private address":        {"private.test", public, DNSBroken, "can't be reached"},
		"internal service":       {"metadata.test", public, DNSBroken, "can't be reached"},
		"own hosts file":         {"hosts.test", public, DNSUnknown, "hosts file"},
		"resolver down":          {"broken.test", public, DNSUnknown, "Try again"},
		"server behind a router": {"away.test", []string{"192.168.1.2"}, DNSUnknown, "behind a router"},
	} {
		checker := Checker{Resolver: dns, Local: func() ([]netip.Addr, error) {
			var out []netip.Addr
			for _, a := range c.local {
				out = append(out, netip.MustParseAddr(a))
			}
			return out, nil
		}}
		if got := checker.Check(t.Context(), c.domain); got.Status != c.want || !strings.Contains(got.Message, c.says) {
			t.Errorf("%s: %d %q", name, got.Status, got.Message)
		}
	}
}

func TestLocalAddresses(t *testing.T) {
	v4 := parseFibTrie(strings.NewReader("Main:\n  +-- 0.0.0.0/0 3 0 5\n     |-- 203.0.113.0\n        /24 link UNICAST\n     |-- 203.0.113.5\n        /32 host LOCAL\n     |-- 203.0.113.255\n        /32 link BROADCAST\n"))
	v6 := parseInet6(strings.NewReader("20010db8000000000000000000000005 02 40 00 80     eth0\n"))
	if len(v4) != 1 || v4[0].String() != "203.0.113.5" || len(v6) != 1 || v6[0].String() != "2001:db8::5" {
		t.Fatalf("%v %v", v4, v6)
	}
}

func TestChallengeTokens(t *testing.T) {
	dir := t.TempDir()
	for _, bad := range []string{"", "../../etc/passwd-long", "short", strings.Repeat("a", 20) + "/x"} {
		if WriteChallenge(dir, bad, "x") == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
	token := strings.Repeat("a", 43)
	if err := WriteChallenge(dir, token, "answer"); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(dir + "/" + token)
	if err != nil || st.Mode().Perm()&0o040 == 0 {
		t.Fatalf("the ACL needs the group bits: %v %v", st, err)
	}
}

type authority struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
}

var serial int64

func sign(t *testing.T, parent *authority, edit func(*x509.Certificate)) (authority, string, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	serial++
	c := &x509.Certificate{SerialNumber: big.NewInt(serial), Subject: pkix.Name{CommonName: "Test"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(90 * day), BasicConstraintsValid: true}
	edit(c)
	signer := authority{c, key}
	if parent != nil {
		signer = *parent
	}
	der, err := x509.CreateCertificate(rand.Reader, c, signer.cert, &key.PublicKey, signer.key)
	if err != nil {
		t.Fatal(err)
	}
	cert, _ := x509.ParseCertificate(der)
	raw, _ := x509.MarshalPKCS8PrivateKey(key)
	return authority{cert, key}, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})), string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: raw}))
}

func TestParseUpload(t *testing.T) {
	ca := func(name string) func(*x509.Certificate) {
		return func(c *x509.Certificate) {
			c.Subject.CommonName, c.IsCA, c.KeyUsage = name, true, x509.KeyUsageCertSign
		}
	}
	root, rootPEM, _ := sign(t, nil, ca("Root"))
	middle, middlePEM, _ := sign(t, &root, ca("Middle"))
	site := func(edit func(*x509.Certificate)) func(*x509.Certificate) {
		return func(c *x509.Certificate) {
			c.DNSNames = []string{"Example.com", "*.example.com", "example.com"}
			if edit != nil {
				edit(c)
			}
		}
	}
	_, leaf, key := sign(t, &middle, site(nil))
	_, _, otherKey := sign(t, &middle, site(nil))

	pair, err := ParseUpload("Bag Attributes\n"+rootPEM+middlePEM+leaf, key, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if pair.ChainPEM != leaf+middlePEM+rootPEM {
		t.Error("the chain is not in order")
	}
	if !slices.Equal(pair.Domains, []string{"example.com", "*.example.com"}) || pair.Warning == "" {
		t.Errorf("%v %q", pair.Domains, pair.Warning)
	}

	refused := func(name, field, says, certs, key string) {
		t.Helper()
		_, err := ParseUpload(certs, key, time.Now())
		var bad *InputError
		if !errors.As(err, &bad) || bad.Field != field || !strings.Contains(bad.Message, says) {
			t.Errorf("%s: %v", name, err)
		}
	}
	build := func(edit func(*x509.Certificate)) (string, string) {
		_, c, k := sign(t, &middle, site(edit))
		return c, k
	}
	refused("other key", "key_pem", "doesn't belong", leaf, otherKey)
	refused("no PEM", "certificate_pem", "PEM", "hello", key)
	refused("key among certificates", "certificate_pem", "private key", leaf+key, key)
	refused("certificate as key", "key_pem", "PEM", leaf, leaf)
	refused("passphrase", "key_pem", "passphrase", leaf, "-----BEGIN ENCRYPTED PRIVATE KEY-----\nAAAA\n-----END ENCRYPTED PRIVATE KEY-----\n")
	c, k := build(func(c *x509.Certificate) { c.NotAfter = time.Now().Add(-time.Minute) })
	refused("expired", "certificate_pem", "expired", c, k)
	c, k = build(func(c *x509.Certificate) { c.NotBefore = time.Now().Add(day) })
	refused("not valid yet", "certificate_pem", "valid only from", c, k)
	c, k = build(func(c *x509.Certificate) { c.DNSNames = nil })
	refused("no domain", "certificate_pem", "no domain", c, k)
	c, k = build(func(c *x509.Certificate) { c.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth} })
	refused("client certificate", "certificate_pem", "web servers", c, k)
	c, k = build(func(c *x509.Certificate) { c.IssuingCertificateURL = []string{"http://ca.test/middle.der"} })
	refused("chain missing", "certificate_pem", "intermediate", c, k)
	if _, err := ParseUpload(c+middlePEM, k, time.Now()); err != nil {
		t.Errorf("with its chain: %v", err)
	}
}
