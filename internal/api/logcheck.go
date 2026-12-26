package api

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"net/http"
	"slices"

	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/clock"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/packs/protocol"
	"bulwarkcp/internal/store/db"
)

const logChecksPerMinute = 2 // of all people together: each reads the logs of all sites

func (s *Server) GetLogCheck(ctx context.Context, _ apigen.GetLogCheckRequestObject) (apigen.GetLogCheckResponseObject, error) {
	c, err := jobs.LoadLogCheckConfig(ctx, s.Store)
	if err != nil {
		return nil, err
	}
	ai, err := jobs.LoadAIConfig(ctx, s.Store)
	if err != nil {
		return nil, err
	}
	next, err := c.NextFor(ctx, s.Store, clock.Now())
	if err != nil {
		return nil, err
	}
	running, err := jobs.LogCheckRuns(ctx, s.Store)
	if err != nil {
		return nil, err
	}
	state, _ := s.look(ctx)
	out := apigen.GetLogCheck200JSONResponse{
		Settings: apigen.LogCheckSettings{Every: apigen.LogCheckSettingsEvery(c.Every), Ai: c.AI, Provider: c.Provider, Model: c.Model, Consent: ai.Consent(jobs.ForLogCheck, c.Provider)},
		AiReady:  c.AI && c.Model != "" && ai.May(jobs.ForLogCheck, c.Provider) && state == apigen.PackStateReady,
		AiSends:  logCheckSends, Module: state, Running: running, NextAt: next.Unix(),
	}
	rows, err := s.Store.ListLogChecks(ctx)
	if err != nil {
		return nil, err
	}
	out.Earlier = mapAll(rows[min(len(rows), 1):], func(r db.ListLogChecksRow) apigen.LogCheckResult {
		return logCheckResult(db.LogCheck{ID: r.ID, At: r.At, Planned: r.Planned, Hours: r.Hours, Truncated: r.Truncated, Verdict: r.Verdict, Rules: r.Rules, AiState: r.AiState})
	})
	last, err := s.Store.LastLogCheck(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	out.Last, err = s.showLogCheck(ctx, last)
	return out, err
}

func logCheckResult(c db.LogCheck) apigen.LogCheckResult {
	return apigen.LogCheckResult{
		ID: c.ID, At: c.At, Planned: c.Planned != 0, Hours: c.Hours, Truncated: c.Truncated != 0, Verdict: apigen.LogVerdict(c.Verdict), Rules: apigen.LogVerdict(c.Rules),
		AiState: apigen.LogCheckResultAiState(cmp.Or(c.AiState, string(apigen.LogCheckResultAiStateOff))),
	}
}

func (s *Server) showLogCheck(ctx context.Context, check db.LogCheck) (*apigen.LogCheck, error) {
	rows, err := jobs.LogRowsOf(check)
	if err != nil {
		return nil, err
	}
	sites, err := s.Store.MetricSites(ctx)
	if err != nil {
		return nil, err
	}
	names := map[int64]string{}
	for _, site := range sites {
		names[site.ID] = site.Name
	}
	count := func(r jobs.LogRow) apigen.LogCount { return logCount(r, names) }
	jobs.SortLogRows(rows)
	out := &apigen.LogCheck{Result: logCheckResult(check), Days: check.Days, Counts: mapAll(rows, count)}
	if check.AiState == "" {
		return out, nil
	}
	ai, err := jobs.LogAIOf(check)
	if err != nil {
		return nil, err
	}
	out.Ai = &apigen.LogAi{Provider: ai.Provider, Model: ai.Model, Message: ai.Message, Tries: ai.Tries, Findings: mapAll(ai.Findings, func(f jobs.LogFinding) apigen.LogAiFinding {
		return apigen.LogAiFinding{Note: f.Note, Counts: mapAll(f.Rows, count)}
	})}
	if ai.Verdict != "" {
		out.Ai.Verdict = ptr(apigen.LogVerdict(ai.Verdict))
	}
	if ai.NextAt != 0 {
		out.Ai.NextAt = &ai.NextAt
	}
	return out, nil
}

func logCount(r jobs.LogRow, names map[int64]string) apigen.LogCount {
	out := apigen.LogCount{What: r.What, Title: jobs.LogTitle(r.What), Now: r.Now, Usual: r.Usual, Percent: jobs.LogPercent(r.What), Verdict: apigen.LogVerdict(cmp.Or(r.Rule, protocol.VerdictOK))}
	if r.SiteID != 0 {
		out.SiteID, out.Site = &r.SiteID, ptr(names[r.SiteID])
	}
	return out
}

func (s *Server) RunLogCheck(ctx context.Context, _ apigen.RunLogCheckRequestObject) (apigen.RunLogCheckResponseObject, error) {
	if !s.logChecks.allow("", logChecksPerMinute) {
		return nil, problem(http.StatusTooManyRequests, "too_many", "Too many log checks at once. Wait a minute.")
	}
	id, err := jobs.StartLogCheck(ctx, s.deps(), jobs.Spec{Actor: who(ctx).Name(), UserID: &who(ctx).User.ID})
	if errors.Is(err, jobs.ErrLogCheckRuns) {
		return nil, problem(http.StatusConflict, "busy", "A log check is running already.")
	}
	if err != nil {
		return nil, err
	}
	s.announce(ctx, id)
	return apigen.RunLogCheck202JSONResponse{JobID: id}, nil
}

func (s *Server) UpdateLogCheck(ctx context.Context, in apigen.UpdateLogCheckRequestObject) (apigen.UpdateLogCheckResponseObject, error) {
	b := in.Body
	old, err := jobs.LoadLogCheckConfig(ctx, s.Store)
	if err != nil {
		return nil, err
	}
	if !slices.Contains([]string{jobs.LogCheckDaily, jobs.LogCheckSixHours}, string(b.Every)) {
		return nil, badInput("every", "Choose once a day or every six hours.")
	}
	if err := checkLogCheckAI(b); err != nil {
		return nil, err
	}
	if b.Provider != "" && b.Provider != old.Provider || b.Ai && !old.AI {
		hello, err := s.catalogue(ctx)
		if err != nil {
			return nil, err
		}
		if hello.Provider(b.Provider) == nil {
			return nil, badInput("provider", "Choose one of the listed providers.")
		}
	}
	note(ctx, "every", b.Every)
	note(ctx, "ai", b.Ai)
	note(ctx, "consent", b.Consent)
	note(ctx, "provider", b.Provider)
	note(ctx, "model", b.Model)
	err = jobs.ChangeAI(ctx, s.Store, s.Box, func(q *db.Queries, c jobs.AIConfig) error {
		if b.Ai || b.Consent {
			if err := hasAccess(c, b.Provider); err != nil {
				return err
			}
		}
		if b.Provider != "" {
			if err := jobs.SetAIConsent(ctx, q, c, b.Provider, jobs.ForLogCheck, b.Consent); err != nil {
				return err
			}
		}
		return jobs.SaveLogCheckConfig(ctx, q, jobs.LogCheckConfig{Every: string(b.Every), AI: b.Ai, Provider: b.Provider, Model: b.Model})
	})
	if err != nil {
		return nil, err
	}
	return apigen.UpdateLogCheck204Response{}, s.aiChanged(ctx)
}

func checkLogCheckAI(b *apigen.LogCheckSettings) error {
	switch {
	case b.Ai && b.Provider == "":
		return badInput("provider", "Choose a provider first.")
	case b.Ai && !b.Consent:
		return badInput("consent", "Confirm first that numbers are sent to this provider.")
	case b.Ai || b.Model != "":
		return checkModel("model", b.Model)
	}
	return nil
}
