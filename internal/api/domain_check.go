package api

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/publicsuffix"

	"bulwarkcp/internal/acme"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/redact"
	"bulwarkcp/internal/store/db"
)

const (
	maxCheckedDomains = 20
	lookupsAtOnce     = 8
	domainCheckTime   = 5 * time.Second
	maxSPFLookups     = 10 // more than that and receivers give up (RFC 7208)
	maxRecordShown    = 500
	certificateIssuer = "letsencrypt.org"
)

func (s *Server) CheckSiteDomains(ctx context.Context, in apigen.CheckSiteDomainsRequestObject) (apigen.CheckSiteDomainsResponseObject, error) {
	site, err := s.site(ctx, in.SiteID, false)
	if err != nil {
		return nil, err
	}
	names, err := siteNames(site)
	if err != nil {
		return nil, err
	}
	names = slices.DeleteFunc(names, func(name string) bool { return strings.HasPrefix(name, "*") })
	names = names[:min(len(names), maxCheckedDomains)]
	var cert *db.Certificate
	if site.CertificateID != nil {
		c, err := s.Store.GetCertificate(ctx, *site.CertificateID)
		if err != nil {
			return nil, err
		}
		cert = &c
	}
	addresses, err := jobs.ServerDNS(ctx, s.Store)
	if err != nil {
		return nil, err
	}
	selectors, err := s.dkimSelectors(ctx)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, domainCheckTime)
	defer cancel()
	return apigen.CheckSiteDomains200JSONResponse(checkDomains(ctx, names, cert, addresses, mailDNS, selectors)), nil
}

// dkimSelectors guesses them from the mail provider of the server. DNS has no list of them. Customers don't get to know the provider.
func (s *Server) dkimSelectors(ctx context.Context) ([]string, error) {
	if who(ctx).Customer != nil || !features.Enabled(ctx, s.Store, "mail") {
		return nil, nil
	}
	relay, err := s.Store.GetMailRelay(ctx)
	if errors.Is(notFoundOr(err), errNotFound) {
		return nil, nil
	}
	return selectorsOf(relay.Host), err
}

func selectorsOf(host string) []string {
	for provider, selectors := range map[string][]string{
		"gmail.com": {"google"}, "office365.com": {"selector1", "selector2"}, "sendgrid.net": {"s1", "s2"}, "mailjet.com": {"mailjet"},
		"fastmail.com": {"fm1", "fm2", "fm3"}, "migadu.com": {"key1", "key2", "key3"}, "protonmail.ch": {"protonmail", "protonmail2", "protonmail3"},
		"resend.com": {"resend"}, "mandrillapp.com": {"mandrill", "mte1", "mte2"}, "brevo.com": {"mail", "brevo1", "brevo2"},
		"sendinblue.com": {"mail", "brevo1", "brevo2"}, "mailgun.org": {"mailo", "smtp", "k1", "pic"},
	} {
		if host == provider || strings.HasSuffix(host, "."+provider) {
			return selectors
		}
	}
	return nil
}

