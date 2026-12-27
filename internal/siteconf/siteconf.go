// Package siteconf turns the stored desired state of a site into the agent's input.
package siteconf

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"bulwarkcp/internal/acme"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/pagecache"
	"bulwarkcp/internal/secrets"
	"bulwarkcp/internal/siterules"
	"bulwarkcp/internal/store/db"
)

// Default is the config of a new site; the wizard and the API fill in the rest.
func Default() apigen.SiteConfig {
	return apigen.SiteConfig{
		Kind: "php", Domains: []string{}, RedirectDomains: []string{}, Docroot: "public", HTTPSRedirect: true,
		Php:     apigen.PhpSettings{MemoryMb: 256, UploadMb: 64, MaxExecutionS: 60, MaxChildren: 5},
		Limits:  apigen.Limits{MemoryMb: 512, CPUPercent: 100, Tasks: 128},
		Command: []string{}, WritablePaths: []string{}, AllowIps: []string{}, DenyIps: []string{}, Redirects: []apigen.Redirect{}, BasicAuthUsers: []string{},
	}
}

func EnvLabel(siteID int64, name string) string { return fmt.Sprintf("env:%d:%s", siteID, name) }

func Parse(site db.Site) (apigen.SiteConfig, error) {
	c := Default()
	err := json.Unmarshal([]byte(site.Config), &c)
	return c, err
}

// FrankenPHP reports whether the config asks for it in place of PHP-FPM.
func FrankenPHP(c apigen.SiteConfig) bool {
	return c.Kind == "php" && c.Php.Runtime != nil && *c.Php.Runtime == apigen.Frankenphp
}

// Build collects config, environment, logins and certificate, and validates the result.
func Build(ctx context.Context, q *db.Queries, box *secrets.Box, site db.Site) (ops.Site, error) {
	c, err := Parse(site)
	if err != nil {
		return ops.Site{}, err
	}
	if site.State == "suspended" { // the server doesn't get these then, and what is refused by now must not keep the site online
		c.Snippet = ""
		c.ProtectedPaths, c.ErrorPages, c.Workers = nil, nil, nil
	}
	return BuildWith(ctx, q, box, site, c)
}

// PageCacheState says whether the page cache of a config is in use, or why not. It is empty without one.
func PageCacheState(site db.Site, c apigen.SiteConfig) string {
	s := ops.Site{Kind: string(c.Kind), Suspended: site.State == "suspended", Maintenance: c.Maintenance, AllowIPs: c.AllowIps, DenyIPs: c.DenyIps, Snippet: c.Snippet, ProtectedPaths: value(c.ProtectedPaths)}
	for _, name := range c.BasicAuthUsers {
		s.BasicAuth = append(s.BasicAuth, ops.BasicAuth{User: name})
	}
	setPerformance(&s, c)
	return pagecache.State(s)
}

func setPerformance(s *ops.Site, c apigen.SiteConfig) {
	if c.Performance != nil && *c.Performance != apigen.SaveMemory {
		s.Performance = string(*c.Performance)
	}
	if p := c.PageCache; p != nil && p.Enabled {
		s.PageCacheSeconds, s.PageCacheMB, s.PageCacheExclude = p.Seconds, p.DiskMb, p.Exclude
	}
}

// value is what an optional setting holds, or its zero value.
func value[T any](p *T) (v T) {
	if p != nil {
		v = *p
	}
	return v
}

