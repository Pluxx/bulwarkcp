package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/fsx"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/panelrestore"
	"bulwarkcp/internal/panelupdate"
)

const panelUpdateUnit = "bulwarkcp-update.service"

// panelOffer is what the panel's own repository has for this server.
type panelOffer struct {
	installed  string
	repository bool
	problem    string
	release    *panelRelease // nil when nothing newer is there
}

func (a *Agent) PanelRelease(ctx context.Context, in ops.PanelReleaseIn) (out ops.PanelReleaseOut, err error) {
	offer, err := a.panelOffer(ctx, in.Refresh)
	out.Installed, out.Repository, out.Problem = offer.installed, offer.repository, offer.problem
	if r := offer.release; r != nil {
		out.Offered, out.Rollout, out.Security = r.version, r.rollout, r.security
	}
	return out, err
}

// panelOffer compares with the index instead of apt's candidate: install.sh lets the installed version outrank a newer one,
// because an upgrade by apt alone would skip the way back.
func (a *Agent) panelOffer(ctx context.Context, refresh bool) (o panelOffer, err error) {
	o.repository = exists(panelSource)
	if o.installed, err = installedPanel(ctx); err != nil || !o.repository {
		return o, err
	}
	unlock, err := a.locks.lock(ctx, "apt")
	if err != nil {
		return o, err
	}
	defer unlock()
	if refresh {
		if err := refreshPanelIndex(ctx); err != nil {
			return o, err
		}
	}
	suite, err := panelSuite()
	if err != nil {
		return o, err
	}
	if o.problem, err = panelIndexProblem(ctx, suite); err != nil || o.problem != "" {
		return o, err
	}
	releases, err := panelReleases(ctx)
	if err != nil {
		return o, err
	}
	newest := newestRelease(releases, suite)
	if newest == nil {
		return o, nil
	}
	newer, err := isNewer(ctx, newest.version, o.installed)
	if err == nil && newer {
		o.release = newest
	}
	return o, err
}

// PanelUpdate only starts the work, because the agent restarts during it.
func (a *Agent) PanelUpdate(ctx context.Context, in ops.PanelUpdateIn) (out ops.PanelUpdateOut, err error) {
	unlock, err := a.locks.lock(ctx, "panel")
	if err != nil {
		return out, err
	}
	defer unlock()
	running, err := panelupdate.Current()
	if err != nil {
		return out, err
	}
	if running != nil {
		// After a crash that systemd gave up on, asking again brings it to its end.
		return out, errors.Join(proto.Errorf("conflict", "the update to %s is still running", running.To), startPanelUpdate(ctx))
	}
	offer, err := a.panelOffer(ctx, false)
	if err != nil {
		return out, err
	}
	release := offer.release
	if release == nil || release.version != in.Version {
		return out, proto.Errorf("not_found", "the repository doesn't offer %s as an update", in.Version)
	}
	if err := prepareUpdater(); err != nil {
		return out, fmt.Errorf("prepare the update: %w", err)
	}
	plan := panelupdate.Plan{From: offer.installed, To: release.version, SHA256: release.sha256, Security: release.security, Step: panelupdate.Prepare}
	if err := savePlan(plan); err != nil {
		return out, err
	}
	restoring, err := panelrestore.Current() // after the plan is there, see startReturn
	if err == nil && restoring != nil {
		err = proto.Errorf("conflict", "the panel is just being brought back from a backup. Try again when that has ended")
	}
	if err == nil {
		err = startPanelUpdate(ctx)
	}
	if err != nil {
		return out, errors.Join(err, os.Remove(filepath.Join(panelupdate.Dir, panelupdate.PlanFile)))
	}
	return out, nil
}

func startPanelUpdate(ctx context.Context) error {
	_ = systemctl(ctx, "reset-failed", "--", panelUpdateUnit) // it may have given up after several crashes
	return systemctl(ctx, "start", "--no-block", "--", panelUpdateUnit)
}

func prepareUpdater() error {
	if err := os.MkdirAll(panelupdate.Dir, 0o755); err != nil {
		return err
	}
	program, err := os.ReadFile("/usr/bin/bulwarkcp")
	if err != nil {
		return err
	}
	return fsx.WriteFile(filepath.Join(panelupdate.Dir, "bulwarkcp"), program, 0o755, 0)
}

func savePlan(p panelupdate.Plan) error { return savePanelState(panelupdate.PlanFile, p) }

func savePanelState(name string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	group, err := groupID(panelUser)
	if err != nil {
		return err
	}
	return fsx.WriteFile(filepath.Join(panelupdate.Dir, name), raw, 0o640, group) // a reason may quote the log of a program
}

// installedPanel returns the version only while the package is completely installed.
func installedPanel(ctx context.Context) (string, error) {
	text, err := exec.Run(ctx, exec.Cmd{Bin: exec.DpkgQuery, Args: []string{"--show", "--showformat=${db:Status-Status} ${Version}", "--", panelPackage}})
	if err != nil {
		return "", err
	}
	state, version, _ := strings.Cut(strings.TrimSpace(text), " ")
	if state != "installed" {
		return "", fmt.Errorf("the package %s is not completely installed (%s)", panelPackage, state)
	}
	return version, nil
}

func isNewer(ctx context.Context, a, b string) (bool, error) {
	_, err := exec.Run(ctx, exec.Cmd{Bin: exec.Dpkg, Args: []string{"--compare-versions", a, "gt", b}})
	var failed *exec.Error
	if errors.As(err, &failed) && failed.Code == 1 {
		return false, nil
	}
	return err == nil, err
}
