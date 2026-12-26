package server

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/packs/protocol"
	"bulwarkcp/internal/panelupdate"
	"bulwarkcp/internal/render"
)

// Optional packages of the panel, see ADR 029. packs_check.go looks into a package, packs_install.go puts it in place and takes it
// away, packs_units.go has the units and what they allow.

// packNames are the packs that exist. A new one needs a line here and in the enum of the operations.
var packNames = []string{"llm"}

const packsDir = "/var/lib/bulwarkcp-packs/" // for each pack the package that is installed, as the way back

func (a *Agent) PackList(ctx context.Context, _ ops.PackListIn) (out ops.PackListOut, err error) {
	out.Packs = []ops.Pack{}
	for _, name := range packNames {
		installed, err := installedPack(ctx, name)
		if err != nil {
			return out, err
		}
		if installed == nil && !hasPackUnits(name) {
			continue
		}
		pack := ops.Pack{Name: name, State: "broken"} // units without a package: somebody removed it with apt
		if installed != nil {
			if pack, err = packState(ctx, name, *installed); err != nil {
				return out, err
			}
		}
		pack.AvailableVersion = newerPack(ctx, name, pack.Version)
		out.Packs = append(out.Packs, pack)
	}
	return out, nil
}

// dpkgPack is what dpkg knows about a package. State is "installed" only when nothing is missing.
type dpkgPack struct{ state, version string }

// installedPack returns nil when there is nothing of it.
func installedPack(ctx context.Context, name string) (*dpkgPack, error) {
	text, err := exec.Run(ctx, exec.Cmd{
		Bin: exec.DpkgQuery, Args: []string{"--show", "--showformat=${db:Status-Status} ${Version}", "--", packPrefix + name}, OKExit: map[int]bool{1: true},
	})
	if err != nil {
		return nil, fmt.Errorf("look for the pack %s: %w", name, err)
	}
	state, version, _ := strings.Cut(strings.TrimSpace(text), " ")
	known := validate.PanelVersion(version) == nil // otherwise it is "no packages found matching …"
	if !known || state == "not-installed" || state == "config-files" {
		return nil, nil
	}
	return &dpkgPack{state, version}, nil
}

func packState(ctx context.Context, name string, installed dpkgPack) (ops.Pack, error) {
	pack := ops.Pack{Name: name, Version: installed.version, State: "broken"}
	text, err := os.ReadFile(render.PackFolder(name) + "/manifest.json")
	if err != nil {
		return pack, nil //nolint:nilerr // that is what "broken" means
	}
	m, err := parseManifest(text, name)
	if err != nil || m.Version != installed.version || installed.state != "installed" || !exists(render.PackProgram(name)) {
		return pack, nil //nolint:nilerr // likewise
	}
	pack.Protocol = m.Protocol
	if !fitsPanel(m.Protocol) {
		pack.State = "unfit"
		return pack, nil
	}
	socket, err := unitProperties(ctx, render.PackSocketUnit(name), "ActiveState")
	if err != nil {
		return pack, err
	}
	if socket["ActiveState"] == "active" && exists(render.PackSocket(name)) {
		pack.State = "ready"
	}
	return pack, nil
}

func fitsPanel(version int) bool { return version == protocol.Version }

// newerPack returns "" when the repository can't be asked. panel.release says what is wrong with it.
func newerPack(ctx context.Context, name, installed string) string {
	release, err := offeredPack(ctx, name, "")
	if err != nil || release == nil {
		return ""
	}
	if installed == "" {
		return release.version
	}
	if newer, err := isNewer(ctx, release.version, installed); err != nil || !newer {
		return ""
	}
	return release.version
}

