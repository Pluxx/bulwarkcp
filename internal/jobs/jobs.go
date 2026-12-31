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
	"bulwarkcp/internal/history"
	"bulwarkcp/internal/secrets"
	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
	"bulwarkcp/internal/wake"
)

const (
	parallel    = 3
	urgent      = 2 // more places for urgent jobs. Alerts share a lock and take one of them at most
	logFlush    = 250 * time.Millisecond
	argsLabel   = "job"
	maxLogLines = 20000

	interruptedText = "The panel restarted while this job was running. Start it again."
)

var errCanceled = errors.New("canceled")

// stopping tells the end of the worker from a person who canceled the job.
func stopping(ctx context.Context) bool {
	return ctx.Err() != nil && !errors.Is(context.Cause(ctx), errCanceled)
}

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
	lock, err := lockOf(ctx, q, s)
	if err != nil {
		return 0, err
	}
	var after int64
	if !s.After.IsZero() {
		after = s.After.Unix()
	}
	return q.CreateJob(ctx, db.CreateJobParams{
		Kind: s.Kind, Title: s.Title, ArgsEnc: args, LockKey: lock, SiteID: s.SiteID, StackID: s.StackID, UserID: s.UserID,
		Actor: s.Actor, RunAfter: after, CreatedAt: time.Now().Unix(),
	})
}

func Wake() { wake.Poke(wake.Worker) }

// Deps is what job handlers and scheduled tasks work with.
type Deps struct {
	Store  *store.Store
	Box    *secrets.Box
	Agent  *ops.Client
	Log    *slog.Logger
	Module *Module // nil for the one of this process
	// Scripts is nil outside of tests.
	Scripts ScriptRunner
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
		err = r.publishLog(ctx, lines)
	}
	if err != nil {
		r.Log.Error("job log", "job", r.Job.ID, "error", err)
	}
}

// publishLog: the log of a copy from a drive names private files, so its lines are for the person who started it only.
// Those of a review are marked, because the API gives them to no program.
func (r *Run) publishLog(ctx context.Context, lines []string) error {
	data := map[string]any{"id": r.Job.ID, "lines": lines}
	if r.Job.Kind == DriveCopyKind {
		if r.Job.UserID == nil {
			return nil
		}
		data["only"] = *r.Job.UserID
	}
	if r.Job.Kind == ReviewKind {
		data["review"] = true
	}
	return events.Publish(ctx, r.Store, events.Event{Type: "job.log", SiteID: r.Job.SiteID, AdminOnly: r.Job.SiteID == nil || namesStorage(r.Job.Kind), Data: data})
}

type handler func(ctx context.Context, r *Run, raw []byte) error

var handlers = map[string]handler{}

// Handle registers the handler of a job kind. Call it from an init function; T is the type of Spec.Args.
func Handle[T any](kind string, fn func(ctx context.Context, r *Run, args T) error) {
	if handlers[kind] != nil {
		panic("job kind registered twice: " + kind)
	}
	handlers[kind] = decoded(fn)
}

// decoded gives fn the arguments that are stored with the job.
func decoded[T any](fn func(ctx context.Context, r *Run, args T) error) handler {
	return func(ctx context.Context, r *Run, raw []byte) error {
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
	mu         sync.Mutex
	running    map[int64]context.CancelCauseFunc
	unfinished []db.Job // over, but the database didn't take it
}

// Run blocks until ctx ends and running jobs have stopped.
func (w *Worker) Run(ctx context.Context, wakeups <-chan struct{}) error {
	w.running = map[int64]context.CancelCauseFunc{}
	if err := alertInterruptedBackups(ctx, w.Deps); err != nil {
		w.Log.Error("interrupted backups", "error", err)
	}
	if err := pickUpInterrupted(ctx, w.Deps); err != nil {
		w.Log.Error("interrupted jobs", "error", err)
	}
	if _, err := w.Store.FailInterruptedJobs(ctx, db.FailInterruptedJobsParams{Error: interruptedText, FinishedAt: time.Now().Unix()}); err != nil {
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
		w.finishLate()
		w.start(ctx, &wg, freed)
		select {
		case <-ctx.Done():
			return nil
		case <-wakeups:
		case <-freed:
		case <-delayed.C:
		}
	}
}

// start fills the free places. The last ones are for urgent jobs only: anyone can start a few slow ones, which must not hold up an alert
// or the look for running work before a restart, or make a new version of the panel look broken.
func (w *Worker) start(ctx context.Context, wg *sync.WaitGroup, freed chan<- struct{}) {
	for w.count() < parallel+urgent {
		claim := w.Store.ClaimJob
		if w.count() >= parallel {
			claim = w.Store.ClaimUrgentJob
		}
		job, err := claim(ctx, time.Now().Unix())
		if errors.Is(err, sql.ErrNoRows) {
			return
		}
		if err != nil {
			if ctx.Err() == nil {
				w.Log.Error("claim job", "error", err)
			}
			return
		}
		jobCtx, cancel := context.WithCancelCause(ctx)
		w.mu.Lock()
		w.running[job.ID] = cancel
		w.mu.Unlock()
		wg.Go(func() {
			w.work(ctx, jobCtx, job)
			cancel(nil)
			w.mu.Lock()
			delete(w.running, job.ID)
			w.mu.Unlock()
			select {
			case freed <- struct{}{}:
			default: // the loop has a signal waiting already
			}
		})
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
			cancel(errCanceled)
		}
	}
	return err
}

