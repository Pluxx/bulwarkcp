// Package jobs runs slow work in the worker: one queue in the database, a few at a time, one per resource.
package jobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/events"
	"bulwarkcp/internal/secrets"
	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
	"bulwarkcp/internal/wake"
)

const (
	parallel    = 3
	logFlush    = 250 * time.Millisecond
	argsLabel   = "job"
	maxLogLines = 20000
)

// Spec describes a job to enqueue. Jobs with the same Lock run in order.
type Spec struct {
	Kind, Title, Lock, Actor string
	Args                     any
	SiteID, StackID, UserID  *int64
	After                    time.Time
}

// SiteLock is the Lock for anything that changes a site.
func SiteLock(id int64) string { return fmt.Sprintf("site:%d", id) }

// Enqueue stores a job and wakes the worker. Pass a transaction's queries to tie it to other changes, then call Wake after the commit.
func Enqueue(ctx context.Context, q *db.Queries, box *secrets.Box, s Spec) (int64, error) {
	args, err := box.SealJSON(argsLabel, s.Args)
	if err != nil {
		return 0, err
	}
	var after int64
	if !s.After.IsZero() {
		after = s.After.Unix()
	}
	return q.CreateJob(ctx, db.CreateJobParams{
		Kind: s.Kind, Title: s.Title, ArgsEnc: args, LockKey: s.Lock, SiteID: s.SiteID, StackID: s.StackID, UserID: s.UserID,
		Actor: s.Actor, RunAfter: after, CreatedAt: time.Now().Unix(),
	})
}

func Wake() { wake.Poke(wake.Worker) }

// Deps is what job handlers and scheduled tasks work with.
type Deps struct {
	AIServer string // for tests
	Store    *store.Store
	Box      *secrets.Box
	Agent    *ops.Client
	Log      *slog.Logger
}

// Run is one execution of a job.
type Run struct {
	*Deps
	Job    db.Job
	Result string // shown with the finished job
	mu     sync.Mutex
	lines  []string
	total  int
	timer  *time.Timer
	quiet  bool // drops the progress, see backUpFirst
}

// Printf adds a progress line. Never pass secrets.
func (r *Run) Printf(format string, args ...any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.total++; r.quiet || r.total > maxLogLines {
		return
	}
	r.lines = append(r.lines, strings.ToValidUTF8(fmt.Sprintf(format, args...), "?"))
	if r.timer == nil {
		r.timer = time.AfterFunc(logFlush, r.flush)
	}
}

func (r *Run) flush() {
	r.mu.Lock()
	lines := r.lines
	r.lines, r.timer = nil, nil
	r.mu.Unlock()
	if len(lines) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err := r.Store.Tx(ctx, func(q *db.Queries) error {
		for _, l := range lines {
			if err := q.AddJobLog(ctx, db.AddJobLogParams{JobID: r.Job.ID, Line: l}); err != nil {
				return err
			}
		}
		return nil
	})
	if err == nil {
		err = events.Publish(ctx, r.Store, events.Event{Type: "job.log", SiteID: r.Job.SiteID, AdminOnly: r.Job.SiteID == nil || namesStorage(r.Job.Kind), Data: map[string]any{"id": r.Job.ID, "lines": lines}})
	}
	if err != nil {
		r.Log.Error("job log", "job", r.Job.ID, "error", err)
	}
}

type handler func(ctx context.Context, r *Run, raw []byte) error

var handlers = map[string]handler{}

// Handle registers the handler of a job kind. Call it from an init function; T is the type of Spec.Args.
func Handle[T any](kind string, fn func(ctx context.Context, r *Run, args T) error) {
	if handlers[kind] != nil {
		panic("job kind registered twice: " + kind)
	}
	handlers[kind] = func(ctx context.Context, r *Run, raw []byte) error {
		var args T
		if err := json.Unmarshal(raw, &args); err != nil {
			return fmt.Errorf("job arguments: %w", err)
		}
		return fn(ctx, r, args)
	}
}

// Worker takes jobs from the queue.
type Worker struct {
	*Deps
	mu      sync.Mutex
	running map[int64]context.CancelFunc
}

