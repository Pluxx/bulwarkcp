package jobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/store/db"
)

const (
	stackImages       = "stack.images"
	stackImagesUpdate = "stack.update"
)

func StackImagesSpec(stack db.Stack) Spec {
	return Spec{Kind: stackImages, Title: "Look for newer images of stack " + stack.Name, Lock: StackLock(stack.ID), StackID: &stack.ID, Args: StackArgs{StackID: stack.ID}}
}

func StackImagesUpdateSpec(stack db.Stack) Spec {
	return Spec{Kind: stackImagesUpdate, Title: "Update the images of stack " + stack.Name, Lock: StackLock(stack.ID), StackID: &stack.ID, Args: StackArgs{StackID: stack.ID}}
}

// runningStack reads the stack again: it may have been stopped while the job waited.
func runningStack(ctx context.Context, r *Run, id int64) (db.Stack, error) {
	stack, err := r.Store.GetStack(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return stack, errors.New("the stack was deleted meanwhile")
	}
	if err == nil && stack.State != StackActive {
		err = fmt.Errorf("the stack %s doesn't run; start it first", stack.Name)
	}
	return stack, err
}

func checkStackImages(ctx context.Context, r *Run, a StackArgs) error {
	stack, err := runningStack(ctx, r, a.StackID)
	if err != nil {
		return err
	}
	ctx, scrub, err := stackSession(ctx, r, stack)
	if err != nil {
		return err
	}
	newer, err := storeStackImages(ctx, r, stack)
	if err != nil {
		return errors.New(scrub(err.Error()))
	}
	r.Result = "No newer images"
	if len(newer) > 0 {
		r.Result = "Newer: " + strings.Join(newer, ", ")
	}
	return publishStack(ctx, r.Deps, stack.ID, stack.State)
}

func storeStackImages(ctx context.Context, r *Run, stack db.Stack) (newer []string, err error) {
	out, err := r.Agent.StackImages(ctx, ops.StackImagesIn{Name: stack.Name})
	if err != nil {
		return nil, err
	}
	for _, image := range out.Images {
		if image.State == "newer" {
			newer = append(newer, image.Image)
		}
	}
	raw, err := json.Marshal(out.Images)
	if err != nil {
		return nil, err
	}
	return newer, r.Store.SetStackImages(context.WithoutCancel(ctx), db.SetStackImagesParams{Images: string(raw), ImagesAt: time.Now().Unix(), ID: stack.ID})
}

func updateStackImages(ctx context.Context, r *Run, a StackArgs) error {
	stack, err := runningStack(ctx, r, a.StackID)
	if err != nil {
		return err
	}
	ctx, scrub, err := stackSession(ctx, r, stack)
	if err != nil {
		return err
	}
	if err := backUpBeforeUpdate(ctx, r, stack); err != nil {
		return fmt.Errorf("nothing was updated, because the backup before it failed: %s", scrub(err.Error()))
	}
	reason := ""
	out, err := r.Agent.StackUpdate(ctx, ops.StackUpdateIn{Name: stack.Name})
	switch {
	case err != nil:
		reason = "The update of the images failed: " + scrub(err.Error())
	case out.WentBack:
		reason = "The new images don't work, so the previous ones run again. The log of the job says why."
	case len(out.Changed) == 0:
		r.Result = "The newest images run already"
	default:
		r.Result = "Updated " + strings.Join(out.Changed, ", ")
	}
	if ctx.Err() == nil {
		if _, err := storeStackImages(ctx, r, stack); err != nil {
			r.Printf("The registries could not be asked again: %s", scrub(err.Error()))
		}
	}
	if err := SetStackState(context.WithoutCancel(ctx), r.Deps, stack.ID, stack.State, reason); err != nil || reason == "" {
		return err
	}
	return errors.New(reason)
}

// backUpBeforeUpdate also takes a plan that is paused: the images can go back by themselves, but not the data that they changed.
func backUpBeforeUpdate(ctx context.Context, r *Run, stack db.Stack) error {
	place, err := OpenStackPlace(ctx, r.Store.Queries, r.Box, stack.ID)
	if errors.Is(err, sql.ErrNoRows) {
		r.Printf("This stack has no backup plan, so there is no backup of its data before the update")
		return nil
	}
	if err != nil {
		return err
	}
	r.Printf("Backing up first")
	if err := saveOnPlan(ctx, r, stack, place); err != nil {
		return err
	}
	r.Printf("%s", r.Result)
	return ForgetStackBackupAlert(ctx, r.Deps, stack.ID)
}

func init() {
	Handle(stackImages, checkStackImages)
	Handle(stackImagesUpdate, updateStackImages)
}
