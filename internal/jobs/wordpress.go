package jobs

import (
	"context"
	"errors"
	"fmt"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/siteconf"
	"bulwarkcp/internal/store/db"
)

// WordPress is what a person chose for the first administrator. The arguments of a job are stored encrypted.
type WordPress struct {
	Title    string `json:"title"`
	User     string `json:"user"`
	Email    string `json:"email"`
	Password string `json:"password"`
}

type WordPressArgs struct {
	SiteID    int64     `json:"site_id"`
	WordPress WordPress `json:"wordpress"`
	// Previous is the config to go back to when the installation fails.
	Previous string `json:"previous"`
	// Applied is the config that the installation asked for. If the site has another one by now, that one stays.
	Applied string `json:"applied"`
}

// installWordPress leaves a failed site as it is: online but empty, so the installation can be repeated. undo, if any,
// brings back the settings that the site had before.
func installWordPress(ctx context.Context, r *Run, siteID int64, w WordPress, undo func(context.Context) error) error {
	site, err := onlineSite(ctx, r, siteID)
	if err != nil {
		return err
	}
	_, err = r.Agent.SiteWordpress(ctx, ops.SiteWordpressIn{Name: site.Name, Title: w.Title, AdminUser: w.User, AdminEmail: w.Email, AdminPassword: w.Password})
	if err != nil {
		err = fmt.Errorf("the site is ready, but WordPress could not be installed: %w. Try again with More actions, Install WordPress", err)
		clean := context.WithoutCancel(ctx)
		if undo != nil {
			err = errors.Join(err, undo(clean))
		}
		return errors.Join(err, SetSiteState(clean, r.Deps, site.ID, site.State, err.Error()))
	}
	if err := r.Store.SetSiteApp(ctx, db.SetSiteAppParams{App: "wordpress", ID: site.ID}); err != nil {
		return err
	}
	r.Result = "WordPress is installed. Its sign-in page is /wp-login.php."
	return SetSiteState(ctx, r.Deps, site.ID, site.State, "")
}

// appDatabase reports whether the environment of a site leads to a MariaDB database of its own.
func appDatabase(ctx context.Context, r *Run, siteID int64) (bool, error) {
	env, err := r.Store.ListEnv(ctx, siteID)
	if err != nil {
		return false, err
	}
	name := ""
	for _, e := range env {
		if e.Name != "DB_NAME" {
			continue
		}
		value, err := r.Box.Open(siteconf.EnvLabel(siteID, e.Name), e.ValueEnc)
		if err != nil {
			return false, err
		}
		name = string(value)
	}
	if name == "" {
		return false, nil
	}
	rows, err := r.Store.DatabasesOfSite(ctx, &siteID)
	if err != nil {
		return false, err
	}
	for _, d := range rows {
		if d.Name == name && d.Engine == "mariadb" && d.State == DatabaseActive {
			return true, nil
		}
	}
	return false, fmt.Errorf("the variable DB_NAME of the site names %s, which is no MariaDB database of this site. Correct the DB_ variables under Environment, or delete them to get a new database", name)
}

func init() {
	Handle("site.wordpress", func(ctx context.Context, r *Run, a WordPressArgs) error {
		if _, err := onlineSite(ctx, r, a.SiteID); err != nil {
			return errors.Join(err, restoreConfig(context.WithoutCancel(ctx), r, a.SiteID, a.Applied, a.Previous))
		}
		if err := applyOrRevert(ctx, r, SiteArgs{SiteID: a.SiteID, Previous: a.Previous, Applied: a.Applied}); err != nil {
			return err
		}
		undo := func(ctx context.Context) error { return restoreConfig(ctx, r, a.SiteID, a.Applied, a.Previous) }
		if err := needDatabase(ctx, r, a.SiteID); err != nil {
			return errors.Join(err, undo(context.WithoutCancel(ctx)))
		}
		return installWordPress(ctx, r, a.SiteID, a.WordPress, undo)
	})
}

// needDatabase creates the database of an app unless the site has one.
func needDatabase(ctx context.Context, r *Run, siteID int64) error {
	site, err := onlineSite(ctx, r, siteID)
	if err != nil {
		return err
	}
	ready, err := appDatabase(ctx, r, siteID)
	if err != nil || ready {
		return err
	}
	return createSiteDatabase(ctx, r, site, SiteCreateArgs{SiteID: site.ID, Database: "mariadb"})
}
