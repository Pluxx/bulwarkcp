package api

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"maps"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"bulwarkcp/internal/acme"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/costs"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/store/db"
)

// systemAgent answers each operation with a fixed output or what a function makes of the input. An io error hangs up without an answer.
type systemAgent struct {
	mu     sync.Mutex
	output map[string]any
	calls  map[string]int
}

func (a *systemAgent) set(op string, output any) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.output[op] = output
}

func (a *systemAgent) count(op string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.calls[op]
}

func (a *systemAgent) serve(conn net.Conn) {
	defer conn.Close()
	var req proto.Request
	if proto.Read(conn, &req) != nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.calls[req.Op]++
	res := proto.Response{Done: true, Output: json.RawMessage("{}")}
	if out, ok := a.output[req.Op]; ok {
		if answer, ok := out.(func(map[string]any) any); ok {
			in := map[string]any{}
			_ = json.Unmarshal(req.Input, &in)
			out = answer(in)
		}
		if err, failed := out.(error); failed && errors.Is(err, io.ErrUnexpectedEOF) {
			return
		}
		if e, failed := out.(*proto.Error); failed {
			res.Error = e
		} else {
			res.Output, _ = json.Marshal(out)
		}
	}
	_ = proto.Write(conn, res)
}

func newSystemAPI(t *testing.T) (*testAPI, *systemAgent) {
	t.Helper()
	a := newTestAPI(t)
	agent := &systemAgent{output: map[string]any{}, calls: map[string]int{}}
	socket := filepath.Join(t.TempDir(), "agent.sock")
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go agent.serve(conn)
		}
	}()
	a.Agent = &ops.Client{Socket: socket}
	return a, agent
}

func (p *person) list(path string) (out []map[string]any) {
	p.api.t.Helper()
	w := p.do("GET", path, nil)
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil {
		p.api.t.Fatalf("%s: %d %s", path, w.Code, w.Body)
	}
	return out
}

func selfSigned(t *testing.T, domains ...string) (cert, key string) {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	c := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: domains, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(100 * 24 * time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, c, c, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := x509.MarshalPKCS8PrivateKey(k)
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})), string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: raw}))
}

func (a *testAPI) withDomains(site db.Site) db.Site {
	a.t.Helper()
	if err := a.Store.AddSiteDomain(a.t.Context(), db.AddSiteDomainParams{Domain: site.Name + ".test", SiteID: site.ID}); err != nil {
		a.t.Fatal(err)
	}
	return site
}

