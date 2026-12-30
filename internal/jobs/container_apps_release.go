package jobs

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/secrets"
	"bulwarkcp/internal/siteconf"
	"bulwarkcp/internal/store/db"
)

const (
	appImageMB = 2048
	appDiskMB  = 6144 // for a build and its cache
)

// appBuilds is the place for the one build that the server does at a time. ClaimJob leaves the others in the queue, where they take no place
// of the worker. Only what it can't foresee waits here: the build for a new server, and an update right behind a change from an image to Git.
var appBuilds = make(chan struct{}, 1)

// appChange takes an app from the live release to another one.
type appChange struct {
	*appWork
	args       *AppReleaseArgs
	next       AppVersion
	registry   string
	row        db.AppRelease
	source     string // repository of the live release, see RepositoryChanged
	nextSource string // that of the new one
	paused     bool
	started    bool // containers may run that belong to no live release
}

func (c *appChange) first() bool { return c.app.Release == 0 }

// PausesApp says whether two releases can't run side by side: both would write to the same files, or one to a database that the other
// has changed already.
func PausesApp(c apigen.AppConfig) bool { return len(c.Volumes) > 0 || len(c.Commands.Migrate) > 0 }

// mustPause also counts what restarts the database: another size or version of it, or that it comes or goes.
func (c *appChange) mustPause() (bool, error) {
	if c.first() || c.args.Before != StackActive || c.args.LoadDump || PausesApp(c.config) || PausesApp(c.next.Config) || c.config.Database != c.next.Config.Database {
		return true, nil
	}
	if !c.config.Database {
		return false, nil
	}
	next, err := c.plan(c.next.Config, c.next).Render(true)
	if err != nil {
		return false, err
	}
	same, err := sameDatabase(c.stack.Compose, next.Compose)
	return !same, err
}

func releaseApp(ctx context.Context, r *Run, a AppReleaseArgs) error {
	err := tryRelease(ctx, r, a)
	if err != nil {
		err = errors.Join(err, failPendingApp(context.WithoutCancel(ctx), r, a.SiteID, err))
	}
	return errors.Join(err, reportRelease(ctx, r, a.SiteID, err))
}

func tryRelease(ctx context.Context, r *Run, a AppReleaseArgs) error {
	if a.Limits != nil {
		done, err := takeLimits(ctx, r, &a)
		if done || err != nil {
			return err
		}
	}
	if _, err := onlineSite(ctx, r, a.SiteID); err != nil {
		return err
	}
	ctx, w, err := openApp(ctx, r, a.SiteID)
	if err != nil {
		return err
	}
	if r.Job.Actor == "webhook" && w.app.Release > 0 && w.stack.State == StackStopped { // while the push waited
		r.Result = "The app is stopped, so the push changed nothing."
		return nil
	}
	c := &appChange{appWork: w, args: &a}
	if r.Job.Kind == AppSetUp {
		err = c.setUpSite(ctx)
	} else {
		err = c.run(ctx)
	}
	return w.hidden(err)
}

// takeLimits only stores them for an app that doesn't run: nobody asked to start it.
func takeLimits(ctx context.Context, r *Run, a *AppReleaseArgs) (done bool, err error) {
	_, w, err := openApp(ctx, r, a.SiteID)
	if err != nil {
		return false, err
	}
	wanted := AppWanted{Config: WithLimits(w.config, *a.Limits), Env: w.env, Registry: w.registry}
	if w.stack.State == StackActive && !rests(w.site) {
		a.Wanted, a.Limits, a.Reuse = &wanted, nil, true
		return false, nil
	}
	return true, r.Store.Tx(ctx, func(q *db.Queries) error { return StoreAppSettings(ctx, q, r.Box, w.app, wanted) })
}

// failPendingApp is for whatever ended before it could settle the app: "pending" would lock it for good.
func failPendingApp(ctx context.Context, r *Run, siteID int64, cause error) error {
	app, err := r.Store.GetApp(ctx, siteID)
	if err != nil {
		return err
	}
	stack, err := r.Store.GetStack(ctx, app.StackID)
	if err != nil || stack.State != StackPending {
		return err
	}
	return SetStackState(ctx, r.Deps, stack.ID, StackFailed, cause.Error())
}

// reportRelease tells people about a failed update that a push started, because nobody watched it.
func reportRelease(ctx context.Context, r *Run, siteID int64, failure error) error {
	canceled := ctx.Err() != nil && !stopping(ctx)
	ctx = context.WithoutCancel(ctx)
	if failure == nil {
		return ClearAlert(ctx, r.Deps, DeployAlertKey(siteID))
	}
	if canceled || r.Job.UserID != nil {
		return nil
	}
	site, err := r.Store.GetSite(ctx, siteID)
	if err != nil {
		return err
	}
	return RaiseAlert(ctx, r.Deps, Alert{
		Key: DeployAlertKey(siteID), Severity: "warning", Title: "The update of the app " + site.Name + " failed", SiteID: &siteID,
		Detail: "Open the app to see its state. The log of the job says why the update failed.",
	})
}

