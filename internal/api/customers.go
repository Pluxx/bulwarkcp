package api

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"golang.org/x/net/publicsuffix"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/siteconf"
	"bulwarkcp/internal/store/db"
)

// openTo: a customer reaches only what is marked for them, in a browser. New operations are closed to them by default.
func (p Permission) openTo(who *auth.Principal) bool {
	if who.Customer != nil {
		return p.Customer && who.Token == nil
	}
	return who.Role().Has(p.Role)
}

// grows lists what a customer without free storage can't do. Changing and deleting files stays possible, and so do the
// planned backups: their number is limited by the plan.
var grows = map[string]bool{
	"CreateSite": true, "CreateDatabase": true, "InstallApp": true, "InstallWordPress": true, "DeploySite": true,
	"UploadFile": true, "ExtractFile": true, "ArchiveFiles": true, "DumpDatabase": true, "ImportDatabase": true, "RunBackup": true, "RestoreBackup": true,
}

func errLimit(format string, args ...any) error {
	return problem(http.StatusForbidden, "customer_limit", format+" Ask your administrator for more.", args...)
}

// hasStorage looks at the last measurement, which is at most a day old.
func (s *Server) hasStorage(ctx context.Context, c *db.Customer, more int64) error {
	return storageFor(ctx, s.Store.Queries, c, more)
}

func storageFor(ctx context.Context, q *db.Queries, c *db.Customer, more int64) error {
	if c.DiskMb == 0 {
		return nil
	}
	used, err := q.CustomerUsage(ctx, c.UserID)
	if err == nil && (used.LiveBytes+used.BackupBytes >= c.DiskMb<<20 || used.LiveBytes+used.BackupBytes+more > c.DiskMb<<20) {
		err = errLimit("The storage is full: %.1f GB for files, databases and backups.", float64(c.DiskMb)/1024)
	}
	return err
}

func roomForDatabase(ctx context.Context, q *db.Queries, c db.Customer) error {
	err := jobs.RoomForDatabase(ctx, q, &c.UserID)
	if errors.Is(err, jobs.ErrDatabaseLimit) {
		err = errLimit("The limit of %d databases is reached.", c.MaxDatabases)
	}
	return err
}

const (
	customerRequests     = 600 // a minute
	customerJobs         = 20  // waiting at the same time
	customerCertificates = 20  // a day; the certificate authority limits the whole server
)

// customerMayQueue keeps one customer from filling the queue, or using up what the certificate authority allows everybody.
func customerMayQueue(ctx context.Context, q *db.Queries, c db.Customer, kind string) error {
	waiting, err := q.CountQueuedJobsOfUser(ctx, &c.UserID)
	if err != nil {
		return err
	}
	if waiting >= customerJobs {
		return problem(http.StatusTooManyRequests, "too_many", "Too many of your jobs are waiting. Try again when some are done.")
	}
	if kind != "certificate.issue" {
		return nil
	}
	today, err := q.CountJobsOfUserSince(ctx, db.CountJobsOfUserSinceParams{UserID: &c.UserID, Kind: kind, CreatedAt: time.Now().AddDate(0, 0, -1).Unix()})
	if err == nil && today >= customerCertificates {
		err = problem(http.StatusTooManyRequests, "too_many", "You requested many certificates today. Try again tomorrow.")
	}
	return err
}

// hideFromCustomer replaces failures inside the server, whose text can name programs, paths and the backup storage.
func hideFromCustomer(ctx context.Context, s *Server, err error) error {
	if who(ctx) == nil || who(ctx).Customer == nil {
		return err
	}
	switch code := ops.ErrorCode(err); code {
	case "", "invalid", "not_found", "conflict":
		return err
	default:
		s.Log.Error("request of a customer", "error", err)
		return problem(http.StatusBadGateway, code, "Something went wrong on the server. Ask your administrator.")
	}
}

