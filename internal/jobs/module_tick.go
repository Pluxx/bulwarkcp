package jobs

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/clock"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/modules"
	"bulwarkcp/internal/recipes"
	"bulwarkcp/internal/secrets"
	"bulwarkcp/internal/store/db"
	catalogfiles "bulwarkcp/recipes"
)

const (
	tickLimit     = 20 * time.Second // for one module of one stack
	allTicks      = 50 * time.Second // before the next minute
	tickFailures  = 10               // in a row until there is an alert: an app may take minutes to start
	tickSuccesses = 30               // in a row until it goes away: a script must not send mails by failing now and then
	tickAlerts    = "module:"

	memoKept    = 24 * time.Hour // without a tick that renews it
	memoRenewed = memoKept / 2
)

type tickKey struct {
	stack  int64
	module string
}

func (k tickKey) name() string { return strconv.FormatInt(k.stack, 10) + ":" + k.module }

// tickState is kept as long as the module has work for the stack.
type tickState struct {
	asked     []string // what the module asked the console the last time; see tick
	last      time.Time
	stored    time.Time // when its memo was written, as far as this worker knows
	failures  int
	successes int
	alert     bool // there may be one
}

// ticker asks modules once a minute, one after another, for the stacks where a change has switched that on. Without such a stack it
// starts nothing and remembers nothing.
type ticker struct {
	started bool
	states  map[tickKey]*tickState
}

// due is also true for what a stopped stack or a removed module has left.
func (t *ticker) due(ctx context.Context, d *Deps) (bool, error) {
	if !t.started || len(t.states) > 0 {
		return true, nil
	}
	work, err := d.Store.HasModuleWork(ctx)
	return work != 0, err
}

func (t *ticker) run(ctx context.Context, d *Deps, now time.Time) error {
	work, err := t.look(ctx, d)
	if err != nil {
		return err
	}
	if err := errors.Join(t.forget(ctx, d, work), dropMemos(ctx, d, work, now)); err != nil {
		return err
	}
	slices.SortStableFunc(work.due, func(a, b tickKey) int { return t.states[a].last.Compare(t.states[b].last) }) // whoever had no turn the last time comes first
	limited, cancel := context.WithTimeout(ctx, allTicks)
	defer cancel()
	for _, key := range work.due {
		if limited.Err() != nil {
			break
		}
		t.states[key].last = now
		if err := t.one(limited, d, key, work.stacks[key.stack], now); err != nil {
			return err
		}
	}
	return ctx.Err()
}

type tickWork struct {
	stacks  map[int64]db.Stack
	due     []tickKey
	kept    []tickKey       // the due ones, and those whose stack is being changed
	watched map[string]bool // whose alert stays; also while a stack is being changed
	memos   map[string]bool // keys of the settings, also of stopped stacks
}

// look also switches off what a module has left that isn't there any more.
func (t *ticker) look(ctx context.Context, d *Deps) (tickWork, error) {
	w := tickWork{stacks: map[int64]db.Stack{}, watched: map[string]bool{}, memos: map[string]bool{}}
	stacks, err := d.Store.ListBackgroundStacks(ctx)
	if err != nil {
		return w, err
	}
	installed, err := d.Store.ListModuleNames(ctx)
	if err != nil {
		return w, err
	}
	docker := features.Enabled(ctx, d.Store, "docker")
	for _, stack := range stacks {
		set, err := StackModules(stack.Modules)
		if err != nil {
			return w, err
		}
		busy, err := d.Store.CountStackJobs(ctx, &stack.ID)
		if err != nil {
			return w, err
		}
		w.stacks[stack.ID] = stack
		for _, module := range slices.Sorted(maps.Keys(set)) {
			key := tickKey{stack.ID, module}
			switch {
			case !set[module].Background:
				continue
			case !slices.Contains(installed, module):
				if err := stopTick(ctx, d, key); err != nil {
					return w, err
				}
				continue
			}
			w.memos[memoKey(stack.ID, module)] = true
			if docker && (stack.State == StackActive || stack.State == StackPending) {
				w.kept, w.watched[key.name()] = append(w.kept, key), true
			}
			if docker && stack.State == StackActive && busy == 0 {
				w.due = append(w.due, key)
			}
		}
	}
	return w, nil
}