func TestCertificateAccess(t *testing.T) {
	a, _ := newSystemAPI(t)
	mine, other := a.withDomains(a.site("mine")), a.withDomains(a.site("other"))
	second := a.site("second")
	dev, admin := a.as(auth.RoleDeveloper, mine.ID, second.ID), a.as(auth.RoleAdmin)
	ask := func(site any, challenge string, domains ...string) map[string]any {
		return map[string]any{"domains": domains, "challenge": challenge, "site_id": site}
	}
	dev.want(422, "invalid", "POST", "/certificates", ask(nil, "http-01", "mine.test"))
	dev.want(422, "invalid", "POST", "/certificates", ask(mine.ID, "http-01", "mine.test", "other.test"))
	dev.want(404, "not_found", "POST", "/certificates", ask(other.ID, "http-01", "other.test"))
	dev.want(403, "forbidden", "POST", "/certificates", ask(mine.ID, "dns-01", "mine.test"))
	admin.want(422, "invalid", "POST", "/certificates", ask(nil, "http-01", "*.mine.test"))
	admin.want(422, "invalid", "POST", "/certificates", ask(nil, "dns-01", "*.mine.test"))
	dev.want(202, "", "POST", "/certificates", ask(mine.ID, "http-01", "mine.test"))
	dev.want(409, "running", "POST", "/certificates", ask(mine.ID, "http-01", "mine.test"))
	admin.want(202, "", "POST", "/certificates", ask(other.ID, "http-01", "other.test"))

	if got := dev.list("/certificates"); len(got) != 1 || got[0]["name"] != "mine.test" || got[0]["state"] != "pending" {
		t.Fatalf("%v", got)
	}
	foreign, err := a.Store.GetCertificateByName(t.Context(), "other.test")
	if err != nil {
		t.Fatal(err)
	}
	dev.want(404, "not_found", "POST", "/certificates/"+itoa(int(foreign.ID))+"/renew", nil)
	admin.want(409, "in_use", "DELETE", "/certificates/"+itoa(int(foreign.ID)), nil)

	// Repeating a failed first attempt still knows the site.
	lost, err := jobs.NewACMECertificate(t.Context(), a.Store.Queries, []string{"mine.test", "www.mine.test"}, acme.HTTP01, nil)
	if err == nil {
		err = a.Store.SetCertificateFailed(t.Context(), db.SetCertificateFailedParams{ID: lost.ID, Failures: 1})
	}
	if err != nil {
		t.Fatal(err)
	}
	job := admin.want(202, "", "POST", "/certificates/"+itoa(int(lost.ID))+"/renew", nil)["job_id"].(float64)
	if j, err := a.Store.GetJob(t.Context(), int64(job)); err != nil || j.SiteID == nil || *j.SiteID != mine.ID {
		t.Fatalf("%+v %v", j, err)
	}

	// A healthy certificate can be renewed early, but not again and again.
	a.exec("UPDATE certificates SET state = 'valid', renew_at = unixepoch() + 86400, not_before = unixepoch() - 3600 WHERE id = " + itoa(int(lost.ID)))
	admin.want(409, "too_fresh", "POST", "/certificates/"+itoa(int(lost.ID))+"/renew", nil)
	a.exec("UPDATE certificates SET not_before = unixepoch() - 5 * 86400 WHERE id = " + itoa(int(lost.ID)))
	admin.want(202, "", "POST", "/certificates/"+itoa(int(lost.ID))+"/renew", nil)

	// How an existing certificate proves its domains is up to admins.
	a.exec("UPDATE certificates SET challenge = 'dns-01', state = 'failed' WHERE name = 'mine.test'")
	dev.want(403, "forbidden", "POST", "/certificates", ask(mine.ID, "http-01", "mine.test"))
	if n := a.number("SELECT count(*) FROM certificates WHERE name = 'mine.test' AND challenge = 'dns-01' AND state = 'failed'"); n != 1 {
		t.Error("a developer changed the certificate of an admin")
	}
	admin.want(202, "", "POST", "/certificates", ask(mine.ID, "http-01", "mine.test"))

	// A valid one of a site that is gone proves nothing about whoever has the name now. Neither does one that can't be renewed any more.
	a.exec("UPDATE sites SET certificate_id = NULL WHERE id = ?", mine.ID)
	for _, state := range []string{"failed", "valid"} {
		a.exec("UPDATE jobs SET state = 'done', finished_at = 1")
		a.exec("DELETE FROM certificates WHERE name = 'mine.test-2'")
		a.exec("UPDATE certificates SET challenge = 'http-01', state = ?, not_after = unixepoch() + 86400 WHERE name = 'mine.test'", state)
		a.exec("UPDATE sites SET state = 'trashed', certificate_id = (SELECT id FROM certificates WHERE name = 'mine.test') WHERE id = ?", second.ID)
		dev.want(202, "", "POST", "/certificates", ask(mine.ID, "http-01", "mine.test"))
		if n := a.number("SELECT count(*) FROM sites s JOIN certificates c ON c.id = s.certificate_id WHERE s.id = ? AND c.name = 'mine.test-2' AND c.not_after = 0", mine.ID); n != 1 {
			t.Errorf("%s: no new certificate is requested", state)
		}
		dev.want(409, "running", "POST", "/certificates", ask(mine.ID, "http-01", "mine.test")) // its tries still count
		a.exec("UPDATE sites SET certificate_id = NULL WHERE id = ?", mine.ID)
	}

	// A valid one of another own site can be used as it is, though.
	a.exec("UPDATE jobs SET state = 'done', finished_at = 1")
	a.exec("UPDATE sites SET state = 'active' WHERE id = ?", second.ID)
	a.exec("UPDATE certificates SET challenge = 'dns-01' WHERE name = 'mine.test'")
	dev.want(202, "", "POST", "/certificates", ask(mine.ID, "http-01", "mine.test"))
	if n := a.number("SELECT count(*) FROM sites s JOIN certificates c ON c.id = s.certificate_id WHERE s.id = ? AND c.name = 'mine.test' AND c.challenge = 'dns-01'", mine.ID); n != 1 {
		t.Error("the certificate of the admin isn't used")
	}

	// That goes for one with a wildcard, too, which a developer can't request.
	a.exec("UPDATE jobs SET state = 'done', finished_at = 1")
	wild := []string{"mine.test", "*.mine.test"}
	a.exec(`UPDATE sites SET config = '{"kind":"static","domains":["mine.test","*.mine.test"]}' WHERE id = ?`, mine.ID)
	if err := a.Store.AddSiteDomain(t.Context(), db.AddSiteDomainParams{Domain: "*.mine.test", SiteID: mine.ID}); err != nil {
		t.Fatal(err)
	}
	dev.want(422, "invalid", "POST", "/certificates", ask(mine.ID, "http-01", wild...))
	dev.want(403, "forbidden", "POST", "/certificates", ask(mine.ID, "dns-01", wild...))
	made, err := jobs.NewACMECertificate(t.Context(), a.Store.Queries, wild, acme.DNS01, nil)
	if err != nil {
		t.Fatal(err)
	}
	dev.want(403, "forbidden", "POST", "/certificates", ask(mine.ID, "dns-01", wild...))
	a.exec("UPDATE certificates SET state = 'valid', not_after = unixepoch() + 86400 WHERE id = ?", made.ID)
	dev.want(403, "forbidden", "POST", "/certificates", ask(mine.ID, "dns-01", wild...))
	a.exec("UPDATE sites SET certificate_id = ? WHERE id = ?", made.ID, second.ID)
	dev.want(202, "", "POST", "/certificates", ask(mine.ID, "dns-01", wild...))
	if n := a.number("SELECT count(*) FROM sites WHERE id = ? AND certificate_id = ?", mine.ID, made.ID); n != 1 {
		t.Error("the certificate with a wildcard isn't used")
	}

	// Too many failures in a row wait for the limits of the CA.
	if err := a.Store.SetCertificateFailed(t.Context(), db.SetCertificateFailedParams{ID: foreign.ID, Failures: 5, RenewAt: time.Now().Add(3 * time.Hour).Unix()}); err != nil {
		t.Fatal(err)
	}
	admin.want(429, "retry_later", "POST", "/certificates/"+itoa(int(foreign.ID))+"/renew", nil)
}

