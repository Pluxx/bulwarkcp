package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/events"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/policy"
	"bulwarkcp/internal/redact"
	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
)

// Input and diff of a proposal may hold values such as a new password, so both are sealed at rest.
const (
	changeInputLabel = "change_sets:new:input"
	changeDiffLabel  = "change_sets:new:diff"
)

func (s *Server) sealText(label string, raw []byte) string {
	return base64.StdEncoding.EncodeToString(s.Box.Seal(label, raw))
}

func (s *Server) openText(label, sealed string) ([]byte, error) {
	raw, err := base64.StdEncoding.DecodeString(sealed)
	if err != nil {
		return nil, err
	}
	return s.Box.Open(label, raw)
}

// undoStep is the tool call that takes a change back.
type undoStep struct {
	Tool  string          `json:"tool"`
	Args  json.RawMessage `json:"args"`
	After string          `json:"after,omitempty"` // the site's config after the change; undoing must not overwrite later work
}

func (s *Server) propose(ctx context.Context, c toolCaller, t toolSpec, in toolInput, change target, verdict policy.Verdict) toolResult {
	id, err := s.storeProposal(ctx, c, t, in, change)
	if err != nil {
		var p *Problem
		if errors.As(err, &p) && p.Code == "budget" {
			return refused("%s", p.Message)
		}
		return s.failed(ctx, c, err)
	}
	if verdict == policy.Run {
		if err := s.applyAllowed(ctx, c, id); err != nil {
			res := s.failed(ctx, c, err)
			res.ChangeSet = id
			return res
		}
		return toolResult{Text: fmt.Sprintf("Started as change set %d. Look at it with get_change_set.", id), ChangeSet: id, outcome: "ok"}
	}
	s.alertPendingChange(ctx, c, siteOf(t, in.args))
	return toolResult{
		Text:      fmt.Sprintf("Nothing has changed yet. Change set %d waits up to %d minutes for a person to approve it in the panel. Don't repeat the request.", id, int(c.policy.Approval().Minutes())),
		ChangeSet: id, outcome: "needs_approval",
	}
}

// maxWaiting is how many proposals of the assistant one person can have open. More would bury the ones that matter.
const maxWaiting = 5

func (s *Server) storeProposal(ctx context.Context, c toolCaller, t toolSpec, in toolInput, change target) (id int64, err error) {
	diff, undo := plan(t, in.args, change)
	now, siteID, summary, input, tier := time.Now(), siteOf(t, in.args), t.permission().Summary, in.canonical(), t.tierFor(in.args)
	if siteID != nil {
		site, err := s.site(ctx, *siteID, true)
		if err != nil || !c.who.CanSite(site.ID) {
			return 0, errNotFound
		}
		summary += ": " + site.Name
	}
	err = s.Store.Tx(ctx, func(q *db.Queries) error {
		if c.agent == nil {
			waiting, err := q.CountPendingChangeSets(ctx, db.CountPendingChangeSetsParams{UserID: c.who.User.ID, ExpiresAt: now.Unix()})
			if err != nil {
				return err
			}
			if waiting.Assistant >= maxWaiting {
				return problem(http.StatusTooManyRequests, "budget", "%d changes wait for approval already. They must be decided first.", maxWaiting)
			}
		}
		if c.agent != nil {
			n, err := q.CountChangeSets(ctx, db.CountChangeSetsParams{AgentID: c.agentID(), CreatedAt: now.Add(-time.Hour).Unix()})
			if err != nil {
				return err
			}
			if n >= c.policy.Budget.ChangesPerHour {
				return problem(http.StatusTooManyRequests, "budget", "The limit of %d changes per hour is reached.", c.policy.Budget.ChangesPerHour)
			}
		}
		id, err = q.CreateChangeSet(ctx, db.CreateChangeSetParams{
			AgentID: c.agentID(), UserID: c.who.User.ID, Tool: t.Name, Tier: string(tier), Input: s.sealText(changeInputLabel, input),
			Hash:    policy.Proposal{AgentID: deref(c.agentID()), UserID: c.who.User.ID, Tool: t.Name, Tier: tier, Input: input}.Hash(),
			Base:    change.base(),
			Summary: summary, Diff: s.sealText(changeDiffLabel, []byte(diff)), Reason: clipText(in.reason, 500), SiteID: siteID, Undo: undo,
			CreatedAt: now.Unix(), ExpiresAt: now.Add(c.policy.Approval()).Unix(),
		})
		return err
	})
	if err == nil {
		s.publishChange(ctx, id, siteID)
	}
	return id, err
}

