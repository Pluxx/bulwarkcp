package server

import (
	"context"
	"fmt"
	"os/user"
	"strconv"

	"golang.org/x/sys/unix"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/siteops"
)

// Pseudo-terminals have eight major device numbers from here on.
const firstPtsMajor, lastPtsMajor = 136, 143

// terminalUnit is unique, because the panel keeps the number until the unit has ended.
func terminalUnit(number int) string {
	return "bulwarkcp-terminal-" + strconv.Itoa(number) + ".service"
}

// SiteTerminal starts a shell with the rights and limits of the site's own commands. The panel holds the other end of the
// terminal and ends the shell with SiteTerminalEnd. When the panel itself stops, systemd does.
func (a *Agent) SiteTerminal(ctx context.Context, in ops.SiteTerminalIn) (out ops.SiteTerminalOut, err error) {
	if _, err := siteUserOf(in.Name); err != nil {
		return out, err
	}
	unlock, err := a.locks.lock(ctx, "site:"+in.Name)
	if err != nil {
		return out, err
	}
	defer unlock()
	if _, err := readSite(in.Name); err != nil { // one in the trash has a user, too
		return out, err
	}
	if err := notSuspended(in.Name); err != nil {
		return out, err
	}
	device := "/dev/pts/" + strconv.Itoa(in.Terminal)
	release, err := holdTerminal(device)
	if err != nil {
		return out, err
	}
	defer release()
	props := append(siteops.Sandbox(in.Name), siteops.EnvironmentFile(in.Name))
	props = append(props, terminalProps(device)...)
	args := []string{in.Name, siteops.PHPBinary(lastPHPVersion(in.Name)), siteops.SearchPath()}
	return out, exec.Detach(ctx, terminalUnit(in.Terminal), exec.Cmd{Bin: exec.SiteShell, Args: args}, props...)
}

// terminalProps let a unit live on a terminal of the panel, and no longer than that.
func terminalProps(device string) []string {
	return []string{"BindsTo=bulwarkcp-api.service", "RuntimeMaxSec=8h", "TimeoutStopSec=5", "SendSIGHUP=yes", "StandardInput=tty", "StandardOutput=tty", "StandardError=tty", "TTYPath=" + device}
}

func (a *Agent) SiteTerminalEnd(_ context.Context, in ops.SiteTerminalEndIn) (out ops.SiteTerminalEndOut, err error) {
	return out, exec.Stop(terminalUnit(in.Terminal))
}

// holdTerminal makes sure that the panel itself opened this terminal: systemd gives it to the site, which must never get the
// one of an administrator. The number can't pass to another terminal while it is open here.
func holdTerminal(device string) (release func(), err error) {
	panel, err := user.Lookup(panelUser)
	if err != nil {
		return nil, err
	}
	fd, err := unix.Open(device, unix.O_RDWR|unix.O_NOCTTY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, proto.Errorf("not_found", "there is no terminal %s", device)
	}
	release = func() { _ = unix.Close(fd) }
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		release()
		return nil, fmt.Errorf("%s: %w", device, err)
	}
	major := unix.Major(st.Rdev)
	if st.Mode&unix.S_IFMT != unix.S_IFCHR || major < firstPtsMajor || major > lastPtsMajor || strconv.Itoa(int(st.Uid)) != panel.Uid {
		release()
		return nil, proto.Errorf("invalid", "%s is not a terminal of the panel", device)
	}
	return release, nil
}
