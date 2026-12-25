package exec

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// EndUnit names a unit of HostToEnd. Only one with the same name runs at a time.
type EndUnit struct{ name string }

var (
	PackageUnit = EndUnit{"bulwarkcp-packages"}
	SetupUnit   = EndUnit{"bulwarkcp-setup"}
)

var endLogDir = "/var/log/bulwarkcp/"

const (
	endPoll = 500 * time.Millisecond
	// endPatience is how long systemd may not answer, for example while it restarts itself.
	endPatience = time.Minute
)

// ErrLeft means that the agent was stopped. The unit goes on without it.
var ErrLeft = errors.New("the agent was stopped; the work goes on by itself, but repeat this step to be sure that nothing is missing")

type lifetimeKey struct{}

// WithLifetime marks ctx as the one that ends with the agent, unlike those derived from it for one caller.
func WithLifetime(ctx context.Context) context.Context {
	return context.WithValue(ctx, lifetimeKey{}, ctx.Done())
}

// HostToEnd is for work that must not be interrupted, such as dpkg. Its unit depends on nothing of the agent: once started, it
// runs to its end, whether the caller leaves or the agent stops, and writes to a file instead of a pipe, because a closed
// pipe would kill it. An earlier unit with this name, also one of an agent before a restart, is waited for.
func HostToEnd(ctx context.Context, unit EndUnit, c Cmd, props ...string) (string, error) {
	if c.Stdin != nil || c.Stdout != nil {
		return "", fmt.Errorf("%s: a unit that outlives the agent has no pipes", name(c.Bin))
	}
	unlock, err := unit.lock(ctx)
	if err != nil {
		return "", err
	}
	defer unlock()
	if err := WaitFor(ctx, unit, c.Log); err != nil {
		return "", err
	}
	output := endLogDir + unit.name + ".log"
	args, err := unitArgs(unit.service(), c, append([]string{"StandardOutput=append:" + output, "StandardError=inherit"}, props...))
	if err != nil {
		return "", err
	}
	if err := os.Remove(output); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	start, cancel := context.WithTimeout(context.WithoutCancel(ctx), endPatience)
	defer cancel()
	// A failed unit stays until somebody has read its result, and blocks the name.
	_, _ = Run(start, Cmd{Bin: Systemctl, Args: []string{"reset-failed", "--", unit.service()}})
	args = append([]string{"--no-block", "--service-type=oneshot"}, args...)
	if _, err := Run(start, Cmd{Bin: SystemdRun, Args: args, Env: c.Env}); err != nil {
		return "", fmt.Errorf("start %s: %w", name(c.Bin), err)
	}
	log := &limited{line: c.Log}
	result, err := unit.follow(context.WithoutCancel(ctx), &logTail{file: output, to: log})
	text := log.buf.String()
	if err != nil {
		return text, err
	}
	if result.failed {
		return text, &Error{Name: name(c.Bin), Code: result.code, Output: text}
	}
	return text, nil
}

// Hold keeps units with this name from starting until release is called, after waiting for one that runs. Updates of packages can
// make systemd replace itself, which would end work in Host halfway.
func Hold(ctx context.Context, unit EndUnit, log func(string)) (release func(), err error) {
	release, err = unit.lock(ctx)
	if err != nil {
		return nil, err
	}
	if err := WaitFor(ctx, unit, log); err != nil {
		release()
		return nil, err
	}
	return release, nil
}

// WaitFor returns when no unit with this name runs.
func WaitFor(ctx context.Context, unit EndUnit, log func(string)) error {
	state, err := unit.state(ctx)
	if err == nil && !state.running {
		return nil
	}
	if log != nil {
		log("Waiting for work that is still running since before")
	}
	_, err = unit.follow(ctx, nil)
	return err
}

// lock keeps the agent and the update of the panel, which are two processes, from starting the unit at once or reading each
// other's result. The kernel frees it when its process ends.
func (u EndUnit) lock(ctx context.Context) (unlock func(), err error) {
	f, err := os.OpenFile(endLogDir+u.name+".lock", os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	left, _ := ctx.Value(lifetimeKey{}).(<-chan struct{})
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() { f.Close() }, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) {
			return nil, errors.Join(err, f.Close())
		}
		select {
		case <-ctx.Done():
			return nil, errors.Join(ctx.Err(), f.Close())
		case <-left:
			return nil, errors.Join(ErrLeft, f.Close())
		case <-time.After(endPoll):
		}
	}
}

func (u EndUnit) service() string { return u.name + ".service" }

type endState struct {
	running, failed bool
	code            int
}

func (u EndUnit) follow(ctx context.Context, output *logTail) (endState, error) {
	left, _ := ctx.Value(lifetimeKey{}).(<-chan struct{})
	answered := time.Now()
	for {
		state, err := u.state(ctx)
		if output != nil { // after asking for the state, so that nothing is missing at the end
			output.copy()
		}
		switch {
		case err == nil && !state.running:
			return state, nil
		case err == nil:
			answered = time.Now()
		case ctx.Err() != nil:
			return state, ctx.Err()
		case time.Since(answered) > endPatience:
			return state, fmt.Errorf("ask for the state of %s: %w", u.name, err)
		}
		select {
		case <-ctx.Done():
			return state, ctx.Err()
		case <-left:
			return state, ErrLeft
		case <-time.After(endPoll):
		}
	}
}

func (u EndUnit) state(ctx context.Context) (endState, error) {
	text, err := Run(ctx, Cmd{Bin: Systemctl, Args: []string{"show", "--property=ActiveState,Job,ExecMainStatus", "--", u.service()}})
	if err != nil {
		return endState{}, err
	}
	return parseEndState(text)
}

// parseEndState counts a unit with a job as running: between its creation and its start it is still inactive.
func parseEndState(text string) (endState, error) {
	values := map[string]string{}
	for line := range strings.Lines(text) {
		key, value, _ := strings.Cut(strings.TrimSpace(line), "=")
		values[key] = value
	}
	active := values["ActiveState"]
	if active == "" {
		return endState{}, errors.New("systemd names no state")
	}
	job := values["Job"]
	s := endState{failed: active == "failed", running: active != "failed" && active != "inactive" || job != "" && job != "0"}
	s.code, _ = strconv.Atoi(values["ExecMainStatus"])
	return s, nil
}

// logTail copies what a file has gained.
type logTail struct {
	file   string
	offset int64
	to     io.Writer
}

func (t *logTail) copy() {
	f, err := os.Open(t.file)
	if err != nil {
		return // nothing written yet; the result doesn't depend on it
	}
	defer f.Close()
	if _, err := f.Seek(t.offset, io.SeekStart); err != nil {
		return
	}
	n, _ := io.Copy(t.to, f)
	t.offset += n
}