// checkDomains fills the reports side by side. Mail records belong to the whole domain that somebody registered, so they stand only with
// the first name below it.
func checkDomains(ctx context.Context, names []string, cert *db.Certificate, addresses acme.Checker, dns records, selectors []string) []apigen.DomainReport {
	out := make([]apigen.DomainReport, len(names))
	places := make(chan struct{}, lookupsAtOnce)
	var all sync.WaitGroup
	look := func(work func()) {
		all.Go(func() {
			places <- struct{}{}
			defer func() { <-places }()
			work()
		})
	}
	mail := make([][]*apigen.DomainRecord, len(names))
	seen := map[string]bool{}
	for i, name := range names {
		out[i] = apigen.DomainReport{Domain: name}
		out[i].Certificate, out[i].ExpiresAt = certificateFor(cert, name, time.Now())
		look(func() {
			result := addresses.Check(ctx, name)
			out[i].Addresses, out[i].PointsHere = mapAll(result.Addresses, netip.Addr.String), result.Status == acme.DNSHere
		})
		registered, err := publicsuffix.EffectiveTLDPlusOne(name)
		if err != nil || acme.PrivateName([]string{name}) != "" {
			continue
		}
		checks := []func() apigen.DomainRecord{func() apigen.DomainRecord { return checkCAA(ctx, dns, name, registered) }}
		if !seen[registered] {
			seen[registered] = true
			checks = append([]func() apigen.DomainRecord{
				func() apigen.DomainRecord { return checkMX(ctx, dns, registered) },
				func() apigen.DomainRecord { return checkSPF(ctx, dns, registered) },
				func() apigen.DomainRecord { return checkDKIM(ctx, dns, registered, selectors) },
				func() apigen.DomainRecord { return checkDMARC(ctx, dns, name, registered) },
			}, checks...)
		}
		mail[i] = make([]*apigen.DomainRecord, len(checks))
		for n, check := range checks {
			mail[i][n] = new(apigen.DomainRecord)
			look(func() { *mail[i][n] = check() })
		}
	}
	all.Wait()
	for i := range out {
		out[i].Mail = []apigen.DomainRecord{}
		for _, r := range mail[i] {
			if len(mail[i]) == 1 && r.Hint != apigen.DomainRecordHintCaaBlocks { // of a further name only what is wrong
				continue
			}
			r.Found = clipText(redact.Clean(r.Found), maxRecordShown)
			out[i].Mail = append(out[i].Mail, *r)
		}
	}
	return out
}

func certificateFor(cert *db.Certificate, name string, now time.Time) (apigen.DomainReportCertificate, *int64) {
	switch {
	case cert == nil || cert.NotAfter == 0:
		return "none", nil
	case !acme.Covers(fromJSON[[]string](cert.Domains), name):
		return "mismatch", &cert.NotAfter
	case cert.NotAfter <= now.Unix():
		return "expired", &cert.NotAfter
	case jobs.RunsOutSoon(*cert, now, 14*24*time.Hour):
		return "expiring", &cert.NotAfter
	}
	return "valid", &cert.NotAfter
}

func record(kind apigen.DomainRecordKind, state apigen.DomainRecordState, hint apigen.DomainRecordHint, found ...string) apigen.DomainRecord {
	return apigen.DomainRecord{Kind: kind, State: state, Hint: hint, Found: strings.Join(found, "\n")}
}

func checkMX(ctx context.Context, dns records, domain string) apigen.DomainRecord {
	hosts, err := dns.MX(ctx, domain)
	switch {
	case err != nil:
		return record("mx", "unknown", "lookup_failed")
	case len(hosts) == 0:
		return record("mx", "missing", "no_mx")
	case len(hosts) == 1 && strings.HasSuffix(hosts[0], " "+noMailServer):
		return record("mx", "missing", "no_mx", hosts[0])
	}
	return record("mx", "ok", "", hosts...)
}

// tagged keeps the texts of one kind, such as v=spf1.
func tagged(texts []string, version string) []string {
	return slices.DeleteFunc(slices.Clone(texts), func(text string) bool {
		first, _, _ := strings.Cut(strings.ReplaceAll(strings.TrimSpace(text), ";", " "), " ")
		return !strings.EqualFold(first, version)
	})
}

func checkSPF(ctx context.Context, dns records, domain string) apigen.DomainRecord {
	texts, err := dns.TXT(ctx, domain)
	if err != nil {
		return record("spf", "unknown", "lookup_failed")
	}
	found := tagged(texts, "v=spf1")
	switch len(found) {
	case 0:
		return record("spf", "missing", "no_spf")
	case 1:
	default:
		return record("spf", "warning", "many_spf", found...)
	}
	walk := spfWalk{dns: dns}
	closed := walk.read(ctx, found[0])
	switch {
	case walk.lookups > maxSPFLookups:
		return record("spf", "warning", "spf_lookups", found[0])
	case walk.failed:
		return record("spf", "unknown", "lookup_failed", found[0])
	case !closed:
		return record("spf", "warning", "spf_open", found[0])
	}
	return record("spf", "ok", "", found[0])
}

// spfWalk counts the lookups that a receiver has to do. It stops at the limit, so a record that includes itself ends, too.
type spfWalk struct {
	dns     records
	lookups int
	failed  bool
}