// Run blocks until ctx ends and running jobs have stopped.
func (w *Worker) Run(ctx context.Context, wakeups <-chan struct{}) error {
	w.running = map[int64]context.CancelFunc{}
	if err := alertInterruptedBackups(ctx, w.Deps); err != nil {
		w.Log.Error("interrupted backups", "error", err)
	}
	if _, err := w.Store.FailInterruptedJobs(ctx, time.Now().Unix()); err != nil {
		return err
	}
	freed := make(chan struct{}, 1)
	var wg sync.WaitGroup
	defer wg.Wait()
	delayed := time.NewTicker(30 * time.Second) // only for jobs with a start time
	defer delayed.Stop()
	for {
		if err := w.cancelRequested(ctx); err != nil && ctx.Err() == nil {
			w.Log.Error("cancel", "error", err)
		}
		for w.count() < parallel {
			job, err := w.Store.ClaimJob(ctx, time.Now().Unix())
			if errors.Is(err, sql.ErrNoRows) {
				break
			}
			if err != nil {
				if ctx.Err() == nil {
					w.Log.Error("claim job", "error", err)
				}
				break
			}
			jobCtx, cancel := context.WithCancel(ctx)
			w.mu.Lock()
			w.running[job.ID] = cancel
			w.mu.Unlock()
			wg.Go(func() {
				w.execute(jobCtx, job)
				cancel()
				w.mu.Lock()
				delete(w.running, job.ID)
				w.mu.Unlock()
				select {
				case freed <- struct{}{}:
				default: // the loop has a signal waiting already
				}
			})
		}
		if w.count() >= parallel {
			if err := w.answerPings(ctx); err != nil && ctx.Err() == nil {
				w.Log.Error("health check", "error", err)
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-wakeups:
		case <-freed:
		case <-delayed.C:
		}
	}
}

// answerPings does the health check's jobs while long ones take all places: otherwise anyone with a few slow jobs could make a new
// version look broken.
func (w *Worker) answerPings(ctx context.Context) error {
	search := db.ListJobsParams{State: new("queued")}
	for {
		queued, err := w.Store.ListJobs(ctx, search)
		if err != nil || len(queued) == 0 {
			return err
		}
		for _, job := range queued {
			if job.Kind == PingKind {
				w.execute(ctx, job)
			}
		}
		search.Before = &queued[len(queued)-1].ID // the list comes in parts
	}
}

func (w *Worker) count() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.running)
}

func (w *Worker) cancelRequested(ctx context.Context) error {
	ids, err := w.Store.CanceledRunningJobs(ctx)
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, id := range ids {
		if cancel := w.running[id]; cancel != nil {
			cancel()
		}
	}
	return err
}

func (w *Worker) execute(ctx context.Context, job db.Job) {
	r := &Run{Deps: w.Deps, Job: job}
	PublishJob(ctx, w.Store, job)
	ctx = ops.WithActor(ctx, job.Actor)
	ctx = ops.WithLog(ctx, func(line string) { r.Printf("%s", line) })
	err := w.call(ctx, r)
	canceled := ctx.Err() != nil
	r.flush()

	job.State, job.Error, job.FinishedAt, job.Result = "done", "", time.Now().Unix(), r.Result
	switch {
	case err != nil && canceled:
		job.State, job.Error = "canceled", "Canceled"
	case err != nil:
		job.State, job.Error = "failed", err.Error()
	}
	done, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	// A job left "running" would hold its lock until the next restart.
	for try := range 5 {
		err := w.Store.FinishJob(done, db.FinishJobParams{State: job.State, Error: job.Error, Result: job.Result, FinishedAt: job.FinishedAt, ID: job.ID})
		if err == nil {
			break
		}
		w.Log.Error("finish job", "job", job.ID, "error", err)
		time.Sleep(time.Duration(try) * 500 * time.Millisecond)
	}
	PublishJob(done, w.Store, job)
	measureAfter(ctx, w.Deps, job)
}

func (w *Worker) call(ctx context.Context, r *Run) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("internal error: %v", p)
			w.Log.Error("job panicked", "job", r.Job.ID, "kind", r.Job.Kind, "panic", p)
		}
	}()
	fn := handlers[r.Job.Kind]
	if fn == nil {
		return fmt.Errorf("unknown kind of job %q", r.Job.Kind)
	}
	raw, err := r.Box.Open(argsLabel, r.Job.ArgsEnc)
	if err != nil {
		return err
	}
	return fn(ctx, r, raw)
}

// namesStorage: the output of backup jobs names the repository, which customers of the site must not learn.
func namesStorage(kind string) bool { return strings.HasPrefix(kind, "backup.") }

// PublishJob tells open pages about the state of a job.
func PublishJob(ctx context.Context, s *store.Store, j db.Job) {
	reason := j.Error
	if reason != "" && namesStorage(j.Kind) {
		reason = "Open the job to see why."
	}
	_ = events.Publish(ctx, s, events.Event{Type: "job", SiteID: j.SiteID, AdminOnly: j.SiteID == nil, Data: map[string]any{
		"id": j.ID, "kind": j.Kind, "title": j.Title, "state": j.State, "error": reason, "site_id": j.SiteID, "stack_id": j.StackID,
	}})
}
