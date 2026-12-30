package api

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"golang.org/x/net/idna"
	"golang.org/x/net/publicsuffix"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/siteconf"
	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
)

// normalize lowers and encodes names, fills missing lists and checks the config the way the agent will.
func normalize(c *apigen.SiteConfig) error {
	d := siteconf.Default()
	for _, list := range []*[]string{&c.Domains, &c.RedirectDomains} {
		clean := []string{}
		for _, name := range *list {
			ascii, err := idna.Lookup.ToASCII(strings.ToLower(strings.TrimSuffix(strings.TrimSpace(name), ".")))
			if strings.HasPrefix(name, "*.") {
				ascii, err = strings.ToLower(strings.TrimSpace(name)), nil
			}
			if err != nil || validate.Domain(ascii) != nil {
				return badInput("domains", "%q is not a valid domain name.", name)
			}
			clean = append(clean, ascii)
		}
		*list = clean
	}
	if len(c.Domains) == 0 {
		return badInput("domains", "Enter at least one domain.")
	}
	if c.Docroot == "" {
		c.Docroot = "."
	}
	if c.Limits == (apigen.Limits{}) {
		c.Limits = d.Limits
	}
	if c.Php == (apigen.PhpSettings{}) {
		c.Php = d.Php
	}
	return nil
}

func siteTLS(cert *db.Certificate) apigen.SiteSummaryTLS {
	now := time.Now().Unix()
	switch {
	case cert == nil:
		return "none"
	case cert.NotAfter == 0 && cert.State == "failed":
		return "failed"
	case cert.NotAfter == 0:
		return "pending"
	case cert.NotAfter < now:
		return "expired"
	case cert.NotAfter < now+14*86400 && cert.RenewAt < now:
		return "expiring"
	}
	return "valid"
}

func (s *Server) ListSites(ctx context.Context, in apigen.ListSitesRequestObject) (apigen.ListSitesResponseObject, error) {
	rows, err := s.Store.ListSites(ctx)
	if err != nil {
		return nil, err
	}
	certs, err := s.Store.ListCertificates(ctx)
	if err != nil {
		return nil, err
	}
	byID := map[int64]*db.Certificate{}
	for i := range certs {
		byID[certs[i].ID] = &certs[i]
	}
	traffic, err := s.trafficToday(ctx)
	if err != nil {
		return nil, err
	}
	apps, err := s.Store.ListAppSites(ctx)
	if err != nil {
		return nil, err
	}
	marked, err := s.siteMarks(ctx)
	if err != nil {
		return nil, err
	}
	out := apigen.ListSites200JSONResponse{}
	for _, site := range rows {
		if (site.State == "trashed") != deref(in.Params.Trashed) || !who(ctx).CanSite(site.ID) {
			continue
		}
		c, err := siteconf.Parse(site)
		if err != nil {
			return nil, err
		}
		row := apigen.SiteSummary{
			ID: site.ID, Name: site.Name, Kind: string(c.Kind), State: site.State, TLS: "none", DiskBytes: site.DiskBytes, CreatedAt: site.CreatedAt, TrashedAt: site.TrashedAt,
			Requests24H: traffic[site.ID].requests, Errors24H: traffic[site.ID].errors, ParentID: site.ParentID, ContainerApp: some(slices.Contains(apps, site.ID)),
		}
		row.Tags, row.Favourite = marked.of(site.ID)
		if len(c.Domains) > 0 {
			row.Domain = c.Domains[0]
		}
		if c.Kind == "php" {
			row.PhpVersion = &c.PhpVersion
		}
		if site.CertificateID != nil {
			row.TLS = siteTLS(byID[*site.CertificateID])
		}
		out = append(out, row)
	}
	return out, nil
}

