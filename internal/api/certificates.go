package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"time"

	"golang.org/x/net/idna"

	"bulwarkcp/internal/acme"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/siteconf"
	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
)

func certificateDomains(c db.Certificate) []string { return fromJSON[[]string](c.Domains) }

// cleanDomains lowers, encodes and deduplicates names; the order stays, because the first one names the certificate.
func cleanDomains(names []string) ([]string, error) {
	out := []string{}
	for _, name := range names {
		clean := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(name), "."))
		if !strings.HasPrefix(clean, "*.") {
			if ascii, err := idna.Lookup.ToASCII(clean); err == nil {
				clean = ascii
			}
		}
		if validate.Domain(clean) != nil {
			return nil, badInput("domains", "%q is not a valid domain name.", name)
		}
		if !slices.Contains(out, clean) {
			out = append(out, clean)
		}
	}
	if len(out) == 0 {
		return nil, badInput("domains", "Enter at least one domain.")
	}
	return out, nil
}

// siteNames are the domains a site answers to, redirects included.
func siteNames(site db.Site) ([]string, error) {
	c, err := siteconf.Parse(site)
	return append(slices.Clone(c.Domains), c.RedirectDomains...), err
}

// canCertificate: a certificate is visible through a site that uses it, or when all its names belong to own sites.
func (s *Server) canCertificate(ctx context.Context, c db.Certificate, sites []db.Site) (bool, error) {
	p := who(ctx)
	if p.AllSites() || slices.ContainsFunc(sites, func(site db.Site) bool { return p.CanSite(site.ID) }) {
		return true, nil
	}
	if len(sites) > 0 {
		return false, nil
	}
	for _, name := range certificateDomains(c) {
		id, err := s.Store.SiteOfDomain(ctx, name)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && !p.CanSite(id)) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
	}
	return true, nil
}

func (s *Server) certificate(ctx context.Context, id int64) (db.Certificate, []db.Site, error) {
	cert, err := s.Store.GetCertificate(ctx, id)
	if err != nil {
		return cert, nil, notFoundOr(err)
	}
	sites, err := s.Store.SitesOfCertificate(ctx, &id)
	if err != nil {
		return cert, nil, err
	}
	if ok, err := s.canCertificate(ctx, cert, sites); err != nil || !ok {
		return cert, nil, errors.Join(err, errNotFound)
	}
	return cert, sites, nil
}

func (s *Server) ListCertificates(ctx context.Context, _ apigen.ListCertificatesRequestObject) (apigen.ListCertificatesResponseObject, error) {
	certs, err := s.Store.ListCertificates(ctx)
	if err != nil {
		return nil, err
	}
	all, err := s.Store.ListSites(ctx)
	if err != nil {
		return nil, err
	}
	panel, err := jobs.AppliedPanel(ctx, s.Store)
	if err != nil {
		return nil, err
	}
	users, inUse := map[int64][]db.Site{}, map[int64]bool{}
	for _, site := range all {
		if site.CertificateID != nil {
			users[*site.CertificateID] = append(users[*site.CertificateID], site)
			inUse[*site.CertificateID] = inUse[*site.CertificateID] || site.State != "trashed"
		}
	}
	out := apigen.ListCertificates200JSONResponse{}
	for _, c := range certs {
		ok, err := s.canCertificate(ctx, c, users[c.ID])
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		names := []string{}
		for _, site := range users[c.ID] {
			if who(ctx).CanSite(site.ID) {
				names = append(names, site.Name)
			}
		}
		row := certificateOut(c, names)
		row.Unused = ptr(!inUse[c.ID] && panel.Certificate != c.Name)
		out = append(out, row)
	}
	return out, nil
}

// certificateSite checks the site a certificate is meant for. People without access to all sites may only ask for names
// of one of their own.
func (s *Server) certificateSite(ctx context.Context, id *int64, domains []string) (*db.Site, error) {
	limited := !who(ctx).AllSites()
	if id == nil {
		if limited {
			return nil, badInput("site_id", "Choose the site this certificate is for.")
		}
		return nil, nil
	}
	if !who(ctx).CanSite(*id) {
		return nil, errNotFound
	}
	site, err := s.site(ctx, *id, false)
	if err != nil {
		return nil, err
	}
	from(ctx).siteID = &site.ID
	names, err := siteNames(site)
	if err != nil {
		return nil, err
	}
	for _, d := range domains {
		if limited && !slices.Contains(names, d) {
			return nil, badInput("domains", "%s isn't a domain of this site. Add it to the site first.", d)
		}
	}
	if !slices.ContainsFunc(names, func(n string) bool { return acme.Covers(domains, n) }) {
		return nil, badInput("domains", "This certificate covers none of the site's domains.")
	}
	return &site, nil
}

