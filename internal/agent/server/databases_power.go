package server

import (
	"context"
	"errors"
	"slices"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/render"
)

// databaseServers maps the engines to their units. postgresql.service takes its clusters along.
var databaseServers = []struct{ engine, unit string }{{"mariadb", "mariadb.service"}, {"postgresql", "postgresql.service"}}

func (a *Agent) DBPower(ctx context.Context, in ops.DBPowerIn) (out ops.DBPowerOut, err error) {
	units := []string{render.LDBSocket}
	for _, s := range databaseServers {
		unlock, err := a.locks.lock(ctx, "db:"+s.engine)
		if err != nil {
			return out, err
		}
		defer unlock()
		units = append(units, s.unit)
	}
	states, err := unitStates(ctx, units...)
	if err != nil {
		return out, err
	}
	units = slices.DeleteFunc(units, func(u string) bool { return !states[u].loaded }) // not installed
	if in.On {
		return out, switchUnits(ctx, "enable", units)
	}
	for _, s := range databaseServers {
		if states[s.unit].active {
			if err := noDatabases(ctx, s.engine); err != nil {
				return out, err
			}
		}
	}
	if err := switchOffDatabases(ctx, units); err != nil {
		wasOn := slices.DeleteFunc(units, func(u string) bool { return !states[u].enabled })
		undo, cancel := context.WithTimeout(context.WithoutCancel(ctx), undoTimeout)
		defer cancel()
		return out, errors.Join(err, switchUnits(undo, "enable", wasOn))
	}
	return out, nil
}

// noDatabases protects databases that somebody made without the panel. Then the server isn't the panel's to stop.
func noDatabases(ctx context.Context, name string) error {
	limited, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	e := engine(name)
	all, err := e.list(limited)
	if err != nil {
		return err
	}
	for _, d := range all {
		if !slices.Contains(e.system(), d.Name) {
			return proto.Errorf("conflict", "%s still has the database %s, so it keeps running", name, d.Name)
		}
	}
	return nil
}

func switchOffDatabases(ctx context.Context, units []string) error {
	if err := switchUnits(ctx, "disable", units); err != nil {
		return err
	}
	if !slices.Contains(units, render.LDBSocket) {
		return nil
	}
	return systemctl(ctx, "stop", render.LDBService) // a visitor may still have it running
}

func switchUnits(ctx context.Context, action string, units []string) error {
	for _, unit := range units {
		if err := systemctl(ctx, action, "--now", unit); err != nil {
			return err
		}
	}
	return nil
}
