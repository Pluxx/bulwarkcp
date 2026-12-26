package api

import (
	"cmp"
	"context"
	"crypto/rand"
	"net/http"
	"slices"
	"strings"

	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/apps"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/siteconf"
	"bulwarkcp/internal/store/db"
)

// appSetup checks what a person entered. field is the prefix of the names in errors.
func appSetup(field string, app apps.App, in apigen.AppSetup) (jobs.AppSetup, error) {
	out := jobs.AppSetup{App: app.ID, Webapp: app.ID == "symfony" && deref(in.Webapp)}
	if !app.Admin {
		return out, nil
	}
	out.Title, out.User = strings.TrimSpace(deref(in.Title)), deref(in.AdminUser)
	out.Email, out.Password = strings.TrimSpace(deref(in.AdminEmail)), deref(in.AdminPassword)
	for _, check := range []struct {
		name string
		err  error
	}{
		{"title", validate.SiteTitle(out.Title)},
		{"admin_user", validate.WordPressUser(out.User)},
		{"admin_email", validate.Email(out.Email)},
		{"admin_password", validate.WordPressPassword(out.Password)},
	} {
		if check.err != nil {
			return out, badInput(field+check.name, "%s", sentence(check.err))
		}
	}
	if name, err := apps.CheckAdmin(app.ID, out.User, out.Password); err != nil {
		return out, badInput(field+name, "%s", sentence(err))
	}
	return out, nil
}

// configureApp refuses sites that the app cannot run on, and sets the options that it needs. The person can change them later.
func configureApp(app apps.App, c *apigen.SiteConfig) error {
	if c.Kind != apigen.SiteConfigKind(app.Kind) {
		return badInput("kind", "%s needs a %s site.", app.Name, map[string]string{"php": "PHP", "static": "static"}[app.Kind])
	}
	if deref(c.Php.WorkerScript) != "" {
		return badInput("php.worker_script", "%s can't be set up as a FrankenPHP worker. Clear the worker script first.", app.Name)
	}
	if app.Kind == "php" {
		if _, err := apps.Constraint(app.ID, c.PhpVersion); err != nil {
			return badInput("php_version", "%s", sentence(err))
		}
	}
	c.Docroot, c.FrontController = app.Docroot, app.Kind == "php"
	c.LockCode, c.WritablePaths = app.Writable != nil, append([]string{}, app.Writable...)
	c.Php.MaxExecutionS = max(c.Php.MaxExecutionS, app.MaxExecutionS)
	siteconf.LimitLogins(c, app.Logins)
	if !strings.Contains(c.Snippet, app.Snippet) {
		c.Snippet = app.Snippet + c.Snippet
	}
	return nil
}

// newApp checks the part of a new site that belongs to its app. It returns nil for WordPress and for sites without one.
func (s *Server) newApp(ctx context.Context, in *apigen.SiteCreate, c *apigen.SiteConfig) (*jobs.AppSetup, error) {
	id := string(deref(in.App))
	if id == "" || id == "wordpress" {
		if in.Setup != nil {
			return nil, badInput("app", "Choose the app that setup belongs to.")
		}
		return nil, nil
	}
	app, ok := apps.Find(id)
	if !ok {
		return nil, badInput("app", "This app is not known.")
	}
	if err := configureApp(app, c); err != nil {
		return nil, err
	}
	setup, err := appSetup("setup.", app, deref(in.Setup))
	if err != nil {
		return nil, err
	}
	if app.Admin {
		if err := cmp.Or(s.wantsMariaDB(ctx, app.Name, deref(in.Database)), s.engineInstalled(ctx, "mariadb")); err != nil {
			return nil, err
		}
	}
	return &setup, nil
}

// addAppEnv keeps variables that exist, because a new secret would sign everybody out.
func (s *Server) addAppEnv(ctx context.Context, q *db.Queries, siteID int64, setup *jobs.AppSetup) error {
	if setup == nil {
		return nil
	}
	env := map[string]map[string]string{
		"symfony": {"APP_ENV": "prod", "APP_SECRET": rand.Text() + rand.Text()},
		"astro":   {"ASTRO_TELEMETRY_DISABLED": "1"},
	}[setup.App]
	rows, err := q.ListEnv(ctx, siteID)
	if err != nil {
		return err
	}
	for name, value := range env {
		if slices.ContainsFunc(rows, func(e db.SiteEnv) bool { return e.Name == name }) {
			continue
		}
		if err := q.SetEnv(ctx, db.SetEnvParams{SiteID: siteID, Name: name, ValueEnc: s.Box.Seal(siteconf.EnvLabel(siteID, name), []byte(value))}); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) InstallApp(ctx context.Context, in apigen.InstallAppRequestObject) (apigen.InstallAppResponseObject, error) {
	site, err := s.appSite(ctx, in.SiteID)
	if err != nil {
		return nil, err
	}
	app, ok := apps.Find(string(in.Body.App))
	if !ok {
		return nil, badInput("app", "This app is not known.")
	}
	c, err := siteconf.Parse(site)
	if err != nil {
		return nil, err
	}
	if first, _, _ := strings.Cut(c.Docroot, "/"); first == "current" {
		return nil, problem(http.StatusConflict, "conflict", "The code of this site comes from Git.")
	}
	if err := configureApp(app, &c); err != nil {
		return nil, problem(http.StatusConflict, "conflict", "%s", err)
	}
	setup, err := appSetup("setup.", app, in.Body.Setup)
	if err != nil {
		return nil, err
	}
	if app.Admin {
		if err := cmp.Or(s.databasesOn(ctx, app.Name), s.engineInstalled(ctx, "mariadb")); err != nil {
			return nil, err
		}
	}
	ref, err := s.withSite(ctx, site.ID, func(q *db.Queries, now db.Site) (int64, error) {
		if now.Config != site.Config || now.State != site.State {
			return 0, problem(http.StatusConflict, "conflict", "The site was changed at the same time. Try again.")
		}
		if err := s.addAppEnv(ctx, q, site.ID, &setup); err != nil {
			return 0, err
		}
		if _, err := siteconf.BuildWith(ctx, q, s.Box, site, c); err != nil {
			return 0, configError(err)
		}
		if err := jobs.StoreSiteConfig(ctx, q, s.Box, site.ID, toJSON(c)); err != nil {
			return 0, err
		}
		return s.enqueueIn(ctx, q, jobs.Spec{
			Kind: "site.app", Title: "Install " + app.Name + " on " + site.Name, Lock: jobs.SiteLock(site.ID), SiteID: &site.ID,
			Args: jobs.AppArgs{SiteID: site.ID, Setup: setup, Previous: site.Config, Applied: toJSON(c)},
		})
	})
	return apigen.InstallApp202JSONResponse(ref), err
}
