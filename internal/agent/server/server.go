// Package server implements the operations of the root agent.
package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sys/unix"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
)

const maxConns = 64

// Agent implements ops.Handler. The files of this package group the operations by area.
type Agent struct {
	Version string
	// locks serialize changes to one site, stack or shared resource.
	locks keyedLocks
	// packages is the last answer of PackageList, guarded by the lock "apt".
	packages  packageAnswer
	builds    buildSlot
	reviews   atomic.Int32 // that run and take the memory of a console
	reviewing atomic.Pointer[toolInUse]
}

var _ ops.Handler = (*Agent)(nil)

type logKey struct{}

// progress sends a line to the caller while an operation runs.
func progress(ctx context.Context, format string, args ...any) {
	if fn, ok := ctx.Value(logKey{}).(func(string)); ok {
		fn(fmt.Sprintf(format, args...))
	}
}

// logLines is progress for exec.Cmd.Log.
func logLines(ctx context.Context) func(string) {
	return func(line string) { progress(ctx, "%s", line) }
}

// Serve accepts connections from processes that run as allowedUID.
func Serve(ctx context.Context, l *net.UnixListener, a *Agent, allowedUID uint32, audit *slog.Logger) error {
	ctx = exec.WithLifetime(ctx)
	if err := os.RemoveAll(zipOutbox); err != nil { // of work that ended with the previous process
		audit.Error("delete unfinished ZIP files", "error", err.Error())
	}
	if err := removePanelCopy(); err != nil {
		audit.Error("delete an unfinished backup of the panel", "error", err.Error())
	}
	table := ops.Table(a)
	slots := make(chan struct{}, maxConns)
	var running sync.WaitGroup
	running.Go(func() { a.resumePausedStacks(ctx, audit) })
	dropOldSavegames(time.Now())
	expireSavegames(savegameLife)
	running.Go(func() { a.undoOpenUpdates(ctx, audit) })
	running.Go(func() { a.restoreSwap(ctx, audit) })
	running.Go(func() { a.resumeSlowQueries(ctx, audit) })
	running.Go(func() { a.sweepBuilds(ctx, audit) })
	defer later.flush()
	defer running.Wait()
	defer context.AfterFunc(ctx, func() { l.Close() })()
	for {
		conn, err := l.AcceptUnix()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			conn.Close()
			return nil
		}
		running.Go(func() {
			defer func() { <-slots }()
			defer conn.Close()
			serveConn(ctx, conn, table, allowedUID, audit)
		})
	}
}

const logPatience = 30 * time.Second

// auditMax keeps one entry small: some inputs hold a whole snippet or thousands of networks.
const auditMax = 4096

func clipText(s string) string { return cutText(s, auditMax) }

// auditInput takes an input whose secrets are already hidden. The hash stands for what is cut off. Commands stay whole, so that a long
// argument can't push out what follows it; their number and length have limits of their own.
func auditInput(input any) []any {
	text, err := json.Marshal(input)
	if err != nil {
		return []any{"input", "it can't be written: " + clipText(err.Error())}
	}
	sum := sha256.Sum256(text)
	proof := []any{"input_sha256", hex.EncodeToString(sum[:]), "input_bytes", len(text)}
	if len(text) <= auditMax {
		return append([]any{"input", input}, proof...)
	}
	attrs := append([]any{"input", clipText(string(text))}, proof...)
	var parts any
	if json.Unmarshal(text, &parts) == nil {
		if found := commandsIn(parts); len(found) > 0 {
			attrs = append(attrs, "commands", found)
		}
	}
	return attrs
}

func commandsIn(part any) (found []any) {
	switch part := part.(type) {
	case map[string]any:
		for key, value := range part {
			if key == "command" && value != nil {
				found = append(found, value)
				continue
			}
			found = append(found, commandsIn(value)...)
		}
	case []any:
		for _, value := range part {
			found = append(found, commandsIn(value)...)
		}
	}
	return found
}

