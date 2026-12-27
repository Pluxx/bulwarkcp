package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"bulwarkcp/internal/agent/fsx"
	"bulwarkcp/internal/agent/proto"
)

func init() { Helpers["stack-containers"] = stackContainersHelper }

const (
	// pausedStacks has a file per stack whose containers wait for the end of a backup. One that is there when the agent starts is
	// from an agent that was killed, or from a server that lost its power.
	pausedStacks = "/var/lib/bulwarkcp-paused"
	// pauseTimeout covers long grace periods, but a container that never ends must not keep others from the repository.
	pauseTimeout = 15 * time.Minute
	// resumeTimeout is shorter than what systemd gives the agent for its own end.
	resumeTimeout = 2 * time.Minute
	// healthTimeout is what all health checks get together, so that time is left to start the rest.
	healthTimeout = 45 * time.Second
	// answerTimeout is for a question to Docker, which belongs to the stack and may never answer.
	answerTimeout = time.Minute
	maxStartPause = 15 * time.Second
)

// pausedStack are the containers that ran before.
type pausedStack struct {
	stack
	Containers []pausedContainer
}

type pausedContainer struct {
	ID, Service string
	Needs       []serviceNeed
}

type serviceNeed struct {
	Service string
	Healthy bool
}

type containersCall struct {
	Action     string // list, stop or start
	Containers []pausedContainer
}

// pause stops the containers and remembers which ran. After an error they run again. all includes those that are frozen already.
func (s stack) pause(ctx context.Context, all bool) (p pausedStack, err error) {
	p.stack = s
	if !s.daemonRuns(ctx) {
		return p, nil
	}
	list, err := s.runningContainers(ctx)
	if err != nil {
		return p, err
	}
	for _, c := range list {
		if all || c.State != "paused" {
			p.Containers = append(p.Containers, toPause(c))
		}
	}
	p.addWaiting()
	if len(p.Containers) == 0 {
		return p, nil
	}
	if err := p.remember(); err != nil {
		return p, err
	}
	progress(ctx, "Stopping the containers")
	limited, cancel := context.WithTimeout(ctx, pauseTimeout)
	defer cancel()
	if err := s.callContainers(limited, containersCall{Action: "stop", Containers: p.Containers}, nil); err != nil {
		if ctx.Err() == nil && limited.Err() != nil {
			err = proto.Errorf("failed", "the containers did not stop within %d minutes", int(pauseTimeout.Minutes()))
		}
		return p, alsoFailed(err, p.resumeHalf(ctx))
	}
	return p, nil
}

func (s stack) runningContainers(ctx context.Context) (list []dockerContainer, err error) {
	asking, cancel := context.WithTimeout(ctx, answerTimeout)
	defer cancel()
	out := &tailBuffer{max: 8 << 20}
	err = s.callContainers(asking, containersCall{Action: "list"}, out)
	if ctx.Err() == nil && asking.Err() != nil {
		return nil, proto.Errorf("failed", "Docker of the stack %s doesn't answer", s.name)
	}
	if err == nil {
		err = json.Unmarshal([]byte(out.String()), &list)
	}
	if err != nil {
		return nil, fmt.Errorf("list the containers: %w", err)
	}
	return list, nil
}

// addWaiting adds what an earlier pause could not start again, so that this one tries it once more.
func (p *pausedStack) addWaiting() {
	earlier, _ := p.recall() // unreadable: only these containers count
	for _, c := range earlier {
		if !slices.ContainsFunc(p.Containers, func(other pausedContainer) bool { return other.ID == c.ID }) {
			p.Containers = append(p.Containers, c)
		}
	}
}

// resume starts exactly the containers that ran, also when the operation was canceled. What doesn't start stays remembered.
func (p pausedStack) resume(ctx context.Context) error {
	if len(p.Containers) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), resumeTimeout)
	defer cancel()
	progress(ctx, "Starting the containers again")
	if err := p.start(ctx); err != nil {
		return fmt.Errorf("not all containers of the stack %s run again, so it has to be started by hand; the panel tries it once more after the next backup: %w", p.name, err)
	}
	return p.forget()
}

