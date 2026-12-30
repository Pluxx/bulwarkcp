package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/clock"
	"bulwarkcp/internal/coding"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/store/db"
)

func reviewDay() string { return clock.Now().Format("2006-01-02") }

func (s *Server) GetReviewer(ctx context.Context, in apigen.GetReviewerRequestObject) (apigen.GetReviewerResponseObject, error) {
	w, err := s.readyWorkspace(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	active, err := s.Store.ActiveReviews(ctx)
	if err != nil {
		return nil, err
	}
	out := apigen.GetReviewer200JSONResponse{
		Tool: apigen.ReviewerToolClaudeCode, Model: apigen.Sonnet, Focus: coding.ReviewFocus, DefaultFocus: coding.ReviewFocus,
		Minutes: 10, BudgetUsd: 2, Daily: 20, Busy: len(active) > 0,
	}
	r, err := s.Store.GetReviewer(ctx, w.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	out.Enabled, out.Tool, out.Model, out.Focus = true, apigen.ReviewerTool(r.Tool), apigen.ReviewModel(r.Model), r.Focus
	out.Minutes, out.BudgetUsd, out.Daily = int(r.Minutes), int(r.BudgetUsd), int(r.Daily)
	if r.Day == reviewDay() {
		out.UsedToday = int(r.Runs)
	}
	return out, nil
}

func (s *Server) SetReviewer(ctx context.Context, in apigen.SetReviewerRequestObject) (apigen.SetReviewerResponseObject, error) {
	b := in.Body
	key := ""
	if b.Key != nil {
		key = *b.Key
	}
	// The agent has the same rules. Checked here, a mistake shows in the form and not in the first review.
	probe := ops.CodingReviewIn{Workspace: "w", Folder: ".", Tool: string(b.Tool), Model: string(b.Model), Key: "x", Focus: "x", Minutes: b.Minutes, BudgetUsd: b.BudgetUsd}
	if err := probe.Validate(); err != nil || b.Daily < 1 || b.Daily > 100 {
		return nil, badInput("minutes", "Choose one of the tools and models, and limits in the given range.")
	}
	if err := validate.LongText(b.Focus); err != nil || len(b.Focus) > 8000 {
		return nil, badInput("focus", "Say in up to 2000 characters what the reviewer looks for.")
	}
	if key != "" && (len(key) < 8 || validate.CloudCredential(key) != nil) {
		return nil, badInput("key", "This is no API key. Copy it again, without spaces.")
	}
	w, err := s.readyWorkspace(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	err = s.Store.Tx(ctx, func(q *db.Queries) error {
		before, err := q.GetReviewer(ctx, w.ID)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		sealed := before.KeyEnc
		if key != "" {
			sealed = s.Box.Seal(jobs.ReviewerLabel(w.ID), []byte(key))
		}
		if len(sealed) == 0 {
			return badInput("key", "Enter the API key.")
		}
		return q.SetReviewer(ctx, db.SetReviewerParams{
			WorkspaceID: w.ID, Tool: string(b.Tool), Model: string(b.Model), KeyEnc: sealed, Focus: b.Focus,
			Minutes: int64(b.Minutes), BudgetUsd: int64(b.BudgetUsd), Daily: int64(b.Daily),
		})
	})
	if err != nil {
		return nil, err
	}
	s.codingChanged(ctx)
	return apigen.SetReviewer204Response{}, nil
}

func (s *Server) RemoveReviewer(ctx context.Context, in apigen.RemoveReviewerRequestObject) (apigen.RemoveReviewerResponseObject, error) {
	w, err := s.Store.GetWorkspace(ctx, in.ID)
	if err != nil {
		return nil, notFoundOr(err)
	}
	note(ctx, "name", w.Name)
	err = s.Store.Tx(ctx, func(q *db.Queries) error {
		return errors.Join(jobs.CancelReviews(ctx, q, w.ID), q.DeleteReviewer(ctx, w.ID), q.DeleteReviews(ctx, w.ID))
	})
	if err != nil {
		return nil, err
	}
	jobs.Wake()
	s.codingChanged(ctx)
	return apigen.RemoveReviewer204Response{}, nil
}

func (s *Server) GetReview(ctx context.Context, in apigen.GetReviewRequestObject) (apigen.GetReviewResponseObject, error) {
	w, err := s.repository(ctx, in.ID, in.Params.Folder)
	if err != nil {
		return nil, err
	}
	out := apigen.GetReview200JSONResponse{Findings: []apigen.ReviewFinding{}}
	active, err := s.Store.ActiveReviews(ctx)
	if err != nil {
		return nil, err
	}
	for _, one := range active {
		if one.WorkspaceID == w.ID && one.JobFolder == in.Params.Folder {
			out.JobID = one.JobID
		}
	}
	r, err := s.Store.GetReview(ctx, db.GetReviewParams{WorkspaceID: w.ID, Folder: in.Params.Folder})
	if errors.Is(err, sql.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	out.At, out.Model, out.Seconds, out.CostCents = r.At, r.Model, int(r.Seconds), int(r.CostCents)
	out.Files, out.LeftOut, out.Cut = int(r.Files), int(r.LeftOut), r.Cut != 0
	return out, json.Unmarshal([]byte(r.Findings), &out.Findings)
}

func (s *Server) StartReview(ctx context.Context, in apigen.StartReviewRequestObject) (apigen.StartReviewResponseObject, error) {
	folder := in.Body.Folder
	w, err := s.repository(ctx, in.ID, folder)
	if err != nil {
		return nil, err
	}
	ref, err := s.enqueueTx(ctx, func(q *db.Queries) (int64, error) {
		r, err := q.GetReviewer(ctx, w.ID)
		if errors.Is(err, sql.ErrNoRows) {
			return 0, problem(http.StatusConflict, "conflict", "Switch on the reviewer first.")
		}
		if err != nil {
			return 0, err
		}
		active, err := q.ActiveReviews(ctx)
		if err != nil {
			return 0, err
		}
		if len(active) > 0 {
			return 0, problem(http.StatusConflict, "conflict", "A review is running already. There is only one at a time on this server.")
		}
		counted, err := q.CountReview(ctx, db.CountReviewParams{Today: reviewDay(), WorkspaceID: w.ID})
		if err != nil {
			return 0, err
		}
		if counted == 0 {
			return 0, problem(http.StatusConflict, "limit", "The reviewer has reached its %d checks for today. You can raise the limit in the workspace settings.", r.Daily)
		}
		id, err := s.enqueueIn(ctx, q, jobs.ReviewSpec(w, folder))
		if err != nil {
			return 0, err
		}
		return id, q.SetReviewJob(ctx, db.SetReviewJobParams{JobID: id, JobFolder: folder, WorkspaceID: w.ID})
	})
	return apigen.StartReview202JSONResponse(ref), err
}
