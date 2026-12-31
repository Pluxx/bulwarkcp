package api

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/clock"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/store/db"
)

const (
	studioMost   = 200
	studioRecent = 24 * time.Hour
)

// studioOrder is that of the page: what needs a person first.
var studioOrder = []apigen.StudioItemState{
	apigen.StudioItemStateWaits, apigen.StudioItemStateFailed, apigen.StudioItemStateEnded,
	apigen.StudioItemStateQuiet, apigen.StudioItemStateWorks, apigen.StudioItemStateDone,
}

type studio struct {
	since int64 // what ended before is left out
	awake map[int64]*ops.CodingConsole
	items []apigen.StudioItem
}

// GetStudio asks the agent once, whatever the number of workspaces. It carries no texts of cards or findings.
func (s *Server) GetStudio(ctx context.Context, _ apigen.GetStudioRequestObject) (apigen.GetStudioResponseObject, error) {
	status, err := s.Agent.CodingStatus(ctx, ops.CodingStatusIn{})
	if err != nil {
		return nil, err
	}
	workspaces, err := s.Store.ListWorkspaces(ctx)
	if err != nil {
		return nil, err
	}
	consoles, err := s.Store.ListConsoles(ctx)
	if err != nil {
		return nil, err
	}
	reviewers, err := s.Store.ListReviewers(ctx)
	if err != nil {
		return nil, err
	}
	out := studio{since: clock.Now().Add(-studioRecent).Unix(), awake: map[int64]*ops.CodingConsole{}, items: []apigen.StudioItem{}}
	for i, c := range status.Consoles {
		out.awake[c.ID] = &status.Consoles[i]
	}
	for _, w := range workspaces {
		if w.State != jobs.WorkspaceReady {
			continue
		}
		own := slices.DeleteFunc(slices.Clone(consoles), func(c db.CodingConsole) bool { return c.WorkspaceID != w.ID })
		used := map[int64]bool{}
		if w.Board != 0 {
			cards, err := s.Store.ListCards(ctx, w.ID)
			if err != nil {
				return nil, err
			}
			for _, c := range cards {
				out.card(w, c, own, used)
			}
		}
		for _, c := range own {
			if !used[c.ID] {
				out.console(w, c)
			}
		}
		for _, r := range reviewers {
			if r.WorkspaceID == w.ID {
				if err := s.studioReview(ctx, &out, w, r); err != nil {
					return nil, err
				}
			}
		}
	}
	slices.SortStableFunc(out.items, func(a, b apigen.StudioItem) int {
		return cmp.Or(cmp.Compare(slices.Index(studioOrder, a.State), slices.Index(studioOrder, b.State)), cmp.Compare(b.Since, a.Since))
	})
	return apigen.GetStudio200JSONResponse{Items: out.items[:min(len(out.items), studioMost)]}, nil
}

func (o *studio) add(w db.CodingWorkspace, item apigen.StudioItem) {
	item.WorkspaceID, item.Workspace = w.ID, w.Name
	o.items = append(o.items, item)
}

// awakeState is the rule of placeOf in web/src/lib/features/coding/board/board.ts, its TypeScript twin, with the time it holds since.
func awakeState(c *ops.CodingConsole) (apigen.StudioItemState, int64) {
	switch consoleState(c, time.Now().Unix()) {
	case apigen.CodingConsoleStateWaiting:
		return apigen.StudioItemStateWaits, c.WaitingAt
	case apigen.CodingConsoleStateWorking:
		return apigen.StudioItemStateWorks, c.StartedAt
	}
	return apigen.StudioItemStateQuiet, cmp.Or(c.ActiveAt, c.StartedAt)
}

// card adds a started or lately finished task, and marks the console that a started one uses.
func (o *studio) card(w db.CodingWorkspace, c db.CodingCard, consoles []db.CodingConsole, used map[int64]bool) {
	item := apigen.StudioItem{Kind: apigen.StudioItemKindCard, Title: c.Title, Tool: c.Tool, Folder: c.Folder, CardID: c.ID, ConsoleID: c.ConsoleID}
	switch {
	case c.State == jobs.CardDone && c.DoneAt >= o.since:
		item.State, item.Since = apigen.StudioItemStateDone, c.DoneAt
	case c.State == jobs.CardStarted:
		item.State, item.Since = apigen.StudioItemStateEnded, c.StartedAt
		if slices.ContainsFunc(consoles, func(one db.CodingConsole) bool { return one.ID == c.ConsoleID }) {
			used[c.ConsoleID] = true
			if awake := o.awake[c.ConsoleID]; awake != nil {
				item.State, item.Since = awakeState(awake)
			}
		}
	default:
		return
	}
	o.add(w, item)
}

// console adds one without a task. Nothing records when a console ended, so of those that sleep only the ones that lately called
// for a person are known, with the time of that call.
func (o *studio) console(w db.CodingWorkspace, c db.CodingConsole) {
	item := apigen.StudioItem{Kind: apigen.StudioItemKindConsole, Tool: c.Tool, Folder: c.Folder, ConsoleID: c.ID}
	switch awake := o.awake[c.ID]; {
	case awake != nil:
		item.State, item.Since = awakeState(awake)
	case c.SignaledAt >= o.since:
		item.State, item.Since = apigen.StudioItemStateEnded, c.SignaledAt
	default:
		return
	}
	o.add(w, item)
}

// studioReview shows the last review of a workspace that runs, or that ended lately.
func (s *Server) studioReview(ctx context.Context, out *studio, w db.CodingWorkspace, r db.CodingReviewer) error {
	job, err := s.Store.GetJob(ctx, r.JobID)
	if errors.Is(err, sql.ErrNoRows) || err == nil && job.Kind != jobs.ReviewKind {
		return nil
	}
	if err != nil {
		return err
	}
	item := apigen.StudioItem{Kind: apigen.StudioItemKindReview, Tool: r.Tool, Folder: r.JobFolder, Since: job.FinishedAt}
	switch {
	case job.State == "queued" || job.State == "running":
		item.State, item.Since = apigen.StudioItemStateWorks, cmp.Or(job.StartedAt, job.CreatedAt)
	case job.State == "failed" && job.FinishedAt >= out.since:
		item.State = apigen.StudioItemStateFailed
	case job.State == "done" && job.FinishedAt >= out.since:
		review, err := s.Store.GetReview(ctx, db.GetReviewParams{WorkspaceID: w.ID, Folder: r.JobFolder})
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		var findings []json.RawMessage
		if err := json.Unmarshal([]byte(review.Findings), &findings); err != nil {
			return err
		}
		item.State, item.Tool, item.Findings = apigen.StudioItemStateDone, review.Tool, len(findings)
	default:
		return nil
	}
	out.add(w, item)
	return nil
}