func checkChallenge(ctx context.Context, q *db.Queries, in *apigen.CertificateInput, domains []string) error {
	if in.Challenge == acme.HTTP01 {
		in.DNSAccountID = nil
		if i := slices.IndexFunc(domains, func(d string) bool { return strings.HasPrefix(d, "*.") }); i >= 0 {
			return badInput("challenge", "%s is a wildcard, which needs the DNS check with a DNS account.", domains[i])
		}
		return nil
	}
	if in.Challenge != acme.DNS01 {
		return badInput("challenge", "Choose the web or the DNS check.")
	}
	if !who(ctx).AllSites() {
		return problem(http.StatusForbidden, "forbidden", "DNS accounts are managed by admins. Ask one of them to request this certificate.")
	}
	if in.DNSAccountID == nil {
		return badInput("dns_account_id", "Choose a DNS account.")
	}
	if _, err := q.GetDNSAccount(ctx, *in.DNSAccountID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return badInput("dns_account_id", "This DNS account doesn't exist any more.")
		}
		return err
	}
	return nil
}

func sameNames(a, b []string) bool {
	return slices.Equal(slices.Sorted(slices.Values(a)), slices.Sorted(slices.Values(b)))
}

func (s *Server) RequestCertificate(ctx context.Context, in apigen.RequestCertificateRequestObject) (apigen.RequestCertificateResponseObject, error) {
	domains, err := cleanDomains(in.Body.Domains)
	if err != nil {
		return nil, err
	}
	if name := acme.PrivateName(domains); name != "" {
		return nil, badInput("domains", "%s only works in private networks, so no public authority can check it. Upload a certificate of your own instead.", name)
	}
	note(ctx, "domains", domains)
	site, err := s.certificateSite(ctx, in.Body.SiteID, domains)
	if err != nil {
		return nil, err
	}
	var jobID int64
	err = s.Store.Tx(ctx, func(q *db.Queries) error {
		jobID, err = s.requestIn(ctx, q, domains, *in.Body, site)
		return err
	})
	if err != nil {
		return nil, err
	}
	s.announce(ctx, jobID)
	return apigen.RequestCertificate202JSONResponse{JobID: jobID}, nil
}

// requestIn reuses a certificate for the same names, because the CA limits duplicates.
func (s *Server) requestIn(ctx context.Context, q *db.Queries, domains []string, in apigen.CertificateInput, site *db.Site) (int64, error) {
	// Whoever can't choose the method takes a valid certificate as it is, also one with a wildcard that they can't request.
	limited := !who(ctx).AllSites()
	refused := checkChallenge(ctx, q, &in, domains)
	if refused != nil && !limited {
		return 0, refused
	}
	certs, err := q.ListCertificates(ctx)
	if err != nil {
		return 0, err
	}
	if limited {
		if certs, err = reusable(ctx, q, certs, domains); err != nil {
			return 0, err
		}
	}
	var cert db.Certificate
	method := db.SetCertificateMethodParams{Challenge: string(in.Challenge), DnsAccountID: in.DNSAccountID}
	sameMethod := func(c db.Certificate) bool {
		return limited || c.Challenge == method.Challenge && deref(c.DnsAccountID) == deref(method.DnsAccountID)
	}
	i := slices.IndexFunc(certs, func(c db.Certificate) bool { return c.Kind == "acme" && sameNames(certificateDomains(c), domains) })
	valid := i >= 0 && certs[i].State == "valid" && certs[i].NotAfter > time.Now().Unix()
	switch {
	case refused != nil && !valid:
		return 0, refused
	case i < 0:
		if cert, err = jobs.NewACMECertificate(ctx, q, domains, method.Challenge, method.DnsAccountID); err != nil {
			return 0, err
		}
	case valid && sameMethod(certs[i]):
		cert = certs[i]
		if site == nil || deref(site.CertificateID) == cert.ID {
			return 0, problem(http.StatusConflict, "exists", "There is a valid certificate for these names already. It renews by itself.")
		}
		if err := q.SetSiteCertificate(ctx, db.SetSiteCertificateParams{CertificateID: &cert.ID, ID: site.ID}); err != nil {
			return 0, err
		}
		return s.applySite(ctx, q, *site, "Switch on HTTPS for")
	case certs[i].Challenge != method.Challenge && limited:
		return 0, problem(http.StatusForbidden, "forbidden", "An administrator set this certificate up with the DNS check. Renew it as it is under Certificates, or ask them to change it.")
	default:
		cert, method.ID = certs[i], certs[i].ID
		if err := claimCertificate(ctx, q, cert); err != nil {
			return 0, err
		}
		if err := q.SetCertificateMethod(ctx, method); err != nil {
			return 0, err
		}
	}
	var siteID *int64
	if site != nil {
		siteID = &site.ID
		if waits, err := awaitsCertificate(ctx, q, *site); err != nil {
			return 0, err
		} else if waits { // shows "pending" at the site; a working certificate stays until the new one is there
			if err := q.SetSiteCertificate(ctx, db.SetSiteCertificateParams{CertificateID: &cert.ID, ID: site.ID}); err != nil {
				return 0, err
			}
		}
	}
	return s.enqueueIn(ctx, q, jobs.IssueSpec(cert, siteID))
}