func (s *Server) publishChange(ctx context.Context, id int64, siteID *int64) {
	_ = events.Publish(ctx, s.Store, events.Event{Type: "change_set", SiteID: siteID, AdminOnly: siteID == nil, Data: map[string]any{"id": id}})
}

// alertPendingChange says only that something waits: the arguments may be private, and alerts leave the server.
// There is one alert for each person, so that many proposals don't become many messages.
func (s *Server) alertPendingChange(ctx context.Context, c toolCaller, siteID *int64) {
	userID := c.who.User.ID
	ctx = context.WithoutCancel(ctx)
	waiting, err := s.waitingChanges(ctx, userID)
	if err == nil && waiting <= 1 { // an open alert is about an older one that has expired
		err = jobs.ClearAlert(ctx, s.deps(), jobs.ChangeAlertKey(userID))
	}
	if err == nil {
		err = jobs.RaiseAlert(ctx, s.deps(), jobs.Alert{
			Key: jobs.ChangeAlertKey(userID), Severity: "info", SiteID: siteID, Title: "An AI change waits for approval",
			Detail: fmt.Sprintf("Approve or reject it in the panel within %d minutes: %s Nothing has changed yet.", int(c.policy.Approval().Minutes()), s.panelLink(ctx, "/agents")),
		})
	}
	if err != nil {
		s.Log.Error("alert about a change set", "user", userID, "error", err)
	}
}

// panelLink is an address that works for whoever reads it elsewhere: the panel's name, or the tunnel.
func (s *Server) panelLink(ctx context.Context, page string) string {
	if name, err := s.Store.Setting(ctx, "hostname"); err == nil && name != "" {
		return jobs.PanelURL(name) + page
	}
	return "http://localhost:8443" + page
}

// similar is how long an owner can let an agent repeat a kind of change without asking again.
const similar = time.Hour

func (s *Server) granted(ctx context.Context, c toolCaller, t toolSpec, args map[string]any) bool {
	if c.agent == nil || t.tierFor(args) != policy.Change {
		return false
	}
	key, siteID, err := s.similarTo(ctx, t, args)
	if err != nil {
		return false
	}
	n, err := s.Store.CountAgentGrants(ctx, db.CountAgentGrantsParams{AgentID: c.agent.ID, Tool: key, SiteID: siteID, ExpiresAt: time.Now().Unix()})
	return err == nil && n > 0
}

// similarTo names what a repeated change has to have in common with the approved one: the tool, and the site, stack,
// certificate or service that it is about. IDs of stacks and certificates can come back, so their age counts, too.
func (s *Server) similarTo(ctx context.Context, t toolSpec, args map[string]any) (key string, siteID int64, err error) {
	body, _ := args["body"].(map[string]any)
	if site := siteOf(t, args); site != nil {
		if t.Name == "request_certificate" { // each other name costs a new certificate
			return t.Name + " " + certificateKey(body), *site, nil
		}
		if name, _ := body["name"].(string); t.Name == "set_env" { // another variable is another decision
			return t.Name + " " + name, *site, nil
		}
		return t.Name, *site, nil
	}
	id, err := argID(args["id"])
	if err != nil {
		return "", 0, err
	}
	resource, _, _ := strings.Cut(t.Path, "/{id}")
	service, _ := body["service"].(string)
	action, _ := body["action"].(string)
	switch {
	case t.Name == "control_service" && service != "":
		return t.Name + " " + service + " " + action, 0, nil
	case resource == "/stacks" && id != 0:
		row, err := s.Store.GetStack(ctx, id)
		return strings.TrimSpace(fmt.Sprintf("%s %d of %d %s", t.Name, id, row.CreatedAt, action)), 0, notFoundOr(err)
	case resource == "/certificates" && id != 0:
		row, err := s.Store.GetCertificate(ctx, id)
		return fmt.Sprintf("%s %d of %d", t.Name, id, row.CreatedAt), 0, notFoundOr(err)
	}
	return "", 0, problem(http.StatusConflict, "conflict", "This change can't be allowed for an hour, because it isn't about one site, stack, certificate or service.")
}