func serveConn(ctx context.Context, conn *net.UnixConn, table map[string]ops.Op, allowedUID uint32, audit *slog.Logger) {
	uid, err := peerUID(conn)
	if err != nil || uid != allowedUID {
		audit.Warn("connection refused", "uid", uid, "error", err)
		return
	}
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	var req proto.Request
	if err := proto.Read(conn, &req); err != nil {
		reply(conn, nil, proto.Errorf("invalid", "request: %v", err))
		return
	}
	_ = conn.SetReadDeadline(time.Time{})
	if !compatible(req.Version) {
		reply(conn, nil, proto.Errorf("version", "protocol %s is not supported, this agent speaks %s", req.Version, ops.ProtocolVersion))
		return
	}
	op, ok := table[req.Op]
	if !ok {
		reply(conn, nil, proto.Errorf("invalid", "unknown operation"))
		return
	}
	input, run, err := op.Prepare(req.Input)
	if err != nil {
		audit.Warn("input refused", "op", req.Op, "actor", clipText(req.Actor), "error", clipText(err.Error()))
		reply(conn, nil, proto.Errorf("invalid", "%v", err))
		return
	}

	ctx, cancel := context.WithTimeout(ctx, op.Timeout)
	defer cancel()
	go func() { // the client sends nothing more; a read returns when it hangs up
		_, _ = conn.Read(make([]byte, 1))
		cancel()
	}()
	var mu sync.Mutex
	deaf := false
	ctx = context.WithValue(ctx, logKey{}, func(line string) {
		mu.Lock()
		defer mu.Unlock()
		if len(line) > 8192 {
			line = line[:8192]
		}
		if deaf {
			return
		}
		// A client that doesn't read must not hold up the work and its locks. After half a frame no other makes sense.
		_ = conn.SetWriteDeadline(time.Now().Add(logPatience))
		if proto.Write(conn, proto.Response{Log: line}) != nil {
			deaf = true
			cancel()
		}
	})

	start := time.Now()
	out, err := safely(ctx, run)
	if op.Mutates || err != nil {
		attrs := append([]any{"op", req.Op, "actor", clipText(req.Actor), "ms", time.Since(start).Milliseconds()}, auditInput(input)...)
		if err != nil {
			audit.Error("failed", append(attrs, "error", clipText(err.Error()))...)
		} else {
			audit.Info("done", attrs...)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if !deaf {
		reply(conn, out, err)
	}
}

func safely(ctx context.Context, run func(context.Context) (any, error)) (out any, err error) {
	defer func() {
		if r := recover(); r != nil {
			out, err = nil, fmt.Errorf("internal error: %v", r)
		}
	}()
	return run(ctx)
}

func reply(conn net.Conn, out any, err error) {
	_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	r := proto.Response{Done: true}
	if err == nil {
		r.Output, err = json.Marshal(out)
	}
	if err != nil {
		r.Output = nil
		if overQuota(err) {
			err = proto.Errorf("conflict", siteFull)
		}
		if !errors.As(err, &r.Error) {
			r.Error = proto.Errorf(code(err), "%s", clip(err.Error()))
		}
	}
	if err := proto.Write(conn, r); errors.Is(err, proto.ErrFrameSize) {
		_ = proto.Write(conn, proto.Response{Done: true, Error: proto.Errorf("failed", "the result is too large")})
	}
}

func clip(s string) string {
	if len(s) > 16<<10 {
		return strings.ToValidUTF8(s[:16<<10], "?") + "…"
	}
	return strings.ToValidUTF8(s, "?")
}

func code(err error) string {
	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return "canceled"
	case errors.Is(err, os.ErrNotExist):
		return "not_found"
	case errors.Is(err, os.ErrPermission):
		return "denied"
	case errors.Is(err, os.ErrExist):
		return "conflict"
	}
	return "failed"
}

func compatible(v string) bool {
	major, _, _ := strings.Cut(ops.ProtocolVersion, ".")
	got, _, ok := strings.Cut(v, ".")
	return ok && got == major
}

func peerUID(conn *net.UnixConn) (uint32, error) {
	raw, err := conn.SyscallConn()
	if err != nil {
		return ^uint32(0), err
	}
	var cred *unix.Ucred
	var credErr error
	if err := raw.Control(func(fd uintptr) { cred, credErr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED) }); err != nil {
		return ^uint32(0), err
	}
	if credErr != nil {
		return ^uint32(0), credErr
	}
	return cred.Uid, nil
}
