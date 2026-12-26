package siteconf

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
)

func TestMailDomains(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	if err := s.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	old := trusted
	t.Cleanup(func() { trusted = old })
	trusted = func(chain, name string, _ time.Time) bool { return chain == "public" && name == "shop.test" }
	site, err := s.CreateSite(t.Context(), db.CreateSiteParams{Name: "shop", Config: "{}"})
	if err != nil {
		t.Fatal(err)
	}
	c, on := Default(), true
	c.Domains, c.RedirectDomains = []string{"shop.test", "bank.test"}, []string{"www.shop.test"}
	check := func(what string, want ...string) {
		t.Helper()
		if got, err := MailDomains(t.Context(), s.Queries, site, c, time.Now()); err != nil || !slices.Equal(got, want) {
			t.Errorf("%s: %v %v", what, got, err)
		}
	}
	check("mail is off")
	c.Mail = &on
	check("a site of the owner", "shop.test", "bank.test", "www.shop.test")
	user, err := s.CreateUser(t.Context(), db.CreateUserParams{Email: "k@example.com", Name: "k", Role: "viewer", PasswordHash: "x"})
	if err == nil {
		err = s.SetCustomer(t.Context(), db.SetCustomerParams{UserID: user.ID, MaxSites: 1, MemoryMb: 64, CpuPercent: 5})
	}
	if err == nil {
		err = s.AddGrant(t.Context(), db.AddGrantParams{UserID: user.ID, SiteID: site.ID})
	}
	if err != nil {
		t.Fatal(err)
	}
	check("a customer without a certificate")
	for chain, want := range map[string][]string{"their own": nil, "public": {"shop.test"}} {
		cert, err := s.CreateCertificate(t.Context(), db.CreateCertificateParams{Name: chain, Domains: `["shop.test"]`, Kind: "custom", ChainPem: chain, DnsAccountID: (*int64)(nil)})
		if err != nil {
			t.Fatal(err)
		}
		site.CertificateID = &cert.ID
		check(chain, want...)
	}
	missing := int64(99)
	site.CertificateID = &missing
	if _, err := MailDomains(t.Context(), s.Queries, site, c, time.Now()); err == nil {
		t.Error("no error without the certificate")
	}
}
