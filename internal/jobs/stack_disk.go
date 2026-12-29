package jobs

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/clock"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/store/db"
)

const (
	stackSizes = "stack.sizes"
	stackClean = "stack.clean"
	// sizesAge keeps the counting to once a day. It reads every file of a stack.
	sizesAge = 23 * time.Hour
)

type StackSizesArgs struct {
	StackID int64 `json:"stack_id,omitempty"` // 0: every stack that wasn't counted for a day
}

// StackSizesSpec counts one stack now. It doesn't block the stack, because it only reads.
func StackSizesSpec(stack db.Stack) Spec {
	return Spec{Kind: stackSizes, Title: "Measure the disk space of stack " + stack.Name, Lock: "stack-sizes", Args: StackSizesArgs{StackID: stack.ID}}
}

func StackCleanSpec(stack db.Stack) Spec {
	return Spec{Kind: stackClean, Title: "Clean up stack " + stack.Name, Lock: StackLock(stack.ID), StackID: &stack.ID, Args: StackArgs{StackID: stack.ID}}
}

// oldSizes are the stacks whose count is missing or more than a day old.
func oldSizes(ctx context.Context, d *Deps, now time.Time) ([]db.Stack, error) {
	stacks, err := d.Store.ListStacks(ctx)
	if err != nil {
		return nil, err
	}
	counted, err := d.Store.ListStackDisks(ctx)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(stacks, func(s db.Stack) bool {
		return s.State == StackPending || s.State == StackDeleting || slices.ContainsFunc(counted, func(c db.StackDisk) bool {
			return c.StackID == s.ID && now.Sub(time.Unix(c.MeasuredAt, 0)) < sizesAge
		})
	}), nil
}

func measureStack(ctx context.Context, d *Deps, stack db.Stack) error {
	size, err := d.Agent.StackDisk(ctx, ops.StackDiskIn{Name: stack.Name})
	if err != nil {
		return fmt.Errorf("the disk space of %s could not be measured: %w", stack.Name, err)
	}
	err = d.Store.SetStackDisk(ctx, db.SetStackDiskParams{
		StackID: stack.ID, Volumes: size.Volumes, Images: size.Images, Project: size.Project, MeasuredAt: clock.Now().Unix(),
	})
	if err != nil {
		return err
	}
	return publishStack(ctx, d, stack.ID, stack.State)
}

func measureStacks(ctx context.Context, r *Run, a StackSizesArgs) error {
	if a.StackID != 0 {
		stack, err := r.Store.GetStack(ctx, a.StackID)
		if err != nil {
			return err
		}
		return measureStack(ctx, r.Deps, stack)
	}
	stacks, err := oldSizes(ctx, r.Deps, clock.Now())
	if err != nil {
		return err
	}
	for _, stack := range stacks {
		if err := measureStack(ctx, r.Deps, stack); err != nil {
			if ctx.Err() != nil {
				return err
			}
			r.Printf("%v", err)
		}
	}
	return nil
}

// cleanStack frees what the stack doesn't need. It holds the lock of the stack, so no update or backup is at work.
func cleanStack(ctx context.Context, r *Run, a StackArgs) error {
	stack, err := r.Store.GetStack(ctx, a.StackID)
	if err != nil {
		return err
	}
	ctx, scrub, err := stackSession(ctx, r, stack)
	if err != nil {
		return err
	}
	out, err := r.Agent.StackClean(ctx, ops.StackCleanIn{Name: stack.Name})
	if err != nil {
		return errors.New(scrub(err.Error()))
	}
	r.Result = "Freed " + byteText(out.Freed)
	if err := measureStack(context.WithoutCancel(ctx), r.Deps, stack); err != nil { // the daily count makes up for it
		r.Printf("%v", err)
	}
	return nil
}

func byteText(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%d MB", n>>20)
	}
	return fmt.Sprintf("%d KB", n>>10)
}

func init() {
	Handle(stackSizes, measureStacks)
	Handle(stackClean, cleanStack)
	Every("stack sizes", 24*time.Hour, func(ctx context.Context, d *Deps) error {
		if !features.Enabled(ctx, d.Store, "docker") {
			return nil
		}
		stacks, err := oldSizes(ctx, d, clock.Now())
		if err != nil || len(stacks) == 0 {
			return err
		}
		return enqueueAndWake(ctx, d, Spec{Kind: stackSizes, Title: "Measure the disk space of all stacks", Lock: "stack-sizes", Actor: "system", Args: StackSizesArgs{}})
	})
}