// forget drops the states and alerts of work that is over, and prepares those of new work.
func (t *ticker) forget(ctx context.Context, d *Deps, w tickWork) error {
	over := func(key tickKey, _ *tickState) bool { return !w.watched[key.name()] }
	stale := !t.started
	for key := range t.states {
		stale = stale || over(key, nil)
	}
	if stale {
		if err := clearStaleAlerts(ctx, d, tickAlerts, func(name string) bool { return w.watched[name] }); err != nil {
			return err
		}
		maps.DeleteFunc(t.states, over)
	}
	t.started = true
	for _, key := range w.kept {
		if t.states == nil {
			t.states = map[tickKey]*tickState{}
		}
		if t.states[key] == nil {
			t.states[key] = &tickState{alert: true} // from before the worker started
		}
	}
	return nil
}

// dropMemos: they can hold names of people, so they don't outlive the work, and not for long a server that is off.
func dropMemos(ctx context.Context, d *Deps, w tickWork, now time.Time) error {
	memos, err := d.Store.ListMemos(ctx)
	if err != nil {
		return err
	}
	for _, m := range memos {
		if w.memos[m.Key] && m.StoredAt > now.Add(-memoKept).Unix() {
			continue
		}
		if err := d.Store.DeleteSetting(ctx, m.Key); err != nil {
			return err
		}
	}
	return nil
}

var errNoTick = errors.New("the module is gone, or has no work for this stack any more")

// one returns only errors of the panel itself. What goes wrong with a module or an app is counted.
func (t *ticker) one(ctx context.Context, d *Deps, key tickKey, stack db.Stack, now time.Time) error {
	state := t.states[key]
	limited, cancel := context.WithTimeout(ctx, tickLimit)
	defer cancel()
	err := tick(limited, d, state, stack, key.module, now)
	switch {
	case errors.Is(err, errNoTick):
		return stopTick(ctx, d, key)
	case err == nil:
		state.failures = 0
		if state.successes++; state.alert && state.successes >= tickSuccesses {
			if err := ClearAlert(ctx, d, tickAlerts+key.name()); err != nil {
				return err
			}
			state.alert = false
		}
		return nil
	case ctx.Err() != nil: // no time was left for it
		return nil
	}
	state.asked, state.successes = nil, 0
	if busy, err := d.Store.CountStackJobs(ctx, &key.stack); err != nil || busy > 0 { // it was stopped in the middle of this
		return err
	}
	if state.failures++; state.failures == 1 {
		d.Log.Warn("work of a module", "module", key.module, "stack", stack.Name, "error", err)
	}
	if state.failures%tickFailures != 0 {
		return nil
	}
	state.alert = true
	return RaiseAlert(ctx, d, Alert{
		Key: tickAlerts + key.name(), Severity: "warning", Title: "A module can't look after the stack " + stack.Name,
		Detail: fmt.Sprintf("The module %s has failed %d times in a row, so what it does every minute, such as counting playing time, is not done. This message goes away once it has worked for half an hour. Reason: %s", key.module, state.failures, tickReason(err)),
	})
}

// tickReason has no word of the module or the app: alerts are mailed, sent to other services and read by an assistant.
func tickReason(err error) string {
	failure, ofModule := errors.AsType[*modules.Failure](err)
	switch {
	case ofModule && failure.Code == "limit":
		return "The module needs more time, memory or answers than it may have."
	case ofModule && failure.Code == "refused":
		return "The module itself says that it can't go on."
	case ofModule:
		return "The module has a mistake, or wants something that isn't allowed."
	case errors.Is(err, errSilent):
		return "The console of the app doesn't answer."
	case errors.Is(err, context.DeadlineExceeded):
		return "The module or the console of the app took too long."
	case errors.Is(err, modules.ErrUnavailable):
		return "The program that runs modules doesn't answer."
	}
	return "The panel itself had a problem. The log of bulwarkcp-worker says more."
}

