package api

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/siteconf"
	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
)

// The ports of apps on 127.0.0.1 start above those that people like to choose themselves.
const firstAppPort = 20000

var (
	errAppBusy       = &Problem{Status: http.StatusConflict, Code: "busy", Message: "A task of this app is still running. Wait for it to finish."}
	errAppNotStarted = &Problem{Status: http.StatusConflict, Code: "not_started", Message: "This app has no release yet. Update it first."}
)

// app loads an app; access to its site was checked by authorize.
func (s *Server) app(ctx context.Context, q *db.Queries, siteID int64) (db.Site, db.App, error) {
	site, err := q.GetSite(ctx, siteID)
	if err != nil {
		return site, db.App{}, notFoundOr(err)
	}
	app, err := q.GetApp(ctx, siteID)
	return site, app, notFoundOr(err)
}

// idleApp is an app that may change now: its site is online, and no job waits for it or works on it. An administrator's wish ends jobs of the
// given kinds, or whoever can send pushes could keep an app busy for good.
func (s *Server) idleApp(ctx context.Context, q *db.Queries, siteID int64, ends ...string) (db.Site, db.App, error) {
	site, app, err := s.app(ctx, q, siteID)
	if err != nil {
		return site, app, err
	}
	if err := readyForJob(ctx, q, site); err != nil {
		return site, app, err
	}
	if !unrestricted(ctx) {
		ends = nil
	}
	n, err := jobs.CancelAppJobs(ctx, q, app, ends...)
	if err == nil && n > 0 {
		err = errAppBusy
	}
	return site, app, err
}

func readyForJob(ctx context.Context, q *db.Queries, site db.Site) error {
	switch {
	case site.State == "trashed":
		return errNotFound
	case isSuspended(site):
		return errSuspended
	}
	return dockerSteady(ctx, q)
}

// appProblem puts what the rules for apps refuse at its field.
func appProblem(err error) error {
	if wrong, ok := errors.AsType[*jobs.AppFieldError](err); ok {
		return badInput(wrong.Field, "%s", sentence(wrong.Err))
	}
	return err
}

// cleanApp drops what doesn't belong to the source, and fills missing lists.
func cleanApp(c *apigen.AppConfig) error {
	if !c.Source.Valid() {
		return badInput("config.source", "Choose an image or a Git repository.")
	}
	if c.Source == apigen.AppConfigSourceGit {
		c.Image, c.RegistryUser = "", ""
	} else {
		c.Folder, c.Dockerfile, c.Package = "", "", ""
	}
	for _, list := range []*[]string{&c.Commands.Start, &c.Commands.Migrate, &c.Commands.Backup, &c.Commands.Restore} {
		*list = append([]string{}, *list...)
	}
	c.Volumes = append([]apigen.AppVolume{}, c.Volumes...)
	return nil
}

// registryPassword keeps the stored one only for the registry and the user that it was entered for: anybody else must not get it.
func registryPassword(given *string, stored string, old *apigen.AppConfig, next apigen.AppConfig) (string, error) {
	password := deref(given)
	switch {
	case next.RegistryUser == "" && password != "":
		return "", badInput("config.registry_user", "Enter the user of the registry, too.")
	case next.RegistryUser == "":
		return "", nil
	case password != "":
		if err := validate.Secret(password); err != nil {
			return "", badInput("registry_password", "%s", sentence(err))
		}
		return password, nil
	case given != nil || stored == "":
		return "", badInput("registry_password", "Enter the password of the registry.")
	case !jobs.SameRegistry(*old, next):
		return "", badInput("registry_password", "Enter the password again, because the registry or its user is another one now.")
	}
	return stored, nil
}

type newApp struct {
	name        string
	site        apigen.SiteConfig
	certificate bool
	wanted      jobs.AppWanted
	git         *db.SaveGitDeployParams
}

