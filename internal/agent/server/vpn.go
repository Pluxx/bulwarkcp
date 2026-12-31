package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/fsx"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/render"
	"bulwarkcp/internal/vpn"
)

const vpnOpLock = "vpn" // before nginxLock and localPortsLock

func (a *Agent) VpnApply(ctx context.Context, in ops.VpnApplyIn) (out ops.VpnApplyOut, err error) {
	unlock, err := a.locks.lock(ctx, vpnOpLock)
	if err != nil {
		return out, err
	}
	defer unlock()
	if !exists(exec.Wg.String()) {
		return out, proto.Errorf("not_found", "WireGuard is not installed; switch the VPN off and on again")
	}
	if err := checkVPNDevices(in.Devices); err != nil {
		return out, err
	}
	if err := checkVPNAddresses(in.Addresses); err != nil {
		return out, err
	}
	before, err := readVPN()
	if err != nil {
		return out, err
	}
	if before != nil {
		if err := a.shutOut(ctx, before.Devices, in); err != nil {
			return out, err
		}
	}
	if before == nil || before.Port != in.Port {
		if err := freeForVPN(ctx, in.Port); err != nil {
			return out, err
		}
	}
	server, err := knownVPNServer()
	if err != nil {
		return out, err
	}
	report, err := a.changeVPN(ctx, before != nil, in, server)
	if err != nil && before != nil && before.Port == in.Port {
		return out, a.othersAreOut(ctx, err)
	}
	if err != nil {
		return out, err
	}
	out.Network, out.Warnings = server.Network.String(), report.Warnings
	if out.PublicKey, err = server.publicKey(); err != nil {
		return out, err
	}
	// Not undone if it fails: a device that was deleted must stay out, and the kernel has forgotten it already.
	return out, a.refreshPanelFile(ctx)
}

// shutOut comes before everything else, and isn't undone if that fails: a lost phone must not stay because the server has no way to the
// internet, for example.
func (a *Agent) shutOut(ctx context.Context, before []ops.VPNDevice, in ops.VpnApplyIn) error {
	kept := keptDevices(before, in.Devices)
	if len(kept) == len(before) {
		return nil
	}
	state, err := readVPN()
	if err != nil || state == nil {
		return errors.Join(errors.New("the settings of the VPN are missing"), err)
	}
	state.Devices = kept
	var tx fsx.Txn
	if err := writeRecord(&tx, vpnStatePath, state); err != nil {
		return errors.Join(fmt.Errorf("write the settings of the VPN: %w", err), tx.Rollback())
	}
	tx.Commit()
	return a.enforceDevices(ctx)
}

// enforceDevices lets nobody in who isn't in the record, neither to the VPN nor to the panel.
func (a *Agent) enforceDevices(ctx context.Context) error {
	if _, err := exec.Host(ctx, exec.Cmd{Bin: exec.Self, Args: []string{"vpn-sync"}}, vpnWrites...); err != nil {
		return fmt.Errorf("shut out devices: %w", vpnFailure(err))
	}
	return a.refreshPanelFile(ctx)
}

// othersAreOut marks a failure after which the panel may still forget a device that it deletes. An earlier attempt can have stopped
// halfway, so it makes sure first.
func (a *Agent) othersAreOut(ctx context.Context, failure error) error {
	sure, cancel := context.WithTimeout(context.WithoutCancel(ctx), undoTimeout)
	defer cancel()
	if err := a.enforceDevices(sure); err != nil {
		return errors.Join(failure, err)
	}
	return shutOutFailure(failure)
}

func shutOutFailure(failure error) error {
	message := failure.Error()
	if e, ok := errors.AsType[*proto.Error](failure); ok {
		message = e.Message
	}
	return proto.Errorf(ops.CodeOthersOut, "%s", message)
}

func keptDevices(before, now []ops.VPNDevice) []ops.VPNDevice {
	kept := []ops.VPNDevice{}
	for _, d := range before {
		if slices.ContainsFunc(now, func(n ops.VPNDevice) bool { return n.PublicKey == d.PublicKey && n.Host == d.Host }) {
			kept = append(kept, d)
		}
	}
	return kept
}

func freeForVPN(ctx context.Context, port int) error {
	ssh, err := knownSSHPorts(ctx)
	if err != nil {
		return err
	}
	claims, err := savedClaims()
	if err != nil {
		return err
	}
	udp, _ := os.ReadFile("/proc/1/net/udp") // of the server: the agent has a network of its own
	udp6, _ := os.ReadFile("/proc/1/net/udp6")
	return checkVPNPort(port, ssh, claims, string(udp)+string(udp6))
}

