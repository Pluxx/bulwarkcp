package exec

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
	"syscall"
	"time"
)

// publicEnv lists the only variables a transient unit may get. Every local user can read a unit's environment and its
// command line over D-Bus, hosted sites included, so secrets travel through stdin, LoadCredential or an EnvironmentFile
// that only root can read.
var publicEnv = map[string]bool{
	"PATH": true, "HOME": true, "LC_ALL": true, "DEBIAN_FRONTEND": true, "NEEDRESTART_MODE": true,
	"XDG_RUNTIME_DIR": true, "DBUS_SESSION_BUS_ADDRESS": true, "DOCKER_HOST": true,
}

// publicProps would carry values into the unit's readable description.
var publicProps = []string{"Environment", "PassEnvironment", "SetCredential", "Description"}

const (
	unitPrefix = "bulwarkcp-job-"
	// stopTimeout is what a canceled unit gets between SIGTERM and SIGKILL.
	stopTimeout = 10 * time.Second
	// detachTimeout is shorter than that of the operations that use it.
	detachTimeout = 12 * time.Second
)

// Host runs the process as a transient systemd service outside the agent's sandbox. Use it only for work that needs the
// network or the kernel (nft, nginx -t, restic). Props are systemd properties such as "MemoryMax=1G". When ctx ends, the
// unit and all its processes are stopped before Host returns.
func Host(ctx context.Context, c Cmd, props ...string) (string, error) {
	return hostUnit(ctx, unitName(), c, props)
}

// HostAs is Host for a unit that exists only once. What an agent that died has left of it is stopped first.
func HostAs(ctx context.Context, unit string, c Cmd, props ...string) (string, error) {
	if err := Stop(unit); err != nil {
		return "", err
	}
	return hostUnit(ctx, unit, c, props)
}

func hostUnit(ctx context.Context, unit string, c Cmd, props []string) (string, error) {
	args, err := unitArgs(unit, c, props)
	if err != nil {
		return "", err
	}
	mode := []string{"--collect", "--pipe", "--wait", "--service-type=exec", "-p", fmt.Sprintf("TimeoutStopSec=%d", int(stopTimeout.Seconds()))}
	outer := c
	outer.Bin, outer.Args, outer.User, outer.Dir = SystemdRun, append(mode, args...), "", ""
	out, err := run(ctx, outer, func(p *os.Process) error { return stopUnit(unit, p) })
	if e, ok := errors.AsType[*Error](err); ok {
		e.Name = name(c.Bin)
	}
	if ctx.Err() != nil || killed(err) { // systemd-run can also end before its unit, for example when the agent is stopped
		return out, errors.Join(err, stopUnit(unit, nil))
	}
	return out, err
}

// Detach starts a unit that outlives the call and returns once its program runs. Its properties have to say when it ends. After
// an error, also when the caller gave up, no process of it is left and none will start.
func Detach(ctx context.Context, unit string, c Cmd, props ...string) error {
	args, err := unitArgs(unit, c, props)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), detachTimeout)
	defer cancel()
	args = append([]string{"--collect", "--service-type=exec"}, args...)
	for attempt := 1; ; attempt++ {
		if _, err = Run(ctx, Cmd{Bin: SystemdRun, Args: args, Env: c.Env}); err == nil {
			return nil
		}
		if stopErr := Stop(unit); stopErr != nil || attempt == 2 {
			return errors.Join(err, stopErr)
		}
		select { // package updates restart systemd itself, which drops its connections
		case <-ctx.Done():
			return err
		case <-time.After(time.Second):
		}
	}
}

// Stop returns when no process of a unit is left. It is no error when there is no such unit.
func Stop(unit string) error { return stopUnit(unit, nil) }

func unitName() string {
	id := make([]byte, 8)
	_, _ = rand.Read(id) // never fails
	return unitPrefix + hex.EncodeToString(id) + ".service"
}

// unitArgs is the part of the command line that every unit needs.
func unitArgs(unit string, c Cmd, props []string) ([]string, error) {
	args := []string{"--quiet", "--expand-environment=no", "--unit=" + unit, "-p", "KillMode=control-group"}
	for _, p := range props {
		key, _, _ := strings.Cut(p, "=")
		for _, public := range publicProps {
			if strings.EqualFold(strings.TrimSpace(key), public) {
				return nil, fmt.Errorf("%s: every local user could read the property %s", name(c.Bin), key)
			}
		}
		args = append(args, "-p", p)
	}
	if c.User != "" {
		args = append(args, "-p", "User="+c.User)
	}
	if c.Dir != "" {
		args = append(args, "-p", "WorkingDirectory="+c.Dir)
	}
	for _, e := range c.Env {
		key, _, ok := strings.Cut(e, "=")
		if !ok || !publicEnv[key] {
			return nil, fmt.Errorf("%s: every local user could read the variable %s; pass secrets through stdin", name(c.Bin), key)
		}
		args = append(args, "--setenv="+key)
	}
	args = append(args, "--", c.Bin.path)
	return append(args, c.Args...), nil
}

func killed(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Code < 0
}

// stopUnit returns when no process of the unit is left. systemd-run may still be about to create the unit, so a unit that
// isn't there counts as stopped only when systemd-run has ended too.
func stopUnit(unit string, systemdRun *os.Process) error {
	ctx, cancel := context.WithTimeout(context.Background(), stopTimeout+5*time.Second)
	defer cancel()
	for {
		_, err := Run(ctx, Cmd{Bin: Systemctl, Args: []string{"stop", "--", unit}})
		var e *Error
		missing := errors.As(err, &e) && e.Code == 5
		if !missing {
			if err != nil {
				return fmt.Errorf("stop %s: %w", unit, err)
			}
			return nil
		}
		if systemdRun == nil || systemdRun.Signal(syscall.Signal(0)) != nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("stop %s: %w", unit, systemdRun.Kill())
		case <-time.After(50 * time.Millisecond):
		}
	}
}
