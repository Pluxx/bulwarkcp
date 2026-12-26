package api

import (
	"context"
	"net/http"
	"strings"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/clock"
	"bulwarkcp/internal/events"
	"bulwarkcp/internal/jobs"
)

// nextHour is the next time the clock of the server shows this hour.
func nextHour(now time.Time, hour int) time.Time {
	at := time.Date(now.Year(), now.Month(), now.Day(), hour, 0, 0, 0, now.Location())
	if !at.After(now) {
		at = time.Date(now.Year(), now.Month(), now.Day()+1, hour, 0, 0, 0, now.Location())
	}
	return at
}

func rebootDelay(in apigen.RebootInput, now time.Time) (time.Duration, error) {
	switch {
	case in.Minutes != nil && in.Hour != nil:
		return 0, badInput("minutes", "Choose either minutes or an hour.")
	case in.Hour != nil && (*in.Hour < 0 || *in.Hour > 23):
		return 0, badInput("hour", "Choose an hour from 0 to 23.")
	case in.Hour != nil:
		return nextHour(now, *in.Hour).Sub(now), nil
	case in.Minutes != nil && (*in.Minutes < 1 || *in.Minutes > 1440):
		return 0, badInput("minutes", "Choose 1 to 1440 minutes.")
	case in.Minutes != nil:
		return time.Duration(*in.Minutes) * time.Minute, nil
	}
	return time.Minute, nil
}

func (s *Server) ScheduleReboot(ctx context.Context, in apigen.ScheduleRebootRequestObject) (apigen.ScheduleRebootResponseObject, error) {
	delay, err := rebootDelay(*in.Body, clock.Now())
	if err != nil {
		return nil, err
	}
	info, err := s.Agent.SystemInfo(agentCtx(ctx), ops.SystemInfoIn{})
	if err != nil {
		return nil, err
	}
	if info.Hostname == "" || strings.TrimSpace(in.Body.Hostname) != info.Hostname {
		return nil, badInput("hostname", "This is not the name of this server.")
	}
	force := deref(in.Body.Force)
	note(ctx, "force", force)
	work, err := jobs.ImportantWork(ctx, s.Store)
	if err != nil {
		return nil, err
	}
	if len(work) > 0 && !force {
		return nil, problem(http.StatusConflict, "busy", "This runs right now, and a restart would cut it off: %s. Wait for it, or restart anyway.", strings.Join(work, ", "))
	}
	at, err := jobs.PlanReboot(ctx, s.worker(), who(ctx).Name(), delay, force)
	if err != nil {
		return nil, err
	}
	note(ctx, "at", at.Format(time.RFC3339))
	return apigen.ScheduleReboot200JSONResponse{At: at.Unix()}, s.rebootChanged(ctx)
}

func (s *Server) CancelReboot(ctx context.Context, _ apigen.CancelRebootRequestObject) (apigen.CancelRebootResponseObject, error) {
	if _, err := s.Agent.SystemRebootCancel(agentCtx(ctx), ops.SystemRebootCancelIn{}); err != nil {
		return nil, err
	}
	return apigen.CancelReboot204Response{}, s.rebootChanged(ctx)
}

// worker is what shared code of the jobs needs, with the agent.
func (s *Server) worker() *jobs.Deps {
	return &jobs.Deps{Store: s.Store, Box: s.Box, Agent: s.Agent, Log: s.Log}
}

func (s *Server) rebootChanged(ctx context.Context) error {
	return events.Publish(ctx, s.Store, events.Event{Type: "system", Data: map[string]any{}})
}
