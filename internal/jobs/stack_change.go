package jobs

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/store/db"
)

// stackChange gives a stack another version or other data, and takes that back if it fails. Until everything has worked, the database
// keeps the version before: it is the one to go on with, also after the worker was killed.
type stackChange struct {
	*Run
	before db.Stack
	next   db.Stack
	place  *StackPlace // nil without a backup
	safety string      // the snapshot of the state before
	scrub  func(string) string
	rests  bool // it is an app that starts together with its site, which is offline now
}

// newStackChange returns a context whose progress hides the secrets of both versions.
func newStackChange(ctx context.Context, r *Run, before, next db.Stack) (context.Context, *stackChange, error) {
	old, err := StackScrubber(r.Box, before)
	if err != nil {
		return ctx, nil, err
	}
	other, err := StackScrubber(r.Box, next)
	if err != nil {
		return ctx, nil, err
	}
	offline, err := appRests(ctx, r.Store.Queries, before)
	if err != nil {
		return ctx, nil, err
	}
	c := &stackChange{Run: r, before: before, next: next, rests: offline, scrub: func(s string) string { return other(old(s)) }}
	return ops.WithLog(ctx, func(line string) { r.Printf("%s", c.scrub(line)) }), c, nil
}

func (c *stackChange) ran() bool { return c.before.State == StackActive }

// starts says whether the containers must run again, while ran decides about the state.
func (c *stackChange) starts() bool { return c.ran() && !c.rests }

func (c *stackChange) errorf(format string, args ...any) error {
	return errors.New(c.scrub(fmt.Sprintf(format, args...)))
}

// secure makes the snapshot to go back to.
func (c *stackChange) secure(ctx context.Context, reason string) error {
	c.Printf("Backing up the current state")
	out, err := c.place.save(ctx, c.Run, c.before, reason)
	if err != nil {
		return err
	}
	c.safety = out.Snapshot
	c.Result = fmt.Sprintf("The state before is in snapshot %.8s.", out.Snapshot)
	return nil
}

// begin marks the stack as being changed. From here on it needs finish, goBack or fail.
func (c *stackChange) begin(ctx context.Context) error {
	if err := SetStackState(ctx, c.Deps, c.before.ID, StackPending, ""); err != nil {
		return err
	}
	return appStackChanged(ctx, c.Run, c.before.ID)
}

func (c *stackChange) finish(ctx context.Context) error {
	state := StackStopped
	if c.ran() {
		state = StackActive
	}
	ctx = context.WithoutCancel(ctx)
	if err := saveApplied(ctx, c.Run, c.next, StackPorts(c.next.Ports), state); err != nil {
		return err
	}
	stackRulesChanged(ctx, c.Run)
	return errors.Join(appStackChanged(ctx, c.Run, c.before.ID), publishStack(ctx, c.Deps, c.before.ID, state))
}

// StackSwapStarts is a line of the agent, see untilSwap.
const StackSwapStarts = "Replacing the files"

// untilSwap returns a context that can be canceled until the agent says that it replaces the data now. After that, only its answer tells
// which data the stack has.
func (c *stackChange) untilSwap(ctx context.Context) (calling context.Context, done func()) {
	calling, cancel := context.WithCancel(context.WithoutCancel(ctx))
	var mu sync.Mutex
	swaps := false
	detach := context.AfterFunc(ctx, func() {
		mu.Lock()
		defer mu.Unlock()
		if !swaps {
			cancel()
		}
	})
	calling = ops.WithLog(calling, func(line string) {
		if line == StackSwapStarts {
			mu.Lock()
			swaps = true
			mu.Unlock()
		}
		c.Printf("%s", c.scrub(line))
	})
	return calling, func() { detach(); cancel() }
}

func (c *stackChange) load(ctx context.Context, snapshot string) error {
	calling, done := c.untilSwap(ctx)
	defer done()
	out, err := c.Agent.StackRestore(calling, ops.StackRestoreIn{
		Name: c.before.Name, Repository: c.place.Target.Repository, Password: c.place.Password, Env: c.place.Env, Cloud: c.place.Cloud, Snapshot: snapshot,
	})
	if err = c.place.settle(ctx, c.Deps, out.Token, err); err != nil {
		return err
	}
	if len(out.Skipped) > 0 {
		c.Printf("The stack doesn't have these volumes of the snapshot, so they were left out: %s", strings.Join(out.Skipped, ", "))
	}
	return nil
}

func (c *stackChange) start(ctx context.Context) error {
	_, err := c.Agent.StackControl(ctx, ops.StackControlIn{Name: c.before.Name, Action: "start"})
	return err
}

// untouched is for a failure before begin: only the reserved ports have to go.
func (c *stackChange) untouched(ctx context.Context, format string, args ...any) error {
	return errors.Join(c.errorf(format, args...), storeStackAlone(context.WithoutCancel(ctx), c.Deps, c.before))
}

