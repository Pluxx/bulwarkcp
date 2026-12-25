package jobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/events"
	"bulwarkcp/internal/siteconf"
	"bulwarkcp/internal/store/db"
)

type RollbackArgs struct {
	SiteID  int64  `json:"site_id"`
	Release string `json:"release"`
}

const releaseFormat = "20060102150405"

// recordDeploy stores the deployed commit. After the first deploy it also moves the document root into "current",
// and returns the config from before so that a refused change can be undone.
func recordDeploy(ctx context.Context, r *Run, siteID int64, commit string) (previous string, err error) {
	err = r.Store.Tx(ctx, func(q *db.Queries) error {
		if err := q.SetDeployed(ctx, db.SetDeployedParams{LastCommit: commit, LastDeployAt: time.Now().Unix(), SiteID: siteID}); err != nil {
			return err
		}
		site, err := q.GetSite(ctx, siteID)
		if err != nil {
			return err
		}
		c, err := siteconf.Parse(site)
		if err != nil {
			return err
		}
		first, _, _ := strings.Cut(c.Docroot, "/")
		if first == "current" || c.Kind != "static" && c.Kind != "php" {
			return nil
		}
		previous, c.Docroot = site.Config, path.Join("current", c.Docroot)
		raw, err := json.Marshal(c)
		if err != nil {
			return err
		}
		return q.SetSiteConfig(ctx, db.SetSiteConfigParams{Config: string(raw), ID: siteID})
	})
	return previous, err
}

func init() {
	// A failed deploy changes nothing: the agent keeps the live release, and the stored commit stays.
	Handle("site.deploy", func(ctx context.Context, r *Run, a SiteArgs) error {
		err := deploy(ctx, r, a)
		if ctx.Err() != nil {
			return err
		}
		return errors.Join(err, reportDeploy(ctx, r, a.SiteID, err))
	})
	Handle("site.rollback", func(ctx context.Context, r *Run, a RollbackArgs) error {
		site, err := liveSite(ctx, r, a.SiteID)
		if err != nil {
			return err
		}
		if _, err := r.Agent.SiteRollback(ctx, ops.SiteRollbackIn{Name: site.Name, Release: a.Release}); err != nil {
			return err
		}
		r.Result = "Release " + a.Release + " is live."
		return events.Publish(ctx, r.Store, events.Event{Type: "site", SiteID: &a.SiteID, Data: map[string]any{"id": a.SiteID}})
	})
}

// DeployAlertKey is the key of the alert about a deploy that nobody watched.
func DeployAlertKey(siteID int64) string { return fmt.Sprintf("deploy:%d", siteID) }

// reportDeploy tells people about a failure that no one was there to see: a push started the deploy, not a person in the panel.
func reportDeploy(ctx context.Context, r *Run, siteID int64, failure error) error {
	if failure == nil {
		return ClearAlert(ctx, r.Deps, DeployAlertKey(siteID))
	}
	if r.Job.UserID != nil {
		return nil
	}
	site, err := r.Store.GetSite(ctx, siteID)
	if err != nil {
		return err
	}
	return RaiseAlert(ctx, r.Deps, Alert{Key: DeployAlertKey(siteID), Severity: "warning", Title: "The deploy of " + site.Name + " failed",
		Detail: "The site keeps running the release from before. The log of the job says why.", SiteID: &siteID})
}

func deploy(ctx context.Context, r *Run, a SiteArgs) error {
	site, err := onlineSite(ctx, r, a.SiteID)
	if err != nil {
		return err
	}
	d, err := r.Store.GetGitDeploy(ctx, a.SiteID)
	if errors.Is(err, sql.ErrNoRows) {
		r.Result = "Git deploy was removed, so nothing was deployed."
		return nil
	}
	if err != nil {
		return err
	}
	in := ops.SiteDeployIn{Name: site.Name, Repository: d.Repository, Ref: d.Ref, Release: time.Now().UTC().Format(releaseFormat), Keep: int(d.Keep)}
	if err := json.Unmarshal([]byte(d.Build), &in.Build); err != nil {
		return err
	}
	if err := json.Unmarshal([]byte(d.Shared), &in.Shared); err != nil {
		return err
	}
	out, err := r.Agent.SiteDeploy(ctx, in)
	if ops.ErrorCode(err) == "conflict" { // release ids count seconds: the previous deploy may have taken this one
		time.Sleep(time.Second)
		in.Release = time.Now().UTC().Format(releaseFormat)
		out, err = r.Agent.SiteDeploy(ctx, in)
	}
	if err != nil {
		return err
	}
	previous, err := recordDeploy(ctx, r, a.SiteID, out.Commit)
	if err != nil {
		return err
	}
	if previous != "" {
		r.Printf("Serving the files of the release from now on")
		if err := applyOrRevert(ctx, r, SiteArgs{SiteID: a.SiteID, Previous: previous}); err != nil {
			return err
		}
	}
	r.Result = "Release " + in.Release + " is live."
	return events.Publish(ctx, r.Store, events.Event{Type: "site", SiteID: &a.SiteID, Data: map[string]any{"id": a.SiteID}})
}
