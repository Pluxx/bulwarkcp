package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/user"
	"strconv"
	"strings"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/siteops"
	"bulwarkcp/internal/apps"
	"bulwarkcp/internal/lazyre"
	"bulwarkcp/internal/render"
)

type appPrepareIn struct {
	Database string `json:"database"`
}

type appPrepareOut struct {
	// Ours: the tables in the database are left from an interrupted installation.
	Ours bool `json:"ours"`
}

type appActivateIn struct {
	Docroot string `json:"docroot"`
	WebUID  int    `json:"web_uid"`
}

func init() {
	fileOps["app-prepare"] = fileOp(func(ctx context.Context, root *os.Root, in appPrepareIn) (out appPrepareOut, err error) {
		out.Ours, err = siteops.PrepareApp(ctx, root, in.Database)
		return out, err
	})
	fileOps["app-mark"] = fileOp(func(_ context.Context, root *os.Root, in appPrepareIn) (struct{}, error) {
		return struct{}{}, siteops.MarkApp(root, in.Database)
	})
	fileOps["app-activate"] = fileOp(func(ctx context.Context, app *os.Root, in appActivateIn) (struct{}, error) {
		return struct{}{}, inSiteFolder(app, func(site *os.Root) error { return activateApp(ctx, site, in) })
	})
	fileOps["app-discard"] = fileOp(func(_ context.Context, app *os.Root, _ struct{}) (struct{}, error) {
		return struct{}{}, inSiteFolder(app, siteops.DiscardApp)
	})
	Helpers["app-fetch"] = func([]string) error {
		return serviceJob(func(ctx context.Context, in siteops.AppFetchIn) error {
			return answer(siteops.FetchApp(ctx, in, func(line string) { fmt.Fprintln(os.Stderr, line) }))
		})
	}
	Helpers["app-database"] = func([]string) error {
		return serviceJob(func(ctx context.Context, in siteops.ClearDatabaseIn) error {
			return answer(struct{}{}, siteops.ClearDatabase(ctx, in))
		})
	}
	Helpers["app-setup"] = func([]string) error {
		return serviceJob(func(ctx context.Context, in siteops.AppSetupIn) error {
			return answer(struct{}{}, siteops.SetupApp(ctx, in))
		})
	}
}

// inSiteFolder opens the folder above the app. Only root can change its entries.
func inSiteFolder(app *os.Root, do func(site *os.Root) error) error {
	site, err := os.OpenRoot(strings.TrimSuffix(app.Name(), "/app"))
	if err != nil {
		return err
	}
	defer site.Close()
	return do(site)
}

// activateApp lets nginx read the new document root first: files that move into a folder don't take over its access list.
func activateApp(ctx context.Context, site *os.Root, in appActivateIn) error {
	docroot, err := site.OpenRoot("install/" + in.Docroot)
	if err != nil {
		return err
	}
	defer docroot.Close()
	who := "u:" + strconv.Itoa(in.WebUID) + ":rX"
	if _, err := setfacl(ctx, "--recursive", "--physical", "--modify", who+",d:"+who, docroot.Name()); err != nil {
		return fmt.Errorf("give nginx access to the new files: %w", err)
	}
	return siteops.ActivateApp(site, in.Docroot)
}

type appJob struct {
	app      apps.App
	fetch    siteops.AppFetchIn
	setup    siteops.AppSetupIn
	activate appActivateIn
}

// SiteAppInstall builds the app in a folder of its own that takes the place of the app folder for Composer, npm and the
// setup of the app. Visitors get the files only after the setup has ended, so nobody else can claim the site.
func (a *Agent) SiteAppInstall(ctx context.Context, in ops.SiteAppInstallIn) (out ops.SiteAppInstallOut, err error) {
	account, err := user.Lookup("s_" + in.Name)
	if err != nil {
		return out, proto.Errorf("not_found", "there is no site %s", in.Name)
	}
	unlock, err := a.locks.lock(ctx, "site:"+in.Name)
	if err != nil {
		return out, err
	}
	defer unlock()
	if err := notSuspended(in.Name); err != nil {
		return out, err
	}
	if in.Check {
		_, err := asSite[appPrepareOut](ctx, in.Name, "app-prepare", appPrepareIn{})
		return out, err
	}
	site, err := readSite(in.Name)
	if err != nil {
		return out, err
	}
	job, err := newAppJob(site, in)
	if err != nil {
		return out, err
	}
	if job.activate.WebUID, err = webUID(ctx); err != nil {
		return out, err
	}
	database := appPrepareIn{job.setup.Database["DB_NAME"]}
	found, err := asSite[appPrepareOut](ctx, in.Name, "app-prepare", database)
	if err != nil {
		return out, err
	}
	if err := errors.Join(discardApp(ctx, in.Name), makeInstallDir(in.Name, account)); err != nil {
		return out, fmt.Errorf("prepare the folder of the installation: %w", err)
	}
	defer func() { err = errors.Join(err, discardApp(ctx, in.Name)) }()

	if job.app.Admin {
		clear := siteops.ClearDatabaseIn{Site: in.Name, PHP: job.setup.PHP, Database: job.setup.Database, Ours: found.Ours}
		if err := appService(ctx, "app-database", clear, new(struct{}), nil, siteops.AppSetupSandbox(in.Name)); err != nil {
			return out, err
		}
	}
	progress(ctx, "Downloading %s", job.app.Name)
	version, err := fetchApp(ctx, job)
	if err != nil {
		return out, fmt.Errorf("fetch %s: %w", job.app.Name, err)
	}
	progress(ctx, "Setting up %s %s", job.app.Name, version)
	if job.app.Admin { // from here on a killed installation leaves tables
		if _, err := asSite[struct{}](ctx, in.Name, "app-mark", database); err != nil {
			return out, err
		}
	}
	if err := appService(ctx, "app-setup", job.setup, new(struct{}), nil, siteops.AppSetupSandbox(in.Name)); err != nil {
		return out, err
	}
	if _, err := asSite[struct{}](ctx, in.Name, "app-activate", job.activate); err != nil {
		return out, fmt.Errorf("put %s in place: %w", job.app.Name, err)
	}
	out.Version = version
	return out, filesChanged(ctx, in.Name)
}