// withoutArguments leaves out what can hold a password.
func withoutArguments(c apigen.SiteConfig) apigen.SiteConfig {
	c.Command, c.Snippet = programOnly(c.Command), ""
	if c.Workers != nil {
		c.Workers = new(mapAll(*c.Workers, func(w apigen.Worker) apigen.Worker {
			w.Command = programOnly(w.Command)
			return w
		}))
	}
	return c
}

func (s *Server) GetSite(ctx context.Context, in apigen.GetSiteRequestObject) (apigen.GetSiteResponseObject, error) {
	site, err := s.site(ctx, in.SiteID, true)
	if err != nil {
		return nil, err
	}
	c, err := siteconf.Parse(site)
	if err != nil {
		return nil, err
	}
	logins, err := s.Store.ListSiteLogins(ctx, site.ID)
	if err != nil {
		return nil, err
	}
	app, err := siteApp(ctx, s.Store.Queries, site.ID)
	if err != nil {
		return nil, err
	}
	c.BasicAuthUsers = mapAll(logins, func(l db.SiteLogin) string { return l.Username })
	cache := siteconf.PageCacheState(site, c) // looks at the snippet, which not everybody sees
	if !seesArguments(ctx) {
		c = withoutArguments(c)
	}
	out := apigen.GetSite200JSONResponse{
		ID: site.ID, Name: site.Name, Config: c, State: apigen.SiteState(site.State), LastError: site.LastError, DiskBytes: site.DiskBytes,
		CreatedAt: site.CreatedAt, TrashedAt: site.TrashedAt, ParentID: site.ParentID, App: site.App, ContainerApp: some(app != nil),
	}
	out.PageCacheState = some(apigen.SitePageCacheState(cache))
	if site.CertificateID != nil {
		cert, err := s.Store.GetCertificate(ctx, *site.CertificateID)
		if err != nil {
			return nil, err
		}
		out.Certificate = new(certificateOut(cert, nil))
	}
	return out, nil
}

// configError puts a refused config at its field. Other failures stay internal.
func configError(err error) error {
	if wrong, ok := errors.AsType[*siteconf.FieldError](err); ok {
		return badInput(wrong.Field, "%s", sentence(err))
	}
	return err
}

// claimDomains gives the names of a config to one site and refuses names in use elsewhere.
func claimDomains(ctx context.Context, q *db.Queries, siteID int64, c apigen.SiteConfig) error {
	if err := q.DeleteSiteDomains(ctx, siteID); err != nil {
		return err
	}
	if err := checkWildcards(ctx, q, siteID, c); err != nil {
		return err
	}
	panel, err := q.GetSetting(ctx, jobs.SettingHostname)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	for _, name := range slices.Concat(c.Domains, c.RedirectDomains) {
		if panel != "" && validate.DomainsOverlap(name, panel) {
			return badInput("domains", "%s is the address of the panel.", name)
		}
		if err := checkFormerPanel(ctx, q, name); err != nil {
			return err
		}
		if err := q.AddSiteDomain(ctx, db.AddSiteDomainParams{Domain: name, SiteID: siteID}); store.IsUnique(err) {
			return badInput("domains", "%s is already used by a site.", name)
		} else if err != nil {
			return err
		}
	}
	return nil
}

// isOwner is false for agents and restricted access, also of an owner.
func isOwner(ctx context.Context) bool {
	p := who(ctx)
	return p != nil && p.Role() == auth.RoleOwner && !p.Restricted()
}

// checkFormerPanel keeps former names of the panel from sites until an owner gives them away.
func checkFormerPanel(ctx context.Context, q *db.Queries, name string) error {
	former, err := jobs.FormerPanelName(ctx, q, name)
	if err != nil || former == "" {
		return err
	}
	if isOwner(ctx) {
		return jobs.ReleasePanelNames(ctx, q, name)
	}
	return badInput("domains", "%s was the address of the panel before, and browsers may still send sign-ins there. Only an owner can give it to a site.", name)
}