// tick asks a module once. To save a process, what it asked the console the last time is asked before it starts.
func tick(ctx context.Context, d *Deps, state *tickState, stack db.Stack, module string, now time.Time) error {
	row, err := d.Store.GetModule(ctx, module)
	if errors.Is(err, sql.ErrNoRows) {
		return errNoTick
	}
	if err != nil {
		return err
	}
	header, err := modules.ParseHeader(row.Script)
	if err != nil {
		return fmt.Errorf("read the header: %w", err)
	}
	if !header.Background || !slices.Contains(header.Recipes, stack.Recipe) {
		return errNoTick
	}
	recipe, _, err := recipes.Find(catalogfiles.Files, stack.Recipe)
	if err != nil {
		return err
	}
	console, err := NewModuleConsole(d.Agent, d.Box, stack, recipe)
	if err != nil {
		return err
	}
	ctx = ops.WithActor(ctx, "module "+module)
	console.tick = true
	req := modules.Request{Call: modules.CallTick, Script: row.Script} // without hosts: nothing leaves the server
	if req.Context, err = ModuleContext(ctx, d.Store.Queries, d.Box, stack, recipe, module, "en"); err != nil {
		return err
	}
	zone := clock.Zone()
	req.Context.Clock = &modules.Clock{Now: now.Unix(), Today: now.In(zone).Format(time.DateOnly), Zone: zone.String()}
	if req.Context.Console, err = console.Read(ctx, state.asked); err != nil {
		return err
	}
	answer, asked, err := AskModule(ctx, Scripts(d.Scripts), console, req)
	if err != nil {
		return err
	}
	state.asked = state.asked[:0]
	for _, a := range asked.Context.Console {
		if !slices.Contains(state.asked, a.Command) {
			state.asked = append(state.asked, a.Command)
		}
	}
	state.asked = state.asked[max(0, len(state.asked)-modules.MaxAsked):] // the newest: more than one round would leave no room for others
	if answer.Keep == nil {
		return errors.New("the module gave no answer to its tick")
	}
	if err := console.Send(ctx, recipes.ConsoleBackground, answer.Keep.Commands, nil); err != nil {
		return err
	}
	text := req.Context.Memo
	if answer.Keep.Memo != nil {
		text = *answer.Keep.Memo
	}
	if text == req.Context.Memo && (text == "" || now.Sub(state.stored) < memoRenewed) {
		return nil
	}
	state.stored = now
	return saveMemo(ctx, d, tickKey{stack.ID, module}, text, now)
}

// saveMemo writes nothing for a stack where the work was switched off meanwhile: its memo is already deleted.
func saveMemo(ctx context.Context, d *Deps, key tickKey, text string, now time.Time) error {
	return d.Store.Tx(ctx, func(q *db.Queries) error {
		stack, err := q.GetStack(ctx, key.stack)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		set, err := StackModules(stack.Modules)
		if err != nil || !set[key.module].Background {
			return err
		}
		return setMemo(ctx, q, key, text, now)
	})
}

// stopTick switches the work of a module off for one stack, with its memo. A job of the stack can't switch it on again, see withoutNewTicks.
func stopTick(ctx context.Context, d *Deps, key tickKey) error {
	return d.Store.Tx(ctx, func(q *db.Queries) error {
		stack, err := q.GetStack(ctx, key.stack)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		return stopTickIn(ctx, q, d.Box, stack, key.module)
	})
}

func stopTickIn(ctx context.Context, q *db.Queries, box *secrets.Box, stack db.Stack, module string) error {
	set, err := StackModules(stack.Modules)
	if err != nil || !set[module].Background {
		return err
	}
	mine := set[module]
	mine.Background = false
	set[module] = mine
	if stack.Modules, err = encodeModules(set); err != nil {
		return err
	}
	return StoreStack(ctx, q, box, stack)
}

// stopTicksOf belongs to removing a module.
func stopTicksOf(ctx context.Context, q *db.Queries, box *secrets.Box, module string) error {
	stacks, err := q.ListBackgroundStacks(ctx)
	if err != nil {
		return err
	}
	for _, stack := range stacks {
		if err := stopTickIn(ctx, q, box, stack, module); err != nil {
			return err
		}
	}
	return nil
}

func init() {
	t := &ticker{}
	EveryApart("modules", time.Minute, t.due, func(ctx context.Context, d *Deps) error { return t.run(ctx, d, time.Now()) })
}