func certificateKey(body map[string]any) string {
	names := []string{}
	list, _ := body["domains"].([]any)
	for _, name := range list {
		names = append(names, strings.ToLower(fmt.Sprint(name)))
	}
	slices.Sort(names)
	return sha256Hex(toJSON([]any{slices.Compact(names), body["challenge"], body["dns_account_id"]}))
}

// agentGrant holds for the policy under which it was given.
type agentGrant struct {
	db.GrantAgentParams
	policy string
}

// newGrant is made before the change runs, so that a refusal comes before anything happens.
func (s *Server) newGrant(ctx context.Context, p *auth.Principal, cs db.ChangeSet) (grant agentGrant, err error) {
	if cs.AgentID == nil || policy.Tier(cs.Tier) != policy.Change || !p.Role().Has(auth.RoleOwner) {
		return grant, problem(http.StatusConflict, "conflict", "Similar changes can only be allowed by an owner, and only for agents and changes that aren't destructive.")
	}
	if !s.mayAct(ctx, p.Session) {
		return grant, errReauth
	}
	t, args, err := s.storedCall(cs)
	if err != nil {
		return grant, err
	}
	c, err := s.requester(ctx, cs)
	if err != nil {
		return grant, err
	}
	change, err := s.findTarget(ctx, c, t, args)
	if err != nil {
		return grant, err
	}
	if change.runs {
		return grant, problem(http.StatusConflict, "conflict", "A person has to look at every new or changed command. Approve this one alone.")
	}
	key, siteID, err := s.similarTo(ctx, t, args)
	if err != nil {
		return grant, err
	}
	agent, err := s.Store.GetAgent(ctx, *cs.AgentID)
	if err != nil {
		return grant, notFoundOr(err)
	}
	return agentGrant{policy: agent.Policy, AgentID: agent.ID, Tool: key, SiteID: siteID, GrantedBy: p.User.ID, ExpiresAt: time.Now().Add(similar).Unix()}, nil
}

// storeGrant does nothing if the agent was stopped or got another policy while the change ran.
func (s *Server) storeGrant(ctx context.Context, grant agentGrant) error {
	return s.Store.Tx(ctx, func(q *db.Queries) error {
		reason, err := agentStopped(ctx, &store.Store{Queries: q}, grant.AgentID)
		if err != nil || reason != "" {
			return err
		}
		agent, err := q.GetAgent(ctx, grant.AgentID)
		if err != nil || agent.Policy != grant.policy {
			return err
		}
		return q.GrantAgent(ctx, grant.GrantAgentParams)
	})
}

func (s *Server) storedCall(cs db.ChangeSet) (toolSpec, map[string]any, error) {
	t, ok := findTool(cs.Tool)
	if !ok {
		return t, nil, problem(http.StatusConflict, "conflict", "This tool isn't offered any more.")
	}
	input, err := s.openText(changeInputLabel, cs.Input)
	if err != nil {
		return t, nil, err
	}
	args, err := decodeArgs(input)
	return t, args, err
}

type approverKey struct{}

// approverConfirmed tells a handler that whoever approved this change of an AI passed mayAct. An AI has no session that could.
func approverConfirmed(ctx context.Context) bool {
	confirmed, _ := ctx.Value(approverKey{}).(bool)
	return confirmed
}

func (s *Server) waitingChanges(ctx context.Context, userID int64) (int64, error) {
	n, err := s.Store.CountPendingChangeSets(ctx, db.CountPendingChangeSetsParams{UserID: userID, ExpiresAt: time.Now().Unix()})
	return n.Total, err
}

func (s *Server) clearChangeAlert(ctx context.Context, userID int64) {
	ctx = context.WithoutCancel(ctx)
	waiting, err := s.waitingChanges(ctx, userID)
	if err == nil && waiting == 0 {
		err = jobs.ClearAlert(ctx, s.deps(), jobs.ChangeAlertKey(userID))
	}
	if err != nil {
		s.Log.Error("alert about a change set", "user", userID, "error", err)
	}
}

