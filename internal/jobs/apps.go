package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/apps"
	"bulwarkcp/internal/store/db"
)

// AppSetup is what a person chose for a new app. The arguments of a job are stored encrypted.
type AppSetup struct {
	App      string `json:"app"`
	Title    string `json:"title,omitempty"`
	User     string `json:"user,omitempty"`
	Email    string `json:"email,omitempty"`
	Password string `json:"password,omitempty"`
	Webapp   bool   `json:"webapp,omitempty"`
}

type AppArgs struct {
	SiteID int64    `json:"site_id"`
	Setup  AppSetup `json:"setup"`
	// Previous is the config to go back to when the server refuses the one that the app needs.
	Previous string `json:"previous"`
	// Applied is the config that the installation asked for. If the site has another one by now, that one stays.
	Applied string `json:"applied"`
}

// installApp leaves a failed site as it is: online but empty, so the installation can be repeated. undo, if any, brings back
// the settings that the site had before.
func installApp(ctx context.Context, r *Run, siteID int64, in AppSetup, undo func(context.Context) error) error {
	site, err := onlineSite(ctx, r, siteID)
	if err != nil {
		return err
	}
	app, ok := apps.Find(in.App)
	if !ok {
		return fmt.Errorf("the app %s is not known", in.App)
	}
	out, err := r.Agent.SiteAppInstall(ctx, ops.SiteAppInstallIn{
		Name: site.Name, App: app.ID, Title: in.Title, AdminUser: in.User, AdminEmail: in.Email, AdminPassword: in.Password, Webapp: in.Webapp,
	})
	if err != nil {
		err = fmt.Errorf("the site is ready, but %s could not be installed: %w. Try again with More actions, Install an app", app.Name, err)
		clean := context.WithoutCancel(ctx)
		if undo != nil {
			err = errors.Join(err, undo(clean))
		}
		return errors.Join(err, SetSiteState(clean, r.Deps, site.ID, site.State, err.Error()))
	}
	r.Result = fmt.Sprintf("%s %s is installed.", app.Name, out.Version)
	if app.Login != "" {
		r.Result += " Its sign-in page is " + app.Login + "."
	}
	if err := SetSiteState(ctx, r.Deps, site.ID, site.State, ""); err != nil {
		return err
	}
	if err := r.Store.SetSiteApp(ctx, db.SetSiteAppParams{App: app.ID, ID: site.ID}); err != nil {
		return err
	}
	if err := addAppCron(ctx, r, site, app); err != nil {
		return fmt.Errorf("%s is installed, but not its scheduled command: %w", app.Name, err)
	}
	return nil
}

func addAppCron(ctx context.Context, r *Run, site db.Site, app apps.App) error {
	if app.Cron == nil {
		return nil
	}
	command, err := json.Marshal(app.Cron.Command)
	if err != nil {
		return err
	}
	rows, err := r.Store.ListCronJobs(ctx, site.ID)
	if err != nil {
		return err
	}
	for _, c := range rows {
		if c.Command == string(command) { // from an earlier installation
			return applyCron(ctx, r, site, c)
		}
	}
	c := db.CronJob{SiteID: site.ID, Name: app.Cron.Name, Schedule: app.Cron.Schedule, Command: string(command), TimeoutS: app.Cron.TimeoutS}
	if !app.Cron.OnDemand {
		c.Enabled = 1
	}
	err = r.Store.Tx(ctx, func(q *db.Queries) error {
		c, err = AddCron(ctx, q, r.Box, db.CreateCronJobParams{
			SiteID: c.SiteID, Name: c.Name, Schedule: c.Schedule, Command: c.Command, TimeoutS: c.TimeoutS, Enabled: c.Enabled, Alert: 1, CreatedAt: time.Now().Unix(),
		})
		return err
	})
	if err != nil {
		return err
	}
	return errors.Join(applyCron(ctx, r, site, c), cronChanged(ctx, r, site.ID))
}

func init() {
	Handle("site.app", func(ctx context.Context, r *Run, a AppArgs) error {
		site, err := onlineSite(ctx, r, a.SiteID)
		if err != nil {
			return errors.Join(err, restoreConfig(context.WithoutCancel(ctx), r, a.SiteID, a.Applied, a.Previous))
		}
		// Before a site in use gets the settings of the app.
		if _, err := r.Agent.SiteAppInstall(ctx, ops.SiteAppInstallIn{Name: site.Name, App: a.Setup.App, Check: true}); err != nil {
			return errors.Join(err, restoreConfig(context.WithoutCancel(ctx), r, a.SiteID, a.Applied, a.Previous)) // an earlier job may have applied it
		}
		if err := applyOrRevert(ctx, r, SiteArgs{SiteID: a.SiteID, Previous: a.Previous, Applied: a.Applied}); err != nil {
			return err
		}
		if app, _ := apps.Find(a.Setup.App); app.Admin {
			if err := needDatabase(ctx, r, a.SiteID); err != nil {
				return errors.Join(err, restoreConfig(context.WithoutCancel(ctx), r, a.SiteID, a.Applied, a.Previous))
			}
		}
		return installApp(ctx, r, a.SiteID, a.Setup, func(ctx context.Context) error { return restoreConfig(ctx, r, a.SiteID, a.Applied, a.Previous) })
	})
}

// restoreConfig matters for a site in use: the installation refuses it, but by then it has the public folder of the app.
func restoreConfig(ctx context.Context, r *Run, siteID int64, applied, previous string) error {
	if changed, err := revertConfig(ctx, r, siteID, applied, previous); err != nil || !changed {
		return err
	}
	if err := ApplySite(ctx, r, siteID); err != nil {
		return fmt.Errorf("bring back the previous settings: %w", err)
	}
	return nil
}

// revertConfig stores the previous config, unless somebody changed the site since.
func revertConfig(ctx context.Context, r *Run, siteID int64, applied, previous string) (changed bool, err error) {
	err = r.Store.Tx(ctx, func(q *db.Queries) error {
		site, err := q.GetSite(ctx, siteID)
		if err != nil || previous == "" || site.Config == previous || site.Config != applied {
			return err
		}
		changed = true
		return StoreSiteConfig(ctx, q, r.Box, siteID, previous)
	})
	return changed && err == nil, err
}
