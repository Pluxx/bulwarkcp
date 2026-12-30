package server

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"os/user"
	"runtime/debug"
	"slices"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/siteops"
	"bulwarkcp/internal/agent/validate"
)

// The agent starts itself as "bulwarkcp-agent fileop <site> <operation>" with the site's user. Input is JSON on stdin,
// the result a proto.Response on stdout, progress goes to stderr. The site can interfere with a process of its own
// user, so the agent treats the answer as untrusted and never acts on it as root.

func init() {
	Helpers["fileop"] = fileHelper
}

// fileOps is what the helper can do. input is the JSON from stdin.
var fileOps = map[string]func(ctx context.Context, root *os.Root, input json.RawMessage) (any, error){}

func fileOp[I, O any](fn func(context.Context, *os.Root, I) (O, error)) func(context.Context, *os.Root, json.RawMessage) (any, error) {
	return func(ctx context.Context, root *os.Root, raw json.RawMessage) (any, error) {
		var in I
		if err := proto.Decode(raw, &in); err != nil {
			return nil, err
		}
		if v, ok := any(in).(interface{ Validate() error }); ok {
			if err := v.Validate(); err != nil {
				return nil, proto.Errorf("invalid", "%v", err)
			}
		}
		return fn(ctx, root, in)
	}
}

// helperMemory keeps a hostile archive or folder from using up the memory the agent shares with its helpers. The kernel
// counts what Go reserves, in steps of 64 MB: packing 100,000 files really uses 70 MB and fails with a limit of 128 MB.
const helperMemory = 192 << 20

func fileHelper(args []string) error {
	if len(args) != 2 {
		return errors.New("usage: fileop <site> <operation>")
	}
	run, known := fileOps[args[1]]
	if !known {
		return errors.New("unknown file operation")
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	root, err := siteRoot(args[0], args[1])
	if err != nil {
		return answer(nil, err)
	}
	defer root.Close()
	input, err := io.ReadAll(io.LimitReader(os.Stdin, 2*proto.MaxFrame))
	if err != nil {
		return err
	}
	return answer(run(ctx, root, input))
}

// siteRoot opens the folder of a site that an operation works in. It works only in a process of that site's user.
func siteRoot(site, op string) (*os.Root, error) {
	if err := validate.FilePlace(site); err != nil {
		return nil, err
	}
	if os.Geteuid() == 0 {
		return nil, errors.New("refusing to work in a site's files as root")
	}
	if err := protectHelper(); err != nil {
		return nil, err
	}
	if err := unix.Setrlimit(unix.RLIMIT_DATA, &unix.Rlimit{Cur: helperMemory, Max: helperMemory}); err != nil {
		return nil, err
	}
	debug.SetMemoryLimit(helperMemory / 2) // collect garbage early instead of running into the limit
	if op == opDumps || op == opDumpRead {
		return os.OpenRoot(sitePath(site) + "/backups")
	}
	if op == opKeyList || op == opKeyCreate || op == opKeyDelete || op == opConsoleTask {
		name, ok := strings.CutPrefix(site, validate.WorkspaceMark)
		if !ok {
			return nil, errors.New("only workspaces have project keys")
		}
		return os.OpenRoot(siteops.WorkspaceDir(name) + "/home")
	}
	return os.OpenRoot(siteops.AppDir(site))
}

// protectHelper makes the kernel end this process before the agent when memory runs out, and keeps other processes of
// the same user from reading or controlling it.
func protectHelper() error {
	// Before the next step, which closes /proc/self.
	if err := os.WriteFile("/proc/self/oom_score_adj", []byte("1000"), 0); err != nil { //nolint:forbidigo // no file, and not run as root
		return err
	}
	return unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0)
}

func answer(out any, err error) error {
	r := proto.Response{Done: true}
	if err == nil {
		r.Output, err = json.Marshal(out)
	}
	if err != nil {
		r.Output, r.Error = nil, helperError(err)
	}
	return json.NewEncoder(os.Stdout).Encode(r)
}

func helperError(err error) *proto.Error {
	if coded, ok := errors.AsType[*proto.Error](err); ok {
		return coded
	}
	if strings.Contains(err.Error(), "path escapes from parent") { // os.Root has no exported error for this
		return proto.Errorf("denied", "a link leads outside the site's app folder")
	}
	return proto.Errorf(code(err), "%s", clip(err.Error()))
}

// helperLimit: long work waits for one of the few places for it and ends with the caller's deadline.
type helperLimit struct {
	long bool
	time time.Duration
}

