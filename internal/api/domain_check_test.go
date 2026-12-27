package api

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"

	"bulwarkcp/internal/acme"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/store/db"
)

// zone holds records by kind and name, such as "TXT example.com". The value "broken" is a server that doesn't answer.
type zone struct {
	mu    sync.Mutex
	rows  map[string][]string
	asked map[string]int
}

func (z *zone) look(kind, domain string) ([]string, error) {
	z.mu.Lock()
	defer z.mu.Unlock()
	if z.asked == nil {
		z.asked = map[string]int{}
	}
	key := kind + " " + domain
	z.asked[key]++
	if rows := z.rows[key]; len(rows) != 1 || rows[0] != "broken" {
		return rows, nil
	}
	return nil, errors.New("timeout")
}

func (z *zone) MX(_ context.Context, domain string) ([]string, error)  { return z.look("MX", domain) }
func (z *zone) TXT(_ context.Context, domain string) ([]string, error) { return z.look("TXT", domain) }
func (z *zone) CAA(_ context.Context, domain string) (out []caaRecord, err error) {
	rows, err := z.look("CAA", domain)
	for _, row := range rows {
		tag, value, _ := strings.Cut(row, " ")
		flags := byte(0)
		if strings.HasPrefix(tag, "!") {
			tag, flags = tag[1:], 128
		}
		out = append(out, caaRecord{flags, tag, value})
	}
	return out, err
}

func TestSPF(t *testing.T) {
	for name, c := range map[string]struct {
		texts []string
		more  map[string][]string
		want  apigen.DomainRecordHint
	}{
		"strict":             {texts: []string{"google-site-verification=x", "v=spf1 mx -all"}},
		"soft":               {texts: []string{"V=SPF1 a ~ALL"}},
		"missing":            {texts: []string{"v=spf10 -all"}, want: "no_spf"},
		"two":                {texts: []string{"v=spf1 -all", "v=spf1 mx -all"}, want: "many_spf"},
		"open":               {texts: []string{"v=spf1 +all"}, want: "spf_open"},
		"open without sign":  {texts: []string{"v=spf1 all"}, want: "spf_open"},
		"neutral":            {texts: []string{"v=spf1 ?all"}, want: "spf_open"},
		"no end":             {texts: []string{"v=spf1 mx"}, want: "spf_open"},
		"redirect":           {texts: []string{"v=spf1 redirect=b.test"}, more: map[string][]string{"TXT b.test": {"v=spf1 -all"}}},
		"redirect open":      {texts: []string{"v=spf1 redirect=b.test"}, more: map[string][]string{"TXT b.test": {"v=spf1 +all"}}, want: "spf_open"},
		"include":            {texts: []string{"v=spf1 include:b.test -all"}, more: map[string][]string{"TXT b.test": {"v=spf1 ip4:192.0.2.1 -all"}}},
		"include of nothing": {texts: []string{"v=spf1 include:b.test -all"}, want: "lookup_failed"},
		"ten":                {texts: []string{"v=spf1" + strings.Repeat(" a:x.test", 10) + " -all"}},
		"eleven":             {texts: []string{"v=spf1" + strings.Repeat(" a:x.test", 11) + " -all"}, want: "spf_lookups"},
		"loop":               {texts: []string{"v=spf1 include:example.com -all"}, want: "spf_lookups"},
		"macro":              {texts: []string{"v=spf1 include:%{i}.b.test -all"}},
		"not answered":       {texts: []string{"broken"}, want: "lookup_failed"},
	} {
		z := &zone{rows: map[string][]string{"TXT example.com": c.texts}}
		for k, v := range c.more {
			z.rows[k] = v
		}
		if got := checkSPF(t.Context(), z, "example.com"); got.Hint != c.want || (got.State == "ok") != (c.want == "") {
			t.Errorf("%s: %+v, want %q", name, got, c.want)
		}
		if n := z.asked["TXT example.com"]; n > maxSPFLookups+1 {
			t.Errorf("%s: %d lookups", name, n)
		}
	}
}

