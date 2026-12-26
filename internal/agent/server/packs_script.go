package server

import (
	"context"
	"errors"
	"fmt"
	"time"

	"bulwarkcp/internal/agent/fsx"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/modules"
	"bulwarkcp/internal/render"
)

// emptyModule does nothing. That it loads shows that the runner starts within its limits.
const emptyModule = "def page(ctx): return []\ndef action(ctx, name, args): return []\n"

// PackScriptRunner treats the runner for modules (ADR 032) like a pack without a package: the program is part of the panel.
func (a *Agent) PackScriptRunner(ctx context.Context, in ops.PackScriptRunnerIn) (out ops.PackScriptRunnerOut, err error) {
	unlock, err := a.lockPacks(ctx)
	if err != nil {
		return out, err
	}
	defer unlock()
	if !in.Enabled {
		return out, removePackUnits(ctx, render.ScriptRunner)
	}
	return out, enableScriptRunner(ctx)
}

func enableScriptRunner(ctx context.Context) error {
	if !exists(render.PackProgram(render.ScriptRunner)) {
		return proto.Errorf("not_found", "the runner for modules is missing in this installation of BulwarkCP")
	}
	own, err := ownAddresses(ctx)
	if err != nil {
		return err
	}
	had := hasPackUnits(render.ScriptRunner)
	if err := changePackUnits(ctx, func(tx *fsx.Txn) error { return writePackUnits(ctx, tx, render.ScriptRunner, own) }); err != nil {
		return err
	}
	if err = startScriptRunner(ctx); err == nil || had { // modules that are there need the units, even if something is wrong for now
		return err
	}
	undo, cancel := context.WithTimeout(context.WithoutCancel(ctx), undoTimeout)
	defer cancel()
	return errors.Join(err, removePackUnits(undo, render.ScriptRunner))
}

func startScriptRunner(ctx context.Context) error {
	unit := render.PackSocketUnit(render.ScriptRunner)
	if err := systemctl(ctx, "enable", "--", unit); err != nil {
		return err
	}
	socket, err := unitProperties(ctx, unit, "ActiveState")
	if err != nil {
		return err
	}
	if socket["ActiveState"] != "active" || !exists(render.PackSocket(render.ScriptRunner)) {
		if err := systemctl(ctx, "restart", "--", unit); err != nil {
			return err
		}
	}
	client := modules.Client{Socket: render.PackSocket(render.ScriptRunner)}
	for try := 1; ; try++ {
		_, err := client.Ask(ctx, modules.Request{Call: modules.CallCheck, Script: emptyModule})
		if err == nil {
			return nil
		}
		if try == packHelloTries {
			return fmt.Errorf("the runner for modules doesn't work: %w", err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(packHelloPause):
		}
	}
}