// checkWildcards finds what the unique names of the database can't: "*.example.com" takes visitors from every site below.
func checkWildcards(ctx context.Context, q *db.Queries, siteID int64, c apigen.SiteConfig) error {
	sites, err := q.ListSites(ctx)
	if err != nil {
		return err
	}
	for _, site := range sites {
		if site.ID == siteID {
			continue
		}
		other, err := siteconf.Parse(site)
		if err != nil {
			return err
		}
		for _, taken := range slices.Concat(other.Domains, other.RedirectDomains) {
			for _, name := range slices.Concat(c.Domains, c.RedirectDomains) {
				if name != taken && validate.DomainsOverlap(name, taken) {
					return badInput("domains", "%s overlaps with a domain of another site: a wildcard covers both.", name)
				}
			}
		}
	}
	return nil
}

// checkForeignDomains keeps people with access to some sites only from adding a name below the domain of another one, such as
// login.example.com: visitors would trust it, and it can set cookies for the whole domain.
// had are the names that the site already uses.
func checkForeignDomains(ctx context.Context, q *db.Queries, had []string, c apigen.SiteConfig) error {
	p := who(ctx)
	if p.AllSites() {
		return nil
	}
	sites, err := q.ListSites(ctx)
	if err != nil {
		return err
	}
	panel, err := q.GetSetting(ctx, jobs.SettingHostname)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	var foreign []string
	for _, other := range sites {
		if p.CanSite(other.ID) {
			continue
		}
		theirs, err := siteconf.Parse(other)
		if err != nil {
			return err
		}
		foreign = append(foreign, slices.Concat(theirs.Domains, theirs.RedirectDomains)...)
	}
	if panel != "" {
		foreign = append(foreign, panel)
	}
	for _, name := range slices.Concat(c.Domains, c.RedirectDomains) {
		if slices.Contains(had, name) {
			continue
		}
		bare := strings.TrimPrefix(name, "*.")
		if suffix, _ := publicsuffix.PublicSuffix(bare); suffix == bare {
			return badInput("domains", "%s is an ending for domains, not a domain.", name)
		}
		if p.Customer != nil {
			if err := checkCustomerDomain(name, foreign); err != nil {
				return err
			}
		}
		if slices.ContainsFunc(foreign, func(domain string) bool { return related(name, domain) }) {
			return badInput("domains", "%s belongs to the domain of another site. Ask an administrator to add it.", name)
		}
	}
	return nil
}

// related goes both ways, because a site may set cookies for the domain above it.
func related(name, domain string) bool {
	return strings.HasSuffix(name, "."+strings.TrimPrefix(domain, "www.")) || strings.HasSuffix(domain, "."+strings.TrimPrefix(name, "www."))
}

func checkNewCertificate(wanted bool, c apigen.SiteConfig) error {
	names := slices.Concat(c.Domains, c.RedirectDomains)
	i := slices.IndexFunc(names, func(d string) bool { return strings.HasPrefix(d, "*.") })
	if !wanted || i < 0 {
		return nil
	}
	return badInput("certificate", "%s is a wildcard, which needs a DNS account. Untick the certificate, create the site, then request it under Certificates.", names[i])
}

