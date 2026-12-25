package jobs

import (
	"context"
	"fmt"
	"runtime/debug"
	"time"

	"bulwarkcp/internal/auth"
)

type task struct {
	name  string
	every time.Duration
	run   func(context.Context, *Deps) error
	next  time.Time
}

var tasks []*task

// Every registers background work. Tasks run one after another in a single goroutine, so keep them short and
// enqueue a job for anything slow. Check the feature switch inside, and return early when it is off.
func Every(name string, interval time.Duration, run func(context.Context, *Deps) error) {
	tasks = append(tasks, &task{name: name, every: interval, run: run})
}

// RunSchedule blocks until ctx ends.
func RunSchedule(ctx context.Context, d *Deps) {
	start := time.Now()
	for i, t := range tasks {
		t.next = start.Add(time.Duration(i+1) * 5 * time.Second) // not all at once
	}
	for len(tasks) > 0 {
		next := tasks[0]
		for _, t := range tasks {
			if t.next.Before(next.next) {
				next = t
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Until(next.next)):
		}
		limit, cancel := context.WithTimeout(ctx, 2*time.Minute)
		if err := guarded(func() error { return next.run(limit, d) }); err != nil && ctx.Err() == nil {
			d.Log.Error("scheduled task", "task", next.name, "error", err)
		}
		cancel()
		next.next = time.Now().Add(next.every)
	}
}

// guarded turns a panic into an error, so that one task can't end the worker and the jobs it runs.
func guarded(run func() error) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("internal error: %v\n%s", p, debug.Stack())
		}
	}()
	return run()
}

func init() {
	Every("cleanup", time.Hour, func(ctx context.Context, d *Deps) error {
		now := time.Now()
		for _, err := range []error{
			d.Store.DeleteOldEvents(ctx, now.Add(-time.Hour).Unix()),
			d.Store.DeleteOldJobs(ctx, now.AddDate(0, 0, -90).Unix()),
			d.Store.DeleteOldInvites(ctx, now.Unix()),
			d.Store.DeleteOldAudit(ctx, now.AddDate(-1, 0, 0).Unix()),
			(&auth.Service{Store: d.Store, Box: d.Box}).CleanUp(ctx),
		} {
			if err != nil {
				return err
			}
		}
		return nil
	})
}