func (c *appChange) run(ctx context.Context) error {
	if err := c.retryDeletion(ctx, c.stack.State == StackActive); err != nil && c.wantsDatabase() {
		return fmt.Errorf("nothing was changed, because the database from before must be deleted first: %w", err)
	}
	if err := c.prepare(ctx); err != nil {
		return fmt.Errorf("nothing was changed: %w", err)
	}
	if c.first() {
		if err := c.setUp(ctx); err != nil {
			return c.fail(ctx, err)
		}
	}
	if err := c.image(ctx); err != nil {
		return c.fail(ctx, err)
	}
	if c.runsAlready() {
		return c.nothingNew(ctx)
	}
	if err := c.launch(ctx); err != nil {
		return c.fail(ctx, err)
	}
	return c.goLive(ctx)
}

func (c *appChange) wantsDatabase() bool {
	return c.args.Wanted != nil && c.args.Wanted.Config.Database
}

// prepare finds out what is wanted and gives it a number.
func (c *appChange) prepare(ctx context.Context) (err error) {
	c.args.Before = c.stack.State
	c.next = AppVersion{Config: c.config, Env: c.env}
	c.registry = c.appWork.registry
	if wanted := c.args.Wanted; wanted != nil {
		c.next.Config, c.next.Env, c.registry = wanted.Config, wanted.Env, wanted.Registry
	}
	if !c.first() {
		c.next.Slot = 1 - c.app.Slot
	}
	cache, err := loadAppCache(ctx, c.Store.Queries, c.site.ID)
	if err != nil {
		return err
	}
	c.source, c.nextSource = cache.Live, cache.Live
	if err := c.keepPassword(ctx); err != nil {
		return err
	}
	if c.args.Activate > 0 {
		err = c.takeOlder(ctx)
	} else {
		err = c.addRelease(ctx)
	}
	if err != nil {
		return err
	}
	known := []string{c.registry, c.password}
	for _, e := range c.next.Env {
		known = append(known, e.Value)
	}
	c.secrets.add(known...)
	if err := c.accept(ctx); err != nil { // nobody else would close the release
		return errors.Join(err, c.close(ctx, err))
	}
	return nil
}

// accept checks what is wanted, and notes it for the next worker.
func (c *appChange) accept(ctx context.Context) (err error) {
	if err := CheckApp(c.stack.Name, c.next.Config, c.next.Env); err != nil {
		return err
	}
	if c.paused, err = c.mustPause(); err != nil {
		return err
	}
	if err := noteAppVolumes(ctx, c.Store.Queries, c.site.ID, c.next.Config.Volumes); err != nil {
		return err
	}
	return c.remember(ctx)
}

// keepPassword stores the password of the database before anything uses it.
func (c *appChange) keepPassword(ctx context.Context) error {
	if !c.next.Config.Database || c.password != "" {
		return nil
	}
	password := NewAppPassword()
	sealed := SealAppText(c.Box, AppDatabaseLabel(c.site.ID), password)
	err := c.Store.SetAppConfig(ctx, db.SetAppConfigParams{Config: c.app.Config, EnvEnc: c.app.EnvEnc, RegistryEnc: c.app.RegistryEnc, DatabaseEnc: sealed, SiteID: c.site.ID})
	if err != nil {
		return fmt.Errorf("store the password of the database: %w", err)
	}
	c.password, c.app.DatabaseEnc = password, sealed
	return nil
}

// takeOlder keeps the limits and the database of today: they belong to the app and its data, not to a release.
func (c *appChange) takeOlder(ctx context.Context) (err error) {
	if c.row, err = c.Store.GetAppRelease(ctx, db.GetAppReleaseParams{SiteID: c.site.ID, Number: c.args.Activate}); err != nil {
		return fmt.Errorf("load release %d: %w", c.args.Activate, err)
	}
	if c.row.State != releaseReady {
		return fmt.Errorf("release %d isn't on this server any more", c.args.Activate)
	}
	if c.next, err = OlderVersion(c.Box, c.row, c.config); err != nil {
		return err
	}
	if c.nextSource, err = currentRepository(ctx, c.Store.Queries, c.site.ID); err != nil { // whoever goes back now prefers this release to it
		return err
	}
	c.next.Slot, c.args.Number = 1-c.app.Slot, c.row.Number
	c.olderSecrets()
	return nil
}

// olderSecrets decides which secrets an older release starts with. Only an administrator brings back variables that were changed since.
func (c *appChange) olderSecrets() {
	switch same := slices.Equal(c.next.Env, c.env); {
	case same:
	case c.args.OwnEnv:
		c.Printf("Release %d starts with its own variables, as they were then", c.row.Number)
	default:
		c.Printf("Release %d starts with the current variables of the app", c.row.Number)
		c.next.Env = c.env
	}
	if c.registry != "" && !SameRegistry(c.config, c.next.Config) {
		c.Printf("The password of the registry was removed, because release %d has another registry or user. Enter it in the settings before the next update", c.row.Number)
		c.registry = ""
	}
}

