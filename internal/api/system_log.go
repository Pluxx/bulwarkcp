package api

import (
	"cmp"
	"context"
	"strings"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/api/apigen"
)

const (
	systemLogLines    = 200
	maxSystemLogLines = 1000
)

// ReadSystemLog gets lines whose secrets the agent has hidden already.
func (s *Server) ReadSystemLog(ctx context.Context, in apigen.ReadSystemLogRequestObject) (apigen.ReadSystemLogResponseObject, error) {
	p := in.Params
	ask := ops.JournalReadIn{
		Source: cmp.Or(deref(p.Source), "all"), Lines: cmp.Or(deref(p.Lines), systemLogLines), Priority: string(deref(p.Priority)),
		Since: deref(p.Since), Search: strings.TrimSpace(deref(p.Q)),
	}
	switch {
	case validate.JournalSource(ask.Source) != nil:
		return nil, badInput("source", "Choose all, kernel, signin, panel or a service of this server.")
	case ask.Lines < 1 || ask.Lines > maxSystemLogLines:
		return nil, badInput("lines", "Ask for 1 to %d lines.", maxSystemLogLines)
	case ask.Priority != "" && ask.Priority != "err" && ask.Priority != "warning":
		return nil, badInput("priority", "Choose errors, or warnings and errors.")
	case ask.Since < 0:
		return nil, badInput("since", "This isn't a time.")
	case ask.Search != "" && validate.SearchText(ask.Search) != nil:
		return nil, badInput("q", "Search for up to 200 characters.")
	}
	out, err := s.Agent.JournalRead(ops.WithActor(ctx, who(ctx).Name()), ask)
	return apigen.ReadSystemLog200JSONResponse{Lines: append([]string{}, out.Lines...), Truncated: out.Truncated}, err
}
