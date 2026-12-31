package server

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/fsx"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/lazyre"
	"bulwarkcp/internal/render"
	"bulwarkcp/internal/sshports"
)

// socketState is ssh.socket, which holds the port in Ubuntu 24.04. Debian has it, too, but doesn't use it.
type socketState struct {
	active, enabled bool
	ports           []uint16
	service         bool // ssh.service runs
}

func sshSocket(ctx context.Context) (s socketState, err error) {
	text, err := exec.Run(ctx, exec.Cmd{Bin: exec.Systemctl, Args: []string{"show", "--property=ActiveState,UnitFileState,Listen", render.SSHSocket}})
	if err != nil {
		return s, fmt.Errorf("look at ssh.socket: %w", err)
	}
	s = parseSSHSocket(text)
	service, err := unitProperties(ctx, render.SSHService, "ActiveState")
	if err != nil {
		return s, fmt.Errorf("look at %s: %w", render.SSHService, err)
	}
	s.service = slices.Contains([]string{"active", "reloading", "activating"}, service["ActiveState"])
	return s, nil
}

// unit: a server can also run without its unit, for example after a failed start of a second one.
func (s socketState) unit(answers bool) string {
	switch {
	case s.active:
		return render.SSHSocket
	case s.service, answers:
		return render.SSHService
	}
	return ""
}

func parseSSHSocket(text string) socketState {
	lines := strings.Split(text, "\n")
	return socketState{
		active: slices.Contains(lines, "ActiveState=active"), enabled: slices.Contains(lines, "UnitFileState=enabled"), ports: parseSSHPorts("", text),
	}
}

// configuredSSHPorts are those of the settings on the disk. Without an SSH server there are none.
func configuredSSHPorts(ctx context.Context) ([]uint16, error) {
	config, err := sshdConfig(ctx, "")
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("find the SSH port, so it stays open: %w", err)
	}
	socket, err := sshSocket(ctx)
	if err != nil {
		return nil, err
	}
	ports := config.ports()
	if socket.active || socket.enabled { // it can listen elsewhere
		ports = append(ports, socket.ports...)
	}
	slices.Sort(ports)
	if ports = slices.Compact(ports); len(ports) == 0 {
		return nil, errors.New("sshd names no port; the firewall stays unchanged, because it could lock you out")
	}
	return ports, nil
}

// listeningSSHPorts are those that answer. A socket decides alone.
func listeningSSHPorts(config sshdValues, socket socketState) []uint16 {
	if socket.active && len(socket.ports) > 0 {
		return socket.ports
	}
	return config.ports()
}

// hasFirewall reports whether the panel's rules are loaded.
func hasFirewall(ctx context.Context, nft nftRunner) (bool, error) {
	_, err := nft(ctx, "", "--stateless", "list", "set", "inet", "bulwarkcp", "ssh_ports")
	var e *exec.Error
	if errors.As(err, &e) && strings.Contains(e.Output, "No such file or directory") {
		return false, nil
	}
	return err == nil, err
}

// openSSHPort lets the firewall know a port before sshd moves there. The old one stays open until the change is confirmed.
func openSSHPort(ctx context.Context, nft nftRunner, port int) error {
	unlock, err := lockFirewall()
	if err != nil {
		return err
	}
	defer unlock()
	on, err := hasFirewall(ctx, nft)
	if err != nil || !on {
		return err
	}
	if _, err := nft(ctx, "add element inet bulwarkcp ssh_ports { "+joinPorts([]uint16{uint16(port)})+" }\n", "-f", "-"); err != nil {
		return fmt.Errorf("open the new SSH port in the firewall: %w", err)
	}
	return nil
}

// settleSSHPorts leaves only the ports of today open: in the rules that are loaded, in those for the next start of the server and in
// those that wait for a confirmation.
func settleSSHPorts(ctx context.Context, nft nftRunner) error {
	ports, err := configuredSSHPorts(ctx)
	if err != nil || len(ports) == 0 {
		return err
	}
	unlock, err := lockFirewall()
	if err != nil {
		return err
	}
	defer unlock()
	on, err := hasFirewall(ctx, nft)
	if err != nil {
		return err
	}
	if on {
		if _, err := nft(ctx, "flush set inet bulwarkcp ssh_ports\nadd element inet bulwarkcp ssh_ports { "+joinPorts(ports)+" }\n", "-f", "-"); err != nil {
			return fmt.Errorf("set the SSH port in the firewall: %w", err)
		}
	}
	pending, err := readPending()
	if err != nil {
		return err
	}
	if pending != nil {
		pending.Rules = withSSHPorts(pending.Rules, ports)
		if err := writePending(*pending); err != nil {
			return err
		}
	}
	rules, err := os.ReadFile(firewallRules)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if next := withSSHPorts(string(rules), ports); next != string(rules) {
		return fsx.WriteFile(firewallRules, []byte(next), 0o600, 0)
	}
	return nil
}

