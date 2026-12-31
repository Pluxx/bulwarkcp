// Package ops holds the typed operations of the root agent and the client for them.
package ops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"time"

	"bulwarkcp/internal/agent/proto"
)

type input[T any] interface {
	Validate() error
	Redact() T
}

// Op decodes, validates and runs one operation.
type Op struct {
	Mutates bool
	Timeout time.Duration
	// Prepare returns the input for the audit log and the call itself.
	Prepare func(raw json.RawMessage) (audit any, run func(context.Context) (any, error), err error)
}

func define[I input[I], O any](mutates bool, timeout time.Duration, fn func(context.Context, I) (O, error)) Op {
	return Op{Mutates: mutates, Timeout: timeout, Prepare: func(raw json.RawMessage) (any, func(context.Context) (any, error), error) {
		var in I
		if err := proto.Decode(raw, &in); err != nil {
			return nil, nil, fmt.Errorf("input: %w", err)
		}
		if err := in.Validate(); err != nil {
			return nil, nil, err
		}
		return in.Redact(), func(ctx context.Context) (any, error) { return fn(ctx, in) }, nil
	}}
}

// Client calls the agent. Each call uses its own connection; canceling ctx closes it, which cancels the operation.
type Client struct {
	Socket string
}

type ctxKey int

const (
	actorKey ctxKey = iota
	logKey
)

// WithActor names who caused the calls made with ctx, for the audit log.
func WithActor(ctx context.Context, actor string) context.Context {
	return context.WithValue(ctx, actorKey, actor)
}

// WithLog receives progress lines of the calls made with ctx.
func WithLog(ctx context.Context, fn func(string)) context.Context {
	return context.WithValue(ctx, logKey, fn)
}

func call[I input[I], O any](ctx context.Context, c *Client, op string, timeout time.Duration, in I) (out O, err error) {
	if err := in.Validate(); err != nil {
		return out, proto.Errorf("invalid", "%s", err)
	}
	ctx, cancel := context.WithTimeout(ctx, timeout+5*time.Second)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", c.Socket)
	if err != nil {
		return out, fmt.Errorf("agent is not reachable: %w", err)
	}
	defer conn.Close()
	defer context.AfterFunc(ctx, func() { conn.Close() })()

	raw, err := json.Marshal(in)
	if err != nil {
		return out, err
	}
	actor, _ := ctx.Value(actorKey).(string)
	if err := proto.Write(conn, proto.Request{Version: ProtocolVersion, Actor: actor, Op: op, Input: raw}); err != nil {
		return out, fmt.Errorf("agent request: %w", err)
	}
	onLog, _ := ctx.Value(logKey).(func(string))
	for {
		var r proto.Response
		if err := proto.Read(conn, &r); err != nil {
			if ctx.Err() != nil {
				return out, ctx.Err()
			}
			if errors.Is(err, io.EOF) {
				err = errors.New("connection closed")
			}
			return out, fmt.Errorf("agent response: %w", err)
		}
		if !r.Done {
			if onLog != nil {
				onLog(r.Log)
			}
			continue
		}
		if r.Error != nil {
			return out, r.Error
		}
		return out, json.Unmarshal(r.Output, &out)
	}
}

// FilesReplaced is the code of an error after the new files of a site are in place.
const FilesReplaced = "files_replaced"

// ResticMissing is the code of an error that only matters if there are backups already.
const ResticMissing = "restic_missing"

// CodeOthersOut: vpn.apply failed, but devices that aren't in its list are shut out.
const CodeOthersOut = "others_out"

// ErrorCode returns the agent's error code, or "" for other errors.
func ErrorCode(err error) string {
	if e, ok := errors.AsType[*proto.Error](err); ok {
		return e.Code
	}
	return ""
}