// OlderVersion is a release from before the way it would run now.
func OlderVersion(box *secrets.Box, row db.AppRelease, now apigen.AppConfig) (v AppVersion, err error) {
	v.Image = row.ImageNumber
	if err := json.Unmarshal([]byte(row.Config), &v.Config); err != nil {
		return v, fmt.Errorf("read the settings of release %d: %w", row.Number, err)
	}
	if v.Env, err = OpenAppEnv(box, row.SiteID, row.EnvEnc); err != nil {
		return v, err
	}
	if v.Config.Database && !now.Database {
		return v, fmt.Errorf("release %d needs a database, and that of the app was deleted since", row.Number)
	}
	v.Config.Limits, v.Config.Build, v.Config.Database = now.Limits, now.Build, now.Database
	if now.Database { // a variable of that name would hide the database
		v.Env = slices.DeleteFunc(v.Env, func(e ops.Env) bool { return e.Name == appDatabaseURL })
	}
	return v, nil
}

func (c *appChange) addRelease(ctx context.Context) error {
	config, err := json.Marshal(c.next.Config)
	if err != nil {
		return err
	}
	env, err := c.Box.SealJSON(AppEnvLabel(c.site.ID), c.next.Env)
	if err != nil {
		return err
	}
	image := c.next.Config.Image
	if c.next.Config.Source == apigen.AppConfigSourceGit {
		image = ""
	}
	err = c.Store.Tx(ctx, func(q *db.Queries) error {
		if c.args.Number, err = q.NextAppRelease(ctx, c.site.ID); err != nil {
			return err
		}
		err = q.AddAppRelease(ctx, db.AddAppReleaseParams{
			SiteID: c.site.ID, Number: c.args.Number, ImageNumber: c.args.Number, Image: image, Config: string(config), EnvEnc: env, Actor: c.Job.Actor, CreatedAt: time.Now().Unix(),
		})
		if err == nil {
			c.row, err = q.GetAppRelease(ctx, db.GetAppReleaseParams{SiteID: c.site.ID, Number: c.args.Number})
		}
		return err
	})
	if err != nil {
		return fmt.Errorf("store the new release: %w", err)
	}
	return nil
}

// remember stores the progress for the next worker.
func (c *appChange) remember(ctx context.Context) error {
	sealed, err := c.Box.SealJSON(argsLabel, c.args)
	if err == nil {
		err = c.Store.SetRunningJobArgs(ctx, db.SetRunningJobArgsParams{ArgsEnc: sealed, ID: c.Job.ID})
	}
	if err != nil {
		return fmt.Errorf("store the progress: %w", err)
	}
	return nil
}

// setUp prepares the server for a first release: the site with its certificate, and a stack without containers.
func (c *appChange) setUp(ctx context.Context) error {
	if err := c.setUpSite(ctx); err != nil {
		return err
	}
	c.Printf("Preparing Docker for this app")
	c.next.Image = c.args.Number
	return c.apply(ctx, c.next.Config, false, c.next)
}

func (c *appChange) setUpSite(ctx context.Context) error {
	c.Printf("Creating the site")
	if err := c.settle(ctx, StackPending, ""); err != nil {
		failSite(context.WithoutCancel(ctx), c.Deps, c.site.ID, err)
		return err
	}
	if c.Job.Kind == AppCreate || c.Job.Kind == AppSetUp {
		for _, step := range afterCreate {
			if err := step(ctx, c.Run, c.site, SiteCreateArgs{SiteID: c.site.ID, Certificate: c.args.Certificate}); err != nil {
				return err
			}
		}
	}
	return nil
}

// image gets the program of the release into the Docker of the app.
func (c *appChange) image(ctx context.Context) error {
	switch {
	case c.args.Activate > 0:
		return nil
	case c.args.Reuse && !c.first() && SameAppSource(c.config, c.next.Config): // another release may have gone live since this was asked for
		c.row.ImageNumber, c.row.Image, c.row.Digest, c.row.ImageID, c.row.CommitID, c.row.Size =
			c.release.ImageNumber, c.release.Image, c.release.Digest, c.release.ImageID, c.release.CommitID, c.release.Size
	case c.next.Config.Source == apigen.AppConfigSourceGit:
		if err := c.build(ctx); err != nil {
			return err
		}
	default:
		c.nextSource = ""
		if err := c.fetch(ctx, c.next.Config.Image); err != nil {
			return err
		}
	}
	c.next.Image = c.row.ImageNumber
	err := c.Store.SetAppReleaseImage(ctx, db.SetAppReleaseImageParams{
		ImageNumber: c.row.ImageNumber, Digest: c.row.Digest, ImageID: c.row.ImageID, CommitID: c.row.CommitID, Size: c.row.Size, SiteID: c.site.ID, Number: c.row.Number,
	})
	if err != nil {
		return fmt.Errorf("store what the image is: %w", err)
	}
	return nil
}

func (w *appWork) fetchInto(ctx context.Context, row *db.AppRelease, image, user, password string) error {
	if user != "" && password == "" {
		return errors.New("the password of the registry is missing. Enter it in the settings of the app")
	}
	w.Printf("Getting the image")
	in := ops.StackFetchImageIn{Name: w.stack.Name, Number: int(row.ImageNumber), Image: image, Username: user, ImageMB: appImageMB}
	if user != "" {
		in.Password = password
	}
	out, err := w.Agent.StackFetchImage(ctx, in)
	if err != nil {
		return fmt.Errorf("the image could not be fetched: %w", err)
	}
	row.Digest, row.ImageID, row.Size = out.Digest, out.ImageID, out.Size
	return nil
}