func checkNewApp(in apigen.AppCreate) (app newApp, err error) {
	app.name, app.certificate, app.wanted.Config = in.Name, in.Certificate, in.Config
	if err := errors.Join(validate.SiteName(in.Name), validate.StackName(in.Name)); err != nil {
		return app, badInput("name", "%s", sentence(cmp.Or(validate.SiteName(in.Name), validate.StackName(in.Name))))
	}
	app.site = siteconf.Default()
	app.site.Kind, app.site.Domains, app.site.PhpVersion = "proxy", in.Domains, ""
	if err := normalize(&app.site); err != nil {
		return app, err
	}
	if err := checkNewCertificate(in.Certificate, app.site); err != nil {
		return app, err
	}
	if err := cleanApp(&app.wanted.Config); err != nil {
		return app, err
	}
	if app.wanted.Registry, err = registryPassword(in.RegistryPassword, "", nil, app.wanted.Config); err != nil {
		return app, err
	}
	if app.wanted.Env, err = mergeEnv(&in.Env, nil); err != nil {
		return app, err
	}
	if app.wanted.Config.Source == apigen.AppConfigSourceGit {
		app.git = &db.SaveGitDeployParams{Repository: deref(in.Repository), Ref: deref(in.Ref), Build: "[]", Shared: "[]", Keep: 5, WebhookEnc: []byte{}}
		if err := checkGitDeploy(apigen.GitDeployInput{Repository: app.git.Repository, Ref: app.git.Ref, Keep: 5}); err != nil {
			return app, err
		}
	}
	return app, appProblem(jobs.CheckApp(app.name, app.wanted.Config, app.wanted.Env))
}

func (s *Server) CreateApp(ctx context.Context, in apigen.CreateAppRequestObject) (apigen.CreateAppResponseObject, error) {
	next, err := checkNewApp(*in.Body)
	if err != nil {
		return nil, err
	}
	start := in.Body.Start == nil || *in.Body.Start
	note(ctx, "name", next.name)
	note(ctx, "source", next.wanted.Config.Source)
	note(ctx, "start", start)
	var siteID int64
	ref, err := s.enqueueTx(ctx, func(q *db.Queries) (int64, error) {
		if err := dockerSteady(ctx, q); err != nil {
			return 0, err
		}
		app, err := s.addApp(ctx, q, next)
		if err != nil {
			return 0, err
		}
		siteID, from(ctx).siteID = app.SiteID, &app.SiteID
		kind := jobs.AppCreate
		if !start {
			kind = jobs.AppSetUp
		}
		return s.enqueueIn(ctx, q, jobs.AppSpec(kind, "Create the app "+next.name, app, jobs.AppReleaseArgs{SiteID: app.SiteID, Certificate: next.certificate}))
	})
	return apigen.CreateApp202JSONResponse{JobID: ref.JobID, SiteID: siteID}, err
}

// addApp makes the site, the stack and the app as one.
func (s *Server) addApp(ctx context.Context, q *db.Queries, next newApp) (app db.App, err error) {
	now, c := time.Now().Unix(), next.wanted.Config
	ports, err := freeAppPorts(ctx, q)
	if err != nil {
		return app, err
	}
	next.site.Port, next.site.UploadMb, next.site.Streaming = ports[0], &c.UploadMb, &c.Streaming
	if err := checkForeignDomains(ctx, q, nil, next.site); err != nil {
		return app, err
	}
	site, err := jobs.AddSite(ctx, q, s.Box, db.CreateSiteParams{Name: next.name, Config: toJSON(next.site), CreatedAt: now})
	if store.IsUnique(err) {
		return app, badInput("name", "A site with this name exists already.")
	}
	if err != nil {
		return app, err
	}
	if err := claimDomains(ctx, q, site.ID, next.site); err != nil {
		return app, err
	}
	stored, err := jobs.AppPorts(ports, c.Port)
	if err != nil {
		return app, err
	}
	if err := reservePorts(ctx, q, 0, jobs.StackPorts(stored)); err != nil {
		return app, err
	}
	stack, err := jobs.AddStack(ctx, q, s.Box, db.CreateStackParams{Name: next.name, Recipe: jobs.AppRecipe, Limits: toJSON(c.Limits), Ports: stored, CreatedAt: now})
	if store.IsUnique(err) {
		return app, badInput("name", "A stack with this name exists already.")
	}
	if err != nil {
		return app, err
	}
	if err := q.CreateApp(ctx, db.CreateAppParams{SiteID: site.ID, StackID: stack.ID, Config: toJSON(c), CreatedAt: now}); err != nil {
		return app, err
	}
	if app, err = q.GetApp(ctx, site.ID); err != nil {
		return app, err
	}
	if err := jobs.StoreAppSettings(ctx, q, s.Box, app, next.wanted); err != nil {
		return app, err
	}
	if next.git != nil {
		next.git.SiteID = site.ID
		if err := q.SaveGitDeploy(ctx, *next.git); err != nil {
			return app, err
		}
	}
	if site, err = q.GetSite(ctx, site.ID); err != nil {
		return app, err
	}
	_, err = siteconf.Build(ctx, q, s.Box, site)
	return app, configError(err)
}

