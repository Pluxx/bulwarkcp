package jobs

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/clock"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/store/db"
)

const codingRun = "coding.run"

type CodingRunArgs struct {
	ConsoleID int64 `json:"console_id"`
	// At is the planned time, so that a job that waited too long does nothing.
	At int64 `json:"at"`
}

func planTime(p db.CodingPlan, from, to time.Time) (time.Time, bool) {
	return plannedRestart(db.StackRestart{Days: p.Days, Minute: p.Minute}, from, to)
}

// runCodingPlans queues the tasks that are due, and ends the runs that took too long.
func runCodingPlans(ctx context.Context, d *Deps, now time.Time) error {
	enabled := features.Enabled(ctx, d.Store, codingFeature)
	plans, err := d.Store.ListCodingPlans(ctx)
	if err != nil {
		return err
	}
	var problems []error
	for _, p := range plans {
		// Also when the agents are switched off: a run must not go on unseen.
		if p.StopAt > 0 && now.Unix() >= p.StopAt {
			problems = append(problems, endCodingRun(ctx, d, p))
		}
		if at, ok := planTime(p, now.Add(-restartGrace), now); ok && enabled && p.Enabled != 0 && at.Unix() > p.DoneAt {
			problems = append(problems, queueCodingRun(ctx, d, p, at))
		}
	}
	return errors.Join(problems...)
}

// endCodingRun does nothing if a person has taken over since the list was read.
func endCodingRun(ctx context.Context, d *Deps, p db.CodingPlan) error {
	n, err := d.Store.ClaimCodingPlanStop(ctx, db.ClaimCodingPlanStopParams{ConsoleID: p.ConsoleID, StopAt: p.StopAt})
	if err != nil || n == 0 {
		return err
	}
	if _, err := d.Agent.CodingConsoleStop(ctx, ops.CodingConsoleStopIn{ID: p.ConsoleID}); err != nil {
		return errors.Join(err, d.Store.SetCodingPlanStop(context.WithoutCancel(ctx), db.SetCodingPlanStopParams{StopAt: p.StopAt, ConsoleID: p.ConsoleID}))
	}
	return PublishCoding(ctx, d)
}

func queueCodingRun(ctx context.Context, d *Deps, p db.CodingPlan, at time.Time) error {
	err := d.Store.Tx(ctx, func(q *db.Queries) error {
		c, err := q.GetConsole(ctx, p.ConsoleID)
		if err != nil {
			return err
		}
		if err := q.SetCodingPlanDone(ctx, db.SetCodingPlanDoneParams{DoneAt: at.Unix(), ConsoleID: p.ConsoleID}); err != nil {
			return err
		}
		_, err = Enqueue(ctx, q, d.Box, Spec{
			Kind: codingRun, Title: "Planned task in " + c.Workspace, Lock: "coding", Actor: "system",
			Args: CodingRunArgs{ConsoleID: p.ConsoleID, At: at.Unix()},
		})
		return err
	})
	if err != nil {
		return err
	}
	Wake()
	return nil
}

// startCodingRun begins a new conversation. It leaves a console alone that is awake: a person or an earlier run is at work there.
func startCodingRun(ctx context.Context, r *Run, a CodingRunArgs) error {
	c, err := r.Store.GetConsole(ctx, a.ConsoleID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	p, err := r.Store.GetCodingPlan(ctx, a.ConsoleID)
	if err != nil {
		return err
	}
	now := clock.Now()
	at := time.Unix(a.At, 0).In(now.Location())
	_, planned := planTime(p, at, at)
	switch {
	case p.Enabled == 0 || !planned || c.WorkspaceState != WorkspaceReady:
		r.Result = "The plan was changed meanwhile, so the task was not started"
		return nil
	case now.Sub(at) > restartGrace:
		r.Result = "The planned time is long over, so the task was not started"
		return nil
	case !features.Enabled(ctx, r.Store, codingFeature):
		return nil
	}
	status, err := r.Agent.CodingStatus(ctx, ops.CodingStatusIn{})
	if err != nil {
		return err
	}
	const wasAwake = "The console was awake, so the task was not started"
	if slices.ContainsFunc(status.Consoles, func(one ops.CodingConsole) bool { return one.ID == c.ID }) {
		r.Result = wasAwake // before the end is stored, which would hit the person or run that is at work there
		return nil
	}
	if held, err := FolderHeld(ctx, r.Store.Queries, c.WorkspaceID, c.Folder); err != nil || held {
		r.Result = "A task of the board is at work in this folder, so the planned one was not started"
		return err
	}
	start := ops.CodingConsoleStartIn{ID: c.ID, Workspace: c.Workspace, Tool: c.Tool, Folder: c.Folder, SleepMinutes: int(c.SleepMinutes), Task: p.Task}
	// The end is stored first: the start can succeed without an answer that arrives here.
	stopAt := now.Add(time.Duration(p.LimitMinutes) * time.Minute).Unix()
	if err := r.Store.SetCodingPlanStop(ctx, db.SetCodingPlanStopParams{StopAt: stopAt, ConsoleID: c.ID}); err != nil {
		return err
	}
	out, err := r.Agent.CodingConsoleStart(ctx, start)
	ctx = context.WithoutCancel(ctx) // from here on it may run, and needs its end
	if !out.Started && (err == nil || ops.ErrorCode(err) != "") {
		_, clearErr := r.Store.ClaimCodingPlanStop(ctx, db.ClaimCodingPlanStopParams{ConsoleID: c.ID, StopAt: stopAt})
		if err == nil {
			r.Result = wasAwake
		}
		return errors.Join(err, clearErr)
	}
	if err != nil {
		return err
	}
	n, err := r.Store.MarkConsoleStarted(ctx, c.ID)
	// Deleted or switched off meanwhile, and nothing in the panel would show it any more; or without an end.
	if err != nil || n == 0 || !features.Enabled(ctx, r.Store, codingFeature) {
		_, stopErr := r.Agent.CodingConsoleStop(ctx, ops.CodingConsoleStopIn{ID: c.ID})
		return errors.Join(err, stopErr)
	}
	return PublishCoding(ctx, r.Deps)
}

func init() {
	Handle(codingRun, startCodingRun)
	EveryApart("planned tasks of agents", 20*time.Second, func(ctx context.Context, d *Deps) (bool, error) {
		plans, err := d.Store.ListCodingPlans(ctx)
		return len(plans) > 0, err
	}, func(ctx context.Context, d *Deps) error { return runCodingPlans(ctx, d, clock.Now()) })
}
