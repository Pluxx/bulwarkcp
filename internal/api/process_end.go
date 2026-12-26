package api

import (
	"context"
	"net/http"
	"os"
	"os/user"
	"slices"
	"strconv"
	"strings"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/metrics"
	"bulwarkcp/internal/procs"
)

func (s *Server) EndProcess(ctx context.Context, in apigen.EndProcessRequestObject) (apigen.EndProcessResponseObject, error) {
	b := in.Body
	if b.Pid < 2 || b.Pid > 4194304 || b.Started < 1 {
		return nil, badInput("pid", "This isn't a process from the list.")
	}
	note(ctx, "pid", b.Pid)
	note(ctx, "force", b.Force)
	if p, err := procs.Read("/", b.Pid); err == nil && p.Started == b.Started { // a number alone says nothing later
		note(ctx, "command", metrics.PlainName(p.Name))
		note(ctx, "user", metrics.UserName(p.UIDs[0]))
	}
	_, err := s.Agent.ProcessEnd(ops.WithActor(ctx, who(ctx).Name()), ops.ProcessEndIn{Pid: b.Pid, Started: b.Started, Force: b.Force})
	switch ops.ErrorCode(err) {
	case "not_found":
		return nil, problem(http.StatusNotFound, "ended", "This process has ended already.")
	case "denied":
		return nil, problem(http.StatusConflict, "not_endable", "This process belongs to the server, not to a site or a stack. The panel doesn't end it.")
	case "conflict":
		return nil, problem(http.StatusConflict, "not_endable", "%s", err.Error())
	}
	return apigen.EndProcess204Response{}, err
}

// processOut adds what is needed to end the process. The agent decides again; this only spares people a button that can't work.
func processOut(p metrics.Process, subuid string) apigen.Process {
	out := apigen.Process{Pid: p.PID, User: p.User, Command: p.Command, CPU: float32(p.CPU), Memory: p.Memory}
	seen, err := procs.Read("/", p.PID)
	if err != nil { // it has ended meanwhile
		return out
	}
	endable := seen.Needed(procs.LooksMain("/", p.PID, seen)) == "" && !slices.ContainsFunc(slices.Compact(seen.UIDs), func(uid int) bool { return !isTenant(uid, subuid) })
	out.Started, out.Endable = &seen.Started, &endable
	return out
}

// isTenant reports whether a user belongs to a site or a stack, or lives in a container of a stack.
func isTenant(uid int, subuid string) bool {
	if u, err := user.LookupId(strconv.Itoa(uid)); err == nil {
		return isTenantAccount(u.Username, u.HomeDir)
	}
	for line := range strings.Lines(subuid) {
		f := strings.Split(strings.TrimSpace(line), ":")
		if len(f) != 3 || !strings.HasPrefix(f[0], "c_") {
			continue
		}
		first, err1 := strconv.Atoi(f[1])
		count, err2 := strconv.Atoi(f[2])
		if err1 == nil && err2 == nil && first >= 100000 && first <= uid && uid-first < count {
			return true
		}
	}
	return false
}

func isTenantAccount(name, home string) bool {
	site, isSite := strings.CutPrefix(name, "s_")
	stack, isStack := strings.CutPrefix(name, "c_")
	return isSite && home == "/srv/sites/"+site || isStack && home == "/srv/stacks/"+stack
}

func readSubUIDs() string {
	text, _ := os.ReadFile("/etc/subuid") // missing without stacks
	return string(text)
}
