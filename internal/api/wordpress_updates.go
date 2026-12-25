package api

import (
	"context"
	"database/sql"
	"errors"
	"net/http"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/siteconf"
	"bulwarkcp/internal/store/db"
)

func (s *Server) wordPressState(ctx context.Context, siteID int64) (apigen.WordPressState, error) {
	row, err := s.Store.GetWordPress(ctx, siteID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return apigen.WordPressState{}, err
	}
	return apigen.WordPressState{
		Version: row.Version, CheckedAt: row.CheckedAt, AutoUpdate: row.AutoUpdate != 0,
		Updates: mapAll(fromJSON[[]ops.WordPressUpdate](row.Updates), func(u ops.WordPressUpdate) apigen.WordPressUpdate {
			return apigen.WordPressUpdate{Kind: apigen.WordPressUpdateKind(u.Kind), Name: u.Name, From: u.From, To: u.To}
		}),
	}, nil
}

func (s *Server) GetWordPress(ctx context.Context, in apigen.GetWordPressRequestObject) (apigen.GetWordPressResponseObject, error) {
	if _, err := s.site(ctx, in.SiteID, false); err != nil {
		return nil, err
	}
	out, err := s.wordPressState(ctx, in.SiteID)
	return apigen.GetWordPress200JSONResponse(out), err
}

func (s *Server) SetWordPressUpdates(ctx context.Context, in apigen.SetWordPressUpdatesRequestObject) (apigen.SetWordPressUpdatesResponseObject, error) {
	site, err := s.appSite(ctx, in.SiteID)
	if err != nil {
		return nil, err
	}
	if site.App != "wordpress" {
		return nil, problem(http.StatusConflict, "conflict", "Let the panel look for WordPress in this site first.")
	}
	note(ctx, "auto_update", in.Body.AutoUpdate)
	if err := s.Store.SetWordPressAuto(ctx, db.SetWordPressAutoParams{SiteID: site.ID, AutoUpdate: flag(in.Body.AutoUpdate)}); err != nil {
		return nil, err
	}
	out, err := s.wordPressState(ctx, site.ID)
	return apigen.SetWordPressUpdates200JSONResponse(out), err
}

func (s *Server) UpdateWordPress(ctx context.Context, in apigen.UpdateWordPressRequestObject) (apigen.UpdateWordPressResponseObject, error) {
	if !in.Body.Install.Valid() {
		return nil, badInput("install", "Choose none, minor or all.")
	}
	site, err := s.appSite(ctx, in.SiteID)
	if err != nil {
		return nil, err
	}
	c, err := siteconf.Parse(site)
	if err != nil {
		return nil, err
	}
	if c.Kind != "php" {
		return nil, problem(http.StatusConflict, "conflict", "WordPress needs a PHP site.")
	}
	note(ctx, "install", string(in.Body.Install))
	ref, err := s.enqueue(ctx, jobs.WordPressUpdatesSpec(site, string(in.Body.Install)))
	return apigen.UpdateWordPress202JSONResponse(ref), err
}
