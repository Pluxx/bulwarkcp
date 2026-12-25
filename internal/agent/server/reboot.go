package server

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"time"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
)

// shutdownPlan is where systemd keeps the plan, whoever made it. So a restart that was planned here also happens while the panel is
// stopped, and "shutdown -c" on the server cancels it.
const shutdownPlan = "/run/systemd/shutdown/scheduled"

type plannedShutdown struct {
	At   int64 // 0 without a plan
	Mode string
}

func (p plannedShutdown) reboot() bool { return p.At != 0 && p.Mode == "reboot" }

// rebootAt is 0 unless a restart is planned.
func (p plannedShutdown) rebootAt() int64 {
	if !p.reboot() {
		return 0
	}
	return p.At
}

func readShutdownPlan(file string) (p plannedShutdown, err error) {
	data, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return p, nil
	}
	if err != nil {
		return p, fmt.Errorf("read the planned shutdown: %w", err)
	}
	for line := range strings.Lines(string(data)) {
		key, value, _ := strings.Cut(strings.TrimSpace(line), "=")
		switch key {
		case "USEC":
			usec, err := strconv.ParseInt(value, 10, 64)
			if err != nil {
				return p, fmt.Errorf("read the time of the planned shutdown: %w", err)
			}
			p.At = usec / int64(time.Second/time.Microsecond)
		case "MODE":
			p.Mode = value
		}
	}
	return p, nil
}

// changeReboot runs shutdown unless somebody on the server planned to switch it off: that isn't the panel's to replace.
func (a *Agent) changeReboot(ctx context.Context, args ...string) (plannedShutdown, error) {
	unlock, err := a.locks.lock(ctx, "reboot")
	if err != nil {
		return plannedShutdown{}, err
	}
	defer unlock()
	before, err := readShutdownPlan(shutdownPlan)
	if err != nil {
		return before, err
	}
	if before.At != 0 && !before.reboot() {
		return before, proto.Errorf("conflict", "somebody planned another kind of shutdown on the server itself; look at it there with: shutdown --show")
	}
	if _, err := exec.Run(ctx, exec.Cmd{Bin: exec.Shutdown, Args: args}); err != nil {
		return before, fmt.Errorf("change the planned restart: %w", err)
	}
	return readShutdownPlan(shutdownPlan)
}

func (a *Agent) SystemReboot(ctx context.Context, in ops.SystemRebootIn) (out ops.SystemRebootOut, err error) {
	plan, err := a.changeReboot(ctx, "--reboot", "+"+strconv.Itoa(in.Minutes))
	if err != nil {
		return out, err
	}
	if !plan.reboot() {
		return out, errors.New("systemd did not accept the restart")
	}
	return ops.SystemRebootOut{At: plan.At}, nil
}

func (a *Agent) SystemRebootCancel(ctx context.Context, _ ops.SystemRebootCancelIn) (out ops.SystemRebootCancelOut, err error) {
	plan, err := a.changeReboot(ctx, "-c")
	if err == nil && plan.reboot() {
		err = errors.New("the restart is still planned")
	}
	return out, err
}
