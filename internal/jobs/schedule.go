package jobs

import (
	"context"
	"fmt"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"

	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/history"
)

type task struct {
	name  string
	every time.Duration
	run   func(context.Context, *Deps) error
	next  time.Time

	due  func(context.Context, *Deps) (bool, error) // only of EveryApart
	busy atomic.Bool
}

var tasks []*task

// Every registers background work. Tasks run one after another in a single goroutine, so keep them short and
// enqueue a job for anything slow. Check the feature switch inside, and return early when it is off.
func Every(name string, interval time.Duration, run func(context.Context, *Deps) error) {
	tasks = append(tasks, &task{name: name, every: interval, run: run})
}

// EveryApart is for work that may have to wait for something. When due says that there is some, run gets a goroutine of its own, and
// never a second one meanwhile.
func EveryApart(name string, interval time.Duration, due func(context.Context, *Deps) (bool, error), run func(context.Context, *Deps) error) {
	tasks = append(tasks, &task{name: name, every: interval, run: run, due: due})
}

// RunSchedule blocks until ctx ends.
func RunSchedule(ctx context.Context, d *Deps) {
	var apart sync.WaitGroup
	defer apart.Wait()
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
		if next.due == nil {
			next.work(ctx, d, next.run)
		} else {
			next.startApart(ctx, d, &apart)
		}
		next.next = time.Now().Add(next.every)
	}
}

func (t *task) work(ctx context.Context, d *Deps, run func(context.Context, *Deps) error) {
	limit, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if err := guarded(func() error { return run(limit, d) }); err != nil && ctx.Err() == nil {
		d.Log.Error("scheduled task", "task", t.name, "error", err)
	}
}

func (t *task) startApart(ctx context.Context, d *Deps, all *sync.WaitGroup) {
	if t.busy.Load() {
		return
	}
	due := false
	t.work(ctx, d, func(ctx context.Context, d *Deps) (err error) {
		due, err = t.due(ctx, d)
		return err
	})
	if !due {
		return
	}
	t.busy.Store(true)
	all.Go(func() {
		defer t.busy.Store(false)
		t.work(ctx, d, t.run)
	})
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
			d.Store.DeleteOldRevisions(ctx, now.Add(-history.Keep).Unix()),
			(&auth.Service{Store: d.Store, Box: d.Box}).CleanUp(ctx),
			d.Store.DeleteOldOutages(ctx, now.Add(-outagesKept).Unix()),
			d.Store.DeleteOldPeriods(ctx, now.Add(-outagesKept).Unix()),
			d.Store.DeleteOldCards(ctx, now.AddDate(0, 0, -90).Unix()),
			dropIdleDrives(ctx, d, now),
		} {
			if err != nil {
				return err
			}
		}
		return nil
	})
}