func TestUploadCertificate(t *testing.T) {
	a, agent := newSystemAPI(t)
	site := a.withDomains(a.site("shop"))
	admin := a.as(auth.RoleAdmin)
	cert, key := selfSigned(t, "shop.test")
	_, otherKey := selfSigned(t, "shop.test")
	body := func(cert, key string) map[string]any {
		return map[string]any{"name": "bought", "certificate_pem": cert, "key_pem": key, "site_id": site.ID}
	}
	if got := admin.want(422, "invalid", "POST", "/certificates/upload", body(cert, otherKey)); got["field"] != "key_pem" {
		t.Fatalf("%v", got)
	}
	admin.want(202, "", "POST", "/certificates/upload", body(cert, key))
	a.work()
	if agent.count("cert.install") != 1 || agent.count("site.apply") != 1 {
		t.Fatalf("%v", agent.calls)
	}
	w := admin.do("GET", "/certificates", nil)
	if s := w.Body.String(); strings.Contains(s, "PRIVATE") || strings.Contains(s, "BEGIN") || !strings.Contains(s, `"state":"valid"`) {
		t.Fatal(s)
	}
	// A replacement must still fit the sites that use it.
	wrong, wrongKey := selfSigned(t, "elsewhere.test")
	replacement := body(wrong, wrongKey)
	delete(replacement, "site_id")
	if got := admin.want(422, "invalid", "POST", "/certificates/upload", replacement); !strings.Contains(got["message"].(string), "shop.test") {
		t.Fatalf("%v", got)
	}

	// The one in front of the panel is for owners.
	if err := a.Store.SetSetting(t.Context(), db.SetSettingParams{Key: "panel_applied", Value: `{"hostname":"shop.test","certificate":"bought"}`}); err != nil {
		t.Fatal(err)
	}
	if got := admin.want(422, "invalid", "POST", "/certificates/upload", body(selfSigned(t, "shop.test"))); !strings.Contains(got["message"].(string), "owner") {
		t.Fatalf("%v", got)
	}
	owner := a.as(auth.RoleOwner)
	owner.want(202, "", "POST", "/certificates/upload", body(selfSigned(t, "shop.test")))
	if got, _ := a.Store.Setting(t.Context(), "owner_certificates"); got != `["bought"]` {
		t.Errorf("uploaded by an owner: %s", got)
	}
}

func TestDNSAccounts(t *testing.T) {
	a, _ := newSystemAPI(t)
	admin := a.as(auth.RoleAdmin)
	account := func(provider string, credentials map[string]string) map[string]any {
		return map[string]any{"name": "main", "provider": provider, "credentials": credentials}
	}
	admin.want(422, "invalid", "POST", "/dns-accounts", account("cloudflare", map[string]string{"token": " "}))
	admin.want(422, "invalid", "POST", "/dns-accounts", account("cloudflare", map[string]string{"token": "x", "extra": "y"}))
	admin.want(422, "invalid", "POST", "/dns-accounts", account("ovh", map[string]string{"endpoint": "http://169.254.169.254", "application_key": "a", "application_secret": "b", "consumer_key": "c"}))
	id := itoa(int(admin.want(200, "", "POST", "/dns-accounts", account("cloudflare", map[string]string{"token": "s3cret-token"}))["id"].(float64)))
	for _, path := range []string{"/dns-accounts", "/audit"} {
		if strings.Contains(admin.do("GET", path, nil).Body.String(), "s3cret-token") {
			t.Errorf("%s shows the token", path)
		}
	}
	admin.want(202, "", "POST", "/certificates", map[string]any{"domains": []string{"*.shop.test"}, "challenge": "dns-01", "dns_account_id": 1})
	admin.want(409, "in_use", "DELETE", "/dns-accounts/"+id, nil)
}

type fixedResolver struct{}

func (fixedResolver) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	return []netip.Addr{netip.MustParseAddr("198.51.100.1")}, nil
}