var sshPortsLine = lazyre.New(`(?m)^(\tset ssh_ports \{ type inet_service;)[^\n]*$`)

// withSSHPorts changes one line of what firewallTemplate has written.
func withSSHPorts(rules string, ports []uint16) string {
	return sshPortsLine.ReplaceAllString(rules, "${1} elements = { "+joinPorts(ports)+" } }")
}

// checkSSHPort refuses a port that somebody has or could get.
func checkSSHPort(port int) error {
	if port == 80 || port == 443 {
		return proto.Errorf(codePortTaken, "Port %d belongs to the web server. Choose another one.", port)
	}
	if service, ok := validate.ServicePortIn(port, port); ok {
		return proto.Errorf(codePortTaken, "Port %d belongs to %s. Choose another one.", port, service.Owner)
	}
	claims, err := savedClaims()
	if err != nil {
		return fmt.Errorf("find the ports of sites and stacks: %w", err)
	}
	for owner, ports := range claims {
		if slices.ContainsFunc(ports, func(p publishedPort) bool { return p.Port == port && p.Protocol == "tcp" }) {
			return proto.Errorf(codePortTaken, "Port %d belongs to %s. Choose another one.", port, portOwner(owner))
		}
	}
	if uid, used := listener(port); used {
		return proto.Errorf(codePortTaken, "Another program already listens on port %d. It runs as %s. Choose another port.", port, portHolder(uid))
	}
	return nil
}

func portOwner(username string) string {
	return tenant{name: username, stack: strings.HasPrefix(username, "c_")}.String()
}

// Every startPoll. A server that reads its settings again keeps the old port for a moment and can still give up, so one look isn't enough.
const (
	sshStartTries  = 50
	sshReloadTries = 10
	sshSteadyTries = 3
)

// waitForSSH returns when a program of root holds one of the ports for a while. systemd and sshd both run as root.
func waitForSSH(ctx context.Context, ports []uint16, tries int) error {
	var holder string
	for steady := 0; tries > 0; tries-- {
		uid, found := sshListener(ports)
		if found && uid == 0 {
			steady++
		} else {
			steady = 0
		}
		if steady == sshSteadyTries {
			return nil
		}
		if holder = ""; found && uid != 0 {
			holder = "; " + portHolder(uid) + " holds it"
		}
		if err := sleep(ctx, startPoll); err != nil {
			return err
		}
	}
	return fmt.Errorf("no SSH server answers on port %s%s", joinPorts(ports), holder)
}

// sshListener prefers a program of root.
func sshListener(ports []uint16) (uid int, found bool) {
	for _, port := range ports {
		if holder, taken := listener(int(port)); taken {
			if holder == 0 {
				return 0, true
			}
			uid, found = holder, true
		}
	}
	return uid, found
}

// knownSSHPorts are those that no site or stack may have. A mistake in the settings of sshd must not stop the work on sites: then those
// that were found the last time count.
func knownSSHPorts(ctx context.Context) ([]int, error) {
	ports, err := sshPorts(ctx)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		progress(ctx, "The SSH server doesn't name its port, so the last known one counts: %v", err)
		return sshports.Read(), nil
	}
	out := make([]int, len(ports))
	for i, p := range ports {
		out[i] = int(p)
	}
	return out, nil
}

// checkSSHFree refuses ports for a site or stack that belong to SSH now, or would after a way back.
func checkSSHFree(ctx context.Context, ports []publishedPort) error {
	if len(ports) == 0 {
		return nil
	}
	ssh, err := knownSSHPorts(ctx)
	if err != nil {
		return err
	}
	for _, p := range ports {
		if slices.Contains(ssh, p.Port) {
			return proto.Errorf("conflict", "port %d belongs to %s", p.Port, sshports.Owner)
		}
	}
	return nil
}

// syncSSHGuard renders the rules for local ports again, which also keep others off the ports of SSH.
func syncSSHGuard(ctx context.Context) error {
	unlock, err := lockLocalFile()
	if err != nil {
		return err
	}
	defer unlock()
	if err := syncLocalPorts(ctx); err != nil {
		return fmt.Errorf("keep sites and stacks off the SSH port: %w", err)
	}
	return restartVPN(ctx) // its rules let devices reach SSH
}
