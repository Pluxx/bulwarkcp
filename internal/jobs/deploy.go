package jobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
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
func recordDeploy(ctx context.Context, r *Run, siteID int64, commit string) (previous, applied string, err error) {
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
		applied = string(raw)
		return StoreSiteConfig(ctx, q, r.Box, siteID, applied)
	})
	return previous, applied, err
}

func init() {
	// A failed deploy changes nothing: the agent keeps the live release, and the stored commit stays. A failed page check goes back to it.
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
		if err := backUpIfWanted(ctx, r, site); err != nil {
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
	d, err := r.Store.GetGitDeploy(ctx, siteID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	detail := "The site keeps running the release from before."
	switch {
	case errors.As(failure, new(liveAnyway)):
		detail = "The new release is live, but its page check failed, and the panel did not go back."
	case d.LastDeployAt == 0:
		detail = "It was the first deploy, so there is no release to go back to."
	}
	return RaiseAlert(ctx, r.Deps, Alert{Key: DeployAlertKey(siteID), Severity: "warning", Title: "The deploy of " + site.Name + " failed", Detail: detail + " The log of the job says why.", SiteID: &siteID})
}

// liveAnyway is the failure of a deploy whose release is live all the same.
type liveAnyway struct{ error }

func (e liveAnyway) Unwrap() error { return e.error }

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
	if err := backUpIfWanted(ctx, r, site); err != nil {
		return err
	}
	before, err := beforeDeploy(ctx, r, site, d)
	if err != nil {
		return err
	}
	now, made, err := release(ctx, r, site, d, before)
	if err != nil {
		return err
	}
	commit := made.Commit
	if err := recordRelease(ctx, r, a.SiteID, now, made); err != nil {
		r.Printf("The commit of release %s is not shown: %v", now, err)
	}
	previous, applied, err := recordDeploy(ctx, r, a.SiteID, commit)
	if err != nil {
		return err
	}
	if previous != "" {
		r.Printf("Serving the files of the release from now on")
		if err := applyOrRevert(ctx, r, SiteArgs{SiteID: a.SiteID, Previous: previous, Applied: applied}); err != nil {
			return err
		}
		before.release = "" // the site served something else until now
	}
	err = checkDeploy(ctx, r, site, d, now, before)
	if err == nil {
		r.Result = "Release " + now + " is live."
	}
	return errors.Join(err, events.Publish(context.WithoutCancel(ctx), r.Store, events.Event{Type: "site", SiteID: &a.SiteID, Data: map[string]any{"id": a.SiteID}}))
}

// recordRelease says in the log what was deployed and keeps it for the list of releases.
func recordRelease(ctx context.Context, r *Run, siteID int64, release string, made ops.SiteDeployOut) error {
	r.Printf("Commit %.7s by %s: %s", made.Commit, made.Author, made.Subject)
	return r.Store.Tx(ctx, func(q *db.Queries) error {
		if err := q.SaveGitRelease(ctx, db.SaveGitReleaseParams{SiteID: siteID, ReleaseID: release, CommitID: made.Commit, Subject: made.Subject, Author: made.Author}); err != nil {
			return err
		}
		return q.PruneGitReleases(ctx, siteID)
	})
}

// release has the agent fetch, build and activate the code. It returns the name of the release.
func release(ctx context.Context, r *Run, site db.Site, d db.GitDeploy, before stateBefore) (name string, made ops.SiteDeployOut, err error) {
	ref, err := fullRef(ctx, r.Store.Queries, d)
	if err != nil {
		return "", made, err
	}
	in := ops.SiteDeployIn{Name: site.Name, Repository: d.Repository, Ref: ref, Release: time.Now().UTC().Format(releaseFormat), Keep: max(int(d.Keep), before.keep)}
	if in.KeyOf, err = KeySite(ctx, r.Store.Queries, d); err != nil {
		return "", made, err
	}
	if err := json.Unmarshal([]byte(d.Build), &in.Build); err != nil {
		return "", made, fmt.Errorf("read the build steps: %w", err)
	}
	if err := json.Unmarshal([]byte(d.Shared), &in.Shared); err != nil {
		return "", made, fmt.Errorf("read the shared paths: %w", err)
	}
	out, err := r.Agent.SiteDeploy(ctx, in)
	if ops.ErrorCode(err) == "conflict" { // release ids count seconds: the previous deploy may have taken this one
		time.Sleep(time.Second)
		in.Release = time.Now().UTC().Format(releaseFormat)
		out, err = r.Agent.SiteDeploy(ctx, in)
	}
	return in.Release, out, err
}

const maxReleases = 20 // that the agent keeps

// stateBefore is what a deploy with a page check can go back to.
type stateBefore struct {
	release string // empty: nothing
	keep    int    // so many releases have to stay for that
	page    error  // the page failed already
}

func beforeDeploy(ctx context.Context, r *Run, site db.Site, d db.GitDeploy) (b stateBefore, err error) {
	if d.CheckPath == "" {
		return b, nil
	}
	list, err := r.Agent.SiteReleases(ctx, ops.SiteReleasesIn{Name: site.Name})
	if err != nil {
		return b, fmt.Errorf("look for the release to go back to: %w", err)
	}
	at := slices.Index(list.Releases, list.Current)
	if at < 0 {
		return b, nil
	}
	// After a rollback there are newer ones than the live release, and the agent keeps the newest.
	b.release, b.keep = list.Current, min(at+2, maxReleases)
	b.page = checkPage(ctx, r.Deps, site.ID, d.CheckPath)
	return b, ctx.Err()
}

// checkDeploy opens the page. If it fails only since the deploy, the release from before comes back.
func checkDeploy(ctx context.Context, r *Run, site db.Site, d db.GitDeploy, now string, before stateBefore) error {
	if d.CheckPath == "" {
		return nil
	}
	r.Printf("Opening %s", d.CheckPath)
	failure := checkPage(ctx, r.Deps, site.ID, d.CheckPath)
	switch {
	case failure == nil:
		return nil
	case ctx.Err() != nil:
		return liveAnyway{fmt.Errorf("release %s is live, but its page was not checked: %w", now, ctx.Err())}
	case before.release == "":
		return liveAnyway{fmt.Errorf("release %s is live, but the page check failed, and there is no release from before to go back to: %w", now, failure)}
	case before.page != nil:
		return liveAnyway{fmt.Errorf("release %s is live. The page check failed, but it did before this deploy, too, so the panel did not go back: %w", now, failure)}
	}
	return goBack(context.WithoutCancel(ctx), r, site, d, now, before.release, failure)
}

func goBack(ctx context.Context, r *Run, site db.Site, d db.GitDeploy, from, to string, failure error) error {
	r.Printf("The page check failed: %v", failure)
	r.Printf("Going back to release %s", to)
	if _, err := r.Agent.SiteRollback(ctx, ops.SiteRollbackIn{Name: site.Name, Release: to}); err != nil {
		return liveAnyway{fmt.Errorf("the page check failed: %w; release %s is still live, because the way back to %s failed: %w", failure, from, to, err)}
	}
	if err := r.Store.SetDeployed(ctx, db.SetDeployedParams{LastCommit: d.LastCommit, LastDeployAt: d.LastDeployAt, SiteID: site.ID}); err != nil {
		return fmt.Errorf("release %s is live again, but the panel could not store its commit: %w", to, err)
	}
	if err := deleteFolder(ctx, r, site.Name, "releases/"+from); err != nil {
		r.Printf("The files of release %s are left: %v", from, err)
	}
	err := fmt.Errorf("the page check failed, so release %s is live again: %w. Changes that the deploy made to the database are not undone", to, failure)
	if still := checkPage(ctx, r.Deps, site.ID, d.CheckPath); still != nil {
		err = fmt.Errorf("%w. The page still fails with the release from before, perhaps because of them: %w", err, still)
	}
	return err
}