// reusable leaves out certificates that nobody has proved to the site in question: a name whose site is gone can be added by anybody. One
// that was never issued holds nothing, but its failures count.
func reusable(ctx context.Context, q *db.Queries, certs []db.Certificate, domains []string) ([]db.Certificate, error) {
	var out []db.Certificate
	for _, c := range certs {
		if !sameNames(certificateDomains(c), domains) {
			continue
		}
		sites, err := q.SitesOfCertificate(ctx, &c.ID)
		if err != nil {
			return nil, err
		}
		within := func(site db.Site) bool { return site.State != "trashed" && who(ctx).CanSite(site.ID) }
		if c.NotAfter == 0 || slices.ContainsFunc(sites, within) {
			out = append(out, c)
		}
	}
	return out, nil
}

func awaitsCertificate(ctx context.Context, q *db.Queries, site db.Site) (bool, error) {
	if site.CertificateID == nil {
		return true, nil
	}
	current, err := q.GetCertificate(ctx, *site.CertificateID)
	return current.NotAfter == 0, err
}

// claimCertificate refuses a second job for one certificate and attempts that would hit the CA's limits.
func claimCertificate(ctx context.Context, q *db.Queries, cert db.Certificate) error {
	if next, ok := jobs.MayRetry(cert); !ok {
		return problem(http.StatusTooManyRequests, "retry_later", "This failed %d times in a row. To stay within the limits of the certificate authority, the next attempt is possible in %s.", cert.Failures, waitTime(time.Until(next)))
	}
	claimed, err := jobs.ClaimCertificate(ctx, q, cert.ID)
	if err == nil && !claimed {
		err = problem(http.StatusConflict, "running", "A job for this certificate is running already.")
	}
	return err
}

func waitTime(d time.Duration) string {
	if d > 2*time.Hour {
		return itoa(int(d.Round(time.Hour).Hours())) + " hours"
	}
	return itoa(int(d.Minutes())+1) + " minutes"
}

// renewAgain keeps repeated clicks below the 5 certificates for the same names that Let's Encrypt issues in a week.
const renewAgain = 3 * 24 * time.Hour

