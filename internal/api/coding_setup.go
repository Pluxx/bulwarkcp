package api

import (
	"context"
	"strings"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/clock"
	"bulwarkcp/internal/coding"
	"bulwarkcp/internal/store/db"
)

func (s *Server) SetConsolePlan(ctx context.Context, in apigen.SetConsolePlanRequestObject) (apigen.SetConsolePlanResponseObject, error) {
	c, err := s.console(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	b := in.Body
	if c.Tool == coding.Shell {
		return nil, badInput("task", "A shell takes no task. Choose an agent.")
	}
	if err := validate.LongText(b.Task); err != nil {
		return nil, badInput("task", "%s", sentence(err))
	}
	days := int64(0)
	for _, day := range b.Days {
		if day < 0 || day > 6 {
			return nil, badInput("days", "Choose days of the week.")
		}
		days |= 1 << day
	}
	if days == 0 {
		return nil, badInput("days", "Choose at least one day.")
	}
	if b.Hour < 0 || b.Hour > 23 || b.Minute < 0 || b.Minute > 59 {
		return nil, badInput("hour", "Choose a time of the day.")
	}
	if b.LimitMinutes < 5 || b.LimitMinutes > 720 {
		return nil, badInput("limit_minutes", "Choose 5 to 720 minutes.")
	}
	note(ctx, "enabled", b.Enabled)
	// Saved now: a time that is already over today is not made up for.
	err = s.Store.SetCodingPlan(ctx, db.SetCodingPlanParams{
		ConsoleID: c.ID, Enabled: flag(b.Enabled), Days: days, Minute: int64(b.Hour*60 + b.Minute), Task: b.Task, LimitMinutes: int64(b.LimitMinutes), DoneAt: clock.Now().Unix(),
	})
	if err != nil {
		return nil, err
	}
	s.codingChanged(ctx)
	return apigen.SetConsolePlan204Response{}, nil
}

func (s *Server) consolePlans(ctx context.Context) (map[int64]*apigen.ConsolePlan, error) {
	rows, err := s.Store.ListCodingPlans(ctx)
	plans := map[int64]*apigen.ConsolePlan{}
	for _, p := range rows {
		plan := &apigen.ConsolePlan{
			Enabled: p.Enabled != 0, Days: []int{}, Hour: int(p.Minute / 60), Minute: int(p.Minute % 60), Task: p.Task, LimitMinutes: int(p.LimitMinutes),
		}
		for day := range 7 {
			if p.Days&(1<<day) != 0 {
				plan.Days = append(plan.Days, day)
			}
		}
		plans[p.ConsoleID] = plan
	}
	return plans, err
}

func (s *Server) ListWorkspaceVariables(ctx context.Context, in apigen.ListWorkspaceVariablesRequestObject) (apigen.ListWorkspaceVariablesResponseObject, error) {
	w, err := s.readyWorkspace(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	out, err := s.Agent.CodingVariableList(agentCtx(ctx), ops.CodingVariableListIn{Workspace: w.Name})
	if err != nil {
		return nil, err
	}
	return apigen.ListWorkspaceVariables200JSONResponse(out.Names), nil
}

func (s *Server) SetWorkspaceVariable(ctx context.Context, in apigen.SetWorkspaceVariableRequestObject) (apigen.SetWorkspaceVariableResponseObject, error) {
	if err := validate.ConsoleVariable(in.Name); err != nil {
		return nil, badInput("name", "%s", sentence(err))
	}
	if err := validate.EnvValue(in.Body.Value); err != nil {
		return nil, badInput("value", "%s", sentence(err))
	}
	w, err := s.readyWorkspace(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	note(ctx, "variable", in.Name)
	_, err = s.Agent.CodingVariableSet(agentCtx(ctx), ops.CodingVariableSetIn{Workspace: w.Name, Name: in.Name, Value: in.Body.Value})
	return apigen.SetWorkspaceVariable204Response{}, err
}

func (s *Server) DeleteWorkspaceVariable(ctx context.Context, in apigen.DeleteWorkspaceVariableRequestObject) (apigen.DeleteWorkspaceVariableResponseObject, error) {
	if validate.ConsoleVariable(in.Name) != nil {
		return nil, errNotFound
	}
	w, err := s.readyWorkspace(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	note(ctx, "variable", in.Name)
	_, err = s.Agent.CodingVariableDelete(agentCtx(ctx), ops.CodingVariableDeleteIn{Workspace: w.Name, Name: in.Name})
	return apigen.DeleteWorkspaceVariable204Response{}, err
}

func (s *Server) GetInstructions(ctx context.Context, in apigen.GetInstructionsRequestObject) (apigen.GetInstructionsResponseObject, error) {
	w, err := s.readyWorkspace(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	out, err := s.Agent.CodingInstructions(agentCtx(ctx), ops.CodingInstructionsIn{Workspace: w.Name})
	if err != nil {
		return nil, err
	}
	return apigen.GetInstructions200JSONResponse{Text: out.Text, Own: mapAll(out.Own, func(id string) string { tool, _ := coding.Find(id); return tool.Name })}, nil
}

func (s *Server) SetInstructions(ctx context.Context, in apigen.SetInstructionsRequestObject) (apigen.SetInstructionsResponseObject, error) {
	text := strings.TrimSpace(in.Body.Text)
	if err := validate.OptionalText(text); err != nil {
		return nil, badInput("text", "%s", sentence(err))
	}
	w, err := s.readyWorkspace(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	_, err = s.Agent.CodingInstructionsSet(agentCtx(ctx), ops.CodingInstructionsSetIn{Workspace: w.Name, Text: text})
	return apigen.SetInstructions204Response{}, err
}
