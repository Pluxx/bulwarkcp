// Package script runs the scripts of modules, see ADR 032. It belongs into a process of its own: the limits here end a script that goes
// astray with a sentence, but only the unit of systemd holds one that means harm.
package script

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"runtime"
	"runtime/metrics"
	"slices"
	"strings"
	"time"

	"go.starlark.net/resolve"
	"go.starlark.net/starlark"
	"go.starlark.net/syntax"

	"bulwarkcp/internal/modules"
)

const (
	maxSteps  = 20_000_000       // about a second
	maxHeap   = 44 << 20         // of the 64 MB that the unit allows
	timeLimit = 40 * time.Second // less than modules.CallLimit, so that the answer still gets out
	farewell  = time.Second      // for a script that is in the middle of something

	file = "module" // name of the script in positions
)

var (
	errSteps  = errors.New("The module was stopped after too many steps.")              //nolint:staticcheck // sentences for people
	errMemory = errors.New("The module was stopped because it needed too much memory.") //nolint:staticcheck
	errTime   = errors.New("The module took too long.")                                 //nolint:staticcheck
)

// Runner answers calls.
type Runner struct {
	Version string // for the User-Agent

	transport http.RoundTripper // of tests
}

// Serve answers the one request that r holds. The script ends when the panel closes its side.
func (r Runner) Serve(ctx context.Context, in io.Reader, out io.Writer) error {
	buffered := bufio.NewReaderSize(in, 64<<10)
	req, err := modules.ReadRequest(buffered)
	if err != nil {
		answer := modules.Answer{Failure: &modules.Failure{Code: "script", Message: "The runner can't work with this call."}}
		return errors.Join(err, modules.WriteAnswer(out, answer))
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		_, _ = buffered.ReadByte() // nothing more is expected, so this ends with the connection
		cancel()
	}()
	return modules.WriteAnswer(out, r.Run(ctx, &req))
}

// Run never fails: whatever goes wrong is a Failure in the answer.
func (r Runner) Run(ctx context.Context, req *modules.Request) modules.Answer {
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	timer := time.AfterFunc(timeLimit, func() { stop(errTime) })
	defer timer.Stop()
	go watchMemory(ctx, stop)

	thread := &starlark.Thread{Name: file, Print: func(*starlark.Thread, string) {}}
	thread.SetMaxExecutionSteps(maxSteps)
	thread.OnMaxSteps = func(t *starlark.Thread) { stop(errSteps); t.Cancel("steps") }
	defer context.AfterFunc(ctx, func() { thread.Cancel("stopped") })()

	done := make(chan modules.Answer, 1)
	go func() { done <- r.answer(ctx, thread, req) }()
	select {
	case a := <-done:
		return a
	case <-ctx.Done():
	}
	select { // a builtin such as max(range(…)) doesn't notice that it was canceled; the process ends without it
	case a := <-done:
		return a
	case <-time.After(farewell):
		return failed(failure(ctx, ctx.Err()))
	}
}

func (r Runner) answer(ctx context.Context, thread *starlark.Thread, req *modules.Request) (a modules.Answer) {
	defer func() {
		if recover() != nil { // its text is about the insides of the runner
			a = failed(&modules.Failure{Code: "script", Message: "The module caused an error in the runner."})
		}
	}()
	a, err := r.call(ctx, thread, req)
	if err != nil {
		return failed(failure(ctx, err))
	}
	a.Protocol = modules.Version
	a.Tidy()
	if err := a.Check(req); err != nil {
		return failed(&modules.Failure{Code: "script", Message: "The answer of " + req.Call + " can't be shown: " + err.Error() + "."})
	}
	return a
}

func (r Runner) call(ctx context.Context, thread *starlark.Thread, req *modules.Request) (modules.Answer, error) {
	web := r.newFetcher(ctx, req.Hosts)
	parts, err := load(thread, req.Script, web)
	if err != nil {
		return modules.Answer{}, err
	}
	fn, args := parts.page, starlark.Tuple{contextValue(req.Context)}
	switch req.Call {
	case modules.CallCheck:
		return modules.Answer{}, parts.keepPromise(req.Background)
	case modules.CallAction:
		fn, args = parts.action, append(args, starlark.String(req.Action), stringDict(req.Args))
	case modules.CallTick:
		fn = parts.tick
	}
	if fn == nil {
		return modules.Answer{}, errNoTick
	}
	web.open = req.Call != modules.CallTick // nothing may leave the server while nobody looks
	result, err := starlark.Call(thread, fn, args, nil)
	if err != nil {
		return modules.Answer{}, err
	}
	return toAnswer(req.Call, result)
}