func (s *Server) RenewCertificate(ctx context.Context, in apigen.RenewCertificateRequestObject) (apigen.RenewCertificateResponseObject, error) {
	cert, sites, err := s.certificate(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	if cert.Kind != "acme" {
		return nil, problem(http.StatusConflict, "not_renewable", "This certificate was uploaded. Get a new one where you bought it and upload it under the same name.")
	}
	issued, now := time.Unix(cert.NotBefore, 0), time.Now()
	if cert.State == "valid" && cert.RenewAt > now.Unix() && now.Before(issued.Add(renewAgain)) {
		return nil, problem(http.StatusConflict, "too_fresh", "This certificate is only a few days old and renews by itself. The certificate authority limits how often it can be issued again.")
	}
	args := jobs.CertificateArgs{ID: cert.ID}
	var siteID *int64 // shows the job to people of the site
	if i := slices.IndexFunc(sites, func(site db.Site) bool { return who(ctx).CanSite(site.ID) }); i >= 0 {
		siteID = &sites[i].ID
	} else if cert.NotAfter == 0 { // a first attempt that failed: the site it was meant for still waits
		id, err := s.Store.SiteOfDomain(ctx, certificateDomains(cert)[0])
		if err == nil {
			siteID, args.SiteID = &id, id
		} else if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
	}
	from(ctx).siteID = siteID
	var jobID int64
	err = s.Store.Tx(ctx, func(q *db.Queries) error {
		if err := claimCertificate(ctx, q, cert); err != nil {
			return err
		}
		spec := jobs.IssueSpec(cert, siteID)
		spec.Args = args
		jobID, err = s.enqueueIn(ctx, q, spec)
		return err
	})
	if err != nil {
		return nil, err
	}
	s.announce(ctx, jobID)
	return apigen.RenewCertificate202JSONResponse{JobID: jobID}, nil
}

func (s *Server) UploadCertificate(ctx context.Context, in apigen.UploadCertificateRequestObject) (apigen.UploadCertificateResponseObject, error) {
	name := strings.TrimSpace(in.Body.Name)
	if validate.CertName(name) != nil || len(name) > 60 {
		return nil, badInput("name", "Use up to 60 lowercase letters, digits, dots and dashes.")
	}
	pair, err := acme.ParseUpload(in.Body.CertificatePem, in.Body.KeyPem, time.Now())
	if bad := new(acme.InputError); errors.As(err, &bad) {
		return nil, badInput(bad.Field, "%s", bad.Message)
	} else if err != nil {
		return nil, err
	}
	note(ctx, "name", name)
	note(ctx, "domains", pair.Domains)
	site, err := s.certificateSite(ctx, in.Body.SiteID, pair.Domains)
	if err != nil {
		return nil, err
	}
	var jobID int64
	err = s.Store.Tx(ctx, func(q *db.Queries) error {
		owner := isOwner(ctx)
		if err := checkPanelUpload(ctx, q, name, pair, owner); err != nil {
			return err
		}
		cert, err := s.storeUpload(ctx, q, name, pair)
		if err != nil {
			return err
		}
		if err := jobs.MarkUpload(ctx, q, name, owner); err != nil {
			return err
		}
		spec := jobs.IssueSpec(cert, nil)
		spec.Title = "Install the certificate " + name
		args := jobs.CertificateArgs{ID: cert.ID, Note: pair.Warning}
		if site != nil {
			spec.SiteID, args.SiteID = &site.ID, site.ID
		}
		spec.Args = args
		jobID, err = s.enqueueIn(ctx, q, spec)
		return err
	})
	if err != nil {
		return nil, err
	}
	s.announce(ctx, jobID)
	return apigen.UploadCertificate202JSONResponse{JobID: jobID}, nil
}

// checkPanelUpload protects the certificate that the panel itself uses: whoever replaces it could read everybody's sign-in.
func checkPanelUpload(ctx context.Context, q *db.Queries, name string, pair acme.KeyPair, owner bool) error {
	panel, err := jobs.AppliedPanel(ctx, &store.Store{Queries: q})
	if err != nil || panel.Certificate != name {
		return err
	}
	if !acme.Covers(pair.Domains, panel.Hostname) {
		return badInput("certificate_pem", "The panel itself uses this certificate for %s, which the new one doesn't cover.", panel.Hostname)
	}
	if !owner && !acme.Trusted(pair.ChainPEM, panel.Hostname, time.Now()) {
		return badInput("certificate_pem", "The panel itself uses this certificate, so only an owner can replace it with one that browsers don't trust.")
	}
	return nil
}

// storeUpload creates a certificate or replaces the one uploaded before under this name.
func (s *Server) storeUpload(ctx context.Context, q *db.Queries, name string, pair acme.KeyPair) (db.Certificate, error) {
	key := s.Box.Seal(jobs.CertificateKeyLabel(name), []byte(pair.KeyPEM))
	old, err := q.GetCertificateByName(ctx, name)
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			return old, err
		}
		return q.CreateCertificate(ctx, db.CreateCertificateParams{
			Name: name, Domains: toJSON(pair.Domains), Kind: "custom", Challenge: acme.HTTP01, RenewAt: time.Now().Add(time.Minute).Unix(),
			ChainPem: pair.ChainPEM, KeyEnc: key, CreatedAt: time.Now().Unix(),
		})
	}
	if old.Kind != "custom" {
		return old, badInput("name", "An automatic certificate has this name. Choose another one.")
	}
	sites, err := q.SitesOfCertificate(ctx, &old.ID)
	if err != nil {
		return old, err
	}
	for _, site := range sites {
		names, err := siteNames(site)
		if err != nil {
			return old, err
		}
		for _, n := range names {
			if acme.Covers(certificateDomains(old), n) && !acme.Covers(pair.Domains, n) {
				return old, badInput("certificate_pem", "The site %s uses this certificate for %s, which the new one doesn't cover.", site.Name, n)
			}
		}
	}
	claimed, err := jobs.ClaimCertificate(ctx, q, old.ID)
	if err != nil {
		return old, err
	}
	if !claimed {
		return old, problem(http.StatusConflict, "running", "A job for this certificate is running already.")
	}
	return old, q.SetCertificateFiles(ctx, db.SetCertificateFilesParams{ChainPem: pair.ChainPEM, KeyEnc: key, ID: old.ID})
}

