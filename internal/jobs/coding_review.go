package jobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/clock"
	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
)

const ReviewKind = "coding.review"

// ReviewerLabel is that of the API key.
func ReviewerLabel(workspace int64) string { return fmt.Sprintf("coding_reviewers:%d:key", workspace) }

type ReviewArgs struct {
	Workspace int64  `json:"workspace"`
	Folder    string `json:"folder"`
}

func ReviewSpec(w db.CodingWorkspace, folder string) Spec {
	return Spec{Kind: ReviewKind, Title: "Check the changes in " + path.Join(w.Name, folder), Lock: ReviewKind, Args: ReviewArgs{Workspace: w.ID, Folder: folder}}
}

func reviewProject(ctx context.Context, r *Run, a ReviewArgs) error {
	w, err := r.Store.GetWorkspace(ctx, a.Workspace)
	if err != nil {
		return fmt.Errorf("find the workspace: %w", err)
	}
	if w.State != WorkspaceReady {
		return errors.New("this workspace is not ready")
	}
	reviewer, err := r.Store.GetReviewer(ctx, w.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return errors.New("the reviewer was switched off meanwhile")
	}
	if err != nil {
		return err
	}
	key, err := r.Box.Open(ReviewerLabel(w.ID), reviewer.KeyEnc)
	if err != nil {
		return err
	}
	begun := time.Now()
	out, err := r.Agent.CodingReview(ctx, ops.CodingReviewIn{
		Workspace: w.Name, Folder: a.Folder, Tool: reviewer.Tool, Provider: reviewer.Provider, Model: reviewer.Model, Key: string(key), Focus: reviewer.Focus,
		Minutes: int(reviewer.Minutes), BudgetUsd: int(reviewer.BudgetUsd),
	})
	if err != nil {
		return err
	}
	findings, err := json.Marshal(out.Findings)
	if err != nil {
		return err
	}
	cut := int64(0)
	if out.Cut {
		cut = 1
	}
	r.Result = fmt.Sprintf("Findings: %d", len(out.Findings))
	return r.Store.SaveReview(context.WithoutCancel(ctx), db.SaveReviewParams{
		WorkspaceID: w.ID, Folder: a.Folder, Tool: reviewer.Tool, Model: reviewer.Model, At: clock.Now().Unix(), Seconds: int64(time.Since(begun).Seconds()),
		CostCents: int64(out.CostCents), Files: int64(out.Files), LeftOut: int64(out.LeftOut), Cut: cut, Findings: string(findings),
	})
}

// CancelReviews ends those of a workspace; 0 means all. Call Wake after the commit.
func CancelReviews(ctx context.Context, q *db.Queries, workspace int64) error {
	active, err := q.ActiveReviews(ctx)
	if err != nil {
		return err
	}
	for _, one := range active {
		if workspace != 0 && one.WorkspaceID != workspace {
			continue
		}
		job, err := q.GetJob(ctx, one.JobID)
		if err != nil {
			return err
		}
		if err := Cancel(ctx, q, job); err != nil {
			return err
		}
	}
	return nil
}

func cancelAllReviews(ctx context.Context, s *store.Store) error {
	err := s.Tx(ctx, func(q *db.Queries) error { return CancelReviews(ctx, q, 0) })
	Wake()
	return err
}

func init() { Handle(ReviewKind, reviewProject) }