func TestCheckDNS(t *testing.T) {
	a, _ := newSystemAPI(t)
	old := jobs.DNS
	t.Cleanup(func() { jobs.DNS = old })
	jobs.DNS = acme.Checker{Resolver: fixedResolver{}, Local: func() ([]netip.Addr, error) { return []netip.Addr{netip.MustParseAddr("203.0.113.5")}, nil }}
	got := a.as(auth.RoleDeveloper).want(200, "", "GET", "/dns-check?domain=Shop.test", nil)
	if got["points_here"] != false || got["domain"] != "shop.test" || !strings.Contains(got["message"].(string), "203.0.113.5") {
		t.Fatalf("%v", got)
	}
}

func TestServerAddresses(t *testing.T) {
	a, _ := newSystemAPI(t)
	old := jobs.DNS
	t.Cleanup(func() { jobs.DNS = old })
	local := []netip.Addr{netip.MustParseAddr("10.0.0.5"), netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("fe80::1")}
	jobs.DNS = acme.Checker{Resolver: fixedResolver{}, Local: func() ([]netip.Addr, error) { return local, nil }}
	viewer := a.as(auth.RoleViewer)
	want := func(source string, addresses ...any) {
		t.Helper()
		got := viewer.want(200, "", "GET", "/system", nil)
		if got["addresses_source"] != source || !slices.Equal(got["addresses"].([]any), addresses) {
			t.Fatalf("%v from %v, want %v from %s", got["addresses"], got["addresses_source"], addresses, source)
		}
	}
	want("unknown")
	local = append(local, netip.MustParseAddr("203.0.113.5"))
	want("server", "203.0.113.5")
	if err := a.Store.SetSetting(t.Context(), db.SetSettingParams{Key: jobs.SettingServerIPs, Value: `["198.51.100.1"]`}); err != nil {
		t.Fatal(err)
	}
	want("settings", "198.51.100.1")
	if got := a.as(auth.RoleDeveloper).want(200, "", "GET", "/dns-check?domain=shop.test", nil); got["points_here"] != true {
		t.Fatalf("the check ignores the entered address: %v", got)
	}
}

func TestFirewallWarnings(t *testing.T) {
	rule := func(port, end int64, protocol, sources string) db.FirewallRule {
		return db.FirewallRule{Port: port, PortEnd: end, Protocol: protocol, Sources: sources}
	}
	const caller = "203.0.113.9"
	for name, c := range map[string]struct {
		rule   db.FirewallRule
		caller string
		says   string // "" for no warning
	}{
		"open port":               {rule(3306, 0, "tcp", "[]"), caller, ""},
		"limits SSH":              {rule(2222, 0, "tcp", `["203.0.113.0/24"]`), caller, "limits SSH: new connections"},
		"SSH without the caller":  {rule(2222, 0, "tcp", `["10.0.0.0/8"]`), caller, "Your own address"},
		"range with SSH":          {rule(2000, 3000, "tcp", `["10.0.0.0/8"]`), "127.0.0.1", "limits SSH: new connections"},
		"opens SSH":               {rule(2222, 0, "tcp", "[]"), caller, ""},
		"SSH rate":                {db.FirewallRule{Port: 2222, Protocol: "tcp", Sources: "[]", RatePerMinute: 5}, caller, "always 30 new connections"},
		"limits the web":          {rule(443, 0, "udp", `["10.0.0.0/8"]`), caller, "always open"},
		"without the caller":      {rule(3306, 0, "tcp", `["10.0.0.0/8"]`), caller, "Your own address"},
		"with the caller":         {rule(3306, 0, "tcp", `["203.0.113.0/24"]`), caller, ""},
		"mapped address":          {rule(3306, 0, "tcp", `["203.0.113.9"]`), "::ffff:203.0.113.9", ""},
		"through an SSH tunnel":   {rule(3306, 0, "tcp", `["10.0.0.0/8"]`), "127.0.0.1", ""},
		"SSH number but over UDP": {rule(2222, 0, "udp", "[]"), caller, ""},
	} {
		got := strings.Join(firewallWarnings([]db.FirewallRule{c.rule}, []int{2222}, c.caller, netip.Prefix{}), "\n")
		if (c.says == "") != (got == "") || !strings.Contains(got, c.says) {
			t.Errorf("%s: %q", name, got)
		}
	}
	both := []db.FirewallRule{rule(2222, 0, "tcp", `["10.0.0.0/8"]`), rule(2000, 3000, "tcp", "[]")}
	if got := strings.Join(firewallWarnings(both, []int{2222}, caller, netip.Prefix{}), "\n"); !strings.Contains(got, "doesn't limit SSH, because another rule") {
		t.Errorf("two rules for SSH: %q", got)
	}
	if got := firewallWarnings(nil, nil, caller, netip.Prefix{}); len(got) != 1 {
		t.Errorf("no SSH server: %v", got)
	}
}