// plan describes a change for the person who approves it, and how to take it back where that is possible.
func plan(t toolSpec, args map[string]any, change target) (diff, undo string) {
	site := map[string]any{"site_id": args["site_id"]}
	step := undoStep{}
	switch t.Name {
	case "update_site":
		body, _ := args["body"].(map[string]any)
		next, _ := body["config"].(map[string]any)
		site["body"] = map[string]any{"config": change.before}
		return lineDiff(change.before, next), toJSON(undoStep{Tool: t.Name, Args: json.RawMessage(toJSON(site))})
	case "update_cron":
		body, _ := args["body"].(map[string]any)
		return lineDiff(nil, map[string]any{"id": change.shown["id"]}) + lineDiff(change.before, body), ""
	case "suspend_site":
		step.Tool = "resume_site"
	case "resume_site":
		step.Tool = "suspend_site"
	}
	if step.Tool != "" {
		step.Args = json.RawMessage(toJSON(site))
		undo = toJSON(step)
	}
	shown := change.shown
	if len(change.opens) > 0 {
		shown["opens in the firewall"] = strings.Join(change.opens, "; ")
	}
	if len(change.reads) > 0 {
		shown["can read the stored values of"] = strings.Join(change.reads, ", ")
	}
	return lineDiff(nil, shown), undo
}

func (s *Server) siteConfig(ctx context.Context, c toolCaller, args map[string]any) (map[string]any, error) {
	get, ok := findTool("get_site")
	if !ok {
		return nil, errNotFound
	}
	raw, err := s.runTool(ctx, c.who, c.base, get, map[string]any{"site_id": args["site_id"]}, map[string]any{})
	if err != nil {
		return nil, err
	}
	site, err := decodeArgs(raw)
	if err != nil {
		return nil, err
	}
	config, ok := site["config"].(map[string]any)
	if !ok {
		return nil, errors.New("the site has no config")
	}
	return config, nil
}

// field is one entry of a difference.
type field struct {
	text   string
	hidden string // stands for the text if the name says that it is secret, otherwise empty
}