// jobFor hides from customers who else works on the server, and where backups go.
func (s *Server) jobFor(ctx context.Context, j db.Job) apigen.Job {
	out := s.jobOut(j)
	p := who(ctx)
	if p == nil || p.Customer == nil {
		return out
	}
	if j.Actor != "system" && (j.UserID == nil || *j.UserID != p.User.ID) {
		out.Actor = "Administrator"
	}
	if out.Error != "" && strings.HasPrefix(j.Kind, "backup.") {
		out.Error = "The backup job failed. Ask your administrator."
	}
	return out
}

// giveSite makes a new site the customer's own, within the transaction that creates it.
func giveSite(ctx context.Context, q *db.Queries, c db.Customer, siteID int64, withDatabase bool) error {
	used, err := q.CustomerUsage(ctx, c.UserID)
	if err != nil {
		return err
	}
	if used.Sites >= c.MaxSites {
		return errLimit("The limit of %d sites is reached. Sites in the trash count too.", c.MaxSites)
	}
	if withDatabase {
		if err := roomForDatabase(ctx, q, c); err != nil {
			return err
		}
	}
	site, err := q.GetSite(ctx, siteID)
	if err != nil {
		return err
	}
	if n, err := q.IsRetiredName(ctx, site.Name); err != nil {
		return err
	} else if n > 0 {
		return badInput("name", "A deleted site had this name. Choose another one.")
	}
	return q.AddGrant(ctx, db.AddGrantParams{UserID: c.UserID, SiteID: siteID})
}

// newCustomerConfig sets what the owner decided for all sites of the customer, and refuses the rest that isn't theirs to choose.
func newCustomerConfig(ctx context.Context, customer db.Customer, c *apigen.SiteConfig) error {
	none := siteconf.Default()
	c.Limits = customerLimits(customer)
	c.Command, c.Port = none.Command, none.Port
	return checkCustomerConfig(ctx, none, *c)
}

func customerLimits(c db.Customer) apigen.Limits {
	limits := siteconf.Default().Limits
	limits.MemoryMb, limits.CPUPercent = int(c.MemoryMb), int(c.CpuPercent)
	return limits
}

// checkCustomerConfig keeps customers to websites. What an administrator set up beyond that stays as it is.
func checkCustomerConfig(ctx context.Context, old, next apigen.SiteConfig) error {
	if who(ctx).Customer == nil {
		return nil
	}
	names := slices.Concat(next.Domains, next.RedirectDomains)
	had := slices.Concat(old.Domains, old.RedirectDomains)
	program := next.Kind != "php" && next.Kind != "static"
	wrong := ""
	switch {
	case program && (next.Kind != old.Kind || next.Port != old.Port || !slices.Equal(next.Command, old.Command)):
		wrong = "kind"
	case next.Snippet != old.Snippet:
		wrong = "snippet"
	case siteconf.FrankenPHP(next) && !siteconf.FrankenPHP(old), deref(next.Php.WorkerScript) != deref(old.Php.WorkerScript), deref(next.Php.Workers) != deref(old.Php.Workers):
		wrong = "php.runtime"
	case next.RedisMb != old.RedisMb, next.MemcachedMb != old.MemcachedMb:
		wrong = "limits"
	case slices.ContainsFunc(names, func(name string) bool { return strings.HasPrefix(name, "*.") && !slices.Contains(had, name) }):
		wrong = "domains"
	default:
		return nil
	}
	return badInput(wrong, "Only an administrator can change this.")
}

func (s *Server) customerOut(ctx context.Context, c db.Customer) (apigen.CustomerAccount, error) {
	used, err := s.Store.CustomerUsage(ctx, c.UserID)
	return apigen.CustomerAccount{
		Limits: apigen.CustomerLimits{Sites: int(c.MaxSites), Databases: int(c.MaxDatabases), DiskMb: int(c.DiskMb), MemoryMb: int(c.MemoryMb), CPUPercent: int(c.CpuPercent), Shell: c.Shell != 0},
		Sites:  int(used.Sites), Databases: int(used.Databases), DiskBytes: used.LiveBytes + used.BackupBytes, BackupBytes: used.BackupBytes,
	}, err
}

