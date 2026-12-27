package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
)

func init() {
	Helpers["stack-run"] = stackRunHelper
	Helpers["stack-run-end"] = stackRunEndHelper
}

const (
	maxRunOutput = 256 << 10
	maxRunLines  = 300
	runEndTime   = 30 * time.Second
)

type runCall struct {
	Project, Service string
	Args             []string // of docker
	Override         string
}

// runResult is the last line of the helper. No line of the command can look like it, because control codes are taken out of those.
type runResult struct {
	ExitCode int          `json:"exit_code"`
	Error    *proto.Error `json:"error,omitempty"`
}

const runResultMark = "\x00"

// StackRun starts a container of its own from a service. The command travels in a project file on stdin: every local user can read arguments.
func (a *Agent) StackRun(ctx context.Context, in ops.StackRunIn) (out ops.StackRunOut, err error) {
	out.Lines = []string{}
	override, err := renderRun(in.Service, in.Command)
	if err != nil {
		return out, err
	}
	s, unlock, err := a.runningStack(ctx, in.Name)
	if err != nil {
		return out, err
	}
	defer unlock()
	args := append(s.projectArgs(nil), "--file", "-", "run", "--rm", "--no-deps", "--no-TTY", "--interactive=false", "--pull=never", "--quiet", in.Service)
	call := runCall{Project: s.name, Service: in.Service, Args: args, Override: override}
	limited, cancel := context.WithTimeout(ctx, time.Duration(in.Minutes)*time.Minute)
	defer cancel()
	text := &tailBuffer{max: maxRunOutput}
	_, runErr := s.runHelper(limited, "stack-run", call, text, nil)
	if runErr != nil { // its helper can't clean up any more
		runErr = errors.Join(runErr, s.endRuns(ctx, call))
	}
	result, lines, ended := splitRun(text.String())
	out.Lines, out.ExitCode = lines, result.ExitCode
	switch {
	case ctx.Err() != nil:
		return out, ctx.Err()
	case limited.Err() != nil:
		return out, proto.Errorf("failed", "the command was ended, because it took longer than %d minutes. Its last lines:\n%s", in.Minutes, lastText(lines))
	case runErr != nil:
		return out, runErr
	case !ended:
		return out, errors.New("the helper process returned no valid answer")
	case result.Error != nil:
		return out, untrustedError(result.Error)
	}
	return out, nil
}

// renderRun: Compose fills in variables wherever it sees a dollar sign.
func renderRun(service string, command []string) (string, error) {
	escaped := make([]string, len(command))
	for i, arg := range command {
		escaped[i] = strings.ReplaceAll(arg, "$", "$$")
	}
	data, err := yaml.Marshal(map[string]any{"services": map[string]any{service: map[string]any{"command": escaped}}})
	return string(data), err
}

func splitRun(text string) (result runResult, lines []string, ended bool) {
	output, last, ended := strings.Cut(text, runResultMark)
	if ended {
		ended = json.Unmarshal([]byte(last), &result) == nil
	}
	return result, lastLines(outputLines(output), maxRunLines), ended
}

const shownRunLines = 10

func lastText(lines []string) string {
	return clamped(strings.Join(lines[max(0, len(lines)-shownRunLines):], "\n"))
}

func (s stack) endRuns(ctx context.Context, call runCall) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), runEndTime)
	defer cancel()
	call.Args, call.Override = nil, ""
	if _, err := s.runHelper(ctx, "stack-run-end", call, nil, nil); err != nil {
		return fmt.Errorf("delete the container of the command: %w", err)
	}
	return nil
}

func readRunCall() (call runCall, err error) {
	if os.Geteuid() == 0 {
		return call, errors.New("usage, as a stack user: stack-run, with a call on stdin")
	}
	if err := json.NewDecoder(os.Stdin).Decode(&call); err != nil {
		return call, fmt.Errorf("read the call: %w", err)
	}
	return call, nil
}

func stackRunEndHelper([]string) error {
	call, err := readRunCall()
	if err != nil {
		return err
	}
	return removeRuns(context.Background(), call)
}

func stackRunHelper([]string) error {
	call, err := readRunCall()
	if err != nil {
		return err
	}
	ctx, cancel := helperContext()
	defer cancel()
	code, err := runOnce(ctx, call)
	result := runResult{ExitCode: code}
	if err != nil {
		result.Error = helperError(err)
	}
	line, err := json.Marshal(result)
	fmt.Fprintf(os.Stdout, "%s%s", runResultMark, line)
	return err
}

// runOnce removes its container in any case: docker compose leaves it when it is killed, or when the program ignores the signal.
func runOnce(ctx context.Context, call runCall) (code int, err error) {
	if err := removeRuns(ctx, call); err != nil { // of a helper that was killed
		return 0, err
	}
	defer func() {
		ending, cancel := context.WithTimeout(context.WithoutCancel(ctx), runEndTime)
		defer cancel()
		err = errors.Join(err, removeRuns(ending, call))
	}()
	if err := checkBeforeStart(ctx, os.Getenv("HOME")); err != nil {
		return 0, err
	}
	_, err = exec.Run(ctx, exec.Cmd{
		Bin: exec.Docker, Args: call.Args, Env: composeEnv(), Dir: os.Getenv("HOME"), Stdin: strings.NewReader(call.Override),
		Log: func(line string) { fmt.Fprintln(os.Stdout, line) },
	})
	if failed, ok := errors.AsType[*exec.Error](err); ok && failed.Code > 0 {
		return failed.Code, nil
	}
	return 0, err
}

func removeRuns(ctx context.Context, call runCall) error {
	filters, err := json.Marshal(map[string][]string{"label": {
		"com.docker.compose.project=" + call.Project, "com.docker.compose.service=" + call.Service, "com.docker.compose.oneoff=True",
	}})
	if err != nil {
		return err
	}
	var list []dockerContainer
	if err := dockerJSON(ctx, "GET", "/containers/json?all=1&filters="+url.QueryEscape(string(filters)), nil, &list); err != nil {
		return err
	}
	for _, c := range list {
		if err := dockerJSON(ctx, "DELETE", "/containers/"+c.ID+"?force=1&v=1", nil, nil); err != nil && !isGone(err) && !isConflict(err) { // conflict: --rm is at it
			return err
		}
	}
	return nil
}
