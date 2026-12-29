package jobs

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/store/db"
)

const (
	StackHealthPrefix = "stack-health:"
	stackGrace        = 5 * time.Minute // of trouble before anyone is told
	stackHealthyLooks = 2               // in a row end the trouble
)

// StackHealthKey is the key of the alert about a stack that keeps crashing.
func StackHealthKey(id int64) string { return StackHealthPrefix + strconv.FormatInt(id, 10) }

// stackSeen is what the watch remembers of a stack between two looks. A restart of the panel forgets it.
type stackSeen struct {
	health  stackHealth
	since   time.Time // of the trouble, zero without
	healthy int       // looks in a row
}

type stackWatch struct{ seen map[int64]*stackSeen }

func newStackWatch() *stackWatch { return &stackWatch{seen: map[int64]*stackSeen{}} }

// trouble is empty when all containers are as they should be. A clean exit is fine while others run: some
// steps of a setup end that way.
func (s *stackSeen) trouble(list []ops.Container, now time.Time) string {
	problem := ""
	for _, c := range list {
		reason := ""
		switch {
		case c.State == "restarting":
			reason = "restarts again and again"
		case c.State == "dead":
			reason = "is dead"
		case strings.Contains(c.Status, "(unhealthy)"):
			reason = "fails its health check"
		case c.State == "exited" && !strings.HasPrefix(c.Status, "Exited (0)"):
			reason = "stopped with an error"
		case c.State == "running" && s.health.restarted(c, now): // for every container, so that all are remembered
			reason = "restarted by itself"
		}
		if reason != "" && problem == "" {
			problem = "The container " + clip(plainAnswer(c.Name, ""), 80) + " " + reason + "."
		}
	}
	runs := func(c ops.Container) bool { return c.State == "running" }
	if problem == "" && !slices.ContainsFunc(list, runs) {
		return "No container runs, or Docker of this stack doesn't run."
	}
	return problem
}

// look judges one stack. It returns the reason once the trouble has lasted, and whether an open alert may close.
func (w *stackWatch) look(id int64, list []ops.Container, now time.Time) (reason string, over bool) {
	s := w.seen[id]
	if s == nil {
		s = &stackSeen{health: stackHealth{restarts: map[string]int{}, since: map[string]time.Time{}}}
		w.seen[id] = s
	}
	problem := s.trouble(list, now)
	if problem == "" {
		if s.healthy++; s.healthy < stackHealthyLooks {
			return "", false
		}
		s.since = time.Time{}
		return "", true
	}
	s.healthy = 0
	if s.since.IsZero() {
		s.since = now
	}
	if now.Sub(s.since) < stackGrace {
		return "", false
	}
	return problem, false
}

// run asks only about stacks that should run and that nobody works on. What people or the panel stop is never trouble.
func (w *stackWatch) run(ctx context.Context, d *Deps, now time.Time) error {
	var stacks []db.Stack
	if features.Enabled(ctx, d.Store, "docker") {
		var err error
		if stacks, err = d.Store.ListStacks(ctx); err != nil {
			return err
		}
	}
	active := map[string]bool{}
	var problems []error
	for _, stack := range stacks {
		if stack.State != StackActive {
			continue
		}
		active[strconv.FormatInt(stack.ID, 10)] = true
		problems = append(problems, w.check(ctx, d, stack, now))
	}
	for id := range w.seen {
		if !active[strconv.FormatInt(id, 10)] {
			delete(w.seen, id)
		}
	}
	problems = append(problems, clearStaleAlerts(ctx, d, StackHealthPrefix, func(name string) bool { return active[name] }))
	return errors.Join(problems...)
}

func (w *stackWatch) check(ctx context.Context, d *Deps, stack db.Stack, now time.Time) error {
	app, err := d.Store.AppOfStack(ctx, stack.ID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	var site *int64
	if err == nil {
		site = &app.SiteID
	}
	busy, err := d.Store.StackBusy(ctx, db.StackBusyParams{Stack: &stack.ID, Site: site, Now: now.Unix()})
	if err != nil {
		return err
	}
	if busy > 0 {
		delete(w.seen, stack.ID)
		return nil
	}
	out, err := d.Agent.StackStatus(ops.WithActor(ctx, "system"), ops.StackStatusIn{Name: stack.Name})
	if err != nil {
		d.Log.Warn("state of a stack", "stack", stack.Name, "error", err)
		return nil // says nothing about the stack
	}
	reason, over := w.look(stack.ID, out.Containers, now)
	switch {
	case over:
		return ClearAlert(ctx, d, StackHealthKey(stack.ID))
	case reason == "":
		return nil
	}
	return RaiseAlert(ctx, d, Alert{
		Key: StackHealthKey(stack.ID), Severity: "warning", SiteID: site, Title: fmt.Sprintf("The Docker stack %s keeps crashing", stack.Name),
		Detail: reason + " Its log, on the page of the stack, says why.",
	})
}

func init() {
	watch := newStackWatch()
	// Apart, because Docker of a broken stack may take long to answer.
	EveryApart("stacks that crash", 2*time.Minute,
		func(context.Context, *Deps) (bool, error) { return true, nil },
		func(ctx context.Context, d *Deps) error { return watch.run(ctx, d, time.Now()) })
}