const activeRuleset = "table inet bulwarkcp {\n\tset ssh_ports {\n\t\ttype inet_service\n\t\telements = { 22, 2222 }\n\t}\n\tchain input {\n\t}\n}\n"

func TestFirewall(t *testing.T) {
	a, agent := newSystemAPI(t)
	admin := a.as(auth.RoleAdmin)
	rule := map[string]any{"port": 3306, "port_end": 0, "protocol": "tcp", "sources": []string{"203.0.113.77/24"}, "rate_per_minute": 0, "comment": "DB", "enabled": true}
	id := admin.want(200, "", "POST", "/firewall/rules", rule)["id"].(float64)
	rule["port_end"] = 5
	admin.want(422, "invalid", "POST", "/firewall/rules", rule)

	if got := admin.want(200, "", "GET", "/firewall", nil); got["active"] != false || got["changed"] != true {
		t.Fatalf("%v", got)
	}
	agent.set("firewall.show", map[string]any{"ruleset": activeRuleset, "pending": true})
	got := admin.want(200, "", "POST", "/firewall/apply", nil)
	token, _ := got["confirm_token"].(string)
	if token == "" || got["revert_at"] == nil || got["changed"] != false {
		t.Fatalf("%v", got)
	}
	if admin.want(200, "", "GET", "/firewall", nil)["confirm_token"] != nil {
		t.Fatal("everyone who may look gets the token")
	}
	admin.want(204, "", "POST", "/firewall/confirm", map[string]any{"token": token})
	agent.set("firewall.show", map[string]any{"ruleset": activeRuleset, "pending": false})
	if got := admin.want(200, "", "GET", "/firewall", nil); got["changed"] != false {
		t.Fatalf("%v", got)
	}
	admin.want(204, "", "DELETE", "/firewall/rules/"+itoa(int(id)), nil)
	if got := admin.want(200, "", "GET", "/firewall", nil); got["changed"] != true {
		t.Fatalf("%v", got)
	}
	agent.set("firewall.confirm", proto.Errorf("not_found", "nothing waits"))
	admin.want(409, "reverted", "POST", "/firewall/confirm", map[string]any{"token": token})

	if _, err := a.Store.DB.ExecContext(t.Context(), "INSERT INTO stacks (id, name, compose, limits, created_at) VALUES (1, 'game', '', '{}', 1); INSERT INTO firewall_rules (id, stack_id, port, protocol) VALUES (99, 1, 7000, 'udp')"); err != nil {
		t.Fatal(err)
	}
	admin.want(409, "stack_rule", "DELETE", "/firewall/rules/99", nil)
}

func TestSearchAndAuditAccess(t *testing.T) {
	a, _ := newSystemAPI(t)
	mine, other := a.withDomains(a.site("shopmine")), a.withDomains(a.site("shopother"))
	dev, admin := a.as(auth.RoleDeveloper, mine.ID), a.as(auth.RoleAdmin)
	for _, site := range []db.Site{mine, other} {
		admin.want(202, "", "POST", "/certificates", map[string]any{"domains": []string{site.Name + ".test"}, "challenge": "http-01", "site_id": site.ID})
	}
	if _, err := jobs.AddDatabase(t.Context(), a.Store.Queries, a.Box, mine.ID, "mariadb", "shopdata"); err != nil {
		t.Fatal(err)
	}
	if got := dev.list("/search?q=SHOP"); len(got) != 2 || got[0]["title"] != "shopmine" || got[1]["title"] != "shopmine.test" {
		t.Fatalf("developer: %v", got) // no databases while the feature is off
	}
	if got := dev.list("/search?q=example.com"); len(got) != 0 {
		t.Fatalf("a developer finds accounts: %v", got)
	}
	if got := admin.list("/search?q=example.com"); len(got) != 2 {
		t.Fatalf("admin: %v", got)
	}
	if got := admin.list("/search?q=%25"); len(got) != 0 {
		t.Fatalf("a wildcard matches everything: %v", got)
	}

	dev.want(403, "forbidden", "GET", "/audit", nil)
	all := admin.list("/audit")
	if len(all) != 2 || all[0]["id"].(float64) < all[1]["id"].(float64) {
		t.Fatalf("%v", all)
	}
	if got := admin.list("/audit?before=" + itoa(int(all[0]["id"].(float64)))); len(got) != 1 {
		t.Fatalf("next page: %v", got)
	}
	if got := admin.list("/audit?site_id=" + itoa(int(mine.ID))); len(got) != 1 {
		t.Fatalf("one site: %v", got)
	}
	if got := admin.list("/audit?q=nothing-like-it"); len(got) != 0 {
		t.Fatalf("filter: %v", got)
	}
}