// BuildWith uses c in place of the stored config, for previews.
func BuildWith(ctx context.Context, q *db.Queries, box *secrets.Box, site db.Site, c apigen.SiteConfig) (ops.Site, error) {
	if c.PageCache != nil && c.PageCache.Enabled && c.PageCache.Seconds < 1 {
		return ops.Site{}, &FieldError{"page_cache.seconds", errors.New("keep pages for at least one second")}
	}
	php := ops.PHPSettings{MemoryMB: c.Php.MemoryMb, UploadMB: c.Php.UploadMb, MaxExecutionS: c.Php.MaxExecutionS, MaxChildren: c.Php.MaxChildren, DisplayErrors: c.Php.DisplayErrors}
	php.Runtime, php.WorkerScript, php.Workers = string(value(c.Php.Runtime)), value(c.Php.WorkerScript), value(c.Php.Workers)
	php.Timezone, php.MaxInputVars, php.SessionMinutes = value(c.Php.Timezone), value(c.Php.MaxInputVars), value(c.Php.SessionMinutes)
	if c.Php.Opcache != nil && !*c.Php.Opcache {
		php.Opcache = "off"
	}
	s := ops.Site{
		Name: site.Name, Kind: string(c.Kind), Domains: c.Domains, RedirectDomains: c.RedirectDomains, Docroot: c.Docroot, PHPVersion: c.PhpVersion,
		PHP:             php,
		FrontController: c.FrontController, Command: c.Command, Port: c.Port,
		Limits:        ops.Limits{MemoryMB: c.Limits.MemoryMb, CPUPercent: c.Limits.CPUPercent, Tasks: c.Limits.Tasks},
		HTTPSRedirect: c.HTTPSRedirect, HSTS: c.Hsts, Maintenance: c.Maintenance, Suspended: site.State == "suspended", LockCode: c.LockCode, WritablePaths: c.WritablePaths,
		AllowIPs: c.AllowIps, DenyIPs: c.DenyIps, RateLimitRPS: c.RateLimitRps, HotlinkProtection: c.HotlinkProtection, Snippet: c.Snippet,
		LoginLimit: value(c.LoginLimit), LoginPaths: value(c.LoginPaths), PHPPerVisitor: value(c.PhpPerVisitor),
		MemcachedMB: c.MemcachedMb, RedisMB: c.RedisMb, Mail: value(c.Mail), ProtectedPaths: value(c.ProtectedPaths),
	}
	if c.Kind == "proxy" || c.Kind == "app" {
		s.UploadMB, s.Streaming = value(c.UploadMb), value(c.Streaming)
	}
	if err := followApp(ctx, q, site.ID, &s); err != nil {
		return s, err
	}
	for _, p := range value(c.ErrorPages) {
		s.ErrorPages = append(s.ErrorPages, ops.ErrorPage{Code: int(p.Code), Path: p.Path})
	}
	for _, w := range value(c.Workers) {
		s.Workers = append(s.Workers, ops.Worker{Name: w.Name, Command: w.Command, Count: w.Count, MemoryMB: w.MemoryMb, MaxHours: value(w.MaxHours)})
	}
	var err error
	if s.MailDomains, err = MailDomains(ctx, q, site, c, time.Now()); err != nil {
		return s, err
	}
	setPerformance(&s, c)
	if site.ParentID != nil { // a staging copy is never indexed, whatever its snippet says
		s.Snippet = "add_header X-Robots-Tag \"noindex, nofollow\" always;\n" + s.Snippet
	}
	for _, r := range c.Redirects {
		s.Redirects = append(s.Redirects, ops.Redirect{From: r.From, To: r.To, Code: r.Code})
	}
	env, err := q.ListEnv(ctx, site.ID)
	if err != nil {
		return s, err
	}
	for _, e := range env {
		v, err := box.Open(EnvLabel(site.ID, e.Name), e.ValueEnc)
		if err != nil {
			return s, err
		}
		s.Env = append(s.Env, ops.Env{Name: e.Name, Value: string(v)})
	}
	logins, err := q.ListSiteLogins(ctx, site.ID)
	if err != nil {
		return s, err
	}
	for _, l := range logins {
		s.BasicAuth = append(s.BasicAuth, ops.BasicAuth{User: l.Username, Hash: l.Hash})
	}
	if site.CertificateID != nil {
		cert, err := q.GetCertificate(ctx, *site.CertificateID)
		if err != nil {
			return s, err
		}
		if cert.NotAfter > 0 { // issued at least once
			s.Certificate = cert.Name
		}
	}
	if s.Certificate == "" { // redirecting to HTTPS without a certificate would lock visitors out
		s.HTTPSRedirect, s.HSTS = false, false
	}
	return s, check(s)
}

// followApp points the site of an app in containers at the port of the release that runs. Without one, visitors see the maintenance page.
func followApp(ctx context.Context, q *db.Queries, siteID int64, s *ops.Site) error {
	if s.Kind != "proxy" {
		return nil
	}
	app, err := q.GetApp(ctx, siteID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("load the app of the site: %w", err)
	}
	stack, err := q.GetStack(ctx, app.StackID)
	if err != nil {
		return fmt.Errorf("load the stack of the app: %w", err)
	}
	var ports []struct {
		Port int `json:"port"`
	}
	if err := json.Unmarshal([]byte(stack.Ports), &ports); err != nil || int(app.Slot) >= len(ports) {
		return errors.Join(fmt.Errorf("the stored ports of the app %s can't be used", stack.Name), err)
	}
	s.Port = ports[app.Slot].Port
	s.Maintenance = s.Maintenance || app.Release == 0 || stack.State != "active"
	return nil
}