func (a *Agent) PackInstall(ctx context.Context, in ops.PackInstallIn) (out ops.PackInstallOut, err error) {
	unlock, err := a.lockPackages(ctx)
	if err != nil {
		return out, err
	}
	defer unlock()
	if !exists(panelSource) {
		return out, proto.Errorf("not_found", "this server has no BulwarkCP repository. Install the pack from its file: sudo bulwarkcp pack install ./%s%s_<version>.deb", packPrefix, in.Name)
	}
	if err := refreshPanelIndex(ctx); err != nil {
		return out, err
	}
	release, err := offeredPack(ctx, in.Name, in.Version)
	if err != nil {
		return out, err
	}
	if release == nil {
		return out, proto.Errorf("not_found", "the repository has no such version of the pack %s that fits this panel", in.Name)
	}
	installed, err := installedPack(ctx, in.Name)
	if err != nil {
		return out, err
	}
	if installed != nil && installed.version == release.version {
		if pack, err := packState(ctx, in.Name, *installed); err != nil || pack.State == "ready" {
			return ops.PackInstallOut{Version: installed.version, Previous: installed.version}, err
		}
	}
	if err := downloadPack(ctx, in.Name, *release); err != nil {
		return out, err
	}
	return installPack(ctx, in.Name)
}

func (a *Agent) PackRemove(ctx context.Context, in ops.PackRemoveIn) (out ops.PackRemoveOut, err error) {
	unlock, err := a.lockPackages(ctx)
	if err != nil {
		return out, err
	}
	defer unlock()
	return out, removePack(ctx, in.Name)
}

// lockPackages is lockPacks for work with apt or dpkg.
func (a *Agent) lockPackages(ctx context.Context) (unlock func(), err error) {
	free, err := a.lockPacks(ctx)
	if err != nil {
		return nil, err
	}
	freeApt, err := a.locks.lock(ctx, "apt")
	if err != nil {
		free()
		return nil, err
	}
	return func() { freeApt(); free() }, nil
}

// lockPacks also keeps an update of the panel from starting, which would end the agent halfway.
func (a *Agent) lockPacks(ctx context.Context) (unlock func(), err error) {
	free, err := a.locks.lock(ctx, "panel")
	if err != nil {
		return nil, err
	}
	release, err := lockPackFile(ctx)
	if err != nil {
		free()
		return nil, err
	}
	if err := noPanelUpdate(); err != nil {
		release()
		free()
		return nil, err
	}
	return func() { release(); free() }, nil
}

func noPanelUpdate() error {
	running, err := panelupdate.Current()
	if err == nil && running != nil {
		err = proto.Errorf("conflict", "BulwarkCP itself is being updated to %s; try again afterwards", running.To)
	}
	return err
}

// lockPackFile excludes the command line and setup, which are other processes.
func lockPackFile(ctx context.Context) (unlock func(), err error) {
	if err := os.MkdirAll(packsDir, 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(packsDir, "lock"), os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() { f.Close() }, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) {
			return nil, errors.Join(err, f.Close())
		}
		select {
		case <-ctx.Done():
			return nil, errors.Join(fmt.Errorf("another change of a pack is still running: %w", ctx.Err()), f.Close())
		case <-time.After(500 * time.Millisecond):
		}
	}
}

// needsPackStart is also true for an installation that ended before it wrote the units, and for the runner for modules, whose units
// depend on the same addresses.
func needsPackStart(name string) bool {
	return hasPackUnits(name) || exists(newPack(name)) || hasPackUnits(render.ScriptRunner)
}

// startWithPacks also ends an installation that the last agent could not finish.
func (a *Agent) startWithPacks(ctx context.Context, own []netip.Addr) error {
	if err := refreshPacks(ctx, own); err != nil {
		return err
	}
	unfinished := slices.DeleteFunc(slices.Clone(packNames), func(name string) bool { return !exists(newPack(name)) })
	if len(unfinished) == 0 {
		return nil
	}
	unlock, err := a.lockPackages(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	var errs []error
	for _, name := range unfinished {
		errs = append(errs, settlePack(ctx, name))
	}
	return errors.Join(errs...)
}
