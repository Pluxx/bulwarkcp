package jobs

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/recipes"
	"bulwarkcp/internal/store/db"
	catalogfiles "bulwarkcp/recipes"
)

func StackSavegameSpec(stack db.Stack) Spec {
	return Spec{
		Kind: stackSave, Title: "Load a savegame into stack " + stack.Name, Lock: StackLock(stack.ID), StackID: &stack.ID, Args: StackArgs{StackID: stack.ID},
	}
}

// loadSavegame swaps the world. The one before comes back if the game doesn't start with the new one.
func loadSavegame(ctx context.Context, r *Run, a StackArgs) error {
	stack, err := runningStack(ctx, r, a.StackID)
	if err != nil {
		return err
	}
	in, err := savegameInput(r, stack)
	if err != nil {
		return err
	}
	ctx, c, err := newStackChange(ctx, r, stack, stack)
	if err != nil {
		return err
	}
	c.place, err = OpenStackPlace(ctx, r.Store.Queries, r.Box, stack.ID)
	if errors.Is(err, sql.ErrNoRows) {
		c.Printf("This stack has no backup plan, so there is no backup of the world before")
	} else {
		if err == nil {
			err = c.secure(ctx, beforeModule)
		}
		if err != nil {
			return c.untouched(ctx, "nothing was changed, because the backup before it failed: %v", why(ctx, err))
		}
	}
	if err := c.begin(ctx); err != nil {
		return c.untouched(ctx, "nothing was changed: %v", err)
	}
	_, err = r.Agent.StackSaveLoad(ctx, in)
	if err == nil {
		c.Printf("Waiting until the game is ready")
		if err = waitHealthy(ctx, r, stack.Name); err != nil {
			c.showLogs(ctx)
		}
	}
	if err != nil { // also when the call was cut off: the agent may have finished it
		err = why(ctx, err)
		c.Printf("Going back to the world before")
		_, undone := r.Agent.StackSaveEnd(context.WithoutCancel(ctx), ops.StackSaveEndIn{Name: stack.Name})
		if undone != nil {
			return c.fail(ctx, "The savegame doesn't work, and going back to the world before failed, too: %v. Before that: %v.%s", undone, err, safetyText(c.safety))
		}
		return c.savegameFailed(ctx, err)
	}
	if _, err := r.Agent.StackSaveEnd(context.WithoutCancel(ctx), ops.StackSaveEndIn{Name: stack.Name, Keep: true}); err != nil {
		r.Printf("The world before could not be deleted: %v", err) // only about disk space
	}
	r.Result = "The game runs with the savegame. " + r.Result
	return c.finish(ctx)
}

func (c *stackChange) savegameFailed(ctx context.Context, cause error) error {
	return c.leave(ctx, StackActive, "The savegame was not loaded: %v. The game has the world from before.", cause)
}

func savegameInput(r *Run, stack db.Stack) (in ops.StackSaveLoadIn, err error) {
	recipe, _, err := recipes.Find(catalogfiles.Files, stack.Recipe)
	if err != nil {
		return in, err
	}
	if recipe.Savegame == nil {
		return in, fmt.Errorf("the stack %s takes no savegames", stack.Name)
	}
	values := map[string]string{}
	if err := r.Box.OpenJSON(StackFieldsLabel(stack.Name), stack.FieldsEnc, &values); err != nil {
		return in, err
	}
	s := recipe.Savegame
	return ops.StackSaveLoadIn{Name: stack.Name, Volume: s.Volume, Path: s.PathFor(values), Marker: s.Marker, Siblings: s.Siblings}, nil
}

func init() { Handle(stackSave, loadSavegame) }