func (s *Server) CreateSite(ctx context.Context, in apigen.CreateSiteRequestObject) (apigen.CreateSiteResponseObject, error) {
	c := in.Body.Config
	if err := validate.SiteName(in.Body.Name); err != nil {
		return nil, badInput("name", "%s", sentence(err))
	}
	if err := normalize(&c); err != nil {
		return nil, err
	}
	if customer := who(ctx).Customer; customer != nil {
		if err := newCustomerConfig(ctx, *customer, &c); err != nil {
			return nil, err
		}
	} else if err := cmp.Or(checkProxyTarget(ctx, db.Site{Config: "{}"}, c), checkLimits(ctx, db.Site{Config: "{}"}, c)); err != nil { // a new site starts with the usual limits
		return nil, err
	}
	if err := checkNewCertificate(in.Body.Certificate, c); err != nil {
		return nil, err
	}
	wordPress, err := s.newWordPress(ctx, in.Body, &c)
	if err != nil {
		return nil, err
	}
	setup, err := s.newApp(ctx, in.Body, &c)
	if err != nil {
		return nil, err
	}
	ref, err := s.enqueueTx(ctx, func(q *db.Queries) (int64, error) {
		if err := checkForeignDomains(ctx, q, nil, c); err != nil {
			return 0, err
		}
		if err := roomForPageCache(ctx, q, siteconf.Default(), c); err != nil {
			return 0, err
		}
		site, err := jobs.AddSite(ctx, q, s.Box, db.CreateSiteParams{Name: in.Body.Name, Config: toJSON(c), CreatedAt: time.Now().Unix()})
		if store.IsUnique(err) {
			return 0, badInput("name", "A site with this name exists already.")
		}
		if err != nil {
			return 0, err
		}
		from(ctx).siteID = &site.ID
		if customer := who(ctx).Customer; customer != nil {
			if in.Body.Certificate {
				err := jobs.RoomForCertificate(ctx, q, &customer.UserID)
				if errors.Is(err, jobs.ErrCertificateLimit) {
					return 0, badInput("certificate", "You requested many certificates today. Untick the certificate, create the site, then request it tomorrow under Certificates.")
				}
				if err != nil {
					return 0, err
				}
			}
			if err := giveSite(ctx, q, *customer, site.ID, in.Body.Database != nil); err != nil {
				return 0, err
			}
		}
		if err := claimDomains(ctx, q, site.ID, c); err != nil {
			return 0, err
		}
		if err := checkSitePort(ctx, q, site.ID, c); err != nil {
			return 0, err
		}
		if err := s.addAppEnv(ctx, q, site.ID, setup); err != nil {
			return 0, err
		}
		if _, err := siteconf.Build(ctx, q, s.Box, site); err != nil {
			return 0, configError(err)
		}
		return s.enqueueIn(ctx, q, jobs.Spec{
			Kind: "site.create", Title: "Create " + c.Domains[0], Lock: jobs.SiteLock(site.ID), SiteID: &site.ID,
			Args: jobs.SiteCreateArgs{SiteID: site.ID, Certificate: in.Body.Certificate, Database: string(deref(in.Body.Database)), WordPress: wordPress, Setup: setup},
		})
	})
	return apigen.CreateSite202JSONResponse(ref), err
}

// applySite enqueues the job that brings the server to the stored state of a site.
func (s *Server) applySite(ctx context.Context, q *db.Queries, site db.Site, title string) (int64, error) {
	return s.enqueueIn(ctx, q, jobs.Spec{Kind: "site.apply", Title: title + " " + site.Name, Lock: jobs.SiteLock(site.ID), SiteID: &site.ID, Args: jobs.SiteArgs{SiteID: site.ID}})
}

// checkLimits: what one site may take is missing for all others, so it isn't up to the people of the site.
func checkLimits(ctx context.Context, site db.Site, next apigen.SiteConfig) error {
	if unrestricted(ctx) {
		return nil
	}
	old, err := siteconf.Parse(site)
	if err != nil {
		return err
	}
	if old.Limits != next.Limits || old.RedisMb != next.RedisMb || old.MemcachedMb != next.MemcachedMb {
		return problem(http.StatusForbidden, "forbidden", "Only an administrator can change the limits and caches of a site.")
	}
	if deref(old.Mail) != deref(next.Mail) {
		return problem(http.StatusForbidden, "forbidden", "Only an administrator can decide whether a site sends mail.")
	}
	return nil
}

