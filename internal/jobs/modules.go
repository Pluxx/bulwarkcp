package jobs

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/events"
	"bulwarkcp/internal/modules"
	"bulwarkcp/internal/store/db"
)

const (
	moduleAdd    = "module.add"
	moduleRemove = "module.remove"
	modulesLock  = "modules"

	scriptSocket = "/run/bulwarkcp/pack-" + modules.RunnerName + ".sock"
	checkLimit   = 30 * time.Second
)

// ScriptRunner runs a call of a module, see ADR 032.
type ScriptRunner interface {
	Ask(ctx context.Context, req modules.Request) (modules.Answer, error)
}

// Scripts returns the runner of this server unless a test has its own.
func Scripts(own ScriptRunner) ScriptRunner {
	return cmp.Or(own, ScriptRunner(modules.Client{Socket: scriptSocket}))
}

type (
	// ModuleAddArgs has what the owner agreed to. The hash and the header were checked with it.
	ModuleAddArgs struct {
		Script string `json:"script"`
		Sha256 string `json:"sha256"`
	}
	ModuleRemoveArgs struct {
		Name string `json:"name"`
	}
)

func ModuleAddSpec(title string, a ModuleAddArgs) Spec {
	return Spec{Kind: moduleAdd, Title: "Add the module " + title, Lock: modulesLock, Args: a}
}

func ModuleRevertSpec(title string, a ModuleAddArgs) Spec {
	return Spec{Kind: moduleAdd, Title: "Go back to the previous version of the module " + title, Lock: modulesLock, Args: a}
}

func ModuleRemoveSpec(name, title string) Spec {
	return Spec{Kind: moduleRemove, Title: "Remove the module " + title, Lock: modulesLock, Args: ModuleRemoveArgs{Name: name}}
}

func addModule(ctx context.Context, r *Run, a ModuleAddArgs) error {
	header, err := modules.ParseHeader(a.Script)
	if err != nil {
		return fmt.Errorf("read the header: %w", err)
	}
	err = tryScript(ctx, r, header, a.Script)
	if err == nil {
		err = r.Store.SetModule(ctx, db.SetModuleParams{Name: header.Name, Script: a.Script, Sha256: a.Sha256, AddedAt: time.Now().Unix()})
	}
	if err != nil {
		return errors.Join(err, dropIdleRunner(context.WithoutCancel(ctx), r))
	}
	return modulesChanged(ctx, r, header.Name)
}

func tryScript(ctx context.Context, r *Run, header modules.Header, script string) error {
	if _, err := r.Agent.PackScriptRunner(ctx, ops.PackScriptRunnerIn{Enabled: true}); err != nil {
		return fmt.Errorf("prepare the script runner: %w", err)
	}
	r.Printf("Loading the script")
	limited, cancel := context.WithTimeout(ctx, checkLimit)
	defer cancel()
	_, err := Scripts(r.Scripts).Ask(limited, modules.Request{Protocol: modules.Version, Call: modules.CallCheck, Script: script, Hosts: header.Hosts, Background: header.Background})
	if err != nil {
		return fmt.Errorf("the module %s was not added, because its script can't be loaded: %w", header.Name, err)
	}
	return nil
}

// dropIdleRunner removes the units when no module needs them.
func dropIdleRunner(ctx context.Context, r *Run) error {
	n, err := r.Store.CountModules(ctx)
	if err != nil || n > 0 {
		return err
	}
	if _, err := r.Agent.PackScriptRunner(ctx, ops.PackScriptRunnerIn{Enabled: false}); err != nil {
		return fmt.Errorf("remove the script runner: %w", err)
	}
	return nil
}

// removeModule takes the units away first, so that a failure can be repeated: the module is still in the list then.
func removeModule(ctx context.Context, r *Run, a ModuleRemoveArgs) error {
	rows, err := r.Store.ListModules(ctx)
	if err != nil {
		return err
	}
	if len(rows) == 1 && rows[0].Name == a.Name {
		if _, err := r.Agent.PackScriptRunner(ctx, ops.PackScriptRunnerIn{Enabled: false}); err != nil {
			return fmt.Errorf("remove the script runner: %w", err)
		}
	}
	clean := context.WithoutCancel(ctx)
	err = r.Store.Tx(clean, func(q *db.Queries) error {
		if _, err := q.DeleteModule(clean, a.Name); err != nil {
			return err
		}
		return stopTicksOf(clean, q, r.Box, a.Name)
	})
	if err != nil {
		return err
	}
	return modulesChanged(ctx, r, a.Name)
}

func modulesChanged(ctx context.Context, r *Run, name string) error {
	return events.Publish(context.WithoutCancel(ctx), r.Store, events.Event{Type: "module", AdminOnly: true, Data: map[string]any{"name": name}})
}

func init() {
	Handle(moduleAdd, addModule)
	Handle(moduleRemove, removeModule)
}
