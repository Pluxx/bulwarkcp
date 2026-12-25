package server

import (
	"context"
	"errors"

	"bulwarkcp/internal/agent/fsx"
	"bulwarkcp/internal/render"
)

// setupFirewallBoot installs what loads the firewall when the server starts. It never loads rules now: that would end the trial of
// new ones. "reenable", because earlier versions had these units in the package and left links to them.
func setupFirewallBoot(ctx context.Context) error {
	files, err := render.FirewallUnits()
	if err != nil {
		return err
	}
	var tx fsx.Txn
	for _, f := range files {
		if _, err := tx.Write(f.Path, []byte(f.Content), f.Mode, 0); err != nil {
			return errors.Join(err, tx.Rollback())
		}
	}
	if err := errors.Join(systemctl(ctx, "daemon-reload"), systemctl(ctx, "reenable", render.FirewallUnit, render.BlocksUnit)); err != nil {
		return errors.Join(err, tx.Rollback())
	}
	tx.Commit()
	return nil
}
