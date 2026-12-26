package server

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/ops"
)

// clockServices can set the clock over the network. A server has one of them at most: their packages exclude each other.
var clockServices = []string{"systemd-timesyncd", "chrony", "ntpsec", "ntp", "openntpd"}

const (
	// containerFile is made by systemd in a container.
	containerFile = "/run/systemd/container"
	// clockHost is the service of a container: it has the clock of its host and can't set it.
	clockHost = "host"
)

func (a *Agent) TimeShow(ctx context.Context, _ ops.TimeShowIn) (out ops.TimeShowOut, err error) {
	text, err := exec.Run(ctx, exec.Cmd{Bin: exec.Timedatectl, Args: []string{"show", "--no-pager", "--property=Timezone", "--property=NTPSynchronized"}})
	if err != nil {
		return out, fmt.Errorf("ask for the clock: %w", err)
	}
	for line := range strings.Lines(text) {
		switch key, value, _ := strings.Cut(strings.TrimSpace(line), "="); key {
		case "Timezone":
			out.Zone = value
		case "NTPSynchronized":
			out.Synced = value == "yes"
		}
	}
	out.Now = time.Now().Unix()
	if exists(containerFile) {
		out.Service = clockHost
		return out, nil
	}
	services, err := showUnits(ctx, clockServices)
	if err != nil {
		return out, fmt.Errorf("look for what sets the clock: %w", err)
	}
	if i := slices.IndexFunc(services, func(s ops.ServiceState) bool { return s.Active == "active" }); i >= 0 {
		out.Service = services[i].Name
	}
	return out, nil
}

func (a *Agent) TimeSet(ctx context.Context, in ops.TimeSetIn) (out ops.TimeSetOut, err error) {
	unlock, err := a.locks.lock(ctx, "clock")
	if err != nil {
		return out, err
	}
	defer unlock()
	now, err := a.TimeShow(ctx, ops.TimeShowIn{})
	if err != nil {
		return out, err
	}
	if in.Zone != "" && in.Zone != now.Zone { // systemd calculates its timers anew by itself
		if _, err := exec.Run(ctx, exec.Cmd{Bin: exec.Timedatectl, Args: []string{"--no-ask-password", "set-timezone", in.Zone}}); err != nil {
			return out, fmt.Errorf("set the time zone: %w", err)
		}
		// It writes and the panel reads its times without a zone. The bans are in its database and come back.
		if err := systemctl(ctx, "try-restart", "--", "fail2ban.service"); err != nil {
			progress(ctx, "fail2ban keeps the old time zone until its next start: %v", err)
		}
	}
	if !in.Sync || now.Service != "" || now.Synced { // synced without a known service: something else does it
		return out, nil
	}
	return out, a.startClockService(ctx)
}

// startClockService prefers what is installed.
func (a *Agent) startClockService(ctx context.Context) error {
	name, err := installedClockService(ctx)
	if err != nil {
		return err
	}
	if name == "" {
		name = clockServices[0]
		if err := a.installClockService(ctx, name); err != nil {
			return fmt.Errorf("install %s: %w", name, err)
		}
	}
	// The installation runs to its end even when the caller's time is over.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	if err := systemctl(ctx, "enable", "--now", "--", name+".service"); err != nil {
		return fmt.Errorf("start %s: %w", name, err)
	}
	services, err := showUnits(ctx, []string{name})
	if err == nil && (len(services) != 1 || services[0].Active != "active") { // such as a condition in its unit that isn't met
		err = errors.New("it did not start")
	}
	if err != nil {
		return fmt.Errorf("start %s: %w", name, err)
	}
	return nil
}

func installedClockService(ctx context.Context) (string, error) {
	services, err := showUnits(ctx, clockServices)
	if err != nil {
		return "", fmt.Errorf("look for what sets the clock: %w", err)
	}
	i := slices.IndexFunc(services, func(s ops.ServiceState) bool { return s.Installed })
	if i < 0 {
		return "", nil
	}
	return services[i].Name, nil
}

func (a *Agent) installClockService(ctx context.Context, name string) error {
	unlock, err := a.locks.lock(ctx, "apt")
	if err != nil {
		return err
	}
	defer unlock()
	return installFromApt(ctx, aptComponent{packages: []string{name}, noRemove: true})
}
