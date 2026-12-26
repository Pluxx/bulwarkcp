package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"os"
	"slices"
	"time"

	"bulwarkcp/internal/agent/fsx"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/render"
)

const (
	packConfigDir = configDir + "/packs"
	packSetupTime = 10 * time.Second // the most that an update of the panel waits because of packs
)

// PackConfigure counts for the next request: those that run keep what they had.
func (a *Agent) PackConfigure(ctx context.Context, in ops.PackConfigureIn) (out ops.PackConfigureOut, err error) {
	own, err := ownAddresses(ctx)
	if err != nil {
		return out, err
	}
	if err := checkPackServer(in.OwnServer, own); err != nil {
		return out, err
	}
	unlock, err := a.lockPacks(ctx)
	if err != nil {
		return out, err
	}
	defer unlock()
	installed, err := installedPack(ctx, in.Name)
	if err != nil {
		return out, err
	}
	if installed == nil || !hasPackUnits(in.Name) {
		return out, proto.Errorf("not_found", "the pack %s is not installed", in.Name)
	}
	return out, changePackUnits(ctx, func(tx *fsx.Txn) error {
		if err := writePackServer(tx, in.Name, in.OwnServer); err != nil {
			return err
		}
		return writePackUnits(ctx, tx, in.Name, own)
	})
}

// changePackUnits does all of it or nothing.
func changePackUnits(ctx context.Context, change func(*fsx.Txn) error) error {
	var tx fsx.Txn
	if err := change(&tx); err != nil {
		undo, cancel := context.WithTimeout(context.WithoutCancel(ctx), undoTimeout)
		defer cancel()
		return errors.Join(err, tx.Rollback(), systemctl(undo, "daemon-reload"))
	}
	tx.Commit()
	return nil
}

// checkPackServer: systemd filters addresses, but no ports. So at least the panel's own programs can't be what an owner enters.
func checkPackServer(s ops.PackServer, own []netip.Addr) error {
	if (len(s.HostIP) == 0) != (s.Port == 0) {
		return proto.Errorf("invalid", "own_server: an address and a port belong together")
	}
	service, taken := validate.ServicePortIn(s.Port, s.Port)
	for _, text := range s.HostIP {
		address, err := netip.ParseAddr(text)
		if err != nil {
			return proto.Errorf("invalid", "own_server: %q is not an address", text)
		}
		if taken && (address.IsLoopback() || slices.Contains(own, address)) {
			return proto.Errorf("invalid", "own_server: port %d of this server belongs to %s", s.Port, service.Owner)
		}
	}
	return nil
}

func packServerFile(name string) string { return packConfigDir + "/" + name + ".json" }

func writePackServer(tx *fsx.Txn, name string, s ops.PackServer) error {
	if len(s.HostIP) == 0 {
		_, err := tx.Remove(packServerFile(name))
		return err
	}
	text, err := json.Marshal(s)
	if err != nil {
		return err
	}
	if err := ensureConfigDir(packConfigDir); err != nil {
		return err
	}
	_, err = tx.Write(packServerFile(name), append(text, '\n'), 0o600, 0)
	return err
}

func packServer(name string) (out []netip.Addr, err error) {
	text, err := os.ReadFile(packServerFile(name))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var s ops.PackServer
	if err := errors.Join(json.Unmarshal(text, &s), s.Validate()); err != nil {
		return nil, fmt.Errorf("saved server of the pack %s: %w", name, err)
	}
	for _, ip := range s.HostIP {
		address, err := netip.ParseAddr(ip)
		if err != nil {
			return nil, fmt.Errorf("saved server of the pack %s: %w", name, err)
		}
		out = append(out, address)
	}
	return out, nil
}

func hasPackUnits(name string) bool { return exists(render.UnitDir + render.PackSocketUnit(name)) }

// writePackUnits brings the units in line with the owner's server and with the addresses of this one.
func writePackUnits(ctx context.Context, tx *fsx.Txn, name string, own []netip.Addr) error {
	resolvers, err := resolverAddresses()
	if err != nil {
		return err
	}
	server, err := packServer(name)
	if err != nil {
		return err
	}
	files, err := render.PackUnits(render.Pack{Name: name, Resolvers: resolvers, Server: server, Own: own})
	if err != nil {
		return err
	}
	changed := false
	for _, f := range files {
		written, err := tx.Write(f.Path, []byte(f.Content), f.Mode, 0)
		if err != nil {
			return err
		}
		changed = changed || written
	}
	if !changed {
		return nil
	}
	return systemctl(ctx, "daemon-reload")
}

// setupPacks runs with each upgrade of the panel, whose units for packs may be new. An update must never fail or wait because of a pack.
func setupPacks(ctx context.Context) {
	if !anyPackUnits() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, packSetupTime)
	defer cancel()
	own, err := ownAddresses(ctx)
	if err == nil {
		err = refreshPacks(ctx, own)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "The packs keep their old settings until the agent starts again: %v\n", err)
	}
}

func anyPackUnits() bool {
	return slices.ContainsFunc(packNames, hasPackUnits) || hasPackUnits(render.ScriptRunner)
}

func refreshPacks(ctx context.Context, own []netip.Addr) error {
	if !anyPackUnits() {
		return nil
	}
	unlock, err := lockPackFile(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	var errs []error
	for _, name := range packNames {
		if hasPackUnits(name) {
			errs = append(errs, refreshPack(ctx, name, own))
		}
	}
	if hasPackUnits(render.ScriptRunner) {
		errs = append(errs, refreshPackUnits(ctx, render.ScriptRunner, own))
	}
	return errors.Join(errs...)
}

func refreshPack(ctx context.Context, name string, own []netip.Addr) error {
	installed, err := installedPack(ctx, name)
	if err != nil {
		return err
	}
	if installed == nil { // somebody removed it with apt
		return forgetPack(ctx, name)
	}
	return refreshPackUnits(ctx, name, own)
}

func refreshPackUnits(ctx context.Context, name string, own []netip.Addr) error {
	if err := changePackUnits(ctx, func(tx *fsx.Txn) error { return writePackUnits(ctx, tx, name, own) }); err != nil {
		return err
	}
	if exists(render.PackSocket(name)) {
		return nil
	}
	return systemctl(ctx, "restart", "--", render.PackSocketUnit(name))
}

func stopPack(ctx context.Context, name string) error {
	if hasPackUnits(name) {
		if err := systemctl(ctx, "disable", "--now", "--", render.PackSocketUnit(name)); err != nil {
			return err
		}
	}
	return systemctl(ctx, "stop", "--", render.PackInstances(name))
}

func removePackUnits(ctx context.Context, name string) error {
	if err := stopPack(ctx, name); err != nil {
		return err
	}
	for _, unit := range []string{render.PackSocketUnit(name), render.PackServiceUnit(name)} {
		if err := removeIfThere(render.UnitDir + unit); err != nil {
			return err
		}
	}
	_ = systemctl(ctx, "reset-failed", "--", render.PackSocketUnit(name)) // it fails when there is nothing to forget
	return systemctl(ctx, "daemon-reload")
}
