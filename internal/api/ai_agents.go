package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/mcp"
	"bulwarkcp/internal/policy"
	"bulwarkcp/internal/redact"
	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
)

// changeSetTool shows a model what became of its own proposals. People have the change-set pages.
var changeSetTool = toolSpec{Name: "get_change_set", Schema: `{"type":"object","properties":{"id":{"type":"integer"}},"required":["id"],"additionalProperties":false}`}

const (
	changeSetHelp = "What became of a change you proposed: its state, the comment of the person who decided, and its job. Read the log with get_job."

	pausedSetting   = "agents_paused" // also set by the command line
	allPaused       = "All agents were paused."
	mcpPerMinute    = 600 // requests per token, listing tools included
	mcpCallDeadline = 2 * time.Minute
)

// agentsPaused is true when in doubt.
func agentsPaused(ctx context.Context, st *store.Store) bool {
	v, err := st.Setting(ctx, pausedSetting)
	return err != nil || (v != "" && v != "0")
}

// agentCaller gives an agent the rights of its owner, cut down to the sites of its policy.
func (s *Server) agentCaller(ctx context.Context, agent db.AiAgent, owner *auth.Principal, session string, base *request) (toolCaller, error) {
	p, err := policy.Parse(agent.Policy)
	if err != nil {
		return toolCaller{}, err
	}
	if !p.AllSites() {
		sites, err := s.Store.ListSites(ctx)
		if err != nil {
			return toolCaller{}, err
		}
		ids := []int64{}
		for _, site := range sites {
			if slices.Contains(p.Sites, site.Name) {
				ids = append(ids, site.ID)
			}
		}
		owner = owner.Limited(ids)
	}
	return toolCaller{who: owner, agent: &agent, policy: p, session: session, base: base}, nil
}

// serveMCP is the only door for agent tokens. It has no session, so rights, policy and pause are read for every request.
func (s *Server) serveMCP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	c, err := s.mcpCaller(w, r)
	if err != nil {
		s.writeError(w, err)
		return
	}
	tools := []mcp.Tool{{Name: changeSetTool.Name, Description: changeSetHelp, Schema: json.RawMessage(changeSetTool.Schema), Title: "What became of a change", ReadOnly: true}}
	for _, t := range s.offered(r.Context(), c) {
		tools = append(tools, mcp.Tool{Name: t.Name, Description: t.description(), Schema: json.RawMessage(t.Schema), Title: t.permission().Summary, ReadOnly: t.tier() == policy.Observe, Destructive: t.tier() == policy.Destructive})
	}
	mcp.Handler(s.Version, tools, func(ctx context.Context, name string, input json.RawMessage) mcp.Result {
		ctx, cancel := context.WithTimeout(ctx, mcpCallDeadline)
		defer cancel()
		res := s.callTool(ctx, c, name, input)
		return mcp.Result{Text: res.Text, Error: res.Error}
	}).ServeHTTP(w, r)
}