func (s *Server) UpdateSite(ctx context.Context, in apigen.UpdateSiteRequestObject) (apigen.UpdateSiteResponseObject, error) {
	c := in.Body.Config
	if err := normalize(&c); err != nil {
		return nil, err
	}
	ref, err := s.changeConfig(ctx, in.SiteID, func(db.Site) (apigen.SiteConfig, error) { return c, nil })
	return apigen.UpdateSite202JSONResponse(ref), err
}

// changeConfig checks and stores the config that next returns, and enqueues the job that applies it.
func (s *Server) changeConfig(ctx context.Context, siteID int64, next func(db.Site) (apigen.SiteConfig, error)) (apigen.JobRef, error) {
	return s.withSite(ctx, siteID, func(q *db.Queries, site db.Site) (int64, error) {
		if err := stillBase(ctx, site.Config); err != nil {
			return 0, err
		}
		c, err := next(site)
		if err != nil {
			return 0, err
		}
		old, err := siteconf.Parse(site)
		if err != nil {
			return 0, err
		}
		if err := keepAppConfig(ctx, q, site.ID, old, &c); err != nil {
			return 0, err
		}
		if err := checkCustomerConfig(ctx, old, c); err != nil {
			return 0, err
		}
		if err := roomForPageCache(ctx, q, old, c); err != nil {
			return 0, err
		}
		if err := checkForeignDomains(ctx, q, slices.Concat(old.Domains, old.RedirectDomains), c); err != nil {
			return 0, err
		}
		if err := claimDomains(ctx, q, site.ID, c); err != nil {
			return 0, err
		}
		if err := checkSitePort(ctx, q, site.ID, c); err != nil {
			return 0, err
		}
		if err := checkProxyTarget(ctx, site, c); err != nil {
			return 0, err
		}
		if err := checkLimits(ctx, site, c); err != nil {
			return 0, err
		}
		if _, err := siteconf.BuildWith(ctx, q, s.Box, site, c); err != nil {
			return 0, configError(err)
		}
		// The job stores the previous config back when the server refuses the new one.
		jobID, err := s.enqueueIn(ctx, q, jobs.Spec{Kind: "site.apply", Title: "Change " + site.Name, Lock: jobs.SiteLock(site.ID), SiteID: &site.ID,
			Args: jobs.SiteArgs{SiteID: site.ID, Previous: site.Config, Applied: toJSON(c)}})
		if err != nil {
			return 0, err
		}
		return jobID, jobs.StoreSiteConfig(ctx, q, s.Box, site.ID, toJSON(c))
	})
}

func (s *Server) PreviewSite(ctx context.Context, in apigen.PreviewSiteRequestObject) (apigen.PreviewSiteResponseObject, error) {
	site, err := s.site(ctx, in.SiteID, false)
	if err != nil {
		return nil, err
	}
	c := in.Body.Config
	if err := normalize(&c); err != nil {
		return nil, err
	}
	want, err := siteconf.BuildWith(ctx, s.Store.Queries, s.Box, site, c)
	if err != nil {
		return nil, configError(err)
	}
	res, err := s.Agent.SitePreview(ctx, ops.SitePreviewIn{Site: want})
	if err != nil {
		return nil, err
	}
	current := map[string]string{}
	for _, f := range res.Current {
		current[f.Path] = f.Content
	}
	out := apigen.PreviewSite200JSONResponse{Files: []apigen.ConfigDiff{}}
	for _, f := range res.Files {
		out.Files = append(out.Files, apigen.ConfigDiff{Path: f.Path, Current: current[f.Path], Next: f.Content})
		delete(current, f.Path)
	}
	for path, content := range current {
		out.Files = append(out.Files, apigen.ConfigDiff{Path: path, Current: content})
	}
	return out, nil
}

