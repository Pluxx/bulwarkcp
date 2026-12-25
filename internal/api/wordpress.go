package api

import (
	"context"
	"net/http"
	"strings"

	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/siteconf"
	"bulwarkcp/internal/store/db"
)

// wordPressSetup checks what a person entered. field is the prefix of the names in errors.
func wordPressSetup(field string, in apigen.WordPressSetup) (jobs.WordPress, error) {
	in.Title, in.AdminEmail = strings.TrimSpace(in.Title), strings.TrimSpace(in.AdminEmail)
	for _, check := range []struct {
		name string
		err  error
	}{
		{"title", validate.SiteTitle(in.Title)},
		{"admin_user", validate.WordPressUser(in.AdminUser)},
		{"admin_email", validate.Email(in.AdminEmail)},
		{"admin_password", validate.WordPressPassword(in.AdminPassword)},
	} {
		if check.err != nil {
			return jobs.WordPress{}, badInput(field+check.name, "%s", sentence(check.err))
		}
	}
	return jobs.WordPress{Title: in.Title, User: in.AdminUser, Email: in.AdminEmail, Password: in.AdminPassword}, nil
}

// wordPressSite refuses configs that WordPress cannot be installed with.
func wordPressSite(c apigen.SiteConfig) error {
	if c.Kind != "php" {
		return badInput("kind", "WordPress needs a PHP site.")
	}
	if deref(c.Php.WorkerScript) != "" {
		return badInput("php.worker_script", "WordPress can't run as a FrankenPHP worker. Clear the worker script first.")
	}
	if first, _, _ := strings.Cut(c.Docroot, "/"); first == "current" {
		return badInput("docroot", "The folder current belongs to deploys from Git. Choose another public folder for WordPress.")
	}
	for _, name := range c.Domains {
		if !strings.HasPrefix(name, "*") {
			return nil
		}
	}
	return badInput("domains", "WordPress needs a domain without *.")
}

// noUploadedPHP: a plugin that lets a PHP file through must not become a way to run it.
const noUploadedPHP = `# PHP never runs from the folder with uploads.
location ~* "^/wp-content/uploads/.*\.php(?:/|$)" {
    return 404;
}
`

func configureWordPress(c *apigen.SiteConfig) {
	c.FrontController = true // for readable addresses
	if !strings.Contains(c.Snippet, noUploadedPHP) {
		c.Snippet = noUploadedPHP + c.Snippet
	}
}

// newWordPress checks the part of a new site that belongs to WordPress. It returns nil for other sites.
func (s *Server) newWordPress(ctx context.Context, in *apigen.SiteCreate, c *apigen.SiteConfig) (*jobs.WordPress, error) {
	if deref(in.App) != "wordpress" {
		if in.Wordpress != nil {
			return nil, badInput("app", "Set app to wordpress to install it.")
		}
		return nil, nil
	}
	if err := wordPressSite(*c); err != nil {
		return nil, err
	}
	if c.LockCode || len(c.WritablePaths) > 0 {
		return nil, badInput("lock_code", "The code can be locked once WordPress is installed. Its uploads then need wp-content/uploads as a writable folder.")
	}
	if err := s.wantsMariaDB(ctx, "WordPress", deref(in.Database)); err != nil {
		return nil, err
	}
	if in.Wordpress == nil {
		return nil, badInput("wordpress", "Enter the title and the administrator of the new WordPress.")
	}
	setup, err := wordPressSetup("wordpress.", *in.Wordpress)
	if err != nil {
		return nil, err
	}
	if err := s.engineInstalled(ctx, "mariadb"); err != nil {
		return nil, err
	}
	configureWordPress(c)
	return &setup, nil
}

func (s *Server) wantsMariaDB(ctx context.Context, app string, chosen apigen.SiteCreateDatabase) error {
	if chosen != "mariadb" {
		return badInput("database", "%s needs a MariaDB database.", app)
	}
	return s.databasesOn(ctx, app)
}

func (s *Server) databasesOn(ctx context.Context, app string) error {
	if !features.Enabled(ctx, s.Store, "databases") {
		return badInput("database", "%s needs a database, but databases are switched off. An owner can switch them on under Settings, Features.", app)
	}
	return nil
}

// appSite loads a site whose own code may run.
func (s *Server) appSite(ctx context.Context, id int64) (db.Site, error) {
	site, err := s.site(ctx, id, false)
	if err == nil && site.State == "suspended" {
		err = problem(http.StatusConflict, "conflict", "The site is suspended. Bring it back online first.")
	}
	return site, err
}

func (s *Server) InstallWordPress(ctx context.Context, in apigen.InstallWordPressRequestObject) (apigen.InstallWordPressResponseObject, error) {
	site, err := s.appSite(ctx, in.SiteID)
	if err != nil {
		return nil, err
	}
	c, err := siteconf.Parse(site)
	if err != nil {
		return nil, err
	}
	if err := wordPressSite(c); err != nil {
		return nil, problem(http.StatusConflict, "conflict", "%s", err)
	}
	setup, err := wordPressSetup("", *in.Body)
	if err != nil {
		return nil, err
	}
	if err := s.engineInstalled(ctx, "mariadb"); err != nil {
		return nil, err
	}
	configureWordPress(&c)
	ref, err := s.withSite(ctx, site.ID, func(q *db.Queries, now db.Site) (int64, error) {
		if now.Config != site.Config || now.State != site.State {
			return 0, problem(http.StatusConflict, "conflict", "The site was changed at the same time. Try again.")
		}
		if _, err := siteconf.BuildWith(ctx, q, s.Box, site, c); err != nil {
			return 0, configError(err)
		}
		if err := q.SetSiteConfig(ctx, db.SetSiteConfigParams{Config: toJSON(c), ID: site.ID}); err != nil {
			return 0, err
		}
		return s.enqueueIn(ctx, q, jobs.Spec{
			Kind: "site.wordpress", Title: "Install WordPress on " + site.Name, Lock: jobs.SiteLock(site.ID), SiteID: &site.ID,
			Args: jobs.WordPressArgs{SiteID: site.ID, WordPress: setup, Previous: site.Config, Applied: toJSON(c)},
		})
	})
	return apigen.InstallWordPress202JSONResponse(ref), err
}
