package api

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/siteconf"
	"bulwarkcp/internal/store/db"
)

const maxActionSites = 100

// RunSiteAction does the same to several sites, one job each. Like ChangePhpVersion, it leaves out what can't take part.
func (s *Server) RunSiteAction(ctx context.Context, in apigen.RunSiteActionRequestObject) (apigen.RunSiteActionResponseObject, error) {
	action := in.Body.Action
	if !action.Valid() {
		return nil, badInput("action", "Choose one of the listed actions.")
	}
	ids := slices.Compact(slices.Sorted(slices.Values(in.Body.SiteIds)))
	if len(ids) == 0 || len(ids) > maxActionSites {
		return nil, badInput("site_ids", "Choose 1 to %d sites.", maxActionSites)
	}
	if slices.ContainsFunc(ids, func(id int64) bool { return !who(ctx).CanSite(id) }) {
		return nil, badInput("site_ids", "Choose only sites you have access to.")
	}
	note(ctx, "sites", ids)
	note(ctx, "action", action)
	out := apigen.RunSiteAction200JSONResponse{Jobs: []apigen.JobRef{}, Skipped: []apigen.SkippedSite{}}
	for _, id := range ids {
		ref, err := s.siteAction(ctx, id, action)
		var reason *Problem
		switch {
		case errors.As(err, &reason):
			out.Skipped = append(out.Skipped, apigen.SkippedSite{SiteID: id, Reason: reason.Message})
		case err != nil:
			return nil, err
		default:
			out.Jobs = append(out.Jobs, ref)
		}
	}
	return out, nil
}

func (s *Server) siteAction(ctx context.Context, id int64, action apigen.SiteActionInputAction) (apigen.JobRef, error) {
	switch action {
	case apigen.SiteActionInputActionBackup:
		return s.backUpNow(ctx, id)
	case apigen.SiteActionInputActionUpdateWordpress:
		return s.updateAllOfWordPress(ctx, id)
	case apigen.SiteActionInputActionRestart:
		if err := s.canRestart(ctx, id); err != nil {
			return apigen.JobRef{}, err
		}
		return s.siteJob(ctx, id, false, "site.restart", "Restart", nil)
	}
	on := action == apigen.SiteActionInputActionMaintenanceOn
	return s.changeConfig(ctx, id, func(site db.Site) (apigen.SiteConfig, error) { return withMaintenance(site, on) })
}

func (s *Server) updateAllOfWordPress(ctx context.Context, id int64) (apigen.JobRef, error) {
	site, err := s.appSite(ctx, id)
	if err != nil {
		return apigen.JobRef{}, err
	}
	c, err := siteconf.Parse(site)
	if err != nil {
		return apigen.JobRef{}, err
	}
	if site.App != "wordpress" || c.Kind != "php" {
		return apigen.JobRef{}, problem(http.StatusConflict, "conflict", "This site has no WordPress that the panel knows of.")
	}
	return s.enqueue(ctx, jobs.WordPressUpdatesSpec(site, "all"))
}

// canRestart refuses sites without a process of their own, and those that are switched off.
func (s *Server) canRestart(ctx context.Context, id int64) error {
	site, err := s.site(ctx, id, false)
	if err != nil {
		return err
	}
	c, err := siteconf.Parse(site)
	switch {
	case err != nil:
		return err
	case site.State == "suspended":
		return errSuspended
	case c.Kind != "php" && c.Kind != "app":
		return problem(http.StatusConflict, "conflict", "This site has no PHP or app to restart.")
	}
	return nil
}

func withMaintenance(site db.Site, on bool) (apigen.SiteConfig, error) {
	c, err := siteconf.Parse(site)
	switch {
	case err != nil:
		return c, err
	case c.Maintenance == on && on:
		return c, problem(http.StatusConflict, "conflict", "This site is in maintenance mode already.")
	case c.Maintenance == on:
		return c, problem(http.StatusConflict, "conflict", "This site is not in maintenance mode.")
	}
	c.Maintenance = on
	return c, nil
}