// read reports whether the record refuses everybody whom it doesn't name.
func (w *spfWalk) read(ctx context.Context, text string) (closed bool) {
	redirect := ""
	for _, term := range strings.Fields(strings.ToLower(text))[1:] {
		mechanism := strings.TrimLeft(term, "+-~?")
		name, value, _ := strings.Cut(mechanism, ":")
		name, _, _ = strings.Cut(name, "/")
		switch {
		case name == "all":
			return term[0] == '-' || term[0] == '~' // the rest doesn't count
		case strings.HasPrefix(mechanism, "redirect="):
			redirect = strings.TrimPrefix(mechanism, "redirect=")
		case name == "include":
			w.follow(ctx, value)
		case name == "a", name == "mx", name == "ptr", name == "exists":
			w.lookups++
		}
	}
	return redirect != "" && w.follow(ctx, redirect)
}

func (w *spfWalk) follow(ctx context.Context, domain string) (closed bool) {
	w.lookups++
	if w.lookups > maxSPFLookups || strings.Contains(domain, "%") || !strings.Contains(domain, ".") || len(domain) > 253 { // % depends on the sender
		return false
	}
	texts, err := w.dns.TXT(ctx, domain)
	found := tagged(texts, "v=spf1")
	if err != nil || len(found) != 1 {
		w.failed = true
		return false
	}
	return w.read(ctx, found[0])
}

func checkDMARC(ctx context.Context, dns records, name, registered string) apigen.DomainRecord {
	for _, domain := range slices.Compact([]string{name, registered}) {
		texts, err := dns.TXT(ctx, "_dmarc."+domain)
		if err != nil {
			return record("dmarc", "unknown", "lookup_failed")
		}
		found := tagged(texts, "v=DMARC1")
		if len(found) == 0 {
			continue
		}
		for tag := range strings.SplitSeq(found[0], ";") {
			key, value, _ := strings.Cut(tag, "=")
			if strings.EqualFold(strings.TrimSpace(key), "p") && slices.Contains([]string{"quarantine", "reject"}, strings.ToLower(strings.TrimSpace(value))) {
				return record("dmarc", "ok", "", found[0])
			}
		}
		return record("dmarc", "warning", "dmarc_none", found[0])
	}
	return record("dmarc", "missing", "no_dmarc")
}

func checkDKIM(ctx context.Context, dns records, domain string, selectors []string) apigen.DomainRecord {
	for _, selector := range selectors {
		texts, err := dns.TXT(ctx, selector+"._domainkey."+domain)
		if err != nil {
			return record("dkim", "unknown", "lookup_failed")
		}
		for _, text := range texts {
			if _, key, ok := strings.Cut(strings.ReplaceAll(text, " ", ""), "p="); ok && key != "" && key[0] != ';' { // empty: revoked
				return record("dkim", "ok", "", selector+"._domainkey."+domain)
			}
		}
	}
	return record("dkim", "unknown", "dkim_unknown")
}

// checkCAA climbs from the name to the registered domain. The first level with records decides (RFC 8659).
func checkCAA(ctx context.Context, dns records, name, registered string) apigen.DomainRecord {
	for {
		found, err := dns.CAA(ctx, name)
		if err != nil {
			return record("caa", "unknown", "lookup_failed")
		}
		if len(found) > 0 {
			texts := mapAll(found, func(c caaRecord) string { return fmt.Sprintf("%d %s %q", c.flags, c.tag, c.value) })
			if blocksIssuer(found) {
				return record("caa", "warning", "caa_blocks", texts...)
			}
			return record("caa", "ok", "", texts...)
		}
		if name == registered {
			return record("caa", "ok", "")
		}
		_, name, _ = strings.Cut(name, ".")
	}
}

func blocksIssuer(found []caaRecord) bool {
	restricted, allowed := false, false
	for _, c := range found {
		switch strings.ToLower(c.tag) {
		case "issue":
			issuer, _, _ := strings.Cut(c.value, ";")
			restricted, allowed = true, allowed || strings.EqualFold(strings.TrimSpace(issuer), certificateIssuer)
		case "issuewild", "iodef", "contactemail", "contactphone", "issuemail", "issuevmc":
		default:
			if c.flags&128 != 0 { // critical, and nobody knows what it means
				return true
			}
		}
	}
	return restricted && !allowed
}