// start tries it until ctx ends: Docker may be busy, and an update of systemd can end the helper.
func (p pausedStack) start(ctx context.Context) (failed error) {
	for pause := time.Second; ; pause = min(2*pause, maxStartPause) {
		err := p.callContainers(ctx, containersCall{Action: "start", Containers: p.Containers}, nil)
		if err == nil {
			return nil
		}
		if failed == nil || ctx.Err() == nil { // that the time is up says nothing about the reason
			failed = err
		}
		if sleep(ctx, pause) != nil {
			return failed
		}
	}
}

// resumeHalf is for a pause that didn't get to its end. Docker goes on stopping a container when nobody waits for it any more, so one
// that still runs can end a moment later. If the agent has to end meanwhile, the next one does this again.
func (p pausedStack) resumeHalf(ctx context.Context) error {
	stopping, cancel := context.WithTimeout(context.WithoutCancel(ctx), pauseTimeout)
	defer cancel()
	if err := p.callContainers(stopping, containersCall{Action: "stop", Containers: p.Containers}, nil); err != nil {
		progress(ctx, "Not all containers stopped: %v", err)
	}
	return p.resume(ctx)
}

func (p pausedStack) file() string { return pausedStacks + "/" + p.name }

func (p pausedStack) remember() error {
	data, err := json.Marshal(p.Containers)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(pausedStacks, 0o700); err != nil {
		return err
	}
	if err := fsx.WriteFile(p.file(), data, 0o600, 0); err != nil {
		return fmt.Errorf("remember the running containers: %w", err)
	}
	return nil
}

// recall returns nothing if no pause is open.
func (p pausedStack) recall() (list []pausedContainer, err error) {
	data, err := os.ReadFile(p.file())
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, fmt.Errorf("read %s: %w", p.file(), err)
	}
	return list, nil
}

// forget also drops an update of the images that was cut off: what somebody wants now counts.
func (p pausedStack) forget() error {
	if err := forgetUpdate(p.name); err != nil {
		return err
	}
	if err := os.Remove(p.file()); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("forget the paused containers: %w", err)
	}
	return nil
}

// resumePausedStacks ends the pauses that the last agent left behind.
func (a *Agent) resumePausedStacks(ctx context.Context, audit *slog.Logger) {
	files, _ := os.ReadDir(pausedStacks) // missing: there was no pause yet
	var each sync.WaitGroup
	for _, f := range files {
		each.Go(func() {
			if err := a.resumePausedStack(ctx, f.Name()); err != nil {
				audit.Error("start the containers after an interrupted backup", "stack", f.Name(), "error", clipText(err.Error()))
			}
		})
	}
	each.Wait()
}

func (a *Agent) resumePausedStack(ctx context.Context, name string) error {
	unlock, err := a.locks.lock(ctx, "stack:"+name)
	if err != nil {
		return err
	}
	defer unlock()
	s, err := findStack(name)
	p := pausedStack{stack: s}
	if isNotFound(err) {
		return p.forget()
	}
	if err != nil {
		return err
	}
	if p.Containers, err = p.recall(); err != nil {
		return errors.Join(err, p.forget())
	}
	if len(p.Containers) == 0 { // somebody started or stopped the stack meanwhile
		return p.forget()
	}
	starting, cancel := context.WithTimeout(ctx, resumeTimeout)
	defer cancel()
	if err := s.startDaemon(starting); err != nil {
		return err
	}
	return p.resumeHalf(ctx)
}

func (s stack) callContainers(ctx context.Context, call containersCall, out *tailBuffer) error {
	_, err := s.runHelper(ctx, "stack-containers", call, out, logLines(ctx))
	return err
}

