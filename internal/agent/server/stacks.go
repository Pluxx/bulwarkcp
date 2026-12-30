package server

import (
	"context"
	"errors"
	"fmt"
	"os/user"
	"strconv"
	"strings"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/validate"
)

// minStackMemory is what the stack's own Docker daemon needs next to one small container.
const minStackMemory = 256

func (a *Agent) StackApply(ctx context.Context, in ops.StackApplyIn) (out ops.StackApplyOut, err error) {
	if err := dockerReady(); err != nil {
		return out, err
	}
	if in.Limits.MemoryMB < minStackMemory {
		return out, proto.Errorf("invalid", "limits: a stack needs at least %d MB, its Docker daemon runs inside the limit", minStackMemory)
	}
	volumes, err := appVolumes(in.Compose, in.Name, in.AppVolumes)
	if err != nil {
		return out, err
	}
	files, err := projectFiles(in, volumes)
	if err != nil {
		return out, err
	}
	unlock, err := a.locks.lock(ctx, "stack:"+in.Name)
	if err != nil {
		return out, err
	}
	defer unlock()

	s, err := a.createStack(ctx, in.Name)
	if err != nil {
		return out, err
	}
	// Ports and files change together or not at all, and before anything that runs.
	before, err := readStackPorts(s.user)
	if err != nil {
		return out, err
	}
	if err := a.claimStackPorts(ctx, s.user, in.Compose); err != nil {
		return out, err
	}
	if err := s.writeProject(ctx, files); err != nil {
		undo, cancel := context.WithTimeout(context.WithoutCancel(ctx), undoTimeout)
		defer cancel()
		return out, errors.Join(err, a.restoreStackPorts(undo, s.user, before))
	}
	if err := a.configureStack(ctx, s, in.Limits); err != nil {
		return out, err
	}
	if err := s.startDaemon(ctx); err != nil {
		return out, err
	}
	if err := s.giveAppVolumes(ctx, volumes); err != nil {
		return out, err
	}
	if !in.Start {
		return out, nil
	}
	if err := (pausedStack{stack: s}).forget(); err != nil {
		return out, err
	}
	if _, err := s.compose(ctx, "up", "--detach", "--build", "--remove-orphans"); err != nil {
		return out, err
	}
	return out, a.settleStackPorts(ctx, s.user)
}