func TestSettings(t *testing.T) {
	a, _ := newSystemAPI(t)
	owner := a.as(auth.RoleOwner)
	a.withDomains(a.site("shop"))
	with := func(changes map[string]any) map[string]any {
		body := map[string]any{"require_2fa": true, "acme_email": "", "acme_staging": false, "hostname": "", "panel_ips": []string{}, "auto_security_updates": true, "report": "off"}
		maps.Copy(body, changes)
		return body
	}
	for name, changes := range map[string]map[string]any{
		"email": {"acme_email": "Bob <bob@example.com>"}, "address as name": {"hostname": "203.0.113.5", "panel_ips": []string{"203.0.113.5"}},
		"nobody allowed": {"hostname": "panel.test"}, "bad network": {"panel_ips": []string{"nonsense"}},
		"name of a site": {"hostname": "shop.test", "panel_ips": []string{"203.0.113.5"}}, "report": {"report": "hourly"},
		"private address": {"server_ips": []string{"10.0.0.5"}}, "no address": {"server_ips": []string{"web1"}}, "address with zone": {"server_ips": []string{"2001:db8::1%eth0"}},
	} {
		if w := owner.do("PUT", "/settings", with(changes)); w.Code != 422 {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	if saved := owner.want(200, "", "PUT", "/settings", with(map[string]any{"acme_email": "a@example.com"})); saved["job_id"] != nil {
		t.Fatalf("a job without a new address: %v", saved)
	}
	if saved := owner.want(200, "", "PUT", "/settings", with(map[string]any{"hostname": "Panel.test", "panel_ips": []string{"203.0.113.9/24"}})); saved["job_id"] == nil {
		t.Fatalf("no job: %v", saved)
	}
	owner.want(200, "", "PUT", "/settings", with(map[string]any{"server_ips": []string{" 198.51.100.7 ", "::ffff:198.51.100.7"}}))
	owner.want(200, "", "PUT", "/settings", with(map[string]any{"hostname": "Panel.test", "panel_ips": []string{"203.0.113.9/24"}})) // from a client that doesn't know them
	if got := owner.want(200, "", "GET", "/settings", nil)["server_ips"].([]any); len(got) != 1 || got[0] != "198.51.100.7" {
		t.Fatalf("addresses of the server: %v", got)
	}
	got := owner.want(200, "", "GET", "/settings", nil)
	if got["hostname"] != "panel.test" || got["panel_ips"].([]any)[0] != "203.0.113.0/24" || got["auto_security_updates"] != true {
		t.Fatalf("%v", got)
	}
	if live, _ := a.Store.Setting(t.Context(), jobs.SettingHostname); live != "" {
		t.Fatal("the name counts before it works")
	}

	// From here on the owner uses the public name.
	if err := a.Store.SetSetting(t.Context(), db.SetSettingParams{Key: jobs.SettingHostname, Value: "panel.test"}); err != nil {
		t.Fatal(err)
	}
	remote := func(body any) int {
		raw, _ := json.Marshal(body)
		r := httptest.NewRequest(http.MethodPut, "http://panel.test/api/settings", strings.NewReader(string(raw)))
		r.Header = http.Header{"Content-Type": {"application/json"}, "X-Csrf-Token": {owner.csrf}, "X-Real-Ip": {"203.0.113.9"}}
		r.AddCookie(owner.cookie)
		w := httptest.NewRecorder()
		a.h.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), trustKey{}, true)))
		return w.Code
	}
	if code := remote(with(map[string]any{"hostname": "panel.test", "panel_ips": []string{"198.51.100.0/24"}})); code != 422 {
		t.Errorf("locked out by address: %d", code)
	}
	if code := remote(with(nil)); code != 422 {
		t.Errorf("locked out by name: %d", code)
	}
	otherKind := with(map[string]any{"hostname": "2001:db8::5", "panel_ips": []string{"203.0.113.0/24", "::/0"}, "server_ips": []string{"2001:db8::5"}})
	if code := remote(otherKind); code != 422 {
		t.Errorf("locked out by the kind of address: %d", code)
	}
	if code := owner.do("PUT", "/settings", otherKind).Code; code != 200 {
		t.Errorf("the same through the tunnel: %d", code)
	}
	if code := remote(with(map[string]any{"hostname": "next.test", "panel_ips": []string{"203.0.113.0/24"}})); code != 200 {
		t.Errorf("a fine change: %d", code)
	}
}

func TestSettingsComeBackAsSaved(t *testing.T) {
	a, _ := newSystemAPI(t)
	owner := a.as(auth.RoleOwner)
	want := map[string]any{
		"require_2fa": false, "acme_email": "a@example.com", "acme_staging": true, "hostname": "panel.test", "panel_ips": []any{"203.0.113.0/24"}, "server_ips": []any{"198.51.100.7"},
		"auto_security_updates": true, "report": "weekly", "confirm_actions": false, "php_way_back": false, "back_up_first": true, "auto_restart_hour": 4.0, "http2": false, "http3": false,
	}
	a.exec("DELETE FROM events")
	owner.want(200, "", "PUT", "/settings", want)
	var told int
	if err := a.Store.DB.QueryRow("SELECT count(*) FROM events WHERE type = 'system' AND data = '{}'").Scan(&told); err != nil || told != 1 {
		t.Errorf("other tabs were told %d times: %v", told, err)
	}
	got := owner.want(200, "", "GET", "/settings", nil)
	for key, value := range want {
		if !reflect.DeepEqual(got[key], value) {
			t.Errorf("%s: %v, want %v", key, got[key], value)
		}
	}
}

