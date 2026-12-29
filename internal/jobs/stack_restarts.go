package jobs

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/clock"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/recipes"
	"bulwarkcp/internal/store/db"
	catalogfiles "bulwarkcp/recipes"
)

const (
	stackRestart = "stack.restart"
	// restartGrace is how late a planned restart still happens. After that it waits for the next one.
	restartGrace = 30 * time.Minute
	warnTimeout  = 10 * time.Second
)

// warnMinutes is how long before a restart the players are told, the last one first.
var warnMinutes = []int{1, 5, 15}

type StackRestartArgs struct {
	StackID int64 `json:"stack_id"`
	// At is the planned time, so that a job that waited too long does nothing.
	At int64 `json:"at"`
}

// plannedRestart is the first planned time in [from, to], in the time zone of from.
func plannedRestart(plan db.StackRestart, from, to time.Time) (time.Time, bool) {
	for day := -1; day <= 2; day++ {
		at := time.Date(from.Year(), from.Month(), from.Day()+day, 0, int(plan.Minute), 0, 0, from.Location())
		if plan.Days&(1<<at.Weekday()) != 0 && !at.Before(from) && !at.After(to) {
			return at, true
		}
	}
	return time.Time{}, false
}

// planStackRestarts warns the players and queues the restarts that are due.
func planStackRestarts(ctx context.Context, d *Deps, now time.Time) error {
	if !features.Enabled(ctx, d.Store, "docker") {
		return nil
	}
	rows, err := d.Store.ListActiveStackRestarts(ctx)
	if err != nil {
		return err
	}
	var problems []error
	for _, row := range rows {
		if err := planStackRestart(ctx, d, row, now); err != nil { // one stack must not keep the others from theirs
			problems = append(problems, fmt.Errorf("restart of stack %s: %w", row.Name, err))
		}
	}
	return errors.Join(problems...)
}

func planStackRestart(ctx context.Context, d *Deps, row db.ListActiveStackRestartsRow, now time.Time) error {
	plan := row.StackRestart
	if at, ok := plannedRestart(plan, now.Add(-restartGrace), now); ok && at.Unix() > plan.DoneAt {
		return queueRestart(ctx, d, row, at, now)
	}
	if plan.Warn == 0 {
		return nil
	}
	at, ok := plannedRestart(plan, now.Add(time.Second), now.Add(time.Duration(slices.Max(warnMinutes))*time.Minute))
	if !ok || at.Unix() <= plan.DoneAt {
		return nil
	}
	return warnPlayers(ctx, d, row, at, now)
}

// queueRestart marks the time as dealt with, also when it is left out because the whole server restarts. Behind other work on the
// stack the job waits for its turn, and says so if that takes too long.
func queueRestart(ctx context.Context, d *Deps, row db.ListActiveStackRestartsRow, at, now time.Time) error {
	id := row.StackRestart.StackID
	busy, err := restartsSoon(ctx, d, now)
	if err != nil {
		return err
	}
	err = d.Store.Tx(ctx, func(q *db.Queries) error {
		if err := q.SetStackRestartDone(ctx, db.SetStackRestartDoneParams{DoneAt: at.Unix(), StackID: id}); err != nil || busy {
			return err
		}
		_, err := Enqueue(ctx, q, d.Box, Spec{
			Kind: stackRestart, Title: "Planned restart of stack " + row.Name, Lock: StackLock(id), Actor: "system", StackID: &id,
			Args: StackRestartArgs{StackID: id, At: at.Unix()},
		})
		return err
	})
	if err != nil {
		return err
	}
	if busy {
		d.Log.Info("planned restart left out, the server restarts", "stack", row.Name)
		return nil
	}
	Wake()
	return nil
}

// warnPlayers sends the latest warning that is due, once. A game that doesn't take it is restarted all the same.
func warnPlayers(ctx context.Context, d *Deps, row db.ListActiveStackRestartsRow, at, now time.Time) error {
	plan := row.StackRestart
	step := slices.IndexFunc(warnMinutes, func(m int) bool { return !now.Before(at.Add(-time.Duration(m) * time.Minute)) })
	if step < 0 || plan.WarnedFor == at.Unix() && plan.WarnedMin <= int64(warnMinutes[step]) {
		return nil
	}
	recipe, known, err := recipes.Find(catalogfiles.Files, row.Recipe)
	if err != nil || !known || !recipe.Console.CanAnnounce() {
		return err
	}
	busy, err := restartsSoon(ctx, d, now)
	if err != nil || busy {
		return err
	}
	left := int((at.Sub(now) + time.Minute - 1) / time.Minute)
	command, input, err := recipe.Console.Announce(recipes.Warning(plan.Message, left))
	if err != nil {
		return err
	}
	// First noted: players must not read it twice.
	err = d.Store.SetStackRestartWarned(ctx, db.SetStackRestartWarnedParams{WarnedFor: at.Unix(), WarnedMin: int64(warnMinutes[step]), StackID: plan.StackID})
	if err != nil {
		return err
	}
	limited, cancel := context.WithTimeout(ctx, warnTimeout)
	defer cancel()
	_, err = d.Agent.StackExec(limited, ops.StackExecIn{Name: row.Name, Service: recipe.Console.Service, Command: command, Input: input})
	if err != nil { // the answer of the game may hold anything, so it stays out of the log
		d.Log.Warn("the players were not warned of the restart", "stack", row.Name, "code", ops.ErrorCode(err))
	}
	return nil
}

// restartStack never starts a stack: what a person has stopped meanwhile stays stopped.
func restartStack(ctx context.Context, r *Run, a StackRestartArgs) error {
	stack, err := r.Store.GetStack(ctx, a.StackID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	plan, err := r.Store.GetStackRestart(ctx, a.StackID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	at := time.Unix(a.At, 0).In(clock.Now().Location())
	_, planned := plannedRestart(plan, at, at)
	switch {
	case plan.Enabled == 0 || !planned:
		r.Result = "The plan was changed meanwhile, so the stack was not restarted"
	case stack.State != StackActive:
		r.Result = "The stack doesn't run, so it was not restarted"
	case clock.Now().Sub(at) > restartGrace:
		r.Result = "The planned time is long over, so the stack was not restarted"
	default:
		return controlStack(ctx, r, StackControlArgs{StackID: stack.ID, Action: "restart"})
	}
	return nil
}

func init() {
	Handle(stackRestart, restartStack)
	// Often enough for the warning a minute before. Apart, because a game may not answer.
	EveryApart("planned restarts", 20*time.Second, func(ctx context.Context, d *Deps) (bool, error) {
		rows, err := d.Store.ListActiveStackRestarts(ctx)
		return len(rows) > 0, err
	}, func(ctx context.Context, d *Deps) error { return planStackRestarts(ctx, d, clock.Now()) })
}
