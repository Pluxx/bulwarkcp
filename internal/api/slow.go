package api

import (
	"context"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/api/apigen"
)

const slowPagesHours = 24

func (s *Server) GetSlowPages(ctx context.Context, in apigen.GetSlowPagesRequestObject) (apigen.GetSlowPagesResponseObject, error) {
	site, err := s.site(ctx, in.SiteID, false)
	if err != nil {
		return nil, err
	}
	hours := slowPagesHours
	if in.Params.Hours != nil {
		hours = *in.Params.Hours
	}
	if hours < 1 || hours > 168 {
		return nil, badInput("hours", "Choose 1 to 168 hours.")
	}
	since := max(site.CreatedAt, time.Now().Add(-time.Duration(hours)*time.Hour).Unix())
	res, err := s.Agent.SiteSlowPages(agentCtx(ctx), ops.SiteSlowPagesIn{Name: site.Name, Since: since})
	return apigen.GetSlowPages200JSONResponse{Cut: res.Cut, Pages: mapAll(res.Pages, func(p ops.SlowPage) apigen.SlowPage {
		return apigen.SlowPage{Path: p.Path, Count: p.Count, AvgMs: p.AvgMs, MaxMs: p.MaxMs}
	})}, err
}

func (s *Server) GetSlowQueries(ctx context.Context, in apigen.GetSlowQueriesRequestObject) (apigen.GetSlowQueriesResponseObject, error) {
	engine := "mariadb"
	if in.Params.Engine != nil {
		engine = string(*in.Params.Engine)
	}
	if engineTitles[engine] == "" {
		return nil, badInput("engine", "Choose MariaDB or PostgreSQL.")
	}
	res, err := s.Agent.DBSlowReport(agentCtx(ctx), ops.DBSlowReportIn{Engine: engine})
	return apigen.GetSlowQueries200JSONResponse{NeedsRestart: &res.NeedsRestart, Started: res.Started, Until: res.Until, Queries: mapAll(res.Queries, func(q ops.SlowQuery) apigen.SlowQuery {
		return apigen.SlowQuery{Database: q.Database, Query: q.Query, Count: q.Count, TotalMs: q.TotalMs, MaxMs: q.MaxMs}
	})}, err
}

func (s *Server) SetSlowQueries(ctx context.Context, in apigen.SetSlowQueriesRequestObject) (apigen.SetSlowQueriesResponseObject, error) {
	engine := string(in.Body.Engine)
	if engineTitles[engine] == "" {
		return nil, badInput("engine", "Choose MariaDB or PostgreSQL.")
	}
	note(ctx, "engine", engine)
	note(ctx, "minutes", in.Body.Minutes)
	if in.Body.Minutes == 0 {
		_, err := s.Agent.DBSlowStop(agentCtx(ctx), ops.DBSlowStopIn{Engine: engine})
		return apigen.SetSlowQueries204Response{}, err
	}
	if err := s.engineInstalled(ctx, engine); err != nil {
		return nil, err
	}
	restart := in.Body.Restart != nil && *in.Body.Restart
	note(ctx, "restart", restart)
	_, err := s.Agent.DBSlowStart(agentCtx(ctx), ops.DBSlowStartIn{Engine: engine, Minutes: in.Body.Minutes, SlowerMs: in.Body.SlowerMs, Restart: restart})
	return apigen.SetSlowQueries204Response{}, err
}