// knownVPNServer makes the key and picks the network the first time.
func knownVPNServer() (vpnServer, error) {
	server, err := readVPNServer()
	if err != nil {
		return vpnServer{}, err
	}
	if server != nil {
		return *server, nil
	}
	table, err := os.ReadFile("/proc/1/net/route")
	if err != nil {
		return vpnServer{}, fmt.Errorf("find a free network for the VPN: %w", err)
	}
	network, ok := vpn.FreeNetwork(otherNetworks(parseRoutes(string(table))))
	if !ok {
		return vpnServer{}, proto.Errorf("failed", "this server uses all networks that the VPN could take")
	}
	return newVPNServer(network)
}

// changeVPN is all or nothing: the record, the units, the port and the kernel.
func (a *Agent) changeVPN(ctx context.Context, was bool, in ops.VpnApplyIn, server vpnServer) (report vpnReport, err error) {
	var tx fsx.Txn
	err = a.writeVPN(ctx, &tx, in, server)
	if err == nil {
		report, err = hostVPN(ctx)
	}
	if err == nil {
		tx.Commit()
		return report, nil
	}
	undo, cancel := context.WithTimeout(context.WithoutCancel(ctx), undoTimeout)
	defer cancel()
	if was {
		err = errors.Join(err, tx.Rollback(), a.reloadLocalPorts(undo))
		_, back := hostVPN(undo)
		return report, errors.Join(err, back)
	}
	return report, errors.Join(err, stopVPN(undo), tx.Rollback(), systemctl(undo, "daemon-reload"), a.reloadLocalPorts(undo))
}

func (a *Agent) writeVPN(ctx context.Context, tx *fsx.Txn, in ops.VpnApplyIn, server vpnServer) error {
	if err := os.MkdirAll(vpnDir, 0o700); err != nil {
		return err
	}
	units, err := render.VPNUnits()
	if err != nil {
		return err
	}
	if err := errors.Join(writeRecord(tx, vpnServerPath, server), writeRecord(tx, vpnStatePath, in), writeRendered(tx, units...)); err != nil {
		return fmt.Errorf("write the settings of the VPN: %w", err)
	}
	if err := a.reloadLocalPorts(ctx); err != nil {
		return err
	}
	return enableVPN(ctx)
}

func enableVPN(ctx context.Context) error {
	if err := systemctl(ctx, "daemon-reload"); err != nil {
		return err
	}
	if err := systemctl(ctx, "enable", render.VPNRulesUnit, render.VPNUnit); err != nil {
		return fmt.Errorf("start the VPN at boot: %w", err)
	}
	return nil
}

