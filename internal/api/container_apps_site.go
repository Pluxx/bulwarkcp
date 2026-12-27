package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/store/db"
)

// What other pages can't do with a site or a stack that belongs to an app, and what is different there.
var (
	errAppSite  = &Problem{Status: http.StatusConflict, Code: "container_app", Message: "This site belongs to an app. Do this on the page of the app."}
	errAppStack = &Problem{Status: http.StatusConflict, Code: "container_app", Message: "This stack belongs to an app. Do this on the page of the app."}
	errAppAdmin = &Problem{Status: http.StatusForbidden, Code: "forbidden", Message: "Only an administrator can change where the code of an app comes from."}
	errAppImage = &Problem{Status: http.StatusConflict, Code: "container_app", Message: "This app runs an image, so it has no repository."}
)

// siteApp is nil for a site without an app.
func siteApp(ctx context.Context, q *db.Queries, siteID int64) (*db.App, error) {
	app, err := q.GetApp(ctx, siteID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &app, err
}

func refuseAppSite(ctx context.Context, q *db.Queries, siteID int64) error {
	app, err := siteApp(ctx, q, siteID)
	if err == nil && app != nil {
		err = errAppSite
	}
	return err
}

func refuseAppStack(stack db.Stack) error {
	if stack.Recipe == jobs.AppRecipe {
		return errAppStack
	}
	return nil
}

// ownStack is an idle stack that people change themselves.
func (s *Server) ownStack(ctx context.Context, q *db.Queries, id int64) (db.Stack, error) {
	row, err := s.stack(ctx, q, id)
	if err == nil {
		err = refuseAppStack(row)
	}
	if err != nil {
		return row, err
	}
	return s.idleStack(ctx, q, id)
}

// keepAppConfig refuses to change what the settings of the app decide. A request that leaves them out keeps them.
func keepAppConfig(ctx context.Context, q *db.Queries, siteID int64, old apigen.SiteConfig, next *apigen.SiteConfig) error {
	app, err := siteApp(ctx, q, siteID)
	if err != nil || app == nil {
		return err
	}
	if next.UploadMb == nil {
		next.UploadMb = old.UploadMb
	}
	if next.Streaming == nil {
		next.Streaming = old.Streaming
	}
	if next.Kind != old.Kind || next.Port != old.Port || deref(next.UploadMb) != deref(old.UploadMb) || deref(next.Streaming) != deref(old.Streaming) {
		return errAppSite
	}
	return nil
}

// alignApp gives an app the new limits of its customer, if it still has the old ones. The job starts nothing that doesn't run.
func (s *Server) alignApp(ctx context.Context, q *db.Queries, site db.Site, old, next apigen.Limits) ([]int64, error) {
	app, err := siteApp(ctx, q, site.ID)
	if err != nil || app == nil || old == next {
		return nil, err
	}
	if c := fromJSON[apigen.AppConfig](app.Config); c.Limits != old && c.Limits != jobs.WithLimits(c, old).Limits {
		return nil, nil
	}
	id, err := s.enqueueIn(ctx, q, jobs.AppSpec(jobs.AppSettings, "Change the limits of the app "+site.Name, *app, jobs.AppReleaseArgs{SiteID: site.ID, Limits: &next}))
	if err != nil {
		return nil, err
	}
	return []int64{id}, nil
}

// pushedToApp queues an update for a push to the branch or tag of the app. Other branches mean nothing here: apps have no previews.
func (s *Server) pushedToApp(ctx context.Context, app db.App, deploy db.GitDeploy, refs []pushedRef) error {
	ref, ok := followed(deploy, refs)
	if !ok || fromJSON[apigen.AppConfig](app.Config).Source != apigen.AppConfigSourceGit {
		return nil
	}
	stack, err := s.Store.GetStack(ctx, app.StackID)
	if err != nil {
		return err
	}
	if stack.State == jobs.StackStopped {
		return problem(http.StatusConflict, "stopped", "This app is stopped. Start it first.")
	}
	if len(ref.commit) > maxCommit {
		ref.commit = ""
	}
	if known, err := s.knownPush(ctx, app, stack, ref.commit); err != nil || known {
		return err
	}
	if err := ownersHaveStorage(ctx, s.Store.Queries, app.SiteID); err != nil {
		return err
	}
	_, err = s.queueAppUpdate(ctx, "webhook", jobs.AppReleaseArgs{SiteID: app.SiteID, Commit: ref.commit})
	return err
}

const maxCommit = 64 // SHA-256

// knownPush: the app has this commit already, or is about to get it. Anybody who recorded a push could send it again and again. After a
// failure a repeated push is a way to try again.
func (s *Server) knownPush(ctx context.Context, app db.App, stack db.Stack, commit string) (bool, error) {
	if commit == "" {
		return false, nil
	}
	announced, working, err := s.openUpdate(ctx, app.SiteID)
	if err != nil {
		return false, err
	}
	if working && announced != "" {
		return announced == commit, nil
	}
	releases, err := s.Store.ListAppReleases(ctx, app.SiteID)
	if err != nil {
		return false, fmt.Errorf("list the releases of the app: %w", err)
	}
	if working { // somebody else than a push started it, so only its release knows the commit
		return len(releases) > 0 && releases[0].State == string(apigen.AppReleaseStateWorking) && releases[0].CommitID == commit, nil
	}
	if stack.State == jobs.StackFailed || len(releases) == 0 || releases[0].State == string(apigen.AppReleaseStateFailed) {
		return false, nil
	}
	return slices.ContainsFunc(releases, func(r db.AppRelease) bool { return r.Number == app.Release && r.CommitID == commit }), nil
}

// openUpdate looks for the newest update that waits or runs, and for the commit that a push announced for it.
func (s *Server) openUpdate(ctx context.Context, siteID int64) (commit string, found bool, err error) {
	open, err := s.Store.OpenJobsOfSite(ctx, &siteID)
	if err != nil {
		return "", false, fmt.Errorf("list the tasks of the app: %w", err)
	}
	for _, job := range slices.Backward(open) {
		if job.Kind == jobs.AppUpdate && job.Cancel == 0 {
			commit, err = jobs.PushedCommit(s.Box, job)
			return commit, true, err
		}
	}
	return "", false, nil
}

// gitApp is the app of a site that has its code from a repository, or nil for a site without an app.
func (s *Server) gitApp(ctx context.Context, siteID int64, change bool) (*db.App, error) {
	app, err := siteApp(ctx, s.Store.Queries, siteID)
	switch {
	case err != nil || app == nil:
		return nil, err
	case change && !unrestricted(ctx):
		return nil, errAppAdmin
	case fromJSON[apigen.AppConfig](app.Config).Source != apigen.AppConfigSourceGit:
		return nil, errAppImage
	}
	return app, nil
}

// gitSite is a site with settings for a repository: one that receives code, or that of an app.
func (s *Server) gitSite(ctx context.Context, siteID int64, change bool) (site db.Site, isApp bool, err error) {
	app, err := s.gitApp(ctx, siteID, change)
	if err != nil {
		return site, false, err
	}
	if app == nil {
		site, err = s.codeSite(ctx, siteID)
		return site, false, err
	}
	site, err = s.site(ctx, siteID, false)
	return site, true, err
}

// formerGitSite is the site of an app that runs an image now, but still has the repository from before. Changing that is the first step
// back to it. Until then nothing builds from it.
func (s *Server) formerGitSite(ctx context.Context, siteID int64) (db.Site, error) {
	site, err := s.site(ctx, siteID, false)
	if err != nil {
		return site, err
	}
	if _, err = s.Store.GetGitDeploy(ctx, siteID); errors.Is(err, sql.ErrNoRows) {
		err = errAppImage
	}
	return site, err
}

func (s *Server) gitOutOf(ctx context.Context, site db.Site, app bool) (apigen.GitDeploy, error) {
	if app {
		return s.appGitOut(ctx, site)
	}
	return s.gitOut(ctx, site)
}

// appGitOut leaves out what only matters to those who may change it.
func (s *Server) appGitOut(ctx context.Context, site db.Site) (out apigen.GitDeploy, err error) {
	deploy, err := s.Store.GetGitDeploy(ctx, site.ID)
	if err != nil {
		return out, notFoundOr(err)
	}
	out = apigen.GitDeploy{
		Ref: deploy.Ref, LastCommit: deploy.LastCommit, LastDeployAt: deploy.LastDeployAt, Keep: int(deploy.Keep),
		Build: []string{}, Shared: []string{}, Releases: []string{}, AvailableSteps: []string{},
	}
	if !unrestricted(ctx) {
		return out, nil
	}
	out.Repository, out.WebhookURL, out.WebhookSecretSet = deploy.Repository, s.hookURL(ctx, site.ID), len(deploy.WebhookEnc) > 0
	key, err := s.Agent.SiteDeployKey(agentCtx(ctx), ops.SiteDeployKeyIn{Name: site.Name})
	out.DeployKey = key.PublicKey
	return out, err
}

// confirmOtherCode asks for the same confirmation as runsOtherCode: the next update builds what is there.
func (s *Server) confirmOtherCode(ctx context.Context, siteID int64, next apigen.GitDeployInput) error {
	old, err := s.Store.GetGitDeploy(ctx, siteID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if old.Repository == next.Repository && old.Ref == next.Ref || approverConfirmed(ctx) {
		return nil
	}
	return s.recentlyConfirmed(ctx, who(ctx))
}

// checkAppGit refuses what only sites with files have: an app is built in a container, and its health check is in its settings.
func checkAppGit(in apigen.GitDeployInput) error {
	switch {
	case len(in.Build) > 0:
		return badInput("build", "An app is built with its Dockerfile, not with build steps.")
	case len(in.Shared) > 0:
		return badInput("shared", "An app keeps its files in volumes.")
	case deref(in.CheckPath) != "":
		return badInput("check_path", "The health path is in the settings of the app.")
	case in.Previews != nil && in.Previews.Enabled:
		return badInput("previews", "There are no previews of apps.")
	}
	return checkGitDeploy(in)
}
