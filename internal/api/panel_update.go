package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/panelupdate"
	"bulwarkcp/internal/store/db"
)

func (s *Server) GetPanelUpdate(ctx context.Context, _ apigen.GetPanelUpdateRequestObject) (apigen.GetPanelUpdateResponseObject, error) {
	release, errRelease := jobs.GetPanelRelease(ctx, s.Store)
	plan, errPlan := jobs.GetPanelPlan(ctx, s.Store)
	running, errRunning := panelupdate.Current()
	last, errLast := panelupdate.Last()
	if err := errors.Join(errRelease, errPlan, errRunning, errLast); err != nil {
		return nil, err
	}
	out := apigen.GetPanelUpdate200JSONResponse{
		Installed: s.Version, Repository: release.Repository, CheckedAt: release.CheckedAt,
		Plan: apigen.PanelUpdatePlan{Automatic: release.Repository && plan.Automatic, Hour: plan.Hour},
	}
	if release.Offered != s.Version { // the last look may be older than the last update
		out.Offered, out.Security = release.Offered, release.Security
	}
	if release.Problem != "" {
		out.Problem = jobs.PanelIndexProblem(release.Problem)
	}
	if running != nil {
		out.Running, out.Step = true, apigen.PanelUpdateStep(running.Step)
	}
	if last != nil {
		out.Last = &apigen.PanelUpdateResult{From: last.From, To: last.To, Outcome: apigen.PanelUpdateResultOutcome(last.Outcome), Reason: last.Reason, FinishedAt: last.FinishedAt}
	}
	return out, nil
}

func (s *Server) StartPanelUpdate(ctx context.Context, in apigen.StartPanelUpdateRequestObject) (apigen.StartPanelUpdateResponseObject, error) {
	version := in.Body.Version
	if validate.PanelVersion(version) != nil {
		return nil, badInput("version", "This is not a version of BulwarkCP.")
	}
	running, err := panelupdate.Current()
	if err != nil {
		return nil, err
	}
	if running != nil {
		return nil, problem(http.StatusConflict, "running", "An update is running already.")
	}
	release, err := jobs.GetPanelRelease(ctx, s.Store)
	if err != nil {
		return nil, err
	}
	if version == s.Version || version != release.Offered {
		return nil, problem(http.StatusConflict, "not_offered", "This version isn't offered. Reload the page.")
	}
	work, err := jobs.RunningWork(ctx, s.Store)
	if err != nil {
		return nil, err
	}
	force := deref(in.Body.Force)
	if len(work) > 0 && !force {
		return nil, problem(http.StatusConflict, "busy", "This runs right now, and the update would cut it off: %s. Wait for it, or update anyway.", strings.Join(work, ", "))
	}
	note(ctx, "version", version)
	note(ctx, "force", force)
	ref, err := s.enqueueOnce(ctx, jobs.PanelUpdateSpec(version), problem(http.StatusConflict, "running", "An update is running already."), func(*db.Queries) error { return nil })
	return apigen.StartPanelUpdate202JSONResponse(ref), err
}

func (s *Server) SetPanelUpdatePlan(ctx context.Context, in apigen.SetPanelUpdatePlanRequestObject) (apigen.SetPanelUpdatePlanResponseObject, error) {
	next := *in.Body
	if next.Hour < 0 || next.Hour > 23 {
		return nil, badInput("hour", "Choose an hour from 0 to 23.")
	}
	release, err := jobs.GetPanelRelease(ctx, s.Store)
	if err != nil {
		return nil, err
	}
	if next.Automatic && !release.Repository {
		return nil, problem(http.StatusConflict, "no_repository", "The panel was installed from a file, so there is no repository to update it from.")
	}
	note(ctx, "after", next)
	return apigen.SetPanelUpdatePlan204Response{}, jobs.SetPanelPlan(ctx, s.Store, jobs.PanelPlan{Automatic: next.Automatic, Hour: next.Hour})
}