// functions are what the panel calls. Only a module that works in the background has a tick.
type functions struct{ page, action, tick *starlark.Function }

var (
	errNoTick    = errors.New("the header says \"background: yes\", so the module needs a function tick(ctx)")
	errNoPromise = errors.New("a module with a function tick needs the line \"# background: yes\" in its header")
)

// keepPromise: the owner agrees to the header, so it has to tell the truth.
func (f functions) keepPromise(background bool) error {
	switch {
	case background && f.tick == nil:
		return errNoTick
	case !background && f.tick != nil:
		return errNoPromise
	}
	return nil
}

// load runs the top level of the file, which only defines things: there is no network yet.
func load(thread *starlark.Thread, script string, web *fetcher) (f functions, err error) {
	names := builtins(web)
	_, program, err := starlark.SourceProgramOptions(&syntax.FileOptions{Set: true}, file, script, names.Has)
	if err != nil {
		return f, err
	}
	if program.NumLoads() > 0 {
		_, at := program.Load(0)
		return f, resolve.Error{Pos: at, Msg: "load is not available, a module is one file"}
	}
	globals, err := program.Init(thread, names)
	if err != nil {
		return f, err
	}
	globals.Freeze()
	if f.page, err = function(globals, "page", "ctx"); err != nil {
		return f, err
	}
	if _, there := globals["tick"]; there {
		if f.tick, err = function(globals, "tick", "ctx"); err != nil {
			return f, err
		}
	}
	f.action, err = function(globals, "action", "ctx, name, args")
	return f, err
}

func function(globals starlark.StringDict, name, params string) (*starlark.Function, error) {
	f, ok := globals[name].(*starlark.Function)
	if !ok || f.NumParams() != strings.Count(params, ",")+1 || f.HasVarargs() || f.HasKwargs() {
		return nil, fmt.Errorf("the module needs a function %s(%s)", name, params)
	}
	return f, nil
}

func failed(f *modules.Failure) modules.Answer {
	a := modules.Answer{Protocol: modules.Version, Failure: f}
	a.Tidy()
	return a
}

// failure finds the sentence for people.
func failure(ctx context.Context, err error) *modules.Failure {
	if cause := context.Cause(ctx); slices.Contains([]error{errSteps, errMemory, errTime}, cause) {
		return &modules.Failure{Code: "limit", Message: cause.Error()}
	}
	if known, ok := errors.AsType[*modules.Failure](err); ok && known.Code != "script" {
		return known
	}
	line, reason := position(err)
	if line > 0 {
		reason = fmt.Sprintf("Line %d: %s", line, reason)
	}
	return &modules.Failure{Code: "script", Message: reason}
}

func position(err error) (line int32, reason string) {
	if e, ok := errors.AsType[*starlark.EvalError](err); ok {
		for i := range e.CallStack {
			if at := e.CallStack.At(i).Pos; at.Filename() == file && at.Line > 0 {
				return at.Line, e.Msg
			}
		}
		return 0, e.Msg
	}
	if e, ok := errors.AsType[syntax.Error](err); ok {
		return e.Pos.Line, e.Msg
	}
	if list, ok := errors.AsType[resolve.ErrorList](err); ok && len(list) > 0 {
		return list[0].Pos.Line, list[0].Msg
	}
	if e, ok := errors.AsType[resolve.Error](err); ok {
		return e.Pos.Line, e.Msg
	}
	return 0, err.Error()
}

// watchMemory ends a script that collects too much. One that takes everything at once is faster, and is left to the unit.
func watchMemory(ctx context.Context, stop context.CancelCauseFunc) {
	sample := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		if metrics.Read(sample); sample[0].Value.Uint64() <= maxHeap {
			continue
		}
		runtime.GC() // some of it may be garbage
		if metrics.Read(sample); sample[0].Value.Uint64() > maxHeap {
			stop(errMemory)
			return
		}
	}
}
