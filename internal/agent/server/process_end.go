package server

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strconv"

	"golang.org/x/sys/unix"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/procs"
)

var errProcessGone = proto.Errorf("not_found", "this process has ended already")

// ProcessEnd holds a pidfd from before the first look at the process. If the number passes to another one meanwhile, the signal goes
// to the one that has ended, so it reaches nobody.
func (a *Agent) ProcessEnd(ctx context.Context, in ops.ProcessEndIn) (out ops.ProcessEndOut, err error) {
	fd, err := unix.PidfdOpen(in.Pid, 0)
	if errors.Is(err, unix.ESRCH) || errors.Is(err, unix.EINVAL) { // EINVAL: the number of a thread
		return out, errProcessGone
	}
	if err != nil {
		return out, fmt.Errorf("open process %d: %w", in.Pid, err)
	}
	defer unix.Close(fd)
	p, err := procs.Read("/", in.Pid)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, unix.ESRCH) || err == nil && p.Started != in.Started {
		return out, errProcessGone
	}
	if err != nil {
		return out, fmt.Errorf("look at process %d: %w", in.Pid, err)
	}
	all, err := tenants()
	if err != nil {
		return out, fmt.Errorf("find the users of sites and stacks: %w", err)
	}
	main, err := isMain(ctx, in.Pid, p)
	if err != nil {
		return out, err
	}
	if err := mayEnd(p, main, all); err != nil {
		return out, err
	}
	signal := unix.SIGTERM
	if in.Force {
		signal = unix.SIGKILL
	}
	err = unix.PidfdSendSignal(fd, signal, nil, 0)
	if errors.Is(err, unix.ESRCH) {
		return out, errProcessGone
	}
	if err != nil {
		return out, fmt.Errorf("end process %d: %w", in.Pid, err)
	}
	return out, nil
}

// isMain asks systemd about the unit of a site.
func isMain(ctx context.Context, pid int, p procs.Process) (bool, error) {
	unit := p.SiteUnit()
	if unit == "" {
		return false, nil
	}
	found, err := unitProperties(ctx, unit, "MainPID")
	if err != nil {
		return false, fmt.Errorf("find the main process of %s: %w", unit, err)
	}
	return found["MainPID"] == strconv.Itoa(pid), nil
}

// mayEnd wants every user ID of the process to be of one site or stack: a program such as newuidmap runs for a stack as root.
func mayEnd(p procs.Process, main bool, all []tenant) error {
	owned := slices.ContainsFunc(all, func(t tenant) bool {
		return len(p.UIDs) > 0 && !slices.ContainsFunc(p.UIDs, func(uid int) bool { return uid <= 0 || !t.has(uid) })
	})
	if !owned {
		return proto.Errorf("denied", "this process belongs to the server, not to a site or a stack")
	}
	if reason := p.Needed(main); reason != "" {
		return proto.Errorf("conflict", "%s", reason)
	}
	return nil
}