func (s *Server) mcpCaller(w http.ResponseWriter, r *http.Request) (toolCaller, error) {
	ctx, req := r.Context(), newRequest(w, r)
	if !features.Enabled(ctx, s.Store, "agents") {
		return toolCaller{}, errNotFound
	}
	if origin := r.Header.Get("Origin"); origin != "" && !strings.EqualFold(origin, req.origin) {
		return toolCaller{}, problem(http.StatusForbidden, "origin", "Requests from other websites are refused.")
	}
	unknown := func(err error) (toolCaller, error) {
		if err != nil {
			return toolCaller{}, err
		}
		w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="`+req.origin+resourceMetadata+mcpPath+`"`)
		return toolCaller{}, problem(http.StatusUnauthorized, "signed_out", "Send a valid agent token.")
	}
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		return unknown(nil)
	}
	p, err := s.Auth.Bearer(ctx, token)
	if err != nil || p == nil || p.ActorType() != "agent" {
		return unknown(err)
	}
	if !s.ai.limit.allow(fmt.Sprintf("mcp:%d", p.Token.ID), mcpPerMinute) {
		return toolCaller{}, problem(http.StatusTooManyRequests, "rate_limited", "Too many requests. Wait a minute.")
	}
	agent, err := s.Store.GetAgent(ctx, *p.Token.AgentID)
	if err != nil || agent.OwnerID != p.User.ID {
		return unknown(err)
	}
	if agent.Paused != 0 || agentsPaused(ctx, s.Store) {
		return toolCaller{}, problem(http.StatusForbidden, "agent_paused", "This agent is paused.")
	}
	return s.agentCaller(ctx, agent, p, fmt.Sprintf("token-%d", p.Token.ID), req)
}

func (s *Server) showChangeSet(ctx context.Context, c toolCaller, raw json.RawMessage) toolResult {
	in, err := parseInput(changeSetTool.Schema, raw)
	if err != nil {
		return toolResult{Text: "Send the id of a change set.", Error: true, outcome: "error"}
	}
	number, _ := in.args["id"].(json.Number)
	id, err := number.Int64()
	if err != nil {
		return toolResult{Text: "Send the id of a change set.", Error: true, outcome: "error"}
	}
	row, err := s.Store.GetChangeSet(ctx, id)
	if err != nil || deref(row.ChangeSet.AgentID) != deref(c.agentID()) || row.ChangeSet.UserID != c.who.User.ID {
		return s.failed(ctx, c, errNotFound)
	}
	out, err := s.changeOut(row.ChangeSet, "", row.JobState, row.JobError)
	if err != nil {
		return s.failed(ctx, c, err)
	}
	text, err := s.present(ctx, c, changeSetTool.Name, []byte(toJSON(map[string]any{"id": id, "state": out.State, "comment": out.Comment, "job_id": deref(out.JobID), "job_state": row.JobState})))
	if err != nil {
		return s.failed(ctx, c, err)
	}
	return toolResult{Text: text, outcome: "ok"}
}

// checkPolicy refuses mistakes that would silently allow less, or something else, than the owner meant.
func (s *Server) checkPolicy(ctx context.Context, text string) error {
	if err := checkLength("policy", text, maxQuestion); err != nil {
		return err
	}
	p, err := policy.Parse(text)
	if err != nil {
		return badInput("policy", "The policy can't be used: %s", clipText(err.Error(), 300))
	}
	for tier, rule := range p.Allow {
		for _, name := range rule.Tools {
			if strings.ContainsAny(name, "*?[\\") {
				continue
			}
			if t, ok := findTool(name); !ok || !slices.Contains(t.tiers(), tier) {
				return badInput("policy", "%q is not a tool of the tier %s.", name, tier)
			}
		}
	}
	sites, err := s.Store.ListSites(ctx)
	if err != nil {
		return err
	}
	for _, name := range p.Sites {
		if name != "*" && !slices.ContainsFunc(sites, func(site db.Site) bool { return site.Name == name }) {
			return badInput("policy", "There is no site %q.", name)
		}
	}
	return nil
}

func agentName(name string) (string, error) {
	name = strings.TrimSpace(redact.Clean(name))
	if err := checkLength("name", name, 60); err != nil {
		return "", err
	}
	if name == "" || strings.ContainsAny(name, "\n\t") {
		return "", badInput("name", "Enter a name.")
	}
	return name, nil
}

func (s *Server) ListAgents(ctx context.Context, _ apigen.ListAgentsRequestObject) (apigen.ListAgentsResponseObject, error) {
	rows, err := s.Store.ListAgents(ctx, db.ListAgentsParams{Since: time.Now().Add(-24 * time.Hour).Unix(), Now: time.Now().Unix()})
	all := agentsPaused(ctx, s.Store)
	return apigen.ListAgents200JSONResponse(mapAll(rows, func(r db.ListAgentsRow) apigen.Agent {
		out := apigen.Agent{
			ID: r.AiAgent.ID, Name: r.AiAgent.Name, Owner: r.Email, Policy: r.AiAgent.Policy, Paused: r.AiAgent.Paused != 0, PausedReason: r.AiAgent.PausedReason,
			Calls24H: int(r.Calls), CreatedAt: r.AiAgent.CreatedAt, App: ptr(r.App), HasToken: ptr(r.Tokens > 0),
		}
		if all && !out.Paused {
			out.Paused, out.PausedReason = true, "All agents are paused."
		}
		return out
	})), err
}

func (s *Server) CreateAgent(ctx context.Context, in apigen.CreateAgentRequestObject) (apigen.CreateAgentResponseObject, error) {
	name, err := agentName(in.Body.Name)
	if err != nil {
		return nil, err
	}
	if err := s.checkPolicy(ctx, in.Body.Policy); err != nil {
		return nil, err
	}
	id, err := s.Store.CreateAgent(ctx, db.CreateAgentParams{Name: name, OwnerID: who(ctx).User.ID, Policy: in.Body.Policy, CreatedAt: time.Now().Unix()})
	if store.IsUnique(err) {
		return nil, badInput("name", "An agent with this name exists already.")
	}
	note(ctx, "agent", name)
	note(ctx, "policy", in.Body.Policy)
	return apigen.CreateAgent200JSONResponse{ID: id}, err
}

func (s *Server) UpdateAgent(ctx context.Context, in apigen.UpdateAgentRequestObject) (apigen.UpdateAgentResponseObject, error) {
	name, err := agentName(in.Body.Name)
	if err != nil {
		return nil, err
	}
	if err := s.checkPolicy(ctx, in.Body.Policy); err != nil {
		return nil, err
	}
	err = s.Store.Tx(ctx, func(q *db.Queries) error {
		n, err := q.UpdateAgent(ctx, db.UpdateAgentParams{Name: name, Policy: in.Body.Policy, ID: in.ID})
		if err != nil {
			return err
		}
		if n == 0 {
			return errNotFound
		}
		return q.DeleteAgentGrants(ctx, &in.ID) // allowed under the old rules
	})
	if store.IsUnique(err) {
		return nil, badInput("name", "An agent with this name exists already.")
	}
	note(ctx, "policy", in.Body.Policy)
	return apigen.UpdateAgent204Response{}, err
}

func (s *Server) DeleteAgent(ctx context.Context, in apigen.DeleteAgentRequestObject) (apigen.DeleteAgentResponseObject, error) {
	err := s.Store.Tx(ctx, func(q *db.Queries) error {
		if err := jobs.StopAgents(ctx, q, &in.ID, "The agent was deleted."); err != nil { // finds its jobs through its change sets
			return err
		}
		n, err := q.DeleteAgent(ctx, in.ID)
		if err == nil && n == 0 {
			err = errNotFound
		}
		return err
	})
	jobs.Wake()
	return apigen.DeleteAgent204Response{}, err
}

// CreateAgentToken replaces the agent's token, so there is never a forgotten one.
func (s *Server) CreateAgentToken(ctx context.Context, in apigen.CreateAgentTokenRequestObject) (apigen.CreateAgentTokenResponseObject, error) {
	agent, p, err := s.agentReady(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	if err := s.disconnect(ctx, agent.ID); err != nil {
		return nil, err
	}
	id, token, err := s.Auth.NewAPIToken(ctx, agent.OwnerID, &agent.ID, agent.Name, false, time.Duration(p.TokenMinutes)*time.Minute)
	return apigen.CreateAgentToken200JSONResponse{ID: id, Token: token}, err
}

func (s *Server) PauseAgents(ctx context.Context, _ apigen.PauseAgentsRequestObject) (apigen.PauseAgentsResponseObject, error) {
	// The switch first and on its own: it stops everything even if the rest fails.
	if err := s.Store.SetSetting(ctx, db.SetSettingParams{Key: pausedSetting, Value: "1"}); err != nil {
		return nil, err
	}
	return apigen.PauseAgents204Response{}, jobs.StopAllAgents(ctx, s.Store, allPaused)
}

// ResumeAgent resumes one agent. After a pause of all, the others stay paused one by one.
func (s *Server) ResumeAgent(ctx context.Context, in apigen.ResumeAgentRequestObject) (apigen.ResumeAgentResponseObject, error) {
	all := agentsPaused(ctx, s.Store)
	if all { // in case the pause set the switch and then failed
		if err := jobs.StopAllAgents(ctx, s.Store, allPaused); err != nil {
			return nil, err
		}
	}
	err := s.Store.Tx(ctx, func(q *db.Queries) error {
		if all {
			if err := q.SetSetting(ctx, db.SetSettingParams{Key: pausedSetting, Value: "0"}); err != nil {
				return err
			}
		}
		if err := q.DeleteAgentGrants(ctx, &in.ID); err != nil { // what was allowed before the pause doesn't come back
			return err
		}
		n, err := q.SetAgentPaused(ctx, db.SetAgentPausedParams{ID: in.ID})
		if err == nil && n == 0 {
			return errNotFound
		}
		return err
	})
	return apigen.ResumeAgent204Response{}, err
}

func (s *Server) ListToolCalls(ctx context.Context, in apigen.ListToolCallsRequestObject) (apigen.ListToolCallsResponseObject, error) {
	rows, err := s.Store.ListToolCalls(ctx, db.ListToolCallsParams{AgentID: in.Params.AgentID, Before: in.Params.Before})
	return apigen.ListToolCalls200JSONResponse(mapAll(rows, func(r db.ListToolCallsRow) apigen.ToolCall {
		out := apigen.ToolCall{ID: r.ToolCall.ID, Agent: r.Agent, Tool: r.ToolCall.Tool, Input: r.ToolCall.Input, Outcome: r.ToolCall.Outcome, Session: r.ToolCall.Session, At: r.ToolCall.At}
		if r.ToolCall.AgentID == nil {
			out.Agent = "Assistant"
		}
		return out
	})), err
}