func TestSecurityReport(t *testing.T) {
	a, agent := newSystemAPI(t)
	agent.set("firewall.show", map[string]any{"ruleset": activeRuleset})
	agent.set("service.list", map[string]any{"services": []map[string]any{{"name": "nginx", "active": "active", "installed": true}, {"name": "crowdsec", "active": "inactive", "installed": false}}})
	agent.set("package.list", map[string]any{"packages": []map[string]any{{"name": "openssl", "security": true}}})
	mine := a.site("mine")
	a.site("hidden")
	dev, admin := a.as(auth.RoleDeveloper, mine.ID), a.as(auth.RoleAdmin)
	states := func(p *person) map[string]map[string]any {
		out := map[string]map[string]any{}
		for _, c := range p.want(200, "", "GET", "/security", nil)["checks"].([]any) {
			check := c.(map[string]any)
			out[check["id"].(string)] = check
		}
		return out
	}
	got := states(admin)
	for id, want := range map[string]string{"updates": "critical", "reboot": "ok", "firewall": "ok", "nginx": "ok", "crowdsec": "warning", "https": "warning", "backups": "warning", "second_factor": "warning", "panel": "ok"} {
		if got[id]["state"] != want {
			t.Errorf("%s: %v, want %s", id, got[id], want)
		}
	}
	limited := states(dev)
	if len(limited) != 2 || limited["backups"] == nil || strings.Contains(limited["https"]["detail"].(string), "hidden") {
		t.Errorf("a developer sees too much: %v", limited)
	}
	if n := agent.count("package.list"); n != 1 {
		t.Errorf("the server was asked %d times within a minute", n)
	}
	if got["crowdsec"]["fix"] != "Install fail2ban" {
		t.Errorf("%v", got["crowdsec"])
	}
	admin.want(202, "", "POST", "/security/updates/fix", nil)
	admin.want(409, "no_fix", "POST", "/security/reboot/fix", nil)
	admin.want(404, "not_found", "POST", "/security/nonsense/fix", nil)

	agent.set("firewall.show", proto.Errorf("failed", "no answer"))
	admin.want(202, "", "POST", "/security/updates/fix", nil) // the next report asks again
	if got := states(admin); got["firewall"]["state"] != "unknown" {
		t.Errorf("%v", got["firewall"])
	}
}