// systemForCustomer leaves out what tells about the server.
func (s *Server) systemForCustomer(ctx context.Context, info ops.SystemInfoOut, services []ops.ServiceState) (apigen.GetSystemResponseObject, error) {
	addresses, source, err := s.serverAddresses(ctx)
	components := slices.DeleteFunc(componentInfo(info, services), func(c apigen.ComponentInfo) bool { return c.ID != "mariadb" && c.ID != "postgresql" })
	for i := range components {
		components[i] = apigen.ComponentInfo{ID: components[i].ID, Installed: components[i].Installed}
	}
	return apigen.GetSystem200JSONResponse{
		PhpVersions: append([]string{}, info.PHPVersions...), NodeVersions: []string{}, Services: []apigen.Unit{}, Components: components,
		Addresses: &addresses, AddressesSource: &source,
	}, err
}

// limitsIn returns the limits that go with the role, or nil for everybody but customers.
func limitsIn(role auth.Role, in *apigen.CustomerLimits) (*db.Customer, error) {
	switch {
	case role != auth.RoleCustomer && in != nil:
		return nil, badInput("customer", "Only customers have limits.")
	case role != auth.RoleCustomer:
		return nil, nil
	case in == nil:
		return nil, badInput("customer", "Enter the limits of the customer.")
	case in.MemoryMb < 64:
		return nil, badInput("customer.memory_mb", "A site needs at least 64 MB of memory.")
	case in.CPUPercent < 5:
		return nil, badInput("customer.cpu_percent", "A site needs at least 5 percent of a core.")
	}
	return &db.Customer{
		MaxSites: int64(in.Sites), MaxDatabases: int64(in.Databases), DiskMb: int64(in.DiskMb), MemoryMb: int64(in.MemoryMb), CpuPercent: int64(in.CPUPercent), Shell: flag(in.Shell),
	}, nil
}

// saveCustomer stores the limits, or takes them away. It returns the jobs that bring the sites in line.
func (s *Server) saveCustomer(ctx context.Context, q *db.Queries, before db.User, limits *db.Customer, disabled bool) ([]int64, error) {
	old, err := q.GetCustomer(ctx, before.ID)
	was := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if limits == nil {
		return nil, q.DeleteCustomer(ctx, before.ID)
	}
	limits.UserID = before.ID
	if err := q.SetCustomer(ctx, auth.CustomerLimits(*limits)); err != nil {
		return nil, err
	}
	// A customer has no use for tokens, and those of an earlier role must not come back to life later.
	if err := q.DeleteTokensOfUser(ctx, db.DeleteTokensOfUserParams{UserID: before.ID, All: 1}); err != nil {
		return nil, err
	}
	if !was { // sites the person had before keep their limits
		old = *limits
	}
	wasActive := !was || before.Disabled == 0
	ids, err := q.ListGrants(ctx, before.ID)
	if err != nil {
		return nil, err
	}
	var started []int64
	paused := fromJSON[[]int64](old.PausedSites)
	if disabled && wasActive {
		paused = nil
	}
	for _, id := range ids {
		site, err := q.GetSite(ctx, id)
		if err != nil {
			return nil, err
		}
		found, err := s.alignSite(ctx, q, site, customerLimits(old), customerLimits(*limits))
		if err != nil {
			return nil, err
		}
		started = append(started, found...)
		switch {
		case disabled && wasActive && site.State != "suspended" && site.State != "trashed":
			job, err := s.suspend(ctx, q, site)
			if err != nil {
				return nil, err
			}
			started, paused = append(started, job), append(paused, id)
		case !disabled && before.Disabled != 0 && slices.Contains(paused, id) && site.State != "trashed":
			job, err := s.enqueueIn(ctx, q, jobs.Spec{Kind: "site.resume", Title: "Resume " + site.Name, Lock: jobs.SiteLock(site.ID), SiteID: &site.ID, Args: jobs.SiteArgs{SiteID: site.ID}})
			if err != nil {
				return nil, err
			}
			started = append(started, job)
		}
	}
	return started, q.SetPausedSites(ctx, db.SetPausedSitesParams{PausedSites: toJSON(append([]int64{}, paused...)), UserID: before.ID})
}

