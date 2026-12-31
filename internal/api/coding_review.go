package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/clock"
	"bulwarkcp/internal/coding"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/store/db"
)

// readsReviewLog: the program and the company behind the model write into it. Only an administrator in a browser reads that, no AI.
func readsReviewLog(ctx context.Context) bool {
	return administratorInBrowser(who(ctx)) && !byModel(ctx)
}

func administratorInBrowser(p *auth.Principal) bool {
	return p.Session != nil && p.Token == nil && p.Role().Has(auth.RoleAdmin)
}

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
	installed, err := s.installedTools(ctx)
	if err != nil {
		return nil, err
	}
	choice := coding.Reviewers[max(0, slices.IndexFunc(coding.Reviewers, func(r coding.Reviewer) bool { return installed[r.Tool] != "" }))]
	out := apigen.GetReviewer200JSONResponse{
		Tool: apigen.ReviewTool(choice.Tool), Model: strings.Join(choice.Models[:min(1, len(choice.Models))], ""), Focus: coding.ReviewFocus, DefaultFocus: coding.ReviewFocus,
		Minutes: 10, BudgetUsd: 2, Daily: 20, Busy: len(active) > 0, Tools: reviewerChoices(installed),
	}
	r, err := s.Store.GetReviewer(ctx, w.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	out.Enabled, out.Tool, out.Provider, out.Model, out.Focus = true, apigen.ReviewTool(r.Tool), apigen.ReviewProvider(r.Provider), r.Model, r.Focus
	out.Minutes, out.BudgetUsd, out.Daily = int(r.Minutes), int(r.BudgetUsd), int(r.Daily)
	if r.Day == reviewDay() {
		out.UsedToday = int(r.Runs)
	}
	return out, nil
}

// installedTools has the version of each tool, or nothing.
func (s *Server) installedTools(ctx context.Context) (map[string]string, error) {
	status, err := s.Agent.CodingStatus(ctx, ops.CodingStatusIn{})
	if err != nil {
		return nil, err
	}
	installed := map[string]string{}
	for _, t := range status.Tools {
		installed[t.ID] = t.Version
	}
	return installed, nil
}

func reviewerChoices(installed map[string]string) []apigen.ReviewerChoice {
	return mapAll(coding.Reviewers, func(r coding.Reviewer) apigen.ReviewerChoice {
		tool, _ := coding.Find(r.Tool)
		return apigen.ReviewerChoice{
			Tool: apigen.ReviewTool(r.Tool), Name: tool.Name, Installed: installed[r.Tool] != "", Untested: newerVersion(installed[r.Tool], r.Tried), Vendor: r.Vendor(), Budget: r.Budget,
			Providers: mapAll(r.Providers, func(p string) apigen.ReviewProvider { return apigen.ReviewProvider(p) }), Models: append([]string{}, r.Models...),
		}
	})
}

func (s *Server) SetReviewer(ctx context.Context, in apigen.SetReviewerRequestObject) (apigen.SetReviewerResponseObject, error) {
	b := in.Body
	key := ""
	if b.Key != nil {
		key = *b.Key
	}
	// The agent has the same rules. Checked here, a mistake shows in the form and not in the first review.
	if err := validate.Reviewer(string(b.Tool), string(b.Provider), b.Model); err != nil {
		return nil, badInput("model", "Choose a tool, whose model it uses if it works with any, and a model by the name that its provider gives it.")
	}
	probe := ops.CodingReviewIn{Workspace: "w", Folder: ".", Tool: string(b.Tool), Provider: string(b.Provider), Model: b.Model, Key: "x", Focus: "x", Minutes: b.Minutes, BudgetUsd: b.BudgetUsd}
	if err := probe.Validate(); err != nil || b.Daily < 1 || b.Daily > 100 {
		return nil, badInput("minutes", "Choose limits in the given range.")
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
	installed, err := s.installedTools(ctx)
	if err != nil {
		return nil, err
	}
	if installed[string(b.Tool)] == "" {
		return nil, badInput("tool", "This tool isn't installed. Install it on the page of the coding workspaces first.")
	}
	err = s.Store.Tx(ctx, func(q *db.Queries) error {
		before, err := q.GetReviewer(ctx, w.ID)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		sealed := before.KeyEnc
		if before.Tool != string(b.Tool) || before.Provider != string(b.Provider) { // or the key would go to another company
			sealed = nil
		}
		if key != "" {
			sealed = s.Box.Seal(jobs.ReviewerLabel(w.ID), []byte(key))
		}
		if len(sealed) == 0 {
			return badInput("key", "Enter the API key.")
		}
		return q.SetReviewer(ctx, db.SetReviewerParams{
			WorkspaceID: w.ID, Tool: string(b.Tool), Provider: string(b.Provider), Model: b.Model, KeyEnc: sealed, Focus: b.Focus,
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
	out.At, out.Tool, out.Model, out.Seconds, out.CostCents = r.At, r.Tool, r.Model, int(r.Seconds), int(r.CostCents)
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
