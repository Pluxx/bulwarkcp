package jobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/clock"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/recipes"
	"bulwarkcp/internal/secrets"
	"bulwarkcp/internal/store/db"
	catalogfiles "bulwarkcp/recipes"
)

type StackUpgradeArgs struct {
	StackID int64 `json:"stack_id"`
	// Auto: nobody is watching, so only a small step with a backup is fine.
	Auto bool `json:"auto,omitempty"`
}

func StackUpgradeSpec(stack db.Stack) Spec {
	return Spec{
		Kind: stackUpgrade, Title: "Update the app of stack " + stack.Name, Lock: StackLock(stack.ID), StackID: &stack.ID, Args: StackUpgradeArgs{StackID: stack.ID},
	}
}

func stackUpdateAlertKey(stackID int64) string { return fmt.Sprintf("stack-update:%d", stackID) }

// newerApp is nil if the catalog has nothing newer for the stack.
func newerApp(stack db.Stack) (recipe recipes.Recipe, update *recipes.Update, err error) {
	recipe, known, err := recipes.Find(catalogfiles.Files, stack.Recipe)
	if err != nil || !known {
		return recipe, nil, err
	}
	update, err = recipe.Update(stack.Compose)
	return recipe, update, err
}

// upgraded renders the stack again with the recipe of today. The answers, passwords, ports and limits stay.
func upgraded(box *secrets.Box, stack db.Stack, recipe recipes.Recipe) (db.Stack, error) {
	stored, env := map[string]string{}, []ops.Env{}
	err := errors.Join(box.OpenJSON(StackFieldsLabel(stack.Name), stack.FieldsEnc, &stored), box.OpenJSON(StackEnvLabel(stack.Name), stack.EnvEnc, &env))
	if err != nil {
		return stack, err
	}
	in, err := upgradeInput(stack, recipe, stored)
	if err != nil {
		return stack, err
	}
	project, err := recipe.Render(in)
	if err != nil {
		return stack, fmt.Errorf("the new version needs other settings, save them under Settings: %w", err)
	}
	next, own := stack, []ops.Env{}
	for _, e := range project.Env {
		own = append(own, ops.Env{Name: e.Name, Value: e.Value})
	}
	for _, e := range env { // what people have added
		if _, taken := recipe.Env[e.Name]; !taken {
			own = append(own, e)
		}
	}
	next.Compose = project.Compose
	if next.Ports, err = encodePorts(upgradedPorts(recipe, project.Ports, StackPorts(stack.Ports))); err != nil {
		return stack, err
	}
	if next.FieldsEnc, err = box.SealJSON(StackFieldsLabel(stack.Name), project.Values); err != nil {
		return stack, err
	}
	next.EnvEnc, err = box.SealJSON(StackEnvLabel(stack.Name), own)
	return next, err
}

func upgradeInput(stack db.Stack, recipe recipes.Recipe, stored map[string]string) (in recipes.Input, err error) {
	in = recipes.Input{Values: map[string]string{}, Ports: map[string]int{}}
	for _, f := range recipe.Fields {
		if v, ok := stored[f.Name]; ok {
			in.Values[f.Name] = v
		}
	}
	for _, p := range recipe.Ports {
		for _, have := range StackPorts(stack.Ports) {
			if have.Protocol == p.Protocol && have.ContainerPort == p.Container {
				in.Ports[p.ID] = have.Port
			}
		}
	}
	var limits ops.Limits
	if err := json.Unmarshal([]byte(stack.Limits), &limits); err != nil {
		return in, fmt.Errorf("stored limits: %w", err)
	}
	in.MemoryMB = limits.MemoryMB
	in.ModuleEnv, err = StoredModuleEnv(recipe, stack.Modules)
	return in, err
}

// upgradedPorts keeps who may reach each port. A port that is new stays closed until somebody opens it.
func upgradedPorts(recipe recipes.Recipe, published []recipes.Published, old []StackPort) []StackPort {
	out := []StackPort{}
	for _, p := range published {
		def := recipe.Ports[slices.IndexFunc(recipe.Ports, func(d recipes.Port) bool { return d.ID == p.ID })]
		for i := range p.Count {
			port := StackPort{Port: p.Host + i, ContainerPort: def.Container + i, Protocol: p.Protocol, HTTP: p.Loopback}
			if at := slices.IndexFunc(old, func(o StackPort) bool { return o.Port == port.Port && o.Protocol == port.Protocol }); at >= 0 {
				port.Open, port.Sources = old[at].Open && !port.HTTP, old[at].Sources
			}
			out = append(out, port)
		}
	}
	return out
}