func stackContainersHelper([]string) error {
	var call containersCall
	if err := json.NewDecoder(os.Stdin).Decode(&call); err != nil {
		return fmt.Errorf("read the containers: %w", err)
	}
	if os.Geteuid() == 0 {
		return errors.New("usage, as a stack user: stack-containers, with a call on stdin")
	}
	ctx, cancel := helperContext()
	defer cancel()
	switch call.Action {
	case "list":
		list, err := dockerContainers(ctx, nil)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(list)
	case "stop":
		return stopInOrder(ctx, call.Containers)
	case "start":
		return startInOrder(ctx, call.Containers)
	}
	return errors.New("unknown action")
}

// toPause keeps what is needed to start a container after those it depends on. Compose writes the label as "db:service_healthy:false,…".
func toPause(c dockerContainer) pausedContainer {
	p := pausedContainer{ID: c.ID, Service: c.Labels["com.docker.compose.service"]}
	for entry := range strings.SplitSeq(c.Labels["com.docker.compose.depends_on"], ",") {
		service, rest, _ := strings.Cut(entry, ":")
		condition, _, _ := strings.Cut(rest, ":")
		if service != "" {
			p.Needs = append(p.Needs, serviceNeed{Service: service, Healthy: condition == "service_healthy"})
		}
	}
	return p
}

// startOrder puts containers after those they need. What needs each other goes together.
func startOrder(list []pausedContainer) (steps [][]pausedContainer) {
	waiting := slices.Clone(list)
	for len(waiting) > 0 {
		waits := func(c pausedContainer) bool {
			return slices.ContainsFunc(c.Needs, func(n serviceNeed) bool {
				return n.Service != c.Service && slices.ContainsFunc(waiting, func(other pausedContainer) bool { return other.Service == n.Service })
			})
		}
		var step, later []pausedContainer
		for _, c := range waiting {
			if waits(c) {
				later = append(later, c)
			} else {
				step = append(step, c)
			}
		}
		if len(step) == 0 {
			step, later = later, nil
		}
		steps, waiting = append(steps, step), later
	}
	return steps
}

// stopInOrder gives each container its own grace period.
func stopInOrder(ctx context.Context, list []pausedContainer) error {
	for _, step := range slices.Backward(startOrder(list)) {
		failed := make([]error, len(step))
		var all sync.WaitGroup
		for i, c := range step {
			all.Go(func() {
				if err := stopContainer(ctx, c.ID); !isGone(err) {
					failed[i] = err
				}
			})
		}
		all.Wait()
		if err := errors.Join(failed...); err != nil {
			return err
		}
	}
	return nil
}

// startInOrder starts as many as it can.
func startInOrder(ctx context.Context, list []pausedContainer) error {
	patience, cancel := context.WithTimeout(ctx, healthTimeout)
	defer cancel()
	var failed []error
	for _, step := range startOrder(list) {
		for _, c := range step {
			waitForNeeds(patience, c, list)
			if err := dockerJSON(ctx, "POST", "/containers/"+c.ID+"/start", nil, nil); err != nil && !isGone(err) {
				failed = append(failed, fmt.Errorf("start %s: %w", c.Service, err))
			}
		}
	}
	return errors.Join(failed...)
}

func waitForNeeds(ctx context.Context, c pausedContainer, list []pausedContainer) {
	for _, need := range c.Needs {
		for _, other := range list {
			if need.Healthy && other.Service == need.Service && other.ID != c.ID {
				waitUntilHealthy(ctx, other.ID)
			}
		}
	}
}

// waitUntilHealthy gives up without an error: a container that starts too early is better than one that stays off.
func waitUntilHealthy(ctx context.Context, id string) {
	for ctx.Err() == nil {
		var c struct {
			State struct {
				Running bool
				Health  *struct{ Status string }
			}
		}
		if err := dockerJSON(ctx, "GET", "/containers/"+id+"/json", nil, &c); err != nil || !c.State.Running || c.State.Health == nil || c.State.Health.Status == "healthy" {
			return
		}
		_ = sleep(ctx, time.Second)
	}
}