const quickHelper = 30 * time.Second

// helperLimits lists the operations that may take longer than quickHelper.
var helperLimits = map[string]helperLimit{
	"archive": {long: true}, "extract": {long: true}, "scan": {long: true},
	"backup-clean": {long: true}, "clone-swap": {long: true}, "clone-drop": {long: true}, "release-prune": {long: true}, "release-discard": {long: true},
	"release-prepare": {long: true}, "wordpress-discard": {long: true}, "app-prepare": {long: true}, "app-activate": {long: true}, "app-discard": {long: true},
	"search": {time: time.Minute}, "delete": {time: 2 * time.Minute}, "move-many": {time: 2 * time.Minute},
	"remove-many": {time: 5 * time.Minute}, "trash-drop": {long: true},
	"site-prepare": {time: 2 * time.Minute}, // sets the ACL of all files the first time
}

// asSite runs one file operation as the user of a site or workspace, see validate.FilePlace.
func asSite[O any](ctx context.Context, site, op string, in any) (out O, err error) {
	username, err := siteUserOf(site)
	if err != nil {
		return out, err
	}
	input, err := json.Marshal(in)
	if err != nil {
		return out, err
	}
	limit := helperLimits[op]
	release, err := helperQueue.take(ctx, limit.long, site)
	if err != nil {
		return out, err
	}
	defer release()
	if !limit.long {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, cmp.Or(limit.time, quickHelper))
		defer cancel()
	}
	reply := &limitedBuffer{max: 2 * proto.MaxFrame}
	_, err = exec.Run(ctx, exec.Cmd{
		Bin: exec.Self, Args: []string{"fileop", site, op}, User: username,
		Stdin: bytes.NewReader(input), Stdout: reply, Log: helperNotes(ctx),
	})
	if err != nil {
		return out, fmt.Errorf("file operation %s: %w", op, helperCrash(err))
	}
	return out, readAnswer(reply.Bytes(), &out)
}

// helperNotes passes on what a helper wrote for the user.
func helperNotes(ctx context.Context) func(string) {
	return func(line string) {
		if text, ok := strings.CutPrefix(line, siteops.NotePrefix); ok {
			progress(ctx, "%s", text)
		}
	}
}

// helperCrash replaces the report of a crashed Go program, which has exit code 2.
func helperCrash(err error) error {
	if errors.Is(err, exec.ErrStopped) {
		return proto.Errorf("conflict", "a process of the site stopped the panel's work on its files; check what runs there")
	}
	var failed *exec.Error
	if errors.As(err, &failed) && failed.Code == 2 {
		return errors.New("the helper process ran out of memory or crashed; the files may be too many or damaged")
	}
	return err
}

func readAnswer(data []byte, out any) error {
	var r proto.Response
	if err := json.Unmarshal(data, &r); err != nil {
		return errors.New("the helper process returned no valid answer")
	}
	if r.Error != nil {
		return untrustedError(r.Error)
	}
	return json.Unmarshal(r.Output, out)
}

// untrustedError limits what a site's process can put into an error.
func untrustedError(e *proto.Error) *proto.Error {
	if !slices.Contains([]string{"invalid", "not_found", "conflict", "denied", "canceled"}, e.Code) {
		e.Code = "failed"
	}
	return proto.Errorf(e.Code, "%s", clamped(e.Message))
}

// clamped is for text that a site or stack has a say in.
func clamped(text string) string {
	if len(text) > maxErrorText {
		text = text[:maxErrorText] + "…"
	}
	return exec.Printable(strings.ToValidUTF8(text, "?"))
}

const maxErrorText = 4 << 10

func siteUserOf(site string) (string, error) {
	if name, ok := strings.CutPrefix(site, validate.WorkspaceMark); ok {
		w, err := findWorkspace(name)
		return w.user, err
	}
	name := "s_" + site
	if _, err := user.Lookup(name); err != nil {
		return "", proto.Errorf("not_found", "there is no site %s", site)
	}
	return name, nil
}

// limitedBuffer fails instead of growing past max. The buffer isn't embedded: io.Copy would find its ReadFrom, which knows no limit.
type limitedBuffer struct {
	buffer bytes.Buffer
	max    int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.buffer.Len()+len(p) > b.max {
		return 0, errors.New("the output is too long")
	}
	return b.buffer.Write(p)
}

func (b *limitedBuffer) Bytes() []byte { return b.buffer.Bytes() }

func (b *limitedBuffer) String() string { return b.buffer.String() }