// freeAppPorts finds one port for each slot of an app. They stay with it for good.
func freeAppPorts(ctx context.Context, q *db.Queries) (ports [2]int, err error) {
	taken, err := takenPorts(ctx, q, 0)
	if err != nil {
		return ports, err
	}
	sites, err := q.ListSites(ctx)
	if err != nil {
		return ports, err
	}
	for _, site := range sites { // a proxy to a port would show the app under a foreign name
		c, err := siteconf.Parse(site)
		if err != nil {
			return ports, err
		}
		taken[c.Port] = "the site " + site.Name
	}
	found := 0
	for port := firstAppPort; port <= 65535; port++ {
		if _, used := taken[port]; used || validate.HostPorts(port, port) != nil || inUse(port) {
			continue
		}
		ports[found] = port
		if found++; found == len(ports) {
			return ports, nil
		}
	}
	return ports, badInput("config.port", "The server has no free ports left for this app.")
}

// inUse also finds programs that the panel knows nothing about.
func inUse(port int) bool {
	l, err := net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		return errors.Is(err, syscall.EADDRINUSE)
	}
	_ = l.Close()
	return false
}

func (s *Server) UpdateApp(ctx context.Context, in apigen.UpdateAppRequestObject) (apigen.UpdateAppResponseObject, error) {
	unconfirmed := s.recentlyConfirmed(ctx, who(ctx)) // reads the database, so not within the transaction
	ref, err := s.enqueueTx(ctx, func(q *db.Queries) (int64, error) {
		site, app, err := s.idleApp(ctx, q, in.SiteID, jobs.AppUpdate) // not other settings, which would be lost without a word
		if err != nil {
			return 0, err
		}
		args, env, err := s.newSettings(ctx, q, site, app, *in.Body)
		if err != nil {
			return 0, err
		}
		risky := args.DeleteDatabase || runsOtherCode(fromJSON[apigen.AppConfig](app.Config), args.Wanted.Config, env)
		if unconfirmed != nil && risky && !approverConfirmed(ctx) {
			return 0, unconfirmed
		}
		kind := jobs.AppSettings
		if !args.Reuse && args.Wanted.Config.Source == apigen.AppConfigSourceGit {
			kind = jobs.AppSource
		}
		ending, err := q.CountStackJobs(ctx, &app.StackID)
		if err != nil {
			return 0, err
		}
		if app.Release == 0 && ending == 0 { // or a mistake in the first settings could never be corrected
			if err := jobs.StoreAppSettings(ctx, q, s.Box, app, *args.Wanted); err != nil {
				return 0, err
			}
			args.Wanted = nil
		}
		return s.enqueueIn(ctx, q, jobs.AppSpec(kind, "Change the app "+site.Name, app, args))
	})
	return apigen.UpdateApp202JSONResponse(ref), err
}

