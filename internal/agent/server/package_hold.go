package server

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
)

// ownPackage covers the panel and its packs: without updates they would keep their holes.
func ownPackage(name string) bool {
	name, _, _ = strings.Cut(name, ":")
	return name == "bulwarkcp" || strings.HasPrefix(name, "bulwarkcp-")
}

func (a *Agent) PackageHold(ctx context.Context, in ops.PackageHoldIn) (out ops.PackageHoldOut, err error) {
	if in.Hold && ownPackage(in.Name) {
		return out, proto.Errorf("denied", "the packages of BulwarkCP can't be held, because their updates close security holes")
	}
	unlock, err := a.locks.lock(ctx, "apt")
	if err != nil {
		return out, err
	}
	defer unlock()
	release, err := exec.Hold(ctx, exec.PackageUnit, logLines(ctx)) // an installation of the agent before this one may still run
	if err != nil {
		return out, err
	}
	defer release()
	action := "unhold"
	if in.Hold {
		action = "hold"
		if err := packageInstalled(ctx, in.Name); err != nil {
			return out, err
		}
	} else if held, err := heldPackages(ctx); err != nil || !slices.Contains(held, in.Name) { // apt-mark takes an unknown name as a pattern
		return out, err
	}
	if _, err := exec.Run(ctx, exec.Cmd{Bin: exec.AptMark, Args: []string{action, "--", in.Name}}); err != nil {
		if otherWasFaster(err) { // dpkg doesn't wait for its lock here
			return out, proto.Errorf("conflict", "the server is installing packages right now, try again in a few minutes")
		}
		return out, fmt.Errorf("%s the package %s: %w", action, in.Name, err)
	}
	return out, nil
}

// packageInstalled matters because apt would also hold a package that isn't there, which only keeps it from being installed.
func packageInstalled(ctx context.Context, name string) error {
	text, err := exec.Run(ctx, exec.Cmd{Bin: exec.DpkgQuery, Args: []string{"--show", "--showformat=${db:Status-Status}\n", "--", name}})
	var failed *exec.Error
	if err != nil && !errors.As(err, &failed) {
		return fmt.Errorf("look for the package %s: %w", name, err)
	}
	if err != nil || !slices.Contains(strings.Fields(text), "installed") {
		return proto.Errorf("not_found", "the package %s is not installed", name)
	}
	return nil
}

func heldPackages(ctx context.Context) ([]string, error) {
	text, err := exec.Run(ctx, exec.Cmd{Bin: exec.AptMark, Args: []string{"showhold"}})
	if err != nil {
		return nil, fmt.Errorf("list the held packages: %w", err)
	}
	return strings.Fields(text), nil
}

// heldUpdates are those that only a hold keeps back, on the package itself or on another one that it needs.
func heldUpdates(ctx context.Context, others []ops.Package) ([]ops.Package, error) {
	all, err := simulateUpgrade(ctx, "--ignore-hold")
	if err != nil {
		return nil, err
	}
	packages := onlyHeld(all, others)
	return packages, markManaged(ctx, packages)
}

// onlyHeld leaves out packages that would only come along.
func onlyHeld(all, others []ops.Package) []ops.Package {
	all = slices.DeleteFunc(all, func(p ops.Package) bool {
		return p.Current == "" || slices.ContainsFunc(others, func(o ops.Package) bool { return o.Name == p.Name })
	})
	for i := range all {
		all[i].Held = true
	}
	return all
}