func TestDMARCAndCAA(t *testing.T) {
	const name, registered = "a.shop.example.co.uk", "example.co.uk"
	for _, c := range []struct {
		rows  map[string][]string
		dmarc apigen.DomainRecordHint
		caa   apigen.DomainRecordHint
	}{
		{nil, "no_dmarc", ""},
		{map[string][]string{"TXT _dmarc." + registered: {"v=DMARC1; p=reject"}, "CAA " + registered: {"issue letsencrypt.org; validationmethods=dns-01", "issue other.test"}}, "", ""},
		{map[string][]string{"TXT _dmarc." + registered: {"v=DMARC1;p=none"}, "CAA " + registered: {"issue other.test"}}, "dmarc_none", "caa_blocks"},
		{map[string][]string{"TXT _dmarc." + name: {"v=DMARC1; p=quarantine"}, "TXT _dmarc." + registered: {"v=DMARC1; p=none"}, "CAA shop." + registered: {"issue letsencrypt.org"}, "CAA " + registered: {"issue other.test"}}, "", ""},
		{map[string][]string{"TXT _dmarc." + name: {"broken"}, "CAA " + name: {"issue ;"}}, "lookup_failed", "caa_blocks"},
		{map[string][]string{"CAA " + name: {"iodef mailto:a@example.com"}}, "no_dmarc", ""},
		{map[string][]string{"CAA " + name: {"!future x"}}, "no_dmarc", "caa_blocks"},
		{map[string][]string{"CAA " + name: {"broken"}}, "no_dmarc", "lookup_failed"},
		{map[string][]string{"CAA uk": {"issue other.test"}}, "no_dmarc", ""},
	} {
		z := &zone{rows: c.rows}
		if got := checkDMARC(t.Context(), z, name, registered); got.Hint != c.dmarc {
			t.Errorf("%v: DMARC %+v", c.rows, got)
		}
		if got := checkCAA(t.Context(), z, name, registered); got.Hint != c.caa {
			t.Errorf("%v: CAA %+v", c.rows, got)
		}
	}
}

func TestMX(t *testing.T) {
	for host, want := range map[string]apigen.DomainRecordHint{"10 mail.example.com": "", "0 .": "no_mx", "broken": "lookup_failed"} {
		if got := checkMX(t.Context(), &zone{rows: map[string][]string{"MX example.com": {host}}}, "example.com"); got.Hint != want || (got.State == "ok") != (want == "") {
			t.Errorf("%s: %+v", host, got)
		}
	}
}

func TestDKIM(t *testing.T) {
	z := &zone{rows: map[string][]string{"TXT s1._domainkey.example.com": {"v=DKIM1; p="}, "TXT s2._domainkey.example.com": {"v=DKIM1; k=rsa; p=MIIB"}}}
	if got := checkDKIM(t.Context(), z, "example.com", []string{"s1", "s2"}); got.State != "ok" {
		t.Errorf("found: %+v", got)
	}
	for _, selectors := range [][]string{nil, {"s1"}} {
		if got := checkDKIM(t.Context(), z, "example.com", selectors); got.State != "unknown" || got.Hint != "dkim_unknown" {
			t.Errorf("%v: %+v", selectors, got)
		}
	}
	for host, want := range map[string]int{"smtp.office365.com": 2, "smtp.gmail.com": 1, "notgmail.com": 0, "mail.example.com": 0, "": 0} {
		if got := selectorsOf(host); len(got) != want {
			t.Errorf("%s: %v", host, got)
		}
	}
}

// addressesOf has one address for each name; that of "" is for all others.
type addressesOf map[string]netip.Addr

func (m addressesOf) LookupNetIP(_ context.Context, _, name string) ([]netip.Addr, error) {
	if a, ok := m[strings.TrimSuffix(name, ".")]; ok {
		return []netip.Addr{a}, nil
	}
	return []netip.Addr{m[""]}, nil
}

func TestCheckDomains(t *testing.T) {
	z := &zone{rows: map[string][]string{"MX example.com": {"10 mail.example.com"}, "TXT example.com": {"v=spf1 -all \u202e" + strings.Repeat("x", 9000)}, "CAA b.example.com": {"issue other.test"}}}
	here := netip.MustParseAddr("8.8.4.4")
	addresses := acme.Checker{Local: func() ([]netip.Addr, error) { return nil, nil }, Configured: []netip.Addr{here}, Resolver: addressesOf{"b.example.com": netip.MustParseAddr("8.8.8.8"), "": here}}
	cert := &db.Certificate{Domains: `["example.com"]`, NotAfter: time.Now().Add(80 * 24 * time.Hour).Unix(), CreatedAt: time.Now().Unix()}
	got := checkDomains(t.Context(), []string{"example.com", "www.example.com", "b.example.com", "intern.local"}, cert, addresses, z, nil)
	if len(got[0].Mail) != 5 || !got[0].PointsHere || got[0].Certificate != "valid" || got[0].ExpiresAt == nil {
		t.Errorf("first: %+v", got[0])
	}
	if len(got[1].Mail) != 0 || got[1].Certificate != "mismatch" {
		t.Errorf("www: %+v", got[1])
	}
	if len(got[2].Mail) != 1 || got[2].Mail[0].Hint != "caa_blocks" || got[2].PointsHere {
		t.Errorf("b: %+v", got[2])
	}
	if len(got[3].Mail) != 0 || got[3].Mail == nil {
		t.Errorf("private name: %+v", got[3])
	}
	if z.asked["MX example.com"] != 1 || z.asked["TXT example.com"] != 1 {
		t.Errorf("asked: %v", z.asked)
	}
	if text := got[0].Mail[1].Found; len(text) > maxRecordShown+10 || strings.Contains(text, "\u202e") {
		t.Errorf("a long record comes through: %d", len(text))
	}
	for name, c := range map[string]struct {
		cert *db.Certificate
		want apigen.DomainReportCertificate
	}{
		"none":     {nil, "none"},
		"not yet":  {&db.Certificate{Domains: `["example.com"]`}, "none"},
		"expired":  {&db.Certificate{Domains: `["example.com"]`, NotAfter: 5}, "expired"},
		"wildcard": {&db.Certificate{Domains: `["*.example.com"]`, NotAfter: time.Now().Add(time.Hour).Unix()}, "mismatch"},
	} {
		if state, _ := certificateFor(c.cert, "example.com", time.Now()); state != c.want {
			t.Errorf("%s: %s", name, state)
		}
	}
}