// newSettings also returns the names of the variables that change.
func (s *Server) newSettings(ctx context.Context, q *db.Queries, site db.Site, app db.App, in apigen.AppInput) (args jobs.AppReleaseArgs, env []string, err error) {
	old, next := fromJSON[apigen.AppConfig](app.Config), in.Config
	if err := cleanApp(&next); err != nil {
		return args, nil, err
	}
	if old.Database && !next.Database && !deref(in.DeleteDatabase) {
		return args, nil, problem(http.StatusConflict, "delete_database", "Switching the database off deletes all of its data. Confirm that first.")
	}
	if next.Source == apigen.AppConfigSourceGit && old.Source != next.Source {
		if _, err := q.GetGitDeploy(ctx, site.ID); errors.Is(err, sql.ErrNoRows) {
			return args, nil, badInput("config.source", "This app was made from an image. Create a new app for a Git repository.")
		} else if err != nil {
			return args, nil, err
		}
	}
	oldEnv, err := jobs.OpenAppEnv(s.Box, site.ID, app.EnvEnc)
	if err != nil {
		return args, nil, err
	}
	oldPassword, err := jobs.OpenAppText(s.Box, jobs.AppRegistryLabel(site.ID), app.RegistryEnc)
	if err != nil {
		return args, nil, err
	}
	wanted := jobs.AppWanted{Config: next}
	if wanted.Registry, err = registryPassword(in.RegistryPassword, oldPassword, &old, next); err != nil {
		return args, nil, err
	}
	if wanted.Env, err = mergeEnv(&in.Env, oldEnv); err != nil {
		return args, nil, err
	}
	if err := jobs.CheckApp(site.Name, next, wanted.Env); err != nil {
		return args, nil, appProblem(err)
	}
	stored, err := jobs.AppSiteConfig(site, next)
	if err != nil {
		return args, nil, err
	}
	site.Config = stored
	if _, err := siteconf.Build(ctx, q, s.Box, site); err != nil {
		return args, nil, configError(err)
	}
	reuse := app.Release > 0 && jobs.SameAppSource(old, next)
	if reuse && next.Source == apigen.AppConfigSourceGit { // the repository isn't in the settings of the app
		changed, err := jobs.RepositoryChanged(ctx, q, site.ID)
		if err != nil {
			return args, nil, err
		}
		reuse = !changed
	}
	args = jobs.AppReleaseArgs{SiteID: site.ID, Wanted: &wanted, Reuse: reuse, DeleteDatabase: old.Database && !next.Database}
	note(ctx, "source", next.Source)
	note(ctx, "reuse", args.Reuse)
	note(ctx, "delete_database", args.DeleteDatabase)
	env = mapAll(changedEnv(oldEnv, wanted.Env), func(e ops.Env) string { return e.Name })
	note(ctx, "env", env)
	return args, env, nil
}

// runsOtherCode: whatever an app runs can read its variables, its database and its volumes. So a change of that is a way to see them, just
// like asking for the secrets of a stack. env are the names of the variables that change: some make a program load other code.
func runsOtherCode(old, next apigen.AppConfig, env []string) bool {
	a, b := old.Commands, next.Commands
	return !jobs.SameAppSource(old, next) || slices.ContainsFunc(env, steersProgram) || old.RegistryUser != next.RegistryUser ||
		!slices.Equal(a.Start, b.Start) || !slices.Equal(a.Migrate, b.Migrate) || !slices.Equal(a.Backup, b.Backup) || !slices.Equal(a.Restore, b.Restore)
}

// changedEnv is for the audit log, which gets names only.
func changedEnv(old, next []ops.Env) []ops.Env {
	in := func(list []ops.Env) func(ops.Env) bool {
		return func(e ops.Env) bool { return slices.Contains(list, e) }
	}
	changed := append(slices.DeleteFunc(slices.Clone(old), in(next)), slices.DeleteFunc(slices.Clone(next), in(old))...)
	slices.SortFunc(changed, func(a, b ops.Env) int { return strings.Compare(a.Name, b.Name) })
	return slices.CompactFunc(changed, func(a, b ops.Env) bool { return a.Name == b.Name })
}