func (c *appChange) fetch(ctx context.Context, image string) error {
	return c.fetchInto(ctx, &c.row, image, c.next.Config.RegistryUser, c.registry)
}

func (c *appChange) build(ctx context.Context) error {
	d, err := c.repository(ctx)
	if err != nil {
		return err
	}
	if c.nextSource, err = repositoryOf(d); err != nil {
		return err
	}
	return c.buildInto(ctx, d, &c.row, c.next.Config, "", c.args.Fresh)
}

func (w *appWork) repository(ctx context.Context) (db.GitDeploy, error) {
	d, err := w.Store.GetGitDeploy(ctx, w.site.ID)
	if err != nil {
		return d, fmt.Errorf("load the repository of the app: %w", err)
	}
	return d, nil
}

// buildInto builds the branch of the site, or one commit of it.
func (w *appWork) buildInto(ctx context.Context, d db.GitDeploy, row *db.AppRelease, config apigen.AppConfig, commit string, fresh bool) (err error) {
	select {
	case appBuilds <- struct{}{}:
	default:
		w.Printf("Another app is being built. This one is next")
		select {
		case appBuilds <- struct{}{}:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	defer func() { <-appBuilds }()
	if fresh, err = w.openCache(ctx, d, config, row.ImageNumber, fresh); err != nil {
		return err
	}
	w.Printf("Building the app")
	in := ops.StackBuildIn{
		Name: w.stack.Name, Number: int(row.ImageNumber), Repository: d.Repository, Ref: d.Ref, KeyOf: w.site.Name, Folder: config.Folder, Dockerfile: config.Dockerfile,
		Package: config.Package, Minutes: config.Build.Minutes, MemoryMB: config.Build.MemoryMb, DiskMB: appDiskMB, ImageMB: appImageMB, Fresh: fresh,
	}
	if commit != "" {
		in.Ref = commit
	}
	out, err := w.Agent.StackBuild(ctx, in)
	if err != nil {
		return fmt.Errorf("the app could not be built: %w", err)
	}
	row.CommitID, row.ImageID, row.Size = out.Commit, out.ImageID, out.Size
	if fresh {
		return w.cacheIsFresh(ctx)
	}
	return nil
}

// runsAlready is only for updates: whoever changes settings wants them, and whoever starts a stopped app wants it to run.
func (c *appChange) runsAlready() bool {
	return c.Job.Kind == AppUpdate && !c.first() && c.args.Before == StackActive && c.row.ImageID != "" && c.row.ImageID == c.release.ImageID
}

func (c *appChange) nothingNew(ctx context.Context) error {
	ctx = context.WithoutCancel(ctx)
	err := c.Store.Tx(ctx, func(q *db.Queries) error {
		if err := q.DeleteAppRelease(ctx, db.DeleteAppReleaseParams{SiteID: c.site.ID, Number: c.row.Number}); err != nil {
			return err
		}
		return noteRepository(ctx, q, c.site.ID, c.nextSource)
	})
	if err != nil {
		return c.fail(ctx, fmt.Errorf("forget the release, whose version runs already: %w", err))
	}
	_ = c.prune(ctx, false) // the log says so, and the next release tries again
	c.Result = "The newest version runs already."
	return publishStack(ctx, c.Deps, c.stack.ID, c.stack.State)
}

// launch starts the new release and waits until it answers. With data of its own the app pauses first.
func (c *appChange) launch(ctx context.Context) error {
	if !c.paused {
		c.Printf("Starting release %d next to the one that runs", c.row.Number)
		c.started = true
		if err := c.apply(ctx, c.next.Config, true, c.live(), c.next); err != nil {
			return err
		}
		return c.waitUntilHealthy(ctx, c.next.Slot, c.next.Config.HealthPath)
	}
	if err := c.pauseApp(ctx); err != nil {
		return err
	}
	c.started = true
	if c.next.Config.Database && !c.args.Touched { // else it runs already
		if err := c.startDatabase(ctx, c.next.Config); err != nil {
			return err
		}
	}
	if err := c.loadOlderDump(ctx); err != nil {
		return err
	}
	if err := c.apply(ctx, c.next.Config, false, c.next); err != nil {
		return err
	}
	if err := c.migrate(ctx); err != nil {
		return err
	}
	c.Printf("Starting release %d", c.row.Number)
	if err := c.apply(ctx, c.next.Config, true, c.next); err != nil {
		return err
	}
	return c.waitUntilHealthy(ctx, c.next.Slot, c.next.Config.HealthPath)
}

// pauseApp shows the maintenance page, saves what the new release could change, and stops the old one.
func (c *appChange) pauseApp(ctx context.Context) error {
	if c.first() {
		return nil
	}
	c.started = true
	c.Printf("The site shows its maintenance page until the update is over")
	if err := c.settle(ctx, StackPending, ""); err != nil {
		return err
	}
	// Customers may read this log and its error, which must not name where backups go.
	c.Printf("Backing up first, if the app has a backup plan")
	if err := backUpBeforeUpdate(ops.WithLog(ctx, func(string) {}), &Run{Deps: c.Deps, Job: c.Job, quiet: true}, c.stack); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		c.Log.Error("backup before an update", "stack", c.stack.Name, "error", err)
		return errors.New("the backup before the update failed. An administrator finds the reason in the log of the panel")
	}
	c.Result = ""
	if !c.config.Database || c.args.DeleteDatabase {
		return c.control(ctx, "stop")
	}
	base := c.next.Config
	base.Database = true
	if err := c.startDatabase(ctx, base); err != nil {
		return err
	}
	return c.dump(ctx)
}

func (c *appChange) dump(ctx context.Context) (err error) {
	c.Printf("Saving the database")
	if c.args.Dump, err = c.dumpNumber(ctx); err != nil {
		return err
	}
	out, err := c.Agent.StackDump(ctx, ops.StackDumpIn{Name: c.stack.Name, Service: AppDatabase, Number: int(c.args.Dump), Keep: 2 * keptReleases})
	if err == nil {
		err = ctx.Err() // canceled just now: nothing has written to the database yet
	}
	if err != nil {
		return fmt.Errorf("the database could not be saved: %w", err)
	}
	if c.args.Dump == c.app.Release {
		err = c.Store.SetAppReleaseDump(context.WithoutCancel(ctx), db.SetAppReleaseDumpParams{DumpSize: out.Size, SiteID: c.site.ID, Number: c.app.Release})
	}
	if err != nil {
		return fmt.Errorf("note the saved database: %w", err)
	}
	// Whatever comes next may write to the database: also a release without a migration command, when it starts.
	c.args.Touched = true
	return c.remember(ctx)
}

// dumpNumber: whoever only switches releases still wants the copy that the live one has, from before a migration. The copy to go back to
// gets a number without a release then, so the next prune deletes it.
func (c *appChange) dumpNumber(ctx context.Context) (int64, error) {
	if c.args.Activate == 0 || c.args.LoadDump || c.release.DumpSize == 0 {
		return c.app.Release, nil
	}
	number, err := c.Store.NextAppRelease(ctx, c.site.ID)
	if err != nil {
		return 0, fmt.Errorf("take a number for the saved database: %w", err)
	}
	return number, nil
}

func (c *appChange) loadOlderDump(ctx context.Context) error {
	if !c.args.LoadDump {
		return nil
	}
	if !c.args.Touched {
		return errors.New("the app has no database whose data could be replaced")
	}
	c.Printf("Putting back the database of release %d", c.row.Number)
	return c.loadDump(ctx, c.row.Number)
}

func (w *appWork) loadDump(ctx context.Context, number int64) error {
	if _, err := w.Agent.StackLoadDump(ctx, ops.StackLoadDumpIn{Name: w.stack.Name, Service: AppDatabase, Number: int(number)}); err != nil {
		return fmt.Errorf("the saved database could not be put back: %w", err)
	}
	return nil
}

func (c *appChange) migrate(ctx context.Context) error {
	command := c.next.Config.Commands.Migrate
	if len(command) == 0 || c.args.Activate > 0 { // an older release brings no newer database
		return nil
	}
	return c.command(ctx, "the migration", c.next.Slot, command)
}

// truth is what the database says about an app.
type truth struct {
	app     db.SetAppConfigParams
	release db.SetAppReleaseParams
	stack   db.Stack
	site    apigen.AppConfig // what nginx needs of it goes into the settings of the site
	doomed  int64
	retired int64 // release that is live no more
	commit  string
	source  string
}

func (c *appChange) before() truth {
	return truth{
		app:     db.SetAppConfigParams{Config: c.app.Config, EnvEnc: c.app.EnvEnc, RegistryEnc: c.app.RegistryEnc, DatabaseEnc: c.app.DatabaseEnc, SiteID: c.site.ID},
		release: db.SetAppReleaseParams{Release: c.app.Release, Slot: c.app.Slot, SiteID: c.site.ID},
		stack:   c.stack, site: c.config, doomed: c.app.DatabaseDoomed, retired: c.row.Number, commit: c.release.CommitID, source: c.source,
	}
}

func (c *appChange) after() (t truth, err error) {
	t = c.before()
	t.retired, t.commit, t.source = c.app.Release, c.row.CommitID, c.nextSource
	t.release.Release, t.release.Slot = c.row.Number, c.next.Slot
	config, err := json.Marshal(c.next.Config)
	if err != nil {
		return t, err
	}
	t.app.Config, t.site = string(config), c.next.Config
	if c.args.DeleteDatabase && !c.next.Config.Database {
		t.doomed = 1
	}
	if t.app.EnvEnc, err = c.Box.SealJSON(AppEnvLabel(c.site.ID), c.next.Env); err != nil {
		return t, err
	}
	t.app.RegistryEnc = SealAppText(c.Box, AppRegistryLabel(c.site.ID), c.registry)
	if t.stack, err = AppStack(c.Box, c.stack, c.plan(c.next.Config, c.next)); err != nil {
		return t, err
	}
	t.stack.State, t.stack.LastError = StackActive, ""
	return t, nil
}

// AppStack writes a version of an app into the row of its stack.
func AppStack(box *secrets.Box, stack db.Stack, plan AppPlan) (db.Stack, error) {
	in, err := plan.Render(true)
	if err != nil {
		return stack, err
	}
	limits, err := json.Marshal(in.Limits)
	if err != nil {
		return stack, err
	}
	inside := 0
	for _, version := range plan.Versions {
		inside = version.Config.Port
	}
	if stack.Ports, err = AppPorts(plan.Ports, inside); err != nil {
		return stack, err
	}
	stack.Compose, stack.Limits = in.Compose, string(limits)
	stack.EnvEnc, err = box.SealJSON(StackEnvLabel(stack.Name), in.Env)
	return stack, err
}

// AppSiteConfig takes over the settings of an app that nginx needs.
func AppSiteConfig(site db.Site, app apigen.AppConfig) (string, error) {
	c, err := siteconf.Parse(site)
	if err != nil {
		return "", fmt.Errorf("read the settings of the site: %w", err)
	}
	c.UploadMb, c.Streaming = &app.UploadMb, &app.Streaming
	raw, err := json.Marshal(c)
	return string(raw), err
}

// store makes a release the live one, in one step with all that belongs to it.
func (c *appChange) store(ctx context.Context, t truth) error {
	return c.Store.Tx(ctx, func(q *db.Queries) error {
		doomed := db.SetAppDatabaseDoomedParams{DatabaseDoomed: t.doomed, SiteID: c.site.ID}
		if err := errors.Join(q.SetAppConfig(ctx, t.app), q.SetAppRelease(ctx, t.release), q.SetAppDatabaseDoomed(ctx, doomed)); err != nil {
			return err
		}
		now := time.Now().Unix()
		if t.release.Release > 0 {
			if err := q.SetAppReleaseState(ctx, db.SetAppReleaseStateParams{State: releaseLive, LiveAt: now, SiteID: c.site.ID, Number: t.release.Release}); err != nil {
				return err
			}
		}
		if t.retired > 0 {
			live, err := q.GetAppRelease(ctx, db.GetAppReleaseParams{SiteID: c.site.ID, Number: t.retired})
			if err != nil {
				return err
			}
			if err := q.SetAppReleaseState(ctx, db.SetAppReleaseStateParams{State: releaseReady, LiveAt: live.LiveAt, SiteID: c.site.ID, Number: t.retired}); err != nil {
				return err
			}
		}
		if err := StoreStack(ctx, q, c.Box, t.stack); err != nil {
			return err
		}
		if t.commit != "" {
			if err := q.SetDeployed(ctx, db.SetDeployedParams{LastCommit: t.commit, LastDeployAt: now, SiteID: c.site.ID}); err != nil {
				return err
			}
		}
		if err := noteRepository(ctx, q, c.site.ID, t.source); err != nil {
			return err
		}
		return storeSiteOfApp(ctx, q, c.Box, c.site.ID, t.site)
	})
}

// storeSiteOfApp starts from the settings of this moment: people may change the domains or the protection of a site while a release is made.
func storeSiteOfApp(ctx context.Context, q *db.Queries, box *secrets.Box, siteID int64, app apigen.AppConfig) error {
	site, err := q.GetSite(ctx, siteID)
	if err != nil {
		return fmt.Errorf("load the site of the app: %w", err)
	}
	config, err := AppSiteConfig(site, app)
	if err != nil || config == site.Config {
		return err
	}
	return StoreSiteConfig(ctx, q, box, siteID, config)
}

// goLive is the point of no return: a cancel comes too late now.
func (c *appChange) goLive(ctx context.Context) error {
	if ctx.Err() != nil {
		return c.fail(ctx, ctx.Err())
	}
	ctx = context.WithoutCancel(ctx)
	after, err := c.after()
	if err != nil {
		return c.fail(ctx, err)
	}
	before := c.before()
	if err := c.store(ctx, after); err != nil {
		return c.fail(ctx, fmt.Errorf("store the new release: %w", err))
	}
	c.Printf("Switching the site to release %d", c.row.Number)
	if err := ApplySite(ctx, c.Run, c.site.ID); err != nil {
		err = fmt.Errorf("the site could not be switched: %w", err)
		if back := c.store(ctx, before); back != nil {
			return fmt.Errorf("%w; the previous release could not be noted again: %w", err, back)
		}
		return c.fail(ctx, err)
	}
	c.app.DatabaseDoomed = after.doomed
	return c.finish(ctx)
}

// finish cleans up behind a release that is live. It can be repeated.
func (c *appChange) finish(ctx context.Context) error {
	c.Result = fmt.Sprintf("Release %d is live.", c.row.Number)
	if !c.paused {
		_ = pause(ctx, appDrain)
		if err := c.apply(ctx, c.next.Config, true, c.next); err != nil {
			c.Printf("The previous release may still run beside it: %s", c.secrets.hide(err.Error()))
		}
	}
	c.noteResult(ctx, c.row.Number, c.row.ImageID, "")
	err := c.tidy(ctx, c.next, true)
	if err != nil {
		err = fmt.Errorf("release %d is live, but %w. The next task of the app tries that again", c.row.Number, err)
	}
	return errors.Join(err, publishStack(ctx, c.Deps, c.stack.ID, StackActive))
}

// tidy removes what no release needs any more, and first of all a database whose deletion was confirmed. The app runs meanwhile. The mark
// goes away last, so whatever fails here is up to the next job of the app.
func (w *appWork) tidy(ctx context.Context, live AppVersion, running bool) error {
	if w.app.DatabaseDoomed == 0 || live.Config.Database {
		_ = w.prune(ctx, false) // the log says so, and the next job tries again
		return nil
	}
	ctx = context.WithoutCancel(ctx)
	w.Printf("Deleting the database")
	if err := errors.Join(w.dropDatabase(ctx, live, running), w.prune(ctx, true)); err != nil {
		return fmt.Errorf("the deletion of its database is not finished: %w", err)
	}
	return w.noteDeletionOver(ctx)
}

// retryDeletion finishes what an earlier job of the app could not. It never starts an app whose site is offline.
func (w *appWork) retryDeletion(ctx context.Context, running bool) error {
	if w.app.DatabaseDoomed == 0 || w.app.Release == 0 || w.config.Database {
		return nil
	}
	err := w.tidy(ctx, w.live(), running && !rests(w.site))
	if err != nil {
		w.Printf("%s", w.secrets.hide(err.Error()))
	}
	return err
}

func (w *appWork) dropDatabase(ctx context.Context, live AppVersion, running bool) error {
	if err := w.forgetReleasesWithDatabase(ctx); err != nil {
		return fmt.Errorf("forget the releases with a database: %w", err)
	}
	if err := w.noteDatabaseGone(ctx); err != nil {
		return err
	}
	base := live.Config
	base.Database = true
	err := w.apply(ctx, base, false, live)
	if err == nil {
		err = w.removeDatabaseFiles(ctx)
	}
	return errors.Join(err, w.apply(ctx, live.Config, running, live))
}

// forgetReleasesWithDatabase: nobody can go back to them, and no copy of the data stays.
func (w *appWork) forgetReleasesWithDatabase(ctx context.Context) error {
	releases, err := w.Store.ListAppReleases(ctx, w.site.ID)
	if err != nil {
		return err
	}
	for _, release := range releases {
		if release.DumpSize > 0 {
			if err := w.Store.SetAppReleaseDump(ctx, db.SetAppReleaseDumpParams{SiteID: w.site.ID, Number: release.Number}); err != nil {
				return err
			}
		}
		var config apigen.AppConfig
		if err := json.Unmarshal([]byte(release.Config), &config); err != nil {
			return fmt.Errorf("read the settings of release %d: %w", release.Number, err)
		}
		if release.State != releaseReady || !config.Database {
			continue
		}
		if err := w.Store.DeleteAppRelease(ctx, db.DeleteAppReleaseParams{SiteID: w.site.ID, Number: release.Number}); err != nil {
			return err
		}
	}
	return nil
}

// prune keeps the newest releases and what they need. The rows go first: what is left on the disk after that goes the next time.
func (w *appWork) prune(ctx context.Context, dropDumps bool) error {
	keep, forget, err := w.keptNumbers(ctx)
	if err == nil {
		_, err = w.Agent.StackPrune(ctx, ops.StackPruneIn{Name: w.stack.Name, Keep: keep, DropDumps: dropDumps, ForgetDumps: forget})
	}
	if err != nil {
		err = fmt.Errorf("old releases could not be removed: %w", err)
		w.Printf("%s", w.secrets.hide(err.Error()))
	}
	return err
}

// keptNumbers deletes the rows of releases that are too old. A number that is kept only for its image belongs to a release that is gone, so
// its dump goes. That follows from the rows alone, so each later prune says it again, also after a failure.
func (w *appWork) keptNumbers(ctx context.Context) (keep, forgetDumps []int, err error) {
	rows, err := w.Store.ListAppReleases(ctx, w.site.ID)
	if err != nil {
		return nil, nil, err
	}
	slices.SortStableFunc(rows, func(a, b db.AppRelease) int { return int(b.LiveAt - a.LiveAt) })
	var releases, images []int
	good, failed := 0, 0
	for _, row := range rows {
		switch row.State {
		case releaseLive:
		case releaseReady:
			good++
		default:
			failed++
		}
		if row.State == releaseReady && good >= keptReleases || failed > keptFailedReleases && row.State == releaseFailed {
			if err := w.Store.DeleteAppRelease(ctx, db.DeleteAppReleaseParams{SiteID: w.site.ID, Number: row.Number}); err != nil {
				return nil, nil, err
			}
			continue
		}
		if row.State == releaseLive || row.State == releaseReady {
			releases, images = append(releases, int(row.Number)), append(images, int(row.ImageNumber))
		}
	}
	keep = slices.Concat(releases, images)
	slices.Sort(keep)
	keep = slices.Compact(keep)
	forgetDumps = slices.DeleteFunc(slices.Clone(keep), func(number int) bool { return slices.Contains(releases, number) })
	return keep, forgetDumps, nil
}

// fail brings the server back to what the database says, and notes why the release did not make it. Nobody can cancel it.
func (c *appChange) fail(ctx context.Context, cause error) error {
	cause = c.errorf("%v", why(ctx, cause))
	ctx = context.WithoutCancel(ctx)
	c.Printf("%v", cause)
	text, closed := cause.Error(), c.close(ctx, cause)
	var err error
	if c.first() {
		err = c.undoFirst(ctx, text)
	} else {
		text, err = c.goBack(ctx, text)
	}
	c.noteResult(ctx, c.row.Number, c.row.ImageID, text)
	c.Result = ""
	return errors.Join(errors.New(text), err, closed)
}

// close ends a release that never went live. One from before stays as good as it was.
func (c *appChange) close(ctx context.Context, cause error) error {
	if c.args.Activate > 0 {
		return nil
	}
	return c.Store.SetAppReleaseState(context.WithoutCancel(ctx), db.SetAppReleaseStateParams{
		State: releaseFailed, Error: c.secrets.hide(cause.Error()), SiteID: c.site.ID, Number: c.row.Number,
	})
}

func (c *appChange) goBack(ctx context.Context, cause string) (string, error) {
	text := fmt.Sprintf("Release %d did not go live: %s.", c.row.Number, strings.TrimSuffix(cause, "."))
	state := c.args.Before
	if state == StackPending { // an earlier change was cut off
		state = StackFailed
	}
	if c.started {
		c.Printf("Going back to release %d", c.app.Release)
		if err := c.bringBack(ctx, state == StackActive); err != nil {
			state = StackFailed
			text += c.secrets.hide(fmt.Sprintf(" Going back to release %d failed, too: %v.", c.app.Release, err))
		} else {
			text += fmt.Sprintf(" Release %d is back.", c.app.Release)
		}
	}
	if !c.args.Touched || c.args.Dump == c.app.Release { // else the only copy of the data from before would go, as it belongs to no release
		defer func() { _ = c.prune(ctx, false) }()
	}
	if !c.started {
		return text, SetStackState(ctx, c.Deps, c.stack.ID, state, text)
	}
	return text, c.settle(ctx, state, text)
}

// bringBack can be repeated: the mark goes away before the old release writes to the database again.
func (c *appChange) bringBack(ctx context.Context, running bool) error {
	if c.args.Touched {
		if err := c.startDatabase(ctx, c.config); err != nil {
			return err
		}
		if err := c.loadDump(ctx, cmp.Or(c.args.Dump, c.app.Release)); err != nil {
			return err
		}
		c.args.Touched = false
		if err := c.remember(ctx); err != nil {
			return err
		}
	}
	if !running {
		if err := c.control(ctx, "stop"); err != nil {
			return err
		}
		return c.apply(ctx, c.config, false, c.live())
	}
	if err := c.apply(ctx, c.config, true, c.live()); err != nil {
		return err
	}
	return c.waitUntilHealthy(ctx, c.app.Slot, c.config.HealthPath)
}

// undoFirst leaves a clean start for the next try. A database that was healthy stays, and then the containers only stop.
func (c *appChange) undoFirst(ctx context.Context, cause string) error {
	var problems []error
	if c.started {
		c.showLogs(ctx)
		if c.app.Release == 0 && c.app.DatabaseReady == 0 {
			_, err := c.Agent.StackDelete(ctx, ops.StackDeleteIn{Name: c.stack.Name})
			problems = append(problems, err, c.Store.DeleteSetting(ctx, appVolumesKey(c.site.ID)))
		} else {
			problems = append(problems, c.control(ctx, "stop"))
		}
	}
	return errors.Join(append(problems, c.settle(ctx, StackFailed, cause))...)
}

// recoverApp goes on after the end of the worker cut a release off.
func recoverApp(ctx context.Context, r *Run, a AppReleaseArgs) error {
	err := tryRecovery(ctx, r, a)
	if err != nil {
		err = errors.Join(err, failPendingApp(ctx, r, a.SiteID, err))
	}
	return errors.Join(err, reportRelease(ctx, r, a.SiteID, err))
}

func tryRecovery(ctx context.Context, r *Run, a AppReleaseArgs) error {
	ctx, w, err := openApp(ctx, r, a.SiteID)
	if err != nil {
		return err
	}
	return w.hidden(w.recoverRelease(ctx, a))
}

func (w *appWork) recoverRelease(ctx context.Context, a AppReleaseArgs) (err error) {
	c := &appChange{appWork: w, args: &a, started: true}
	if a.Number == 0 { // nothing had begun
		return errors.Join(errors.New("the panel was restarted before this change began; start it again"), c.cleanRows(ctx))
	}
	if c.row, err = w.Store.GetAppRelease(ctx, db.GetAppReleaseParams{SiteID: a.SiteID, Number: a.Number}); err != nil {
		return fmt.Errorf("load the interrupted release: %w", err)
	}
	if w.app.Release != a.Number {
		return errors.Join(c.fail(ctx, errors.New("the panel was restarted")), c.cleanRows(ctx))
	}
	c.next = w.live()
	if err := ApplySite(ctx, w.Run, a.SiteID); err != nil {
		return fmt.Errorf("release %d is live, but the site could not be switched: %w", a.Number, err)
	}
	return c.finish(ctx)
}

func (c *appChange) cleanRows(ctx context.Context) error {
	return failOpenReleases(context.WithoutCancel(ctx), c.Store.Queries, c.site.ID)
}

// failOpenReleases closes what a killed worker left open. Nothing else works on the app then.
func failOpenReleases(ctx context.Context, q *db.Queries, siteID int64) error {
	return q.CleanAppReleases(ctx, db.CleanAppReleasesParams{Error: "The panel was restarted.", SiteID: siteID})
}

func init() {
	for _, kind := range []string{AppCreate, AppSetUp, AppUpdate, AppSettings, AppSource, AppActivate} {
		Handle(kind, releaseApp)
	}
	Handle(appRecover, recoverApp)
}