func TestAttackerCheck(t *testing.T) {
	for name, c := range map[string]struct {
		fail2ban, crowdsec string // state; empty: not installed
		state              apigen.SecurityCheckState
		detail             string
	}{
		"nothing":       {state: stateWarning, detail: "Neither fail2ban nor CrowdSec is installed."},
		"fail2ban":      {fail2ban: "active", state: stateOK, detail: "fail2ban is running."},
		"one is enough": {fail2ban: "active", crowdsec: "inactive", state: stateOK, detail: "fail2ban is running."},
		"stopped":       {fail2ban: "failed", state: stateWarning, detail: "fail2ban is installed but not running."},
		"only CrowdSec": {crowdsec: "active", state: stateOK, detail: "CrowdSec is running."},
	} {
		got := attackerCheck([]ops.ServiceState{
			{Name: "crowdsec", Active: c.crowdsec, Installed: c.crowdsec != ""}, {Name: "fail2ban", Active: c.fail2ban, Installed: c.fail2ban != ""},
		})
		if got.State != c.state || got.Detail != c.detail {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

func TestBans(t *testing.T) {
	a, agent := newSystemAPI(t)
	agent.set("ban.list", map[string]any{"tools": []string{"fail2ban"}, "total": 1, "recent": 4, "bans": []map[string]any{{"address": "198.51.100.7", "tool": "fail2ban", "reason": "sshd", "since": 1, "until": 2}}})
	admin := a.as(auth.RoleAdmin)
	if got := admin.want(200, "", "GET", "/firewall/bans", nil); got["recent"] != float64(4) || len(got["bans"].([]any)) != 1 {
		t.Fatalf("%v", got)
	}
	admin.want(204, "", "POST", "/firewall/bans/remove", map[string]any{"address": "::ffff:198.51.100.7"})
	for _, bad := range []string{"", "198.51.100.0/24", "fe80::1%eth0", "--all"} {
		admin.want(422, "invalid", "POST", "/firewall/bans/remove", map[string]any{"address": bad})
	}
	agent.set("ban.probes", map[string]any{})
	admin.want(204, "", "PUT", "/firewall/bans/probes", map[string]any{"enabled": false})
	developer := a.as(auth.RoleDeveloper)
	developer.want(403, "", "PUT", "/firewall/bans/probes", map[string]any{"enabled": false})
	developer.want(403, "", "GET", "/firewall/bans", nil)
}

func TestBlocks(t *testing.T) {
	a, _ := newSystemAPI(t)
	admin := a.as(auth.RoleAdmin)
	body := func(countries, networks []string) map[string]any {
		return map[string]any{"countries": countries, "networks": networks, "allow": []string{"198.51.100.7"}, "web": false}
	}
	id := int64(admin.want(202, "", "PUT", "/firewall/blocks", body([]string{"ru", "CN", "RU"}, []string{"203.0.113.9/24"}))["job_id"].(float64))
	job, err := a.Store.GetJob(t.Context(), id)
	if err != nil || job.Kind != "firewall.block" {
		t.Fatal(job.Kind, err)
	}
	admin.want(409, "conflict", "PUT", "/firewall/blocks", body([]string{"US"}, []string{})) // it would undo the first
	for name, b := range map[string]map[string]any{
		"no country": body([]string{"R1"}, nil), "no network": body([]string{}, []string{"1 } accept"}), "everything": body([]string{}, []string{"0.0.0.0/0"}),
	} {
		if b["networks"] == nil || b["networks"].([]string) == nil {
			b["networks"] = []string{}
		}
		t.Log(name)
		admin.want(422, "invalid", "PUT", "/firewall/blocks", b)
	}
	a.as(auth.RoleDeveloper).want(403, "", "PUT", "/firewall/blocks", body([]string{}, []string{}))
	for ip, want := range map[string]string{"127.0.0.1": "", "::1": "", "": "", "::ffff:203.0.113.7": "203.0.113.7"} {
		if got := callerAddress(ip); got != want {
			t.Errorf("%s: %s", ip, got)
		}
	}
}

func TestServiceLockOut(t *testing.T) {
	a, _ := newSystemAPI(t)
	admin := a.as(auth.RoleAdmin)
	admin.want(409, "locks_out", "POST", "/system/service", map[string]any{"service": "ssh", "action": "stop"})
	admin.want(422, "invalid", "POST", "/system/service", map[string]any{"service": "bulwarkcp-agent", "action": "stop"})
	admin.want(202, "", "POST", "/system/service", map[string]any{"service": "nginx", "action": "stop"})
	admin.want(422, "invalid", "POST", "/system/components", map[string]any{"component": "netcat"})
	a.exec("UPDATE sessions SET reauth_at = 1") // being signed in is enough for the fixed list of components
	admin.want(202, "", "POST", "/system/components", map[string]any{"component": "php8.5"})
	a.as(auth.RoleDeveloper).want(403, "", "POST", "/system/components", map[string]any{"component": "php8.5"})
}

func TestPHPComponentsMarkEndOfLife(t *testing.T) {
	names := map[string]string{}
	for _, c := range phpComponents(time.Date(2027, time.January, 1, 0, 0, 0, 0, time.UTC)) {
		names[c.id] = c.name
	}
	if names["php8.2"] != "PHP 8.2 (end of life)" || names["php8.3"] != "PHP 8.3" || names["php8.6"] != "PHP 8.6" {
		t.Errorf("%v", names)
	}
}

func TestEveryComponentHasACost(t *testing.T) {
	for _, c := range append(phpComponents(time.Now()), components...) {
		if !strings.Contains(costs.Component(c.id), "MB") {
			t.Errorf("%s: %q", c.id, costs.Component(c.id))
		}
	}
}

func TestConfirmationIsOptional(t *testing.T) {
	a := newTestAPI(t)
	owner, site := a.as(auth.RoleOwner), a.site("shop")
	a.exec("UPDATE sessions SET reauth_at = 1")
	path := "/sites/" + itoa(int(site.ID))
	owner.want(403, "reauth_required", "DELETE", path, nil)
	a.exec("INSERT INTO settings (key, value) VALUES ('confirm_actions', '0')")
	owner.want(200, "", "PUT", "/settings", owner.want(200, "", "GET", "/settings", nil)) // saving the page unchanged keeps it off
	owner.want(202, "", "DELETE", path, nil)
	if until := owner.want(200, "", "GET", "/session", nil)["reauth_until"].(float64); until < float64(time.Now().Unix()) {
		t.Error("the page would still ask")
	}
	for _, operation := range alwaysConfirmed {
		if !permissions[operation].Reauth {
			t.Errorf("%s doesn't ask at all", operation)
		}
	}
	owner.want(403, "reauth_required", "DELETE", "/users/"+itoa(int(owner.user.ID)), nil)
	key := map[string]any{"name": "x", "public_key": "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAABAgMEBQYHCAkKCwwNDg8QERITFBUWFxgZGhscHR4f"}
	owner.want(403, "reauth_required", "POST", "/sites/"+itoa(int(a.site("other").ID))+"/ssh-keys", key)
	owner.want(403, "reauth_required", "POST", "/users/invite", map[string]any{"email": "a@example.com", "role": "owner"})
}