// reloadLocalPorts keeps sites and stacks off the port of the VPN.
func (a *Agent) reloadLocalPorts(ctx context.Context) error {
	unlock, err := a.lockLocalPorts(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	return syncLocalPorts(ctx)
}

// hostVPN brings the kernel in line with the record.
func hostVPN(ctx context.Context) (vpnReport, error) {
	return askHostVPN(ctx, vpnWrites, "vpn-up", "report")
}

func askHostVPN(ctx context.Context, sandbox []string, args ...string) (report vpnReport, err error) {
	stdout := limitedBuffer{max: 256 << 10}
	if _, err := exec.Host(ctx, exec.Cmd{Bin: exec.Self, Args: args, Stdout: &stdout}, sandbox...); err != nil {
		return report, vpnFailure(err)
	}
	return report, json.Unmarshal(stdout.Bytes(), &report)
}

func stopVPN(ctx context.Context) error {
	// The unit first: if it starts just now, such as after Docker, it would bring the VPN up again.
	if err := systemctl(ctx, "disable", "--now", render.VPNUnit); err != nil {
		return err
	}
	if _, err := exec.Host(ctx, exec.Cmd{Bin: exec.Self, Args: []string{"vpn-down"}}, vpnWrites...); err != nil {
		return errors.Join(vpnFailure(err), enableVPN(ctx))
	}
	return systemctl(ctx, "disable", "--now", render.VPNRulesUnit)
}

// vpnFailure passes on what the helper said, which is written for people.
func vpnFailure(err error) error {
	if e, ok := errors.AsType[*exec.Error](err); ok && strings.TrimSpace(e.Output) != "" {
		if strings.Contains(e.Output, "Address already in use") { // taken since freeForVPN looked
			return proto.Errorf(codePortTaken, "Another program has taken the port of the VPN. Choose another one.")
		}
		return proto.Errorf("failed", "the VPN: %s", strings.TrimPrefix(strings.TrimSpace(exec.Printable(e.Output)), "bulwarkcp-agent: "))
	}
	return fmt.Errorf("the VPN: %w", err)
}

// refreshPanelFile lets the devices of today open the panel, if they may, and no others.
func (a *Agent) refreshPanelFile(ctx context.Context) error {
	unlock, err := a.lockNginx(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	panel, err := panelState()
	if err != nil || panel.Hostname == "" {
		return err
	}
	server, err := nginxServer(ctx)
	if err != nil {
		return err
	}
	file, err := panelFile(panel, server, exists(render.LDBVhost))
	if err != nil {
		return err
	}
	if err := switchPanel(ctx, func(tx *fsx.Txn) error { return writeRendered(tx, file) }); err != nil {
		return fmt.Errorf("the VPN works, but the list of devices that may open the panel stayed as it was: %w", err)
	}
	return nil
}

func (a *Agent) VpnStatus(ctx context.Context, _ ops.VpnStatusIn) (out ops.VpnStatusOut, err error) {
	out.Devices, out.Warnings, out.Addresses, out.Mapped = []ops.VPNPeer{}, []string{}, []string{}, []string{}
	unlock, err := a.locks.lock(ctx, "vpn.status") // one look at a time; a change never waits for one, nor the other way round
	if err != nil {
		return out, err
	}
	defer unlock()
	state, err := readVPN()
	if err != nil || state == nil {
		return out, err
	}
	server, err := readVPNServer()
	if err != nil {
		return out, err
	}
	if server == nil {
		return out, errors.New("the key of the VPN is missing")
	}
	out.Network = server.Network.String()
	if out.PublicKey, err = server.publicKey(); err != nil {
		return out, err
	}
	report, err := askHostVPN(ctx, vpnSandbox, "vpn-show")
	if err != nil {
		return out, err
	}
	out.Up, out.Warnings = report.Up, report.Warnings
	for _, address := range report.Addresses {
		out.Addresses = append(out.Addresses, address.String())
	}
	for _, address := range report.Mapped {
		out.Mapped = append(out.Mapped, address.String())
	}
	for _, d := range state.Devices {
		p := report.Peers[d.PublicKey]
		out.Devices = append(out.Devices, ops.VPNPeer{Host: d.Host, HandshakeAt: p.Handshake, Received: p.Received, Sent: p.Sent})
	}
	return out, nil
}

func (a *Agent) VpnRemove(ctx context.Context, _ ops.VpnRemoveIn) (out ops.VpnRemoveOut, err error) {
	unlock, err := a.locks.lock(ctx, vpnOpLock)
	if err != nil {
		return out, err
	}
	defer unlock()
	panel, err := panelState()
	if err != nil {
		return out, err
	}
	if panel.Vpn {
		return out, proto.Errorf("conflict", "the panel is still open for devices of the VPN; close it for them first")
	}
	state, err := readVPN()
	if err != nil {
		return out, err
	}
	if exists(render.UnitDir + render.VPNUnit) {
		if err := stopVPN(ctx); err != nil {
			return out, err
		}
	}
	if err := a.forgetVPN(ctx, state != nil && len(state.Devices) > 0); err != nil {
		return out, err
	}
	if err := a.refreshPanelFile(ctx); err != nil { // what stays closes a network that nobody has any more
		fmt.Fprintln(os.Stderr, "vpn:", err)
	}
	return out, nil
}

// forgetVPN: without devices nobody needs the key any more.
func (a *Agent) forgetVPN(ctx context.Context, devices bool) error {
	var tx fsx.Txn
	for _, path := range []string{render.VPNDropIn, render.UnitDir + render.VPNUnit, render.UnitDir + render.VPNRulesUnit, vpnStatePath} {
		if _, err := tx.Remove(path); err != nil {
			return errors.Join(fmt.Errorf("remove %s: %w", path, err), tx.Rollback())
		}
	}
	tx.Commit()
	if !devices {
		if err := removeBelow(configDir, "vpn"); err != nil {
			return fmt.Errorf("remove the key of the VPN: %w", err)
		}
	}
	return errors.Join(systemctl(ctx, "daemon-reload"), a.reloadLocalPorts(ctx))
}

// setupVPN runs after each upgrade. A failure must not stop the installation: the page of the VPN shows it, too.
func setupVPN(ctx context.Context) {
	if err := renewVPN(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "the VPN stays as it was:", err)
	}
}

func renewVPN(ctx context.Context) error {
	state, err := readVPN()
	if err != nil || state == nil {
		return err
	}
	units, err := render.VPNUnits()
	if err != nil {
		return err
	}
	var tx fsx.Txn
	if err := writeRendered(&tx, units...); err != nil {
		return errors.Join(err, tx.Rollback())
	}
	tx.Commit()
	if err := enableVPN(ctx); err != nil {
		return err
	}
	return restartVPN(ctx)
}

// restartVPN looks at the rules and the interface again, for example after SSH has moved to another port.
func restartVPN(ctx context.Context) error {
	if !exists(vpnStatePath) {
		return nil
	}
	if err := systemctl(ctx, "restart", render.VPNUnit); err != nil {
		fmt.Fprintln(os.Stderr, "the VPN did not come up again:", err)
	}
	return nil
}
