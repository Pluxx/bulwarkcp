package api

import (
	"context"
	"database/sql"
	"errors"

	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/store/db"
)

func (s *Server) ListSiteErrors(ctx context.Context, in apigen.ListSiteErrorsRequestObject) (apigen.ListSiteErrorsResponseObject, error) {
	site, err := s.site(ctx, in.SiteID, false)
	if err != nil {
		return nil, err
	}
	rows, err := s.Store.ListSiteErrors(ctx, site.ID)
	if err != nil {
		return nil, err
	}
	checked, err := s.Store.SiteErrorsRead(ctx, site.ID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) { // no rows: the first look hasn't come yet
		return nil, err
	}
	deploy, err := s.Store.GetGitDeploy(ctx, site.ID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	return apigen.ListSiteErrors200JSONResponse{CheckedAt: checked, Errors: mapAll(rows, func(e db.SiteError) apigen.SiteError {
		return apigen.SiteError{
			ID: e.ID, Kind: apigen.SiteErrorKind(e.Kind), Level: apigen.SiteErrorLevel(e.Level), Message: e.Message, Place: e.Place, Count: e.Count,
			FirstAt: e.FirstAt, LastAt: e.LastAt, State: apigen.SiteErrorState(e.State), SinceDeploy: deploy.LastDeployAt > 0 && e.FirstAt >= deploy.LastDeployAt,
		}
	})}, nil
}

func (s *Server) ReadSiteErrors(ctx context.Context, in apigen.ReadSiteErrorsRequestObject) (apigen.ReadSiteErrorsResponseObject, error) {
	site, err := s.site(ctx, in.SiteID, false)
	if err != nil {
		return nil, err
	}
	ref, err := s.enqueue(ctx, jobs.SiteErrorsSpec(site))
	return apigen.ReadSiteErrors202JSONResponse(ref), err
}

func (s *Server) SetSiteError(ctx context.Context, in apigen.SetSiteErrorRequestObject) (apigen.SetSiteErrorResponseObject, error) {
	site, err := s.site(ctx, in.SiteID, false)
	if err != nil {
		return nil, err
	}
	state := string(in.Body.State)
	if state != "open" && state != "done" && state != "ignored" {
		return nil, badInput("state", "Choose open, done or ignored.")
	}
	note(ctx, "error", in.ErrorID)
	note(ctx, "state", state)
	if err := found(s.Store.SetSiteErrorState(ctx, db.SetSiteErrorStateParams{State: state, SiteID: site.ID, ID: in.ErrorID})); err != nil {
		return nil, err
	}
	return apigen.SetSiteError204Response{}, jobs.ClearSiteErrorsAlert(ctx, s.deps(), site.ID)
}