// lineDiff lists the fields that differ. What the change brings is shown in full, passwords included, so nothing can hide
// from the person who approves. Only secrets that were stored before stay hidden.
func lineDiff(before, after map[string]any) string {
	was, is := map[string]field{}, map[string]field{}
	flatten("", "", before, was)
	flatten("", "", after, is)
	stored := map[field]bool{} // hidden has the name in it, so a stored value shows when it turns up under another one
	for _, f := range was {
		if f.hidden != "" {
			stored[f] = true
		}
	}
	shown := func(f field) string {
		if stored[f] {
			return f.hidden
		}
		return f.text
	}
	names := []string{}
	for name := range is {
		names = append(names, name)
	}
	for name := range was {
		if _, ok := is[name]; !ok {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	var b strings.Builder
	line := func(sign, name, value string) {
		if !strings.Contains(value, "\n") {
			fmt.Fprintf(&b, "%s %s: %s\n", sign, name, value)
			return
		}
		fmt.Fprintf(&b, "%s %s:\n", sign, name)
		for l := range strings.SplitSeq(value, "\n") {
			fmt.Fprintf(&b, "%s   %s\n", sign, l)
		}
	}
	for _, name := range names {
		old, had := was[name]
		next, has := is[name]
		if had && has && old == next {
			continue
		}
		if had {
			line("-", name, shown(old))
		}
		if has {
			line("+", name, shown(next))
		}
	}
	return b.String()
}

// flatten lists the plain values under their full names. key is the last part of the name and tells whether it is a secret.
func flatten(name, key string, v any, into map[string]field) {
	switch v := v.(type) {
	case map[string]any:
		for key, item := range v {
			flatten(join(name, key), key, item, into)
		}
	case []any:
		if len(v) > 0 {
			if _, objects := v[0].(map[string]any); objects {
				for i, item := range v {
					flattenItem(fmt.Sprintf("%s[%d]", name, i), item, into)
				}
				return
			}
		}
		var b bytes.Buffer
		e := json.NewEncoder(&b)
		e.SetEscapeHTML(false)
		_ = e.Encode(v)
		into[name] = field{text: visible(strings.TrimSpace(b.String()))}
	case string:
		f := field{text: visible(v)}
		if v != "" && redact.SecretKey(key) {
			f.hidden = fmt.Sprintf("[value of %s hidden, %d characters]", key, len(v))
		}
		into[name] = f
	default:
		into[name] = field{text: fmt.Sprint(v)}
	}
}

// flattenItem shows {"name": "MODE", "value": "x"} under its name, which also decides whether the value is secret.
func flattenItem(name string, item any, into map[string]field) {
	fields, _ := item.(map[string]any)
	variable, named := fields["name"].(string)
	value, valued := fields["value"]
	if !named || !valued || len(fields) != 2 {
		flatten(name, "", item, into)
		return
	}
	flatten(join(name, variable), variable, value, into)
}

var plainKey = regexp.MustCompile(`\A[A-Za-z0-9_ -]+\z`)

// join quotes unusual names, which could otherwise look like another line or field.
func join(parent, key string) string {
	if !plainKey.MatchString(key) {
		key = fmt.Sprintf("%+q", key)
	}
	if parent == "" {
		return key
	}
	return parent + "." + key
}

// visible spells out characters that would make a text look like something else.
func visible(s string) string {
	if redact.Clean(s) == s {
		return s
	}
	return fmt.Sprintf("%+q", s)
}

// applyAllowed runs a change that the owner's policy lets through without a person.
func (s *Server) applyAllowed(ctx context.Context, c toolCaller, id int64) error {
	row, err := s.Store.GetChangeSet(ctx, id)
	if err != nil {
		return err
	}
	return s.apply(ctx, row.ChangeSet, c, nil, "Allowed by the policy of the agent.")
}

// apply runs exactly the stored call, once. The caller has checked that it may run now.
func (s *Server) apply(ctx context.Context, cs db.ChangeSet, c toolCaller, approver *auth.Principal, comment string) error {
	input, err := s.openText(changeInputLabel, cs.Input)
	if err != nil {
		return err
	}
	args, err := decodeArgs(input)
	if err != nil {
		return err
	}
	t, ok := findTool(cs.Tool)
	hash := policy.Proposal{AgentID: deref(cs.AgentID), UserID: cs.UserID, Tool: cs.Tool, Tier: t.tierFor(args), Input: input}.Hash()
	if !ok || !bytes.Equal(hash, cs.Hash) {
		return problem(http.StatusConflict, "changed", "This proposal no longer matches what was requested. Reject it and ask again.")
	}
	detail := map[string]any{"change_set": cs.ID}
	var decidedBy *int64
	if approver != nil {
		decidedBy, detail["approved_by"] = &approver.User.ID, approver.User.Email
	}
	n, err := s.Store.ClaimChangeSet(ctx, db.ClaimChangeSetParams{DecidedBy: decidedBy, Comment: comment, ID: cs.ID, ExpiresAt: time.Now().Unix(), Hash: hash})
	if err != nil {
		return err
	}
	if n == 0 {
		return problem(http.StatusConflict, "conflict", "This proposal has expired or was already decided.")
	}
	ctx = context.WithoutCancel(ctx) // claimed: finish it even when the person closes the page
	body, runErr := s.runTool(withBase(ctx, cs.Base), c.who, c.base, t, args, c.audit(detail))
	done := db.FinishChangeSetParams{State: "applied", Comment: comment, Undo: cs.Undo, JobID: jobOf(body), ID: cs.ID}
	if runErr != nil {
		done.State, done.Undo, done.Comment = "failed", "", strings.TrimSpace(comment+"\n"+s.failed(ctx, c, runErr).Text)
	} else if done.Undo != "" && t.Name == "update_site" {
		done.Undo = s.rememberConfig(ctx, c, args, done.Undo)
	}
	err = errors.Join(runErr, s.Store.FinishChangeSet(ctx, done), s.stopLateJob(ctx, cs.AgentID, done.JobID))
	s.publishChange(ctx, cs.ID, cs.SiteID)
	return err
}

// stopLateJob cancels a job that started while the agent was being stopped, which could not know of it yet.
func (s *Server) stopLateJob(ctx context.Context, agentID, jobID *int64) error {
	if agentID == nil || jobID == nil {
		return nil
	}
	if reason, err := agentStopped(ctx, s.Store, *agentID); err != nil || reason == "" {
		return err
	}
	job, err := s.Store.GetJob(ctx, *jobID)
	if err != nil || !jobs.MayCancel(job) {
		return err
	}
	defer jobs.Wake()
	return jobs.Cancel(ctx, s.Store.Queries, job)
}

// rememberConfig adds what the config is now to the undo step. Without that the change can't be undone safely.
func (s *Server) rememberConfig(ctx context.Context, c toolCaller, args map[string]any, undo string) string {
	config, err := s.siteConfig(ctx, c, args)
	if err != nil {
		return ""
	}
	step := fromJSON[undoStep](undo)
	step.After = toJSON(config)
	return toJSON(step)
}

func jobOf(body []byte) *int64 {
	var ref struct {
		JobID int64 `json:"job_id"`
	}
	if json.Unmarshal(body, &ref) != nil || ref.JobID == 0 {
		return nil
	}
	return &ref.JobID
}

func maySeeChange(p *auth.Principal, cs db.ChangeSet) bool {
	if cs.SiteID != nil {
		return p.CanSite(*cs.SiteID)
	}
	return p.AllSites() || cs.UserID == p.User.ID
}

func (s *Server) changeOut(cs db.ChangeSet, agent, jobState, jobError string) (apigen.ChangeSet, error) {
	diff, err := s.openText(changeDiffLabel, cs.Diff)
	if err != nil {
		return apigen.ChangeSet{}, err
	}
	out := apigen.ChangeSet{
		ID: cs.ID, Tool: cs.Tool, Tier: apigen.ChangeSetTier(cs.Tier), Summary: cs.Summary, Diff: string(diff), Reason: cs.Reason, State: apigen.ChangeSetState(cs.State),
		CreatedAt: cs.CreatedAt, ExpiresAt: cs.ExpiresAt, Comment: cs.Comment, SiteID: cs.SiteID, JobID: cs.JobID, Agent: some(agent),
		Digest: changeDigest(cs, string(diff)),
	}
	switch {
	case cs.State == "pending" && cs.ExpiresAt <= time.Now().Unix():
		out.State = "expired"
	case cs.State == "applied" && (jobState == "failed" || jobState == "canceled"): // the job came after the answer
		out.State, out.Comment = "failed", strings.TrimSpace(cs.Comment+"\n"+jobError)
	}
	out.Undoable = out.State == "applied" && cs.Undo != ""
	return out, nil
}

// hideDiff keeps new values from API tokens: they can be secrets, and only a person in the browser decides.
func hideDiff(ctx context.Context, c *apigen.ChangeSet) {
	if who(ctx).Session == nil {
		c.Diff = ""
	}
}

// changeDigest stands for what a person sees before the decision.
func changeDigest(cs db.ChangeSet, diff string) string {
	return sha256Hex(toJSON([]any{cs.ID, cs.AgentID, cs.UserID, cs.SiteID, cs.Tool, cs.Tier, cs.Summary, diff, cs.Reason, cs.CreatedAt, cs.Hash, cs.Base}))
}

// sameAsShown refuses a decision about something else than what was on the screen.
func (s *Server) sameAsShown(cs db.ChangeSet, digest string) error {
	diff, err := s.openText(changeDiffLabel, cs.Diff)
	if err != nil {
		return err
	}
	if !equal(digest, changeDigest(cs, string(diff))) {
		return problem(http.StatusConflict, "changed", "This isn't the change that was shown to you. Reload the page.")
	}
	return nil
}

func (s *Server) visibleChange(ctx context.Context, id int64) (db.GetChangeSetRow, error) {
	row, err := s.Store.GetChangeSet(ctx, id)
	if err != nil {
		return row, notFoundOr(err)
	}
	if !maySeeChange(who(ctx), row.ChangeSet) {
		return row, errNotFound
	}
	return row, nil
}

func (s *Server) ListChangeSets(ctx context.Context, in apigen.ListChangeSetsRequestObject) (apigen.ListChangeSetsResponseObject, error) {
	p := who(ctx)
	if err := s.Store.ExpireChangeSets(ctx, time.Now().Unix()); err != nil {
		return nil, err
	}
	rows, err := s.Store.ListChangeSets(ctx, db.ListChangeSetsParams{AllSites: flag(p.AllSites()), UserID: p.User.ID, State: in.Params.State})
	if err != nil {
		return nil, err
	}
	out := apigen.ListChangeSets200JSONResponse{}
	for _, r := range rows {
		c, err := s.changeOut(r.ChangeSet, r.Agent, r.JobState, r.JobError)
		if err != nil {
			return nil, err
		}
		hideDiff(ctx, &c)
		out = append(out, c)
	}
	return out, nil
}

func (s *Server) GetChangeSet(ctx context.Context, in apigen.GetChangeSetRequestObject) (apigen.GetChangeSetResponseObject, error) {
	row, err := s.visibleChange(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	out, err := s.changeOut(row.ChangeSet, row.Agent, row.JobState, row.JobError)
	hideDiff(ctx, &out)
	return apigen.GetChangeSet200JSONResponse(out), err
}

// requester rebuilds who asked for a change, with the rights and policy of this moment.
func (s *Server) requester(ctx context.Context, cs db.ChangeSet) (toolCaller, error) {
	user, err := s.Auth.PrincipalFor(ctx, cs.UserID)
	if err != nil {
		return toolCaller{}, problem(http.StatusConflict, "conflict", "The account behind this request can't be used any more.")
	}
	session := fmt.Sprintf("change-%d", cs.ID)
	if cs.AgentID == nil {
		return toolCaller{who: user, policy: policy.Assistant, session: session, base: from(ctx)}, nil
	}
	agent, err := s.Store.GetAgent(ctx, *cs.AgentID)
	if err != nil {
		return toolCaller{}, notFoundOr(err)
	}
	if agent.Paused != 0 || agentsPaused(ctx, s.Store) || agent.OwnerID != cs.UserID {
		return toolCaller{}, problem(http.StatusConflict, "agent_paused", "This agent is paused. Resume it first.")
	}
	user.Token = &db.ApiToken{UserID: user.User.ID, AgentID: &agent.ID, Name: agent.Name}
	return s.agentCaller(ctx, agent, user, session, from(ctx))
}

func (s *Server) DecideChangeSet(ctx context.Context, in apigen.DecideChangeSetRequestObject) (apigen.DecideChangeSetResponseObject, error) {
	p, err := browser(ctx) // a token may be in the hands of a program
	if err != nil {
		return nil, err
	}
	row, err := s.visibleChange(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	if err := checkLength("comment", in.Body.Comment, maxComment); err != nil {
		return nil, err
	}
	if err := s.sameAsShown(row.ChangeSet, in.Body.Digest); err != nil {
		return nil, err
	}
	cs, comment := row.ChangeSet, strings.TrimSpace(redact.Clean(in.Body.Comment))
	from(ctx).siteID = cs.SiteID
	note(ctx, "tool", cs.Tool)
	note(ctx, "approve", in.Body.Approve)
	repeat := in.Body.Approve && deref(in.Body.Similar)
	var grant agentGrant
	if repeat {
		if grant, err = s.newGrant(ctx, p, cs); err != nil {
			return nil, err
		}
		note(ctx, "similar", true)
	}
	if in.Body.Approve {
		err = s.approve(ctx, p, cs, deref(in.Body.Confirm), comment)
		if err == nil && repeat {
			err = s.storeGrant(ctx, grant)
		}
	} else {
		var n int64
		n, err = s.Store.RejectChangeSet(ctx, db.RejectChangeSetParams{DecidedBy: &p.User.ID, Comment: comment, ID: cs.ID})
		if err == nil && n == 0 {
			err = problem(http.StatusConflict, "conflict", "This proposal was already decided.")
		}
		s.publishChange(ctx, cs.ID, cs.SiteID)
	}
	if err != nil {
		return nil, err
	}
	s.clearChangeAlert(ctx, cs.UserID)
	if row, err = s.Store.GetChangeSet(ctx, cs.ID); err != nil {
		return nil, err
	}
	out, err := s.changeOut(row.ChangeSet, row.Agent, row.JobState, row.JobError)
	return apigen.DecideChangeSet200JSONResponse(out), err
}

func (s *Server) approve(ctx context.Context, p *auth.Principal, cs db.ChangeSet, confirm, comment string) error {
	if cs.State != "pending" || cs.ExpiresAt <= time.Now().Unix() { // apply checks again, in one step with claiming it
		return problem(http.StatusConflict, "conflict", "This proposal has expired or was already decided.")
	}
	t, args, err := s.storedCall(cs)
	if err != nil {
		return err
	}
	confirmed := s.mayAct(ctx, p.Session)
	if err := s.mayUse(ctx, p, t, args); err != nil { // before the proposal is used up
		return err
	}
	if t.tier() == policy.Destructive {
		if !confirmed {
			return errReauth
		}
		if want := s.confirmWord(ctx, cs); confirm != want {
			return badInput("confirm", "Type %s to confirm.", want)
		}
	}
	c, err := s.requester(ctx, cs)
	if err != nil {
		return err
	}
	if c.policy.Decide(t.Name, t.tierFor(args), time.Now()) == policy.Deny {
		return problem(http.StatusConflict, "policy", "The policy of this agent doesn't allow this any more.")
	}
	c.who = c.who.Within(p) // nobody can approve more than they may do themselves
	change, err := s.unchanged(ctx, c, t, args, cs.Base)
	if err != nil {
		return err
	}
	if change.asksForPerson() && !confirmed {
		return errReauth
	}
	return s.apply(context.WithValue(ctx, approverKey{}, confirmed), cs, c, p, comment)
}

func (s *Server) confirmWord(ctx context.Context, cs db.ChangeSet) string {
	if cs.SiteID != nil {
		if site, err := s.Store.GetSite(ctx, *cs.SiteID); err == nil {
			return site.Name
		}
	}
	return cs.Tool
}

func (s *Server) UndoChangeSet(ctx context.Context, in apigen.UndoChangeSetRequestObject) (apigen.UndoChangeSetResponseObject, error) {
	p, err := browser(ctx)
	if err != nil {
		return nil, err
	}
	row, err := s.visibleChange(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	cs := row.ChangeSet
	step := fromJSON[undoStep](cs.Undo)
	t, ok := findTool(step.Tool)
	if cs.State != "applied" || !ok {
		return nil, problem(http.StatusConflict, "conflict", "This change can't be undone.")
	}
	args, err := decodeArgs(step.Args)
	if err != nil {
		return nil, err
	}
	if err := s.mayUse(ctx, p, t, args); err != nil {
		return nil, err
	}
	c := toolCaller{who: p, base: from(ctx)}
	run := ctx
	if step.After != "" {
		change, err := s.findTarget(ctx, c, t, args) // first, so that a later change shows as one
		if err != nil {
			return nil, err
		}
		run = withBase(ctx, change.base())
		if now, err := s.siteConfig(ctx, c, args); err != nil {
			return nil, err
		} else if toJSON(now) != step.After {
			return nil, problem(http.StatusConflict, "changed_since", "The site was changed again since then. Edit its settings instead.")
		}
	}
	if n, err := s.Store.MoveChangeSet(ctx, db.MoveChangeSetParams{Next: "undone", ID: cs.ID, Current: "applied"}); err != nil || n == 0 {
		return nil, errors.Join(err, problem(http.StatusConflict, "conflict", "This change was already undone."))
	}
	ctx = context.WithoutCancel(ctx)
	body, err := s.runTool(context.WithoutCancel(run), p, c.base, t, args, map[string]any{"undo_change_set": cs.ID})
	job := jobOf(body)
	if err == nil && job == nil {
		err = errors.New("undo started no job")
	}
	if err != nil {
		_, back := s.Store.MoveChangeSet(ctx, db.MoveChangeSetParams{Next: "applied", ID: cs.ID, Current: "undone"})
		return nil, errors.Join(err, back)
	}
	s.publishChange(ctx, cs.ID, cs.SiteID)
	return apigen.UndoChangeSet202JSONResponse{JobID: *job}, nil
}
