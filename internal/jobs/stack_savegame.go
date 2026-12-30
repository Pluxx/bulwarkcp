package jobs

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/recipes"
	"bulwarkcp/internal/secrets"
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
	s, values, err := stackSavegame(r.Box, stack)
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
	_, err = r.Agent.StackSaveLoad(ctx, ops.StackSaveLoadIn{Name: stack.Name, Volume: s.Volume, Path: s.PathFor(values), Marker: s.Marker, Siblings: s.Siblings})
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

func SavePackSpec(stack db.Stack) Spec {
	return Spec{Kind: stackSavePack, Title: "Copy the savegame of stack " + stack.Name, Lock: StackLock(stack.ID), StackID: &stack.ID, Args: StackArgs{StackID: stack.ID}}
}

func packSavegame(ctx context.Context, r *Run, a StackArgs) error {
	stack, err := runningStack(ctx, r, a.StackID)
	if err != nil {
		return err
	}
	s, values, err := stackSavegame(r.Box, stack)
	if err != nil {
		return err
	}
	_, err = r.Agent.StackSavePack(ctx, ops.StackSavePackIn{Name: stack.Name, Volume: s.Volume, Path: s.PathFor(values), Marker: s.Marker, Siblings: s.Siblings})
	if err != nil {
		return err
	}
	r.Result = "The savegame can be downloaded for a day."
	return nil
}

func stackSavegame(box *secrets.Box, stack db.Stack) (*recipes.Savegame, map[string]string, error) {
	recipe, _, err := recipes.Find(catalogfiles.Files, stack.Recipe)
	if err != nil {
		return nil, nil, err
	}
	if recipe.Savegame == nil {
		return nil, nil, fmt.Errorf("the stack %s takes no savegames", stack.Name)
	}
	values := map[string]string{}
	err = box.OpenJSON(StackFieldsLabel(stack.Name), stack.FieldsEnc, &values)
	return recipe.Savegame, values, err
}

// SavegameName is what the browser calls the download.
func SavegameName(box *secrets.Box, stack db.Stack) (string, error) {
	s, values, err := stackSavegame(box, stack)
	if err != nil {
		return "", err
	}
	return s.FileName(stack.Name, values), nil
}

func init() {
	Handle(stackSave, loadSavegame)
	Handle(stackSavePack, packSavegame)
}