func (s *Server) DeleteCertificate(ctx context.Context, in apigen.DeleteCertificateRequestObject) (apigen.DeleteCertificateResponseObject, error) {
	cert, sites, err := s.certificate(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	note(ctx, "name", cert.Name)
	if len(sites) > 0 {
		where := ""
		if sites[0].State == "trashed" {
			where = ", which is in the trash,"
		}
		return nil, problem(http.StatusConflict, "in_use", "The site %s%s uses this certificate. Give it another one first.", sites[0].Name, where)
	}
	panel, err := jobs.AppliedPanel(ctx, s.Store)
	if err != nil {
		return nil, err
	}
	if panel.Certificate == cert.Name {
		return nil, problem(http.StatusConflict, "in_use", "The panel itself uses this certificate.")
	}
	ref, err := s.enqueue(ctx, jobs.Spec{Kind: "certificate.delete", Title: "Delete the certificate " + cert.Name, Lock: jobs.CertificateLock, Args: jobs.CertificateArgs{ID: cert.ID}})
	return apigen.DeleteCertificate202JSONResponse(ref), err
}

func (s *Server) ListDNSAccounts(ctx context.Context, _ apigen.ListDNSAccountsRequestObject) (apigen.ListDNSAccountsResponseObject, error) {
	rows, err := s.Store.ListDNSAccounts(ctx)
	return apigen.ListDNSAccounts200JSONResponse(mapAll(rows, func(a db.DnsAccount) apigen.DNSAccount {
		return apigen.DNSAccount{ID: a.ID, Name: a.Name, Provider: a.Provider, CreatedAt: a.CreatedAt}
	})), err
}

func dnsCredentials(provider string, given map[string]string) (map[string]string, error) {
	fields, ok := acme.ProviderFields[provider]
	if !ok {
		return nil, badInput("provider", "This DNS provider isn't supported.")
	}
	out := map[string]string{}
	for _, name := range fields {
		value := strings.TrimSpace(given[name])
		if value == "" {
			return nil, badInput("credentials", "Fill in %s.", strings.ReplaceAll(name, "_", " "))
		}
		if len(value) > 1000 || validate.EnvValue(value) != nil {
			return nil, badInput("credentials", "%s contains characters that can't be part of it.", strings.ReplaceAll(name, "_", " "))
		}
		out[name] = value
	}
	for name := range given {
		if !slices.Contains(fields, name) {
			return nil, badInput("credentials", "This provider takes only: %s.", strings.Join(fields, ", "))
		}
	}
	if provider == "ovh" && !slices.Contains(acme.OVHEndpoints, out["endpoint"]) {
		return nil, badInput("credentials", "The endpoint is one of %s.", strings.Join(acme.OVHEndpoints, ", "))
	}
	return out, nil
}

func (s *Server) CreateDNSAccount(ctx context.Context, in apigen.CreateDNSAccountRequestObject) (apigen.CreateDNSAccountResponseObject, error) {
	name := strings.TrimSpace(in.Body.Name)
	if name == "" {
		return nil, badInput("name", "Enter a name with up to 60 characters.")
	}
	if err := checkName(name); err != nil {
		return nil, err
	}
	credentials, err := dnsCredentials(string(in.Body.Provider), in.Body.Credentials)
	if err != nil {
		return nil, err
	}
	note(ctx, "name", name)
	note(ctx, "provider", in.Body.Provider)
	raw, err := json.Marshal(credentials)
	if err != nil {
		return nil, err
	}
	id, err := s.Store.CreateDNSAccount(ctx, db.CreateDNSAccountParams{
		Name: name, Provider: string(in.Body.Provider), CredentialsEnc: s.Box.Seal(jobs.DNSAccountLabel(name), raw), CreatedAt: time.Now().Unix(),
	})
	return apigen.CreateDNSAccount200JSONResponse{ID: id}, err
}

func (s *Server) DeleteDNSAccount(ctx context.Context, in apigen.DeleteDNSAccountRequestObject) (apigen.DeleteDNSAccountResponseObject, error) {
	uses, err := s.Store.CountDNSAccountUses(ctx, &in.ID)
	if err != nil {
		return nil, err
	}
	if uses > 0 {
		return nil, problem(http.StatusConflict, "in_use", "Certificates renew through this account. Request them with another one or delete them first.")
	}
	n, err := s.Store.DeleteDNSAccount(ctx, in.ID)
	if err == nil && n == 0 {
		err = errNotFound
	}
	return apigen.DeleteDNSAccount204Response{}, err
}

func (s *Server) CheckDNS(ctx context.Context, in apigen.CheckDNSRequestObject) (apigen.CheckDNSResponseObject, error) {
	domains, err := cleanDomains([]string{in.Params.Domain})
	if err != nil {
		return nil, badInput("domain", "%q is not a valid domain name.", in.Params.Domain)
	}
	domain := domains[0]
	if strings.HasPrefix(domain, "*.") {
		return apigen.CheckDNS200JSONResponse{Domain: domain, Addresses: []string{}, Message: "A wildcard can't be checked by its address. Its certificate needs the DNS check with a DNS account."}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	dns, err := jobs.ServerDNS(ctx, s.Store)
	if err != nil {
		return nil, err
	}
	result := dns.Check(ctx, domain)
	return apigen.CheckDNS200JSONResponse{
		Domain: domain, Addresses: mapAll(result.Addresses, netip.Addr.String), PointsHere: result.Status == acme.DNSHere, Message: result.Message,
	}, nil
}

// RemoveSiteCertificate takes a site back to plain HTTP. A request that never worked goes with it, so that nothing repeats it.
func (s *Server) RemoveSiteCertificate(ctx context.Context, in apigen.RemoveSiteCertificateRequestObject) (apigen.RemoveSiteCertificateResponseObject, error) {
	if _, err := s.site(ctx, in.SiteID, false); err != nil {
		return nil, err
	}
	var ids []int64
	err := s.Store.Tx(ctx, func(q *db.Queries) error {
		site, err := q.GetSite(ctx, in.SiteID)
		if err != nil {
			return notFoundOr(err)
		}
		if site.CertificateID == nil {
			return problem(http.StatusConflict, "no_certificate", "This site has no certificate.")
		}
		cert, err := q.GetCertificate(ctx, *site.CertificateID)
		if err != nil {
			return err
		}
		if cert.State == "pending" && cert.RenewAt > time.Now().Unix() { // its job would switch HTTPS on again
			return problem(http.StatusConflict, "running", "A job for this certificate is running already.")
		}
		note(ctx, "name", cert.Name)
		if err := q.SetSiteCertificate(ctx, db.SetSiteCertificateParams{ID: site.ID}); err != nil {
			return err
		}
		id, err := s.applySite(ctx, q, site, "Switch off HTTPS for")
		if err != nil {
			return err
		}
		ids = append(ids, id)
		others, err := q.SitesOfCertificate(ctx, &cert.ID)
		if err != nil || cert.Kind != "acme" || cert.NotAfter > 0 || len(others) > 0 {
			return err
		}
		id, err = s.enqueueIn(ctx, q, jobs.Spec{Kind: "certificate.delete", Title: "Delete the certificate " + cert.Name, Lock: jobs.CertificateLock, SiteID: &site.ID, Args: jobs.CertificateArgs{ID: cert.ID}})
		ids = append(ids, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		s.announce(ctx, id)
	}
	return apigen.RemoveSiteCertificate202JSONResponse{JobID: ids[0]}, nil
}
