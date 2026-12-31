package jobs

import (
	"strings"
	"testing"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/store/db"
)

func newReviewer(t *testing.T, r *Run, w db.CodingWorkspace) {
	t.Helper()
	if _, err := r.Store.SetWorkspaceState(t.Context(), db.SetWorkspaceStateParams{State: WorkspaceReady, ID: w.ID}); err != nil {
		t.Fatal(err)
	}
	if err := r.Store.SetReviewer(t.Context(), db.SetReviewerParams{
		WorkspaceID: w.ID, Tool: "pi", Provider: "deepseek", Model: "deepseek-flash", KeyEnc: r.Box.Seal(ReviewerLabel(w.ID), []byte("sk-key")), Focus: "bugs", Minutes: 10, BudgetUsd: 2, Daily: 20,
	}); err != nil {
		t.Fatal(err)
	}
}

func TestReviewKeepsTheNewestAnswer(t *testing.T) {
	r, agent := newRun(t)
	w := newWorkspace(t, r, "demo")
	newReviewer(t, r, w)
	problem := "first"
	agent.on("coding.review", func(in map[string]any) (any, error) {
		if in["key"] != "sk-key" || in["focus"] != "bugs" || in["folder"] != "shop" || in["tool"] != "pi" || in["provider"] != "deepseek" || in["model"] != "deepseek-flash" {
			t.Errorf("%v", in)
		}
		return ops.CodingReviewOut{Findings: []ops.ReviewFinding{{File: "a.go", Severity: "small", Problem: problem}}, CostCents: 12, Files: 3, Cut: true}, nil
	})
	for _, problem = range []string{"first", "second"} {
		if err := reviewProject(t.Context(), r, ReviewArgs{Workspace: w.ID, Folder: "shop"}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := r.Store.GetReview(t.Context(), db.GetReviewParams{WorkspaceID: w.ID, Folder: "shop"})
	if err != nil || !strings.Contains(got.Findings, "second") || strings.Contains(got.Findings, "first") || got.CostCents != 12 || got.Cut != 1 {
		t.Errorf("%+v, %v", got, err)
	}
}

func TestSwitchingOffEndsReviews(t *testing.T) {
	r, _ := newRun(t)
	w := newWorkspace(t, r, "demo")
	newReviewer(t, r, w)
	id := enqueued(t, r, ReviewSpec(w, "shop"))
	if err := r.Store.SetReviewJob(t.Context(), db.SetReviewJobParams{JobID: id, JobFolder: "shop", WorkspaceID: w.ID}); err != nil {
		t.Fatal(err)
	}
	if active, err := r.Store.ActiveReviews(t.Context()); err != nil || len(active) != 1 {
		t.Fatalf("%v, %v", active, err)
	}
	if err := CancelReviews(t.Context(), r.Store.Queries, w.ID+1); err != nil {
		t.Fatal(err)
	}
	if job, _ := r.Store.GetJob(t.Context(), id); job.State != "queued" {
		t.Error("a review of another workspace was canceled")
	}
	if err := features.Set(t.Context(), r.Store, codingFeature, true); err != nil {
		t.Fatal(err)
	}
	if err := SwitchOff(t.Context(), r.Store, codingFeature); err != nil {
		t.Fatal(err)
	}
	if job, _ := r.Store.GetJob(t.Context(), id); job.State != "canceled" {
		t.Error(job.State)
	}
}