// work measures with the context of the worker: canceling a copy must not cancel its measurement, but the end of the worker does.
func (w *Worker) work(ctx, jobCtx context.Context, job db.Job) {
	if job, stopped := w.execute(jobCtx, job); !stopped {
		measureAfter(ops.WithActor(ctx, job.Actor), w.Deps, job)
	}
}

// execute returns the finished job, and whether the worker is about to end.
func (w *Worker) execute(ctx context.Context, job db.Job) (finished db.Job, stopped bool) {
	r := &Run{Deps: w.Deps, Job: job}
	PublishJob(ctx, w.Store, job)
	ctx = history.By(ops.WithActor(ctx, job.Actor), job.Actor)
	ctx = ops.WithLog(ctx, func(line string) { r.Printf("%s", line) })
	err := w.call(ctx, r)
	canceled := ctx.Err() != nil // before the log is written, which takes a moment
	stopped = stopping(ctx)
	if err != nil && stopped {
		r.Printf("%v", err)
	}
	r.flush()

	job.State, job.Error, job.FinishedAt, job.Result = "done", "", time.Now().Unix(), r.Result
	switch {
	case job.Cancel != 0 && err == nil: // before it started
		job.State, job.Error = "canceled", "Canceled"
	case job.Cancel != 0:
		job.State, job.Error = "failed", err.Error()
	case err != nil && stopped:
		job.State, job.Error = "failed", interruptedText
	case err != nil && canceled:
		job.State, job.Error = "canceled", "Canceled"
	case err != nil:
		job.State, job.Error = "failed", err.Error()
	}
	w.finish(job)
	return job, stopped
}

const (
	finishTries = 3
	finishLimit = 15 * time.Second // longer than the database waits for a lock
)

// finish leaves a job that can't be stored to the loop: "running", it would hold its lock until the next restart.
func (w *Worker) finish(job db.Job) {
	for try := range finishTries {
		time.Sleep(time.Duration(try) * 500 * time.Millisecond)
		err := w.storeFinished(job)
		if err == nil {
			return
		}
		w.Log.Error("finish job", "job", job.ID, "error", err)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.unfinished = append(w.unfinished, job)
}

func (w *Worker) storeFinished(job db.Job) error {
	ctx, cancel := context.WithTimeout(context.Background(), finishLimit)
	defer cancel()
	err := w.Store.FinishJob(ctx, db.FinishJobParams{State: job.State, Error: job.Error, Result: job.Result, FinishedAt: job.FinishedAt, ID: job.ID})
	if err == nil {
		PublishJob(ctx, w.Store, job)
	}
	return err
}

// finishLate stops at the first failure: the others would only wait for the same database.
func (w *Worker) finishLate() {
	for {
		w.mu.Lock()
		if len(w.unfinished) == 0 {
			w.mu.Unlock()
			return
		}
		job := w.unfinished[0]
		w.mu.Unlock()
		if err := w.storeFinished(job); err != nil {
			w.Log.Error("finish job", "job", job.ID, "error", err)
			return
		}
		w.mu.Lock()
		w.unfinished = w.unfinished[1:] // others only append
		w.mu.Unlock()
	}
}

func (w *Worker) call(ctx context.Context, r *Run) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("internal error: %v", p)
			w.Log.Error("job panicked", "job", r.Job.ID, "kind", r.Job.Kind, "panic", p)
		}
	}()
	if r.Job.Cancel != 0 {
		return r.takeBack(ctx)
	}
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