func upgradeStack(ctx context.Context, r *Run, a StackUpgradeArgs) error {
	stack, err := runningStack(ctx, r, a.StackID)
	if err != nil {
		return err
	}
	recipe, update, err := newerApp(stack)
	if err != nil {
		return err
	}
	if update == nil {
		r.Result = "The newest version of the catalog runs already"
		return ClearAlert(ctx, r.Deps, stackUpdateAlertKey(stack.ID))
	}
	if a.Auto && !update.Small {
		r.Result = "This is a big step, so somebody has to start it"
		return nil
	}
	if err := replaceApp(ctx, r, stack, recipe, a.Auto); err != nil {
		if a.Auto && ctx.Err() == nil {
			err = errors.Join(err, autoUpdateFailed(ctx, r.Deps, stack, *update))
		}
		return err
	}
	r.Result = updateText(*update) + ". " + r.Result
	if _, err := r.Agent.StackDropOldImages(ctx, ops.StackDropOldImagesIn{Name: stack.Name}); err != nil { // only about disk space
		r.Printf("The previous images could not be deleted: %v", err)
	}
	clean := context.WithoutCancel(ctx)
	return errors.Join(
		r.Store.SetStackFailedUpdate(clean, db.SetStackFailedUpdateParams{ID: stack.ID}),
		r.Store.SetStackImages(clean, db.SetStackImagesParams{Images: "[]", ID: stack.ID}), // they were about the version before
		ClearAlert(clean, r.Deps, stackUpdateAlertKey(stack.ID)),
	)
}

func updateText(u recipes.Update) string {
	if u.From == u.To {
		return fmt.Sprintf("Updated %s to a new build of %s", u.Image, u.To)
	}
	return fmt.Sprintf("Updated %s from %s to %s", u.Image, u.From, u.To)
}

const updateFailed = "The update failed"

// replaceApp leaves the version before running if the new one doesn't work.
func replaceApp(ctx context.Context, r *Run, stack db.Stack, recipe recipes.Recipe, auto bool) error {
	next, err := upgraded(r.Box, stack, recipe)
	if err != nil {
		return err
	}
	ctx, c, err := newStackChange(ctx, r, stack, next)
	if err != nil {
		return err
	}
	if err := reserveStackPorts(ctx, r, stack, next); err != nil {
		return c.errorf("nothing was updated: %v", err)
	}
	c.place, err = OpenStackPlace(ctx, r.Store.Queries, r.Box, stack.ID)
	if errors.Is(err, sql.ErrNoRows) && !auto {
		c.Printf("This stack has no backup plan, so there is no backup of its data before the update")
		return c.replace(ctx, updateFailed, nil)
	}
	if err == nil {
		err = c.secure(ctx, beforeModule)
	}
	if errors.Is(err, sql.ErrNoRows) {
		err = errNoStackPlan
	}
	if err != nil {
		return c.untouched(ctx, "nothing was updated, because the backup before it failed: %v", why(ctx, err))
	}
	return c.replace(ctx, updateFailed, nil)
}

// reserveStackPorts keeps others from taking a port of the next version while the change runs.
func reserveStackPorts(ctx context.Context, r *Run, stack, next db.Stack) error {
	return r.Store.Tx(ctx, func(q *db.Queries) error {
		wanted := StackPorts(next.Ports)
		p, owner, err := PortOwner(ctx, q, stack.ID, wanted)
		if err != nil {
			return err
		}
		if owner != "" {
			return fmt.Errorf("the new version needs port %d/%s, which %s uses", p.Port, p.Protocol, owner)
		}
		if stack.Ports, err = encodePorts(WithReleasing(StackPorts(stack.Ports), wanted)); err != nil {
			return err
		}
		return StoreStack(ctx, q, r.Box, stack)
	})
}