// siteJob enqueues simple work on an existing site.
func (s *Server) siteJob(ctx context.Context, id int64, trashed bool, kind, title string, args any) (apigen.JobRef, error) {
	site, err := s.site(ctx, id, true)
	if err != nil {
		return apigen.JobRef{}, err
	}
	if (site.State == "trashed") != trashed {
		return apigen.JobRef{}, problem(http.StatusConflict, "conflict", "This doesn't fit the current state of the site.")
	}
	if args == nil {
		args = jobs.SiteArgs{SiteID: id}
	}
	return s.enqueue(ctx, jobs.Spec{Kind: kind, Title: title + " " + site.Name, Lock: jobs.SiteLock(id), SiteID: &id, Args: args})
}

func (s *Server) TrashSite(ctx context.Context, in apigen.TrashSiteRequestObject) (apigen.TrashSiteResponseObject, error) {
	if err := refuseAppSite(ctx, s.Store.Queries, in.SiteID); err != nil {
		return nil, err
	}
	if who(ctx).Customer != nil {
		site, err := s.site(ctx, in.SiteID, false)
		if err != nil {
			return nil, err
		}
		if site.State == "suspended" { // a week later nothing would be left of it
			return nil, problem(http.StatusConflict, "conflict", "An administrator suspended this site. Ask them.")
		}
	}
	ref, err := s.siteJob(ctx, in.SiteID, false, "site.trash", "Move to trash:", nil)
	return apigen.TrashSite202JSONResponse(ref), err
}

func (s *Server) RestoreSite(ctx context.Context, in apigen.RestoreSiteRequestObject) (apigen.RestoreSiteResponseObject, error) {
	ref, err := s.siteJob(ctx, in.SiteID, true, "site.restore", "Restore", nil)
	return apigen.RestoreSite202JSONResponse(ref), err
}

func (s *Server) PurgeSite(ctx context.Context, in apigen.PurgeSiteRequestObject) (apigen.PurgeSiteResponseObject, error) {
	if err := refuseAppSite(ctx, s.Store.Queries, in.SiteID); err != nil {
		return nil, err
	}
	ref, err := s.siteJob(ctx, in.SiteID, true, "site.purge", "Delete for good:", nil)
	return apigen.PurgeSite202JSONResponse(ref), err
}

// SuspendSite also takes a site in the trash: it then comes back suspended. ResumeSite takes that back.
func (s *Server) SuspendSite(ctx context.Context, in apigen.SuspendSiteRequestObject) (apigen.SuspendSiteResponseObject, error) {
	ref, err := s.enqueueTx(ctx, func(q *db.Queries) (int64, error) {
		site, err := q.GetSite(ctx, in.SiteID)
		if err != nil {
			return 0, notFoundOr(err)
		}
		return s.suspend(ctx, q, site)
	})
	return apigen.SuspendSite202JSONResponse(ref), err
}

func (s *Server) ResumeSite(ctx context.Context, in apigen.ResumeSiteRequestObject) (apigen.ResumeSiteResponseObject, error) {
	site, err := s.site(ctx, in.SiteID, true)
	if err != nil {
		return nil, err
	}
	ref, err := s.enqueue(ctx, resumeSpec(site))
	return apigen.ResumeSite202JSONResponse(ref), err
}

func resumeSpec(site db.Site) jobs.Spec {
	return jobs.Spec{Kind: "site.resume", Title: "Resume " + site.Name, Lock: jobs.SiteLock(site.ID), SiteID: &site.ID, Args: jobs.SiteArgs{SiteID: site.ID}}
}

func (s *Server) RestartSite(ctx context.Context, in apigen.RestartSiteRequestObject) (apigen.RestartSiteResponseObject, error) {
	ref, err := s.siteJob(ctx, in.SiteID, false, "site.restart", "Restart", nil)
	return apigen.RestartSite202JSONResponse(ref), err
}

func (s *Server) ScanSite(ctx context.Context, in apigen.ScanSiteRequestObject) (apigen.ScanSiteResponseObject, error) {
	ref, err := s.siteJob(ctx, in.SiteID, false, "site.scan", "Scan", nil)
	return apigen.ScanSite202JSONResponse(ref), err
}