// why replaces the error of a call that was cut off.
func why(ctx context.Context, cause error) error {
	switch {
	case stopping(ctx):
		return errors.New("the panel was restarted")
	case ctx.Err() != nil:
		return errors.New("it was canceled")
	}
	return cause
}

// goBack brings the version before back, with its data if withData, and says so. Nobody can cancel it.
func (c *stackChange) goBack(ctx context.Context, what string, cause error, withData bool) error {
	cause = why(ctx, cause)
	ctx = context.WithoutCancel(ctx)
	c.Printf("%s: %v", what, c.scrub(cause.Error()))
	c.Printf("Going back to the previous version")
	if err := c.bringBack(ctx, withData); err != nil {
		return c.fail(ctx, "%s, and going back to the previous version failed, too: %v. Before that: %v. The settings are those from before.%s", what, err, cause, safetyText(c.safety))
	}
	done := "The stack has its previous version again."
	if withData {
		done = fmt.Sprintf("The stack has its previous version again, with the data of snapshot %.8s.", c.safety)
	}
	return c.leave(ctx, c.before.State, "%s: %v. %s", what, cause, done)
}

func (c *stackChange) bringBack(ctx context.Context, withData bool) error {
	apply, cancel := context.WithTimeout(ctx, reapplyTimeout)
	defer cancel()
	if err := agentApply(apply, c.Run, c.before, c.starts() && !withData); err != nil {
		return err
	}
	if !withData {
		return nil
	}
	if err := c.load(ctx, c.safety); err != nil {
		return err
	}
	if !c.starts() {
		return nil
	}
	start, cancel := context.WithTimeout(ctx, reapplyTimeout)
	defer cancel()
	return c.start(start)
}

func (c *stackChange) fail(ctx context.Context, format string, args ...any) error {
	return c.leave(ctx, StackFailed, format, args...)
}

// leave stores the version before with a message, which is also the error of the job. It gives up the ports of the other version.
func (c *stackChange) leave(ctx context.Context, state, format string, args ...any) error {
	ctx = context.WithoutCancel(ctx)
	failure := c.errorf(format, args...)
	stack := c.before
	stack.State, stack.LastError = state, failure.Error()
	if err := storeStackAlone(ctx, c.Deps, stack); err != nil {
		return errors.Join(failure, err)
	}
	return errors.Join(failure, appStackChanged(ctx, c.Run, stack.ID), publishStack(ctx, c.Deps, stack.ID, state))
}

type StackRestoreArgs struct {
	StackID  int64  `json:"stack_id"`
	Snapshot string `json:"snapshot"`
	Settings bool   `json:"settings"` // the version of that day, too
}

func StackRestoreSpec(stack db.Stack, snapshot string, settings bool) Spec {
	return Spec{
		Kind: stackRestore, Title: "Restore a backup of stack " + stack.Name, Lock: StackLock(stack.ID), StackID: &stack.ID,
		Args: StackRestoreArgs{StackID: stack.ID, Snapshot: snapshot, Settings: settings},
	}
}

// StackOfDay is the stack as it was when the snapshot was made.
func StackOfDay(stack db.Stack, note db.StackBackup) db.Stack {
	stack.Recipe, stack.Compose, stack.FieldsEnc, stack.EnvEnc = note.Recipe, note.Compose, note.FieldsEnc, note.EnvEnc
	stack.Limits, stack.Ports, stack.Modules = note.Limits, note.Ports, note.Modules
	return stack
}

// ErrPortTaken is why the settings of a snapshot can't come back.
type ErrPortTaken struct {
	Port  StackPort
	Owner string
}

func (e ErrPortTaken) Error() string {
	return fmt.Sprintf("Port %d/%s, which the stack had that day, is now used by %s. Free the port first, or restore only the data.", e.Port.Port, e.Port.Protocol, e.Owner)
}

// CheckDayPorts returns ErrPortTaken when somebody else has a port of the earlier version by now.
func CheckDayPorts(ctx context.Context, q *db.Queries, day db.Stack) error {
	p, owner, err := PortOwner(ctx, q, day.ID, StackPorts(day.Ports))
	if err == nil && owner != "" {
		err = ErrPortTaken{p, owner}
	}
	return err
}