// newAppJob refuses sites that cannot run the app before anything is downloaded.
func newAppJob(site ops.Site, in ops.SiteAppInstallIn) (job appJob, err error) {
	app, ok := apps.Find(in.App)
	if !ok {
		return job, proto.Errorf("invalid", "the app %s is not known", in.App)
	}
	if site.Kind != app.Kind || site.Docroot != app.Docroot {
		return job, proto.Errorf("invalid", "%s needs a %s site with the public folder %s", app.Name, app.Kind, app.Docroot)
	}
	if render.UsesFrankenPHP(site) && site.PHP.WorkerScript != "" {
		return job, proto.Errorf("invalid", "%s can't be set up as a FrankenPHP worker; clear the worker script first", app.Name)
	}
	job = appJob{
		app: app, activate: appActivateIn{Docroot: app.Docroot},
		fetch: siteops.AppFetchIn{Site: site.Name, App: app.ID, Webapp: in.Webapp},
		setup: siteops.AppSetupIn{Site: site.Name, App: app.ID},
	}
	if app.Kind == "php" {
		if job.fetch.Constraint, err = apps.Constraint(app.ID, site.PHPVersion); err != nil {
			return job, proto.Errorf("invalid", "%s", err)
		}
		job.fetch.PHP, job.setup.PHP = phpProgram(site), phpProgram(site)
	}
	if !app.Admin {
		return job, nil
	}
	if in.Title == "" || in.AdminUser == "" || in.AdminEmail == "" || in.AdminPassword == "" {
		return job, proto.Errorf("invalid", "%s needs a title and an administrator", app.Name)
	}
	if _, err := apps.CheckAdmin(app.ID, in.AdminUser, in.AdminPassword); err != nil {
		return job, proto.Errorf("invalid", "%s", err)
	}
	job.setup.Title, job.setup.User, job.setup.Email, job.setup.Password = in.Title, in.AdminUser, in.AdminEmail, in.AdminPassword
	job.setup.Database, err = databaseOf(site)
	return job, err
}

func webUID(ctx context.Context) (int, error) {
	server, err := nginxServer(ctx)
	if err != nil {
		return 0, err
	}
	web, err := user.Lookup(server.User)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(web.Uid)
}

func makeInstallDir(site string, account *user.User) error {
	uid, err := strconv.Atoi(account.Uid)
	if err != nil {
		return err
	}
	gid, err := strconv.Atoi(account.Gid)
	if err != nil {
		return err
	}
	return ensureFolder(siteops.InstallDir(site), 0o750, uid, gid)
}

// discardApp lets the site user empty the folder, whose files may be links or belong to nobody else.
func discardApp(ctx context.Context, site string) error {
	dir := siteops.InstallDir(site)
	if _, err := os.Lstat(dir); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err := cleanUp(ctx, site, "app-discard", struct{}{}); err != nil {
		return err
	}
	return inParent(dir, func(parent *os.Root, name string) error { return parent.Remove(name) })
}

func appService(ctx context.Context, helper string, in, out any, log func(string), props []string) error {
	reply := &boundedBuffer{max: proto.MaxFrame}
	if err := runService(ctx, helper, in, reply, log, props); err != nil {
		return err
	}
	return readAnswer(bytes.TrimSpace(reply.Bytes()), out)
}

var plainVersion = lazyre.New(`^[0-9A-Za-z.+-]{1,40}$`)

func fetchApp(ctx context.Context, job appJob) (string, error) {
	resolv, err := os.ReadFile("/etc/resolv.conf")
	if err != nil {
		return "", err
	}
	var v siteops.AppVersion
	props := siteops.AppFetchSandbox(job.setup.Site, siteops.Resolvers(string(resolv)))
	if err := appService(ctx, "app-fetch", job.fetch, &v, logLines(ctx), props); err != nil {
		return "", err
	}
	if !plainVersion.MatchString(v.Version) {
		return "", proto.Errorf("failed", "the download has no valid version")
	}
	return v.Version, nil
}