// restoreStackPorts undoes a claim when the files of the last version stay.
func (a *Agent) restoreStackPorts(ctx context.Context, username string, before stackPorts) error {
	unlock, err := a.lockLocalPorts(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	claims, err := savedClaims()
	if err != nil {
		return err
	}
	return saveStackPorts(ctx, username, before, claims)
}

func (a *Agent) StackControl(ctx context.Context, in ops.StackControlIn) (out ops.StackControlOut, err error) {
	find := readyStack
	if in.Action == "shutdown" { // must work without Docker, too
		find = findStack
	}
	s, err := find(in.Name)
	if err != nil {
		return out, err
	}
	unlock, err := a.locks.lock(ctx, "stack:"+in.Name)
	if err != nil {
		return out, err
	}
	defer unlock()
	if in.Action != "pull" { // what somebody wants now counts, not what ran before a backup
		if err := (pausedStack{stack: s}).forget(); err != nil {
			return out, err
		}
	}
	if in.Action == "shutdown" {
		return out, s.shutDown(ctx)
	}
	if in.Action == "stop" && !s.daemonRuns(ctx) {
		return out, nil
	}
	if in.Action == "restart" && s.outdated() {
		if err := s.stopDaemon(ctx); err != nil {
			return out, err
		}
	}
	if err := s.startDaemon(ctx); err != nil {
		return out, err
	}
	args := map[string][]string{
		// "up" instead of "start": it also creates containers after a pull or an apply without start.
		"start":   {"up", "--detach", "--remove-orphans"},
		"stop":    {"stop"},
		"restart": {"restart"},
		"pull":    {"pull", "--ignore-buildable"},
	}[in.Action]
	if args == nil {
		return out, proto.Errorf("invalid", "unknown action")
	}
	if _, err := s.compose(ctx, args...); err != nil || in.Action != "start" {
		return out, err
	}
	return out, a.settleStackPorts(ctx, s.user) // a restart keeps the old containers and their ports
}

func (a *Agent) StackStatus(ctx context.Context, in ops.StackStatusIn) (out ops.StackStatusOut, err error) {
	out.Containers = []ops.Container{}
	s, err := readyStack(in.Name)
	if err != nil {
		return out, err
	}
	out.Memory = usedMemory("/sys/fs/cgroup/user.slice/" + s.slice())
	if !s.daemonRuns(ctx) {
		return out, nil
	}
	text, err := s.composeOutput(ctx, "ps", "--all", "--no-trunc", "--format", "json")
	if err != nil {
		return out, err
	}
	out.Containers, err = parseContainers(text)
	return out, err
}

func (a *Agent) StackLogs(ctx context.Context, in ops.StackLogsIn) (out ops.StackLogsOut, err error) {
	out.Lines = []string{}
	s, err := readyStack(in.Name)
	if err != nil || !s.daemonRuns(ctx) {
		return out, err
	}
	if in.Search != "" {
		out.Lines, err = s.searchLogs(ctx, in.Search, in.Lines)
		return out, err
	}
	text, err := s.composeOutput(ctx, "logs", "--no-color", "--timestamps", "--tail", strconv.Itoa(in.Lines))
	if err != nil {
		return out, err
	}
	out.Lines = lastLines(byTime(outputLines(text)), in.Lines)
	return out, nil
}

func (a *Agent) StackExec(ctx context.Context, in ops.StackExecIn) (out ops.StackExecOut, err error) {
	s, err := readyStack(in.Name)
	if err != nil {
		return out, err
	}
	if !s.daemonRuns(ctx) {
		return out, proto.Errorf("conflict", "stack %s is not running", in.Name)
	}
	text, err := s.runHelper(ctx, "stack-exec", execCall{Project: s.name, Service: in.Service, Command: in.Command, Input: in.Input}, nil, nil)
	if err != nil {
		return out, err
	}
	lines := cleanLines(text, maxAnswerBytes)
	out.Lines = lastLines(lines, len(lines))
	return out, nil
}

func (a *Agent) StackDelete(ctx context.Context, in ops.StackDeleteIn) (out ops.StackDeleteOut, err error) {
	unlock, err := a.locks.lock(ctx, "stack:"+in.Name)
	if err != nil {
		return out, err
	}
	defer unlock()
	s, err := findStack(in.Name)
	missing := isNotFound(err)
	if err != nil && !missing {
		return out, err
	}
	if err := a.removeBuilder(ctx, in.Name); err != nil {
		return out, fmt.Errorf("delete the builds: %w", err)
	}
	if err := dropSavegames(in.Name); err != nil {
		return out, err
	}
	if missing {
		return out, nil
	}
	if err := (pausedStack{stack: s}).forget(); err != nil {
		return out, err
	}
	return out, a.removeStack(ctx, s)
}

// stack is one Compose project with its Linux user.
type stack struct {
	name, user, home string
	uid, gid         int
}

func (s stack) slice() string      { return "user-" + strconv.Itoa(s.uid) + ".slice" }
func (s stack) runtimeDir() string { return "/run/user/" + strconv.Itoa(s.uid) }

func findStack(name string) (stack, error) {
	if err := validate.StackName(name); err != nil {
		return stack{}, proto.Errorf("invalid", "name: %v", err)
	}
	s := stack{name: name, user: "c_" + name, home: stacksDir + "/" + name}
	u, err := user.Lookup(s.user)
	if err != nil {
		if _, ok := errors.AsType[user.UnknownUserError](err); ok {
			return s, proto.Errorf("not_found", "there is no stack %s", name)
		}
		return s, err
	}
	uid, err1 := strconv.Atoi(u.Uid)
	gid, err2 := strconv.Atoi(u.Gid)
	if err1 != nil || err2 != nil || uid < 1000 || u.HomeDir != s.home {
		return s, proto.Errorf("conflict", "the system user %s exists but does not belong to a stack", s.user)
	}
	s.uid, s.gid = uid, gid
	return s, nil
}

func readyStack(name string) (stack, error) {
	if err := dockerReady(); err != nil {
		return stack{}, err
	}
	return findStack(name)
}

func dockerReady() error {
	for _, file := range []string{
		"/usr/bin/docker", "/usr/bin/dockerd-rootless.sh", "/usr/bin/rootlesskit", "/usr/bin/newuidmap",
		"/usr/libexec/docker/cli-plugins/docker-compose",
	} {
		if !exists(file) {
			return proto.Errorf("conflict", "Docker is not installed (%s is missing). Install the Docker component first", file[strings.LastIndexByte(file, '/')+1:])
		}
	}
	return nil
}
