package api

import (
	"context"
	"database/sql"
	"errors"
	"slices"

	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/clock"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/recipes"
	"bulwarkcp/internal/store/db"
)

func (s *Server) SetStackRestart(ctx context.Context, in apigen.SetStackRestartRequestObject) (apigen.SetStackRestartResponseObject, error) {
	row, err := s.stack(ctx, s.Store.Queries, in.ID)
	if err != nil {
		return nil, err
	}
	if err := refuseAppStack(row); err != nil {
		return nil, err
	}
	plan, err := s.restartPlan(row, *in.Body)
	if err != nil {
		return nil, err
	}
	note(ctx, "name", row.Name)
	note(ctx, "enabled", in.Body.Enabled)
	// Saved now: a time that is already over today is not made up for.
	plan.DoneAt = clock.Now().Unix()
	return apigen.SetStackRestart204Response{}, s.Store.SetStackRestart(ctx, plan)
}

func (s *Server) restartPlan(row db.Stack, in apigen.StackRestart) (plan db.SetStackRestartParams, err error) {
	if in.Hour < 0 || in.Hour > 23 || in.Minute < 0 || in.Minute > 59 {
		return plan, badInput("hour", "Choose a time of the day.")
	}
	days := int64(0)
	for _, day := range in.Days {
		if day < 0 || day > 6 {
			return plan, badInput("days", "Choose days of the week.")
		}
		days |= 1 << day
	}
	if days == 0 {
		return plan, badInput("days", "Choose at least one day.")
	}
	if in.Warn {
		recipe, known, err := findRecipe(row.Recipe)
		if err != nil {
			return plan, err
		}
		if !known || !recipe.Console.CanAnnounce() {
			return plan, badInput("warn", "This app can't show messages to its players.")
		}
	}
	// A text is kept while the warning is off, so it must be sound either way.
	if in.Warn || in.Message != "" {
		if err := recipes.CheckWarning(in.Message); err != nil {
			return plan, badInput("message", "%s", sentence(err))
		}
	}
	return db.SetStackRestartParams{
		StackID: row.ID, Enabled: flag(in.Enabled), Days: days, Minute: int64(in.Hour*60 + in.Minute), Warn: flag(in.Warn), Message: in.Message,
	}, nil
}

func restartOut(plan db.StackRestart) *apigen.StackRestart {
	days := []int{}
	for day := range 7 {
		if plan.Days&(1<<day) != 0 {
			days = append(days, day)
		}
	}
	return &apigen.StackRestart{
		Enabled: plan.Enabled != 0, Days: days, Hour: int(plan.Minute / 60), Minute: int(plan.Minute % 60), Warn: plan.Warn != 0, Message: plan.Message,
	}
}

func stackDiskOut(d db.StackDisk) *apigen.StackDisk {
	return &apigen.StackDisk{Volumes: d.Volumes, Images: d.Images, Project: d.Project, MeasuredAt: d.MeasuredAt}
}

// addStored fills in what the other tables know about the stacks.
func (s *Server) addStored(ctx context.Context, stacks []apigen.Stack) error {
	plans, err := s.Store.ListStackRestarts(ctx)
	if err != nil {
		return err
	}
	disks, err := s.Store.ListStackDisks(ctx)
	if err != nil {
		return err
	}
	for i := range stacks {
		if at := slices.IndexFunc(plans, func(p db.StackRestart) bool { return p.StackID == stacks[i].ID }); at >= 0 {
			stacks[i].Restart = restartOut(plans[at])
		}
		if at := slices.IndexFunc(disks, func(d db.StackDisk) bool { return d.StackID == stacks[i].ID }); at >= 0 {
			stacks[i].Disk = stackDiskOut(disks[at])
		}
	}
	return nil
}

// addOwn is addStored for one stack.
func (s *Server) addOwn(ctx context.Context, out *apigen.Stack) error {
	plan, err := s.Store.GetStackRestart(ctx, out.ID)
	if err == nil {
		out.Restart = restartOut(plan)
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	disk, err := s.Store.GetStackDisk(ctx, out.ID)
	if err == nil {
		out.Disk = stackDiskOut(disk)
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	return nil
}

func (s *Server) MeasureStackDisk(ctx context.Context, in apigen.MeasureStackDiskRequestObject) (apigen.MeasureStackDiskResponseObject, error) {
	ref, err := s.enqueueTx(ctx, func(q *db.Queries) (int64, error) {
		row, err := s.stack(ctx, q, in.ID)
		if err != nil {
			return 0, err
		}
		if row.State == jobs.StackPending || row.State == jobs.StackDeleting {
			return 0, errStackNotStarted
		}
		note(ctx, "name", row.Name)
		return s.enqueueIn(ctx, q, jobs.StackSizesSpec(row))
	})
	return apigen.MeasureStackDisk202JSONResponse(ref), err
}

func (s *Server) CleanStack(ctx context.Context, in apigen.CleanStackRequestObject) (apigen.CleanStackResponseObject, error) {
	ref, err := s.enqueueTx(ctx, func(q *db.Queries) (int64, error) {
		row, err := s.ownStack(ctx, q, in.ID)
		if err != nil {
			return 0, err
		}
		if row.State == jobs.StackPending || row.State == jobs.StackDeleting {
			return 0, errStackNotStarted
		}
		note(ctx, "name", row.Name)
		return s.enqueueIn(ctx, q, jobs.StackCleanSpec(row))
	})
	return apigen.CleanStack202JSONResponse(ref), err
}