func autoUpdateFailed(ctx context.Context, d *Deps, stack db.Stack, update recipes.Update) error {
	return errors.Join(
		d.Store.SetStackFailedUpdate(ctx, db.SetStackFailedUpdateParams{FailedUpdate: update.Images, ID: stack.ID}),
		RaiseAlert(ctx, d, Alert{
			Key: stackUpdateAlertKey(stack.ID), Severity: "warning", Title: "The automatic update of the Docker app " + stack.Name + " failed",
			Detail: "Open the job list to see why, and check that the app runs. The panel doesn't try this version again by itself.",
		}),
	)
}

// planAppUpdates starts one update at a time. What needs a person becomes an alert.
func planAppUpdates(ctx context.Context, d *Deps, now time.Time) error {
	if !features.Enabled(ctx, d.Store, "docker") {
		return nil
	}
	stacks, err := d.Store.ListAutoUpdateStacks(ctx)
	if err != nil {
		return err
	}
	stacks = slices.DeleteFunc(stacks, func(s db.Stack) bool { return !dueSince(s.AutoUpdateHour, s.AutoUpdateAt, now) })
	if len(stacks) == 0 {
		return nil
	}
	if soon, err := restartsSoon(ctx, d, now); err != nil || soon {
		return err
	}
	var problems []error
	for _, stack := range stacks {
		started, err := planAppUpdate(ctx, d, stack, now)
		if started {
			return errors.Join(append(problems, err)...)
		}
		if err != nil { // one stack must not keep the others from their updates
			problems = append(problems, fmt.Errorf("update of stack %s: %w", stack.Name, err))
		}
	}
	return errors.Join(problems...)
}

func planAppUpdate(ctx context.Context, d *Deps, stack db.Stack, now time.Time) (started bool, err error) {
	busy, err := d.Store.CountStackJobs(ctx, &stack.ID)
	if err != nil || busy > 0 { // the next look is in a few minutes
		return false, err
	}
	looked := func(q *db.Queries) error {
		return q.SetStackAutoUpdateLooked(ctx, db.SetStackAutoUpdateLookedParams{AutoUpdateAt: now.Unix(), ID: stack.ID})
	}
	_, update, err := newerApp(stack)
	if err != nil {
		return false, errors.Join(err, looked(d.Store.Queries))
	}
	if update == nil {
		return false, errors.Join(ClearAlert(ctx, d, stackUpdateAlertKey(stack.ID)), looked(d.Store.Queries))
	}
	if update.Images == stack.FailedUpdate { // its alert is open
		return false, looked(d.Store.Queries)
	}
	saved, err := StackBackupWorks(ctx, d.Store.Queries, stack.ID)
	if err != nil {
		return false, err
	}
	if !update.Small || !saved {
		return false, errors.Join(raiseUpdateWaits(ctx, d, stack, *update), looked(d.Store.Queries))
	}
	err = d.Store.Tx(ctx, func(q *db.Queries) error {
		if err := looked(q); err != nil {
			return err
		}
		spec := StackUpgradeSpec(stack)
		spec.Actor, spec.Args = "system", StackUpgradeArgs{StackID: stack.ID, Auto: true}
		_, err := Enqueue(ctx, q, d.Box, spec)
		return err
	})
	if err != nil {
		return false, err
	}
	Wake()
	return true, nil
}

func raiseUpdateWaits(ctx context.Context, d *Deps, stack db.Stack, update recipes.Update) error {
	detail := "The stack needs a working backup plan before it can update itself. Make one under Backups, or update by hand."
	if !update.Small {
		detail = "This is a big step that can need changes by hand. Read the release notes of the app, then update it on the page of the stack."
	}
	return RaiseAlert(ctx, d, Alert{
		Key: stackUpdateAlertKey(stack.ID), Severity: "info", Cause: update.Images,
		Title: fmt.Sprintf("An update of the Docker app %s waits for you: %s %s", stack.Name, update.Image, update.To), Detail: detail,
	})
}

func init() {
	Handle(stackUpgrade, upgradeStack)
	Every("app updates", 10*time.Minute, func(ctx context.Context, d *Deps) error { return planAppUpdates(ctx, d, clock.Now()) })
}
