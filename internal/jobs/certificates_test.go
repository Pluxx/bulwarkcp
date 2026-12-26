package jobs

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"bulwarkcp/internal/acme"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/store/db"
)

// fakeCA signs what it is asked for.
type fakeCA struct {
	t           *testing.T
	registered  int
	orders      []acme.Order
	fail        error
	windowStart time.Time
}

func (f *fakeCA) Register(_ context.Context, directory, email string) (acme.Account, error) {
	f.registered++
	return acme.Account{Directory: directory, Email: email, Key: "account-key", URI: "https://ca.test/1"}, nil
}

func (f *fakeCA) Obtain(_ context.Context, account acme.Account, o acme.Order) (string, string, error) {
	if account.Key != "account-key" {
		f.t.Errorf("account: %+v", account)
	}
	f.orders = append(f.orders, o)
	if f.fail != nil {
		return "", "", f.fail
	}
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	c := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: "Fake CA"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Duration(90*24+len(f.orders)) * time.Hour)}
	for _, name := range o.Domains {
		if ip := net.ParseIP(name); ip != nil {
			c.IPAddresses, c.NotAfter = append(c.IPAddresses, ip), time.Now().Add(time.Duration(159+len(f.orders))*time.Hour)
		} else {
			c.DNSNames = append(c.DNSNames, name)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, c, c, &key.PublicKey, key)
	raw, _ := x509.MarshalPKCS8PrivateKey(key)
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})), string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: raw})), err
}

func (f *fakeCA) RenewalWindow(context.Context, string, string) (time.Time, time.Time, error) {
	if f.windowStart.IsZero() {
		return time.Time{}, time.Time{}, errors.New("not offered")
	}
	return f.windowStart, f.windowStart.Add(time.Hour), nil
}

type fixedDNS string

func (f fixedDNS) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	if f == "" {
		return nil, &net.DNSError{IsNotFound: true}
	}
	return []netip.Addr{netip.MustParseAddr(string(f))}, nil
}

const ownAddress = "203.0.113.5"

func newCA(t *testing.T, points string) *fakeCA {
	t.Helper()
	ca := &fakeCA{t: t}
	oldCA, oldDNS := ACME, DNS
	t.Cleanup(func() { ACME, DNS = oldCA, oldDNS })
	ACME = ca
	DNS = acme.Checker{Resolver: fixedDNS(points), Local: func() ([]netip.Addr, error) { return []netip.Addr{netip.MustParseAddr(ownAddress)}, nil }}
	return ca
}