// answerDNS answers one question over each network.
func answerDNS(t *testing.T, udp, tcp func(q dnsmessage.Message) dnsmessage.Message) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	p, err := net.ListenPacket("udp", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	reply := func(raw []byte, answer func(dnsmessage.Message) dnsmessage.Message) []byte {
		var m dnsmessage.Message
		_ = m.Unpack(raw)
		m.Response = true
		out := answer(m)
		packed, _ := out.Pack()
		return packed
	}
	go func() {
		buf := make([]byte, 512)
		n, from, err := p.ReadFrom(buf)
		if err == nil {
			_, _ = p.WriteTo(reply(buf[:n], udp), from)
		}
	}()
	go func() {
		conn, err := l.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		size := make([]byte, 2)
		_, _ = io.ReadFull(conn, size)
		raw := make([]byte, binary.BigEndian.Uint16(size))
		_, _ = io.ReadFull(conn, raw)
		out := reply(raw, tcp)
		_, _ = conn.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(out))), out...)) //nolint:gosec // small
	}()
	return l.Addr().String()
}

func TestAskCAA(t *testing.T) {
	record := func(m dnsmessage.Message, data string) dnsmessage.Message {
		m.Answers = append(m.Answers, dnsmessage.Resource{Header: dnsmessage.ResourceHeader{Name: m.Questions[0].Name, Type: typeCAA, Class: dnsmessage.ClassINET}, Body: &dnsmessage.UnknownResource{Type: typeCAA, Data: []byte(data)}})
		return m
	}
	good := func(m dnsmessage.Message) dnsmessage.Message { return record(m, "\x00\x05issueletsencrypt.org") }
	for name, c := range map[string]struct {
		udp  func(dnsmessage.Message) dnsmessage.Message
		want int
		fail bool
	}{
		"found":     {udp: good, want: 1},
		"none":      {udp: func(m dnsmessage.Message) dnsmessage.Message { return m }},
		"cut off":   {udp: func(m dnsmessage.Message) dnsmessage.Message { m.Truncated = true; return m }, want: 1},
		"no domain": {udp: func(m dnsmessage.Message) dnsmessage.Message { m.RCode = dnsmessage.RCodeNameError; return m }},
		"refused":   {udp: func(m dnsmessage.Message) dnsmessage.Message { m.RCode = dnsmessage.RCodeRefused; return m }, fail: true},
		"wrong id":  {udp: func(m dnsmessage.Message) dnsmessage.Message { m.ID++; return good(m) }, fail: true},
		"broken":    {udp: func(m dnsmessage.Message) dnsmessage.Message { return record(m, "\x00\xffissue") }, fail: true},
		"other name": {udp: func(m dnsmessage.Message) dnsmessage.Message {
			m.Questions[0].Name = dnsmessage.MustNewName("bank.test.")
			return good(m)
		}, fail: true},
	} {
		found, err := askCAA(t.Context(), answerDNS(t, c.udp, good), "example.com")
		if len(found) != c.want || (err != nil) != c.fail {
			t.Errorf("%s: %+v %v", name, found, err)
		}
		if c.want == 1 && err == nil && (found[0].tag != "issue" || found[0].value != "letsencrypt.org") {
			t.Errorf("%s: %+v", name, found)
		}
	}
	if got := dnsServers("# x\nnameserver 127.0.0.53\nnameserver evil.test\nnameserver ::1\nsearch a.test\n"); len(got) != 2 || got[0] != "127.0.0.53:53" || got[1] != "[::1]:53" {
		t.Errorf("servers: %v", got)
	}
}

func TestDomainCheckIsForThePeopleOfTheSite(t *testing.T) {
	a := newTestAPI(t)
	site, other := a.site("shop"), a.site("other")
	a.exec("UPDATE sites SET config = ? WHERE id = ?", `{"kind":"static","domains":["*.shop.test"]}`, site.ID)
	before := mailDNS
	t.Cleanup(func() { mailDNS = before })
	mailDNS = &zone{}
	p := a.as(auth.RoleCustomer, site.ID)
	p.want(200, "", "GET", sitePathOf(site, "/domain-check"), nil)
	p.want(404, "not_found", "GET", sitePathOf(other, "/domain-check"), nil)
	a.as(auth.RoleViewer, site.ID).want(403, "", "GET", sitePathOf(site, "/domain-check"), nil)
}