// alignSite changes only sites that still have the limits of the customer: others were set by an administrator.
func (s *Server) alignSite(ctx context.Context, q *db.Queries, site db.Site, old, next apigen.Limits) ([]int64, error) {
	if site.State == "trashed" {
		return nil, nil
	}
	var started []int64
	c, err := siteconf.Parse(site)
	if err != nil {
		return nil, err
	}
	if old != next && c.Limits == old {
		c.Limits = next
		if _, err := siteconf.BuildWith(ctx, q, s.Box, site, c); err != nil {
			return nil, configError(err)
		}
		id, err := s.enqueueIn(ctx, q, jobs.Spec{Kind: "site.apply", Title: "Change limits of " + site.Name, Lock: jobs.SiteLock(site.ID), SiteID: &site.ID,
			Args: jobs.SiteArgs{SiteID: site.ID, Previous: site.Config}})
		if err != nil {
			return nil, err
		}
		if err := q.SetSiteConfig(ctx, db.SetSiteConfigParams{Config: toJSON(c), ID: site.ID}); err != nil {
			return nil, err
		}
		started = append(started, id)
	}
	return started, nil
}

// suspend takes a site offline ahead of the other work on it, which its people could otherwise use to delay that.
func (s *Server) suspend(ctx context.Context, q *db.Queries, site db.Site) (int64, error) {
	if n, err := q.IsCustomerSite(ctx, site.ID); err != nil {
		return 0, err
	} else if n > 0 {
		if err := q.CancelJobsOfSite(ctx, db.CancelJobsOfSiteParams{Now: time.Now().Unix(), SiteID: &site.ID}); err != nil {
			return 0, err
		}
	}
	return s.enqueueIn(ctx, q, jobs.Spec{Kind: "site.suspend", Title: "Suspend " + site.Name, Lock: jobs.SiteLock(site.ID), SiteID: &site.ID, Args: jobs.SiteArgs{SiteID: site.ID}})
}

// suspendSitesOf is for a customer whose account is deleted: nobody would look after the sites.
func (s *Server) suspendSitesOf(ctx context.Context, q *db.Queries, userID int64) ([]int64, error) {
	if _, err := q.GetCustomer(ctx, userID); errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	ids, err := q.ListGrants(ctx, userID)
	if err != nil {
		return nil, err
	}
	var started []int64
	for _, id := range ids {
		site, err := q.GetSite(ctx, id)
		if err != nil {
			return nil, err
		}
		if site.State == "trashed" || site.State == "suspended" {
			continue
		}
		job, err := s.suspend(ctx, q, site)
		if err != nil {
			return nil, err
		}
		started = append(started, job)
	}
	return started, nil
}

// checkCustomerDomain: a whole ending such as co.uk belongs to nobody, and sites below one registered domain can set cookies
// for each other, so they stay with one customer.
func checkCustomerDomain(name string, others []string) error {
	if suffix, _ := publicsuffix.PublicSuffix(name); suffix == name {
		return badInput("domains", "%s is an ending for domains, not a domain.", name)
	}
	own, err := publicsuffix.EffectiveTLDPlusOne(name)
	if err != nil {
		return badInput("domains", "%s is not a valid domain name.", name)
	}
	for _, other := range others {
		if theirs, err := publicsuffix.EffectiveTLDPlusOne(strings.TrimPrefix(other, "*.")); err == nil && theirs == own {
			return badInput("domains", "%s can't be added by you. Ask your administrator to add it.", name)
		}
	}
	return nil
}