// trusted is a variable for the tests, which have no certificate of a public authority.
var trusted = acme.Trusted

// MailDomains lists the names that a site may send as. Whoever is restricted to sites can add any name to them that nobody else has, so
// there they only count with a certificate of a public authority, which has checked that they lead here.
func MailDomains(ctx context.Context, q *db.Queries, site db.Site, c apigen.SiteConfig, now time.Time) ([]string, error) {
	if !value(c.Mail) {
		return nil, nil
	}
	names := slices.Concat(c.Domains, c.RedirectDomains)
	editors, err := q.CountRestrictedEditors(ctx, site.ID)
	if err != nil || editors == 0 {
		return names, err
	}
	if site.CertificateID == nil {
		return nil, nil
	}
	cert, err := q.GetCertificate(ctx, *site.CertificateID)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(names, func(name string) bool { return !trusted(cert.ChainPem, name, now) }), nil
}

// FieldError is a config the server would refuse. Field names the input as the API's schema does, such as "limits.memory_mb".
type FieldError struct {
	Field string
	Err   error
}

func (e *FieldError) Error() string { return e.Err.Error() }
func (e *FieldError) Unwrap() error { return e.Err }

func check(s ops.Site) error {
	switch {
	case s.Kind == "php" && s.PHPVersion == "":
		return &FieldError{"php_version", errors.New("choose a PHP version")}
	case s.Kind == "app" && len(s.Command) == 0:
		return &FieldError{"command", errors.New("an app needs a start command")}
	case s.Kind == "app" && s.Port < 1024:
		return &FieldError{"port", errors.New("an app needs a port from 1024")}
	case s.Kind == "proxy" && s.Port < 1024:
		return &FieldError{"port", errors.New("a proxy needs a target port from 1024")}
	}
	if s.LoginLimit > 0 && len(s.LoginPaths) == 0 {
		return &FieldError{"login_paths", errors.New("enter at least one path where people sign in")}
	}
	if err := validate.EscapedPaths(s.LoginPaths); err != nil {
		return &FieldError{"login_paths", err}
	}
	if err := s.Validate(); err != nil {
		return &FieldError{fieldOf(s, err), err}
	}
	if err := siterules.Check(s); err != nil {
		return &FieldError{fieldOf(s, err), err}
	}
	if err := pagecache.Check(s); err != nil {
		return &FieldError{fieldOf(s, err), err}
	}
	if s.Kind != "php" {
		return nil
	}
	if err := validate.PHPWorkers(s.PHP.Runtime, s.PHP.WorkerScript, s.PHP.Workers, s.PHP.MaxChildren); err != nil {
		field, _, _ := strings.Cut(err.Error(), ": ")
		return &FieldError{"php." + field, err}
	}
	return nil
}

// fieldOf reads the field from the agent's "field: reason" errors, which name nested fields one after another.
func fieldOf(s ops.Site, err error) string {
	field, rest, _ := strings.Cut(err.Error(), ": ")
	switch field {
	case "page_cache_seconds", "page_cache_exclude":
		return "page_cache." + strings.TrimPrefix(field, "page_cache_")
	case "page_cache_mb":
		return "page_cache.disk_mb"
	case "php", "limits":
		nested, _, _ := strings.Cut(rest, ": ")
		return field + "." + nested
	case "redirects":
		return fieldIn(field, s.Redirects)
	case "error_pages":
		return fieldIn(field, s.ErrorPages)
	case "workers":
		return fieldIn(field, s.Workers)
	}
	return field
}

// fieldIn finds the wrong entry of a list, which the agent's error does not name.
func fieldIn[T interface{ Validate() error }](field string, list []T) string {
	for i, entry := range list {
		if err := entry.Validate(); err != nil {
			nested, _, _ := strings.Cut(err.Error(), ": ")
			return fmt.Sprintf("%s.%d.%s", field, i, nested)
		}
	}
	return field
}