func restoreStack(ctx context.Context, r *Run, a StackRestoreArgs) error {
	stack, err := r.Store.GetStack(ctx, a.StackID)
	if err != nil {
		return err
	}
	if !hasData(stack) {
		return fmt.Errorf("the stack %s was never set up, or is being deleted", stack.Name)
	}
	if err := CheckAppRestore(ctx, r.Store.Queries, stack); err != nil {
		return fmt.Errorf("nothing was changed: %w", err)
	}
	stack.Ports, err = encodePorts(StackPorts(stack.Ports))
	if err != nil {
		return err
	}
	place, err := OpenStackPlace(ctx, r.Store.Queries, r.Box, stack.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return errNoStackPlan
	}
	if err != nil {
		return err
	}
	list, err := place.Snapshots(ctx, r.Deps, stack)
	if err != nil {
		return err
	}
	snapshot, err := findStackSnapshot(list, a.Snapshot)
	if err != nil {
		return err
	}
	next := stack
	if a.Settings {
		if next, err = reserveDay(ctx, r, stack, snapshot); err != nil {
			return fmt.Errorf("nothing was changed: %w", err)
		}
	}
	ctx, c, err := newStackChange(ctx, r, stack, next)
	if err != nil {
		return errors.Join(err, storeStackAlone(context.WithoutCancel(ctx), r.Deps, stack)) // gives up the reserved ports
	}
	c.place = place
	return c.restore(ctx, snapshot.ID, a.Settings)
}

// reserveDay checks the version of that day, and keeps its ports for this stack until the restore is over.
func reserveDay(ctx context.Context, r *Run, stack db.Stack, snapshot StackSnapshot) (db.Stack, error) {
	if snapshot.Settings == nil {
		return stack, errors.New("the panel doesn't know the settings of this backup; restore only the data")
	}
	day := StackOfDay(stack, *snapshot.Settings)
	in, err := applyInput(r.Box, day, false)
	if err == nil {
		err = in.Validate()
	}
	if err != nil {
		return stack, fmt.Errorf("the settings of that day can't be used any more: %w", err)
	}
	reserved := stack
	if reserved.Ports, err = encodePorts(WithReleasing(StackPorts(stack.Ports), StackPorts(day.Ports))); err != nil {
		return stack, err
	}
	return day, r.Store.Tx(ctx, func(q *db.Queries) error {
		if err := CheckDayPorts(ctx, q, day); err != nil {
			return err
		}
		return StoreStack(ctx, q, r.Box, reserved)
	})
}

func (c *stackChange) restore(ctx context.Context, snapshot string, settings bool) error {
	const failed = "The restore failed"
	if err := c.secure(ctx, beforeRestore); err != nil {
		return c.untouched(ctx, "nothing was changed, because the backup of the current state failed: %v", why(ctx, err))
	}
	if err := c.begin(ctx); err != nil {
		return c.untouched(ctx, "nothing was changed: %v", err)
	}
	if settings {
		c.Printf("Applying the settings of that day")
		if err := agentApply(ctx, c.Run, c.next, false); err != nil {
			return c.goBack(ctx, failed, err, false)
		}
	}
	c.Printf("Restoring the data")
	if err := c.load(ctx, snapshot); err != nil { // the agent swaps the data only once everything is there
		return c.goBack(ctx, failed, err, ops.ErrorCode(err) == ops.FilesReplaced)
	}
	if ctx.Err() != nil {
		c.Printf("It was too late to cancel this: the data is restored already")
		ctx = context.WithoutCancel(ctx)
	}
	if c.starts() {
		err := c.start(ctx)
		if err == nil {
			err = afterAppRestore(ctx, c.Run, c.before)
		}
		if err != nil {
			return c.halfRestored(ctx, snapshot, err, settings)
		}
	} else if err := c.sayWhatWaits(ctx); err != nil {
		return c.fail(ctx, "%s: %v", failed, err)
	}
	return c.finish(ctx)
}

// sayWhatWaits is for an app that a restore didn't start.
func (c *stackChange) sayWhatWaits(ctx context.Context) error {
	if c.ran() {
		c.Result += " The site of the app is offline. The app starts with the restored data when the site is back."
		return nil
	}
	command, err := restoreCommand(ctx, c.Store.Queries, c.before)
	if err == nil && len(command) > 0 {
		c.Result += " The app doesn't run, so its command for restored backups was left out."
	}
	return err
}

// halfRestored leaves the restored data in place, because it is what was asked for, and the containers stopped.
func (c *stackChange) halfRestored(ctx context.Context, snapshot string, cause error, settings bool) error {
	kept := ""
	if settings {
		back, cancel := context.WithTimeout(context.WithoutCancel(ctx), reapplyTimeout)
		defer cancel()
		kept = " Its settings are those from before the restore."
		if err := agentApply(back, c.Run, c.before, false); err != nil {
			kept = fmt.Sprintf(" Its settings are those from before the restore, but they could not be written: %v.", err)
		}
	}
	return c.fail(ctx, "The data of snapshot %.8s is restored, but the stack did not start: %v.%s%s", snapshot, why(ctx, cause), kept, safetyText(c.safety))
}

func init() { Handle(stackRestore, restoreStack) }