func requested(t *testing.T, r *Run, domains ...string) db.Certificate {
	t.Helper()
	c, err := NewACMECertificate(t.Context(), r.Store.Queries, domains, acme.HTTP01, nil)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func reload(t *testing.T, r *Run, c db.Certificate) db.Certificate {
	t.Helper()
	c, err := r.Store.GetCertificate(t.Context(), c.ID)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func jobKinds(t *testing.T, r *Run) (kinds []string) {
	t.Helper()
	rows, err := r.Store.ListJobs(t.Context(), db.ListJobsParams{})
	if err != nil {
		t.Fatal(err)
	}
	for _, j := range rows {
		kinds = append(kinds, j.Kind)
	}
	return kinds
}

func TestIssueCertificate(t *testing.T) {
	r, agent := newRun(t)
	ca := newCA(t, ownAddress)
	site := newSite(t, r, "shop")
	cert := requested(t, r, "shop.test", "www.shop.test")
	ca.windowStart = time.Now().Add(40 * 24 * time.Hour)
	if err := issueCertificate(t.Context(), r, CertificateArgs{ID: cert.ID, SiteID: site.ID}); err != nil {
		t.Fatal(err)
	}
	cert = reload(t, r, cert)
	if cert.State != "valid" || cert.NotAfter == 0 || cert.RenewAt < ca.windowStart.Unix() || cert.RenewAt > ca.windowStart.Add(time.Hour).Unix() {
		t.Fatalf("%+v", cert)
	}
	if strings.Contains(string(cert.KeyEnc), "PRIVATE") {
		t.Fatal("the key is stored readable")
	}
	if got := agent.inputs("cert.install", "name"); !slices.Equal(got, []any{"shop.test"}) {
		t.Fatalf("installed: %v", got)
	}
	site, _ = r.Store.GetSite(t.Context(), site.ID)
	if site.CertificateID == nil || !slices.Contains(jobKinds(t, r), "site.apply") {
		t.Fatal("HTTPS is not switched on")
	}

	// A second job for the same request must not order again.
	if err := issueCertificate(t.Context(), r, CertificateArgs{ID: cert.ID}); err != nil || len(ca.orders) != 1 {
		t.Fatalf("%v, %d orders", err, len(ca.orders))
	}
	// A renewal names what it replaces and uses the same account.
	if ok, err := ClaimCertificate(t.Context(), r.Store.Queries, cert.ID); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if err := issueCertificate(t.Context(), r, CertificateArgs{ID: cert.ID}); err != nil {
		t.Fatal(err)
	}
	if ca.registered != 1 || len(ca.orders) != 2 || ca.orders[1].Replaces != cert.ChainPem {
		t.Fatalf("%d accounts, %d orders", ca.registered, len(ca.orders))
	}
	stored, _ := r.Store.Setting(t.Context(), "acme_account")
	if stored == "" || strings.Contains(stored, "account-key") {
		t.Fatal("the account key is stored readable")
	}
}

func TestIssueFailures(t *testing.T) {
	r, agent := newRun(t)
	ca := newCA(t, "10.0.0.9")
	cert := requested(t, r, "a.test")
	issue := func() (db.Certificate, error) {
		t.Helper()
		if ok, err := ClaimCertificate(t.Context(), r.Store.Queries, cert.ID); err != nil || (!ok && reload(t, r, cert).State != "pending") {
			t.Fatal(ok, err)
		}
		err := issueCertificate(t.Context(), r, CertificateArgs{ID: cert.ID})
		return reload(t, r, cert), err
	}
	c, err := issue()
	if err == nil || len(ca.orders) != 0 || c.State != "failed" || c.Failures != 0 || !strings.Contains(c.LastError, "can't be reached") {
		t.Fatalf("wrong DNS must not reach the CA: %v %+v", err, c)
	}

	if wait := time.Until(time.Unix(c.RenewAt, 0)); wait < 23*time.Hour {
		t.Fatalf("a domain that isn't ready is looked at again after %s", wait)
	}

	newDNS := newCA(t, ownAddress)
	newDNS.fail = &acme.RateLimited{Until: time.Now().Add(100 * time.Hour), Detail: "too many"}
	c, err = issue()
	if err == nil || c.Failures != 1 || c.RenewAt < time.Now().Add(99*time.Hour).Unix() {
		t.Fatalf("the CA's pause is ignored: %v %+v", err, c)
	}
	newDNS.fail = errors.New("refused")
	for range manualRetries {
		c, _ = issue()
	}
	if _, ok := MayRetry(c); ok {
		t.Fatal("endless manual attempts")
	}

	// The CA delivered, the installation failed: the next attempt installs and orders nothing.
	newDNS.fail, newDNS.orders = nil, nil
	agent.reply["cert.install"] = func(map[string]any) (any, error) { return nil, proto.Errorf("failed", "nginx is broken") }
	if c, err = issue(); err == nil || c.State != "failed" || c.NotAfter != 0 {
		t.Fatalf("%v %+v", err, c)
	}
	delete(agent.reply, "cert.install")
	if c, err = issue(); err != nil || c.State != "valid" || c.Failures != 0 || len(newDNS.orders) != 1 {
		t.Fatalf("%v, %d orders", err, len(newDNS.orders))
	}
}

func TestDueCertificates(t *testing.T) {
	r, _ := newRun(t)
	now := time.Now()
	set := func(name string, renew, created time.Time, notAfter int64, state string, used bool) db.Certificate {
		t.Helper()
		c := requested(t, r, name+".test")
		_, err := r.Store.DB.ExecContext(t.Context(), "UPDATE certificates SET renew_at = ?, created_at = ?, not_after = ?, state = ? WHERE id = ?", renew.Unix(), created.Unix(), notAfter, state, c.ID)
		if err == nil && used {
			s := newSite(t, r, name)
			err = r.Store.SetSiteCertificate(t.Context(), db.SetSiteCertificateParams{CertificateID: &c.ID, ID: s.ID})
		}
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	old, later := now.AddDate(0, -3, 0), now.Add(24*time.Hour).Unix()
	due := set("due", now.Add(-time.Hour), old, later, "valid", true)
	set("notyet", now.Add(time.Hour), old, later, "valid", true)
	set("unused", now.Add(-time.Hour), old, later, "valid", false)
	set("givenup", now.Add(-time.Hour), old, 0, "failed", true)
	fresh := set("fresh", now.Add(-time.Hour), now, 0, "failed", true)
	panel := set("panel", now.Add(-time.Hour), old, later, "valid", false)
	if err := r.Store.SetSetting(t.Context(), db.SetSettingParams{Key: "panel_applied", Value: `{"hostname":"panel.test","certificate":"` + panel.Name + `"}`}); err != nil {
		t.Fatal(err)
	}
	for range 2 { // the second round finds them claimed
		if err := renewDue(t.Context(), r.Deps); err != nil {
			t.Fatal(err)
		}
	}
	if got := len(jobKinds(t, r)); got != 3 {
		t.Fatalf("%d jobs", got)
	}
	for _, c := range []db.Certificate{due, fresh, panel} {
		if reload(t, r, c).State != "pending" {
			t.Errorf("%s is not renewed", c.Name)
		}
	}
}

func TestNewSiteCertificate(t *testing.T) {
	r, _ := newRun(t)
	site := newSite(t, r, "shop")
	if err := certificateForNewSite(t.Context(), r, site, SiteCreateArgs{SiteID: site.ID, Certificate: true}); err != nil {
		t.Fatal(err)
	}
	site, _ = r.Store.GetSite(t.Context(), site.ID)
	if site.CertificateID == nil || !slices.Equal(jobKinds(t, r), []string{"certificate.issue"}) {
		t.Fatalf("%v %v", site.CertificateID, jobKinds(t, r))
	}
	if err := dropSiteCertificate(t.Context(), r, site); err != nil {
		t.Fatal(err)
	}
	if err := deleteCertificate(t.Context(), r, CertificateArgs{ID: *site.CertificateID}); err == nil {
		t.Fatal("a certificate in use was deleted")
	}
	if err := deleteCertificate(t.Context(), r, CertificateArgs{ID: *site.CertificateID, PurgedSite: site.ID}); err != nil {
		t.Fatal(err)
	}
}

func TestPanelHostname(t *testing.T) {
	r, agent := newRun(t)
	ca := newCA(t, "")
	setting := func(key, value string) {
		t.Helper()
		if err := r.Store.SetSetting(t.Context(), db.SetSettingParams{Key: key, Value: value}); err != nil {
			t.Fatal(err)
		}
	}
	setting(SettingHostname, "old.test")
	setting(SettingHostnameWanted, "new.test")
	setting(SettingPanelIPs, `["203.0.113.0/24"]`)
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := r.Store.DB.ExecContext(t.Context(), query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("INSERT INTO users (id, email, name, role, password_hash, created_at) VALUES (1, 'a@example.com', 'a', 'owner', '', 1)")
	signIn := func() {
		exec("INSERT OR REPLACE INTO sessions (id, token_hash, user_id, state, csrf, created_at, seen_at, reauth_at, ip, user_agent) VALUES (1, x'01', 1, 'full', '', ?1, ?1, 0, '', '')", time.Now().Unix())
	}
	signedIn := func() (n int) {
		if err := r.Store.DB.QueryRowContext(t.Context(), "SELECT count(*) FROM sessions").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	former := func(domain string) string {
		t.Helper()
		name, err := FormerPanelName(t.Context(), r.Store.Queries, domain)
		if err != nil {
			t.Fatal(err)
		}
		return name
	}
	signIn()
	if err := applyPanel(t.Context(), r, struct{}{}); err == nil {
		t.Fatal("no DNS record, but no error")
	}
	if name, _ := r.Store.Setting(t.Context(), SettingHostname); name != "old.test" || len(ca.orders) != 0 {
		t.Fatalf("the old name is gone: %q", name)
	}
	if signedIn() != 1 || former("old.test") != "" {
		t.Fatal("a move that failed ended sessions, or gave the name up")
	}
	newCA(t, ownAddress)
	if err := applyPanel(t.Context(), r, struct{}{}); err != nil {
		t.Fatal(err)
	}
	name, _ := r.Store.Setting(t.Context(), SettingHostname)
	if name != "new.test" || !slices.Equal(agent.inputs("panel.expose", "certificate"), []any{"new.test"}) {
		t.Fatalf("%q %v", name, agent.inputs("panel.expose", "certificate"))
	}
	if signedIn() != 0 || former("old.test") != "old.test" {
		t.Fatal("sessions outlive the move, or the former name is free")
	}
	signIn()
	if err := applyPanel(t.Context(), r, struct{}{}); err != nil || signedIn() != 1 {
		t.Fatalf("the same name again ended the sessions: %v", err)
	}
	move := func(name string) {
		t.Helper()
		if err := panelApplied(t.Context(), r, PanelTarget{Hostname: name}); err != nil {
			t.Fatal(err)
		}
	}
	for i := range maxFormerNames {
		move(fmt.Sprintf("n%d.test", i))
	}
	move("")
	move("n3.test")
	if former("old.test") != "" || former("n9.test") == "" || former("n3.test") != "" || signedIn() != 0 {
		t.Error("the list keeps the wrong names")
	}
}

func TestUploadsInFrontOfThePanel(t *testing.T) {
	r, _ := newRun(t)
	ca := newCA(t, ownAddress)
	add := func(name string) db.Certificate {
		t.Helper()
		chain, _, err := (&fakeCA{t: t}).Obtain(t.Context(), acme.Account{Key: "account-key"}, acme.Order{Domains: []string{"panel.test"}})
		if err != nil {
			t.Fatal(err)
		}
		cert, err := r.Store.CreateCertificate(t.Context(), db.CreateCertificateParams{Name: name, Domains: `["panel.test"]`, Kind: "custom", Challenge: acme.HTTP01, ChainPem: chain})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := r.Store.DB.ExecContext(t.Context(), "UPDATE certificates SET not_after = ?, state = 'valid' WHERE id = ?", time.Now().AddDate(9, 0, 0).Unix(), cert.ID); err != nil {
			t.Fatal(err)
		}
		return cert
	}
	used := func() string {
		t.Helper()
		cert, err := panelCertificate(t.Context(), r, "panel.test")
		if err != nil {
			t.Fatal(err)
		}
		return cert.Name
	}
	add("planted")
	if got := used(); got != "panel.test" || len(ca.orders) != 1 {
		t.Fatalf("an unknown upload serves the panel: %s", got)
	}
	if err := MarkUpload(t.Context(), r.Store.Queries, "planted", true); err != nil || used() != "planted" {
		t.Fatalf("the upload of an owner isn't used: %v", err)
	}
	if err := MarkUpload(t.Context(), r.Store.Queries, "planted", false); err != nil || used() != "panel.test" {
		t.Fatalf("somebody else has replaced it: %v", err)
	}
	if err := r.Store.SetSetting(t.Context(), db.SetSettingParams{Key: "panel_applied", Value: `{"hostname":"panel.test","certificate":"planted"}`}); err != nil || used() != "planted" {
		t.Fatalf("the one in use since an earlier version is dropped: %v", err)
	}
}

func TestPanelAtAddress(t *testing.T) {
	r, agent := newRun(t)
	ca := newCA(t, ownAddress)
	want := func(hostname string) error {
		t.Helper()
		if err := r.Store.SetSetting(t.Context(), db.SetSettingParams{Key: SettingHostnameWanted, Value: hostname}); err != nil {
			t.Fatal(err)
		}
		return applyPanel(t.Context(), r, struct{}{})
	}
	if err := r.Store.SetSetting(t.Context(), db.SetSettingParams{Key: SettingPanelIPs, Value: `["0.0.0.0/0"]`}); err != nil {
		t.Fatal(err)
	}
	if err := want("198.51.100.9"); err == nil || len(ca.orders) != 0 {
		t.Fatalf("the CA was asked for a foreign address: %v", err)
	}
	if err := want(ownAddress); err != nil {
		t.Fatal(err)
	}
	if len(ca.orders) != 1 || ca.orders[0].Profile != acme.ShortLived || ca.orders[0].Challenge != acme.HTTP01 {
		t.Fatalf("%+v", ca.orders)
	}
	if got := agent.inputs("panel.expose", "hostname"); !slices.Equal(got, []any{ownAddress}) || r.Result != "https://"+ownAddress {
		t.Fatalf("%v %q", got, r.Result)
	}
	cert, err := r.Store.GetCertificateByName(t.Context(), ownAddress)
	if err != nil {
		t.Fatal(err)
	}
	if left := time.Until(time.Unix(cert.RenewAt, 0)); left < 70*time.Hour || left > 85*time.Hour {
		t.Errorf("renewed in %s", left)
	}
	ca.fail = errors.New("refused")
	for range 3 {
		if err := certificateFailed(t.Context(), r, reload(t, r, cert), ca.fail); err == nil {
			t.Fatal("no error")
		}
	}
	if again := time.Until(time.Unix(reload(t, r, cert).RenewAt, 0)); again > 12*time.Hour {
		t.Errorf("the next attempt is in %s", again)
	}

	// The certificate of the address, and the one that was only tried, go with it.
	deletes := func() (n int) {
		for _, kind := range jobKinds(t, r) {
			if kind == "certificate.delete" {
				n++
			}
		}
		return n
	}
	if n := deletes(); n != 1 {
		t.Fatalf("%d certificates deleted at the address", n)
	}
	ca.fail = nil
	if err := want("panel.test"); err != nil {
		t.Fatal(err)
	}
	if n := deletes(); n < 2 {
		t.Fatalf("%d deleted", n)
	}
}

func TestCertificateNameOfAddress(t *testing.T) {
	r, _ := newRun(t)
	name, err := CertificateName(t.Context(), r.Store.Queries, "2001:db8::5")
	if err != nil || name != "2001-db8--5" {
		t.Fatal(name, err)
	}
	if got := PanelURL("2001:db8::5"); got != "https://[2001:db8::5]" {
		t.Error(got)
	}
}

func TestStackRulesLeaveOtherChangesAlone(t *testing.T) {
	r, agent := newRun(t)
	add := func(port int64) {
		t.Helper()
		if _, err := r.Store.CreateFirewallRule(t.Context(), db.CreateFirewallRuleParams{Port: port, Protocol: "tcp", Sources: "[]", Enabled: 1}); err != nil {
			t.Fatal(err)
		}
	}
	add(5000)
	if err := syncStackRules(t.Context(), r); err != nil || len(agent.inputs("firewall.apply", "rules")) != 0 {
		t.Fatalf("a firewall that is off was switched on: %v", err)
	}
	token, err := LoadFirewall(t.Context(), r.Store, r.Agent, r.Box, WantedRules)
	if err == nil {
		err = ConfirmFirewall(t.Context(), r.Store, r.Agent, token)
	}
	if err != nil {
		t.Fatal(err)
	}
	add(6000) // nobody applied this one
	if _, err := r.Store.DB.ExecContext(t.Context(), "INSERT INTO stacks (id, name, compose, limits, created_at) VALUES (1, 'game', '', '{}', 1); INSERT INTO firewall_rules (stack_id, port, protocol) VALUES (1, 7000, 'udp')"); err != nil {
		t.Fatal(err)
	}
	if err := syncStackRules(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	kept, err := KeptRules(t.Context(), r.Store)
	if err != nil || len(kept.Rules) != 2 || kept.Rules[0].Port != 5000 || kept.Rules[1].Port != 7000 {
		t.Fatalf("%+v %v", kept, err)
	}
	if n := len(agent.inputs("firewall.confirm", "confirm_token")); n != 2 {
		t.Fatalf("%d confirmations", n)
	}
}

func TestFirstCertificateTakesLong(t *testing.T) {
	r, _ := newRun(t)
	newCA(t, "")
	site := newSite(t, r, "shop")
	cert := requested(t, r, "shop.test")
	if err := r.Store.SetSiteCertificate(t.Context(), db.SetSiteCertificateParams{CertificateID: &cert.ID, ID: site.ID}); err != nil {
		t.Fatal(err)
	}
	attempt := func(age time.Duration) db.Certificate {
		t.Helper()
		created := time.Now().Add(-age).Unix()
		if _, err := r.Store.DB.ExecContext(t.Context(), "UPDATE certificates SET state = 'pending', created_at = ? WHERE id = ?", created, cert.ID); err != nil {
			t.Fatal(err)
		}
		if issueCertificate(t.Context(), r, CertificateArgs{ID: cert.ID}) == nil {
			t.Fatal("issued without DNS")
		}
		return reload(t, r, cert)
	}
	attempt(time.Hour)
	if openAlerts(t, r) != 0 || !strings.Contains(r.Result, "tries it again") {
		t.Fatalf("an alert after an hour, or no word about the next attempt: %q", r.Result)
	}
	if c := attempt(5 * 24 * time.Hour); time.Until(time.Unix(c.RenewAt, 0)) < 5*time.Hour {
		t.Fatal("an old request is tried too often")
	}
	alert, err := r.Store.OpenAlert(t.Context(), certificateAlertKey(cert.ID))
	if err != nil || alert.SiteID == nil || *alert.SiteID != site.ID {
		t.Fatalf("people of the site don't hear of it: %+v, %v", alert, err)
	}

	r.Result = ""
	if attempt(giveUp + time.Hour); r.Result != "" {
		t.Fatalf("promises an attempt that never comes: %q", r.Result)
	}

	newCA(t, "198.51.100.7") // behind a router: the address of the network is entered by hand
	if err := r.Store.SetSetting(t.Context(), db.SetSettingParams{Key: SettingServerIPs, Value: `["198.51.100.7"]`}); err != nil {
		t.Fatal(err)
	}
	if err := issueCertificate(t.Context(), r, CertificateArgs{ID: claimed(t, r, cert).ID}); err != nil {
		t.Fatal(err)
	}
	if openAlerts(t, r) != 0 {
		t.Fatal("the alert stays")
	}
}

func claimed(t *testing.T, r *Run, c db.Certificate) db.Certificate {
	t.Helper()
	if ok, err := ClaimCertificate(t.Context(), r.Store.Queries, c.ID); err != nil || !ok {
		t.Fatal(ok, err)
	}
	return reload(t, r, c)
}

func TestRenewalsComeBeforeFirstRequests(t *testing.T) {
	r, _ := newRun(t)
	now := time.Now()
	site := newSite(t, r, "shop")
	add := func(name string, notAfter int64) {
		c := requested(t, r, name+".test")
		execSQL(t, r.Deps, "UPDATE certificates SET renew_at = 1, created_at = ?, not_after = ?, state = 'failed' WHERE id = ?", now.Unix(), notAfter, c.ID)
		s := site
		if notAfter == 0 {
			s = newSite(t, r, name)
		}
		if err := r.Store.SetSiteCertificate(t.Context(), db.SetSiteCertificateParams{CertificateID: &c.ID, ID: s.ID}); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 21 {
		add(fmt.Sprintf("first%d", i), 0)
	}
	add("renewal", now.Add(time.Hour).Unix())
	due, err := r.Store.DueCertificates(t.Context(), db.DueCertificatesParams{Now: now.Unix(), GiveUp: 1})
	if err != nil || len(due) != 20 || due[0].NotAfter == 0 {
		t.Fatalf("%v, %d due, first %+v", err, len(due), due[0])
	}
}

func TestHopelessRequestsAreNotRepeated(t *testing.T) {
	r, _ := newRun(t)
	newCA(t, "")
	now := time.Now()
	used := func(name, domain string, notAfter int64) db.Certificate {
		t.Helper()
		c, site := requested(t, r, domain), newSite(t, r, name)
		_, err := r.Store.DB.ExecContext(t.Context(), "UPDATE certificates SET renew_at = 1, state = 'failed', not_after = ? WHERE id = ?", notAfter, c.ID)
		if err == nil {
			err = r.Store.SetSiteCertificate(t.Context(), db.SetSiteCertificateParams{CertificateID: &c.ID, ID: site.ID})
		}
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	private, first, working := used("nas", "nas.local", 0), used("fresh", "fresh.test", 0), used("old", "old.test", now.AddDate(0, 0, 9).Unix())
	round := func(want ...string) {
		t.Helper()
		if err := renewDue(t.Context(), r.Deps); err != nil {
			t.Fatal(err)
		}
		if got := len(jobKinds(t, r)); got != len(want) {
			t.Fatalf("%d jobs, want %v", got, want)
		}
	}
	if err := r.Store.SetSetting(t.Context(), db.SetSettingParams{Key: SettingCertificatesOff, Value: "1"}); err != nil {
		t.Fatal(err)
	}
	round("old")
	if reload(t, r, working).State != "pending" || reload(t, r, first).State != "failed" || reload(t, r, private).State != "failed" {
		t.Fatal("only certificates that worked are renewed while it is switched off")
	}
	if err := r.Store.SetSetting(t.Context(), db.SetSettingParams{Key: SettingCertificatesOff, Value: "0"}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Store.DB.ExecContext(t.Context(), "UPDATE certificates SET renew_at = 1 WHERE not_after = 0"); err != nil {
		t.Fatal(err)
	}
	round("old", "fresh")
	if reload(t, r, private).RenewAt < now.Add(23*time.Hour).Unix() {
		t.Fatal("a name of a private network stays due")
	}
}

func TestNewSitesWithoutCertificate(t *testing.T) {
	r, _ := newRun(t)
	site := newSite(t, r, "shop")
	if err := r.Store.SetSetting(t.Context(), db.SetSettingParams{Key: SettingCertificatesOff, Value: "1"}); err != nil {
		t.Fatal(err)
	}
	if err := certificateForNewSite(t.Context(), r, site, SiteCreateArgs{SiteID: site.ID, Certificate: true}); err != nil || len(jobKinds(t, r)) != 0 {
		t.Fatalf("%v %v", err, jobKinds(t, r))
	}
}
