package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/history"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/policy"
	"bulwarkcp/internal/siteconf"
	"bulwarkcp/internal/store/db"
)

// revisionRights: whoever may see or change the settings themselves may do the same with their history.
var revisionRights = map[string]struct{ read, change string }{
	history.Site:     {"GetSite", "UpdateSite"},
	history.Cron:     {"ListCron", "UpdateCron"},
	history.Firewall: {"GetFirewall", "CreateFirewallRule"},
	history.Stack:    {"GetStack", "UpdateStack"},
	history.Settings: {"GetSettings", "UpdateSettings"},
}

var errUndoChanged = &Problem{Status: http.StatusConflict, Code: "changed_since", Message: "Somebody has changed this again since then. Change the settings themselves instead."}

var errAlreadyUndone = cannotUndo("This change was already undone.")

func cannotUndo(format string, args ...any) error {
	return problem(http.StatusConflict, "conflict", format, args...)
}

// byModel is true when an AI asks, also on behalf of a person.
func byModel(ctx context.Context) bool {
	return who(ctx).ActorType() == "agent" || from(ctx).detail["via"] == "assistant"
}

// readableKinds shows a model only what its other tools show it: never the settings of the panel.
func readableKinds(ctx context.Context) []string {
	kinds := []string{}
	for kind, op := range revisionRights {
		if kind == history.Cron && !who(ctx).Role().Has(auth.RoleDeveloper) { // see cronWithStatus
			continue
		}
		if permissions[op.read].openTo(who(ctx)) && (!byModel(ctx) || modelReads(ctx, op.read)) {
			kinds = append(kinds, kind)
		}
	}
	slices.Sort(kinds)
	return kinds
}

type policyKey struct{}

// withPolicy says what the model behind a tool call may do.
func withPolicy(ctx context.Context, p policy.Policy) context.Context {
	return context.WithValue(ctx, policyKey{}, p)
}

// modelReads reports whether the policy lets a model read the settings themselves without asking. Without a policy it may read nothing.
func modelReads(ctx context.Context, op string) bool {
	p, ok := ctx.Value(policyKey{}).(policy.Policy)
	i := slices.IndexFunc(toolSpecs, func(t toolSpec) bool { return t.Op == op })
	if !ok || i < 0 {
		return false
	}
	t, ok := findTool(toolSpecs[i].Name)
	return ok && p.Decide(t.Name, t.tier(), time.Now()) == policy.Run
}

// shownFields leaves out what no tool shows to a model: the blocked countries and networks.
func shownFields(ctx context.Context, kind string, fields []string) []string {
	if kind != history.Firewall || !byModel(ctx) {
		return fields
	}
	return slices.DeleteFunc(slices.Clone(fields), func(f string) bool { return f != "rules" })
}

// revisions lists only what the caller may see.
func (s *Server) revisions(ctx context.Context, p db.ListRevisionsParams) ([]db.ListRevisionsRow, error) {
	sites := []int64{}
	if !who(ctx).AllSites() {
		all, err := s.Store.ListSiteIDs(ctx)
		if err != nil {
			return nil, err
		}
		sites = slices.DeleteFunc(all, func(id int64) bool { return !who(ctx).CanSite(id) })
	}
	p.Kinds, p.AllSites, p.SiteIds, p.RulesOnly = toJSON(readableKinds(ctx)), flag(who(ctx).AllSites()), toJSON(sites), flag(byModel(ctx))
	return s.Store.ListRevisions(ctx, p)
}

func (s *Server) ListRevisions(ctx context.Context, in apigen.ListRevisionsRequestObject) (apigen.ListRevisionsResponseObject, error) {
	q := in.Params
	if q.Kind != nil && !slices.Contains(readableKinds(ctx), string(*q.Kind)) {
		return nil, errDenied
	}
	if q.SiteID != nil && !who(ctx).CanSite(*q.SiteID) {
		return nil, errNotFound
	}
	rows, err := s.revisions(ctx, db.ListRevisionsParams{Before: q.Before, Kind: q.Kind, ObjectID: q.ObjectID, SiteID: q.SiteID})
	return apigen.ListRevisions200JSONResponse(mapAll(rows, func(r db.ListRevisionsRow) apigen.Revision { return revisionOut(ctx, r) })), err
}

func revisionOut(ctx context.Context, r db.ListRevisionsRow) apigen.Revision {
	out := apigen.Revision{
		ID: r.ID, At: r.At, Actor: r.Actor, Kind: apigen.RevisionKind(r.Kind), ObjectID: r.ObjectID, Name: r.Name, SiteID: r.SiteID,
		Fields: append([]string{}, shownFields(ctx, r.Kind, fromJSON[history.Head](r.Head).Fields)...), Undoable: undoProblem(who(ctx), r) == nil, Undone: r.UndoneBy != 0,
	}
	if r.Created {
		out.Created = new(true)
	}
	if r.Deleted {
		out.Deleted = new(true)
	}
	return out
}

// undoProblem says why a person can't go back, as far as it shows without the settings of today.
func undoProblem(p *auth.Principal, r db.ListRevisionsRow) error {
	head := fromJSON[history.Head](r.Head)
	switch {
	case p.Session == nil || !permissions[revisionRights[r.Kind].change].openTo(p):
		return errDenied
	case r.UndoneBy != 0:
		return errAlreadyUndone
	case r.Created:
		return cannotUndo("This is how it began. Delete it if you don't need it any more.")
	case r.SiteLive == 0:
		return cannotUndo("The site is in the trash. Restore it first.")
	case r.Deleted && r.Kind != history.Cron:
		return cannotUndo("Something that was deleted can't be brought back here.")
	case !r.Deleted && r.SameObject == 0:
		return cannotUndo("%s doesn't exist any more.", r.Name)
	case head.Lost:
		return cannotUndo("A password or variable had another value before, which the history never keeps. Change the settings themselves instead.")
	case head.Large:
		return cannotUndo("The earlier value was too large to be kept in the history. Change the settings themselves instead.")
	case r.Kind == history.Stack && slices.ContainsFunc(head.Fields, func(f string) bool { return f == "recipe" || strings.HasPrefix(f, "modules.") }):
		return cannotUndo("A stack can't go back to being an app, or to what a module had set before.")
	}
	return nil
}

// revision is a change with everything that is needed to show it or to go back.
type revision struct {
	db.ListRevisionsRow
	before, after *history.State // nil if it didn't exist
	now           *history.State // nil if it doesn't exist any more
	compared      history.State  // now in the form of after
	base          []byte         // see withBase
}

func (r revision) fields() []string {
	switch {
	case r.before == nil:
		return r.after.Paths()
	case r.after == nil:
		return r.before.Paths()
	}
	return fromJSON[history.Head](r.Head).Fields
}

func (r revision) changedSince(field string) bool {
	return r.now != nil && r.after != nil && !r.compared.Same(field, *r.after)
}

func (s *Server) loadRevision(ctx context.Context, id int64) (r revision, err error) {
	rows, err := s.revisions(ctx, db.ListRevisionsParams{ID: id})
	if err != nil {
		return r, err
	}
	if len(rows) == 0 {
		return r, errNotFound
	}
	row, err := s.Store.GetRevision(ctx, id)
	if err != nil {
		return r, notFoundOr(err)
	}
	r.ListRevisionsRow = rows[0]
	if r.before, r.after, err = history.Open(s.Box, row); err != nil {
		return r, err
	}
	if r.before == nil && r.after == nil {
		return r, fmt.Errorf("revision %d has no settings", id)
	}
	if r.SameObject != 0 && !r.Deleted {
		var now history.State
		if now, r.base, err = s.settingsNow(ctx, r); err != nil {
			return r, err
		}
		if r.compared, err = now.Like(s.Box, *r.after); err != nil {
			return r, err
		}
		r.now = &now
	}
	return r, nil
}

// settingsNow returns the settings of today, and what withBase needs to notice a change from here on.
func (s *Server) settingsNow(ctx context.Context, r revision) (now history.State, base []byte, err error) {
	switch r.Kind {
	case history.Site:
		site, err := s.site(ctx, r.ObjectID, true)
		if err != nil {
			return now, nil, err
		}
		now, err = jobs.SiteSettings(site)
		return now, target{state: site.Config}.base(), err
	case history.Cron:
		row, err := s.Store.GetCronJob(ctx, db.GetCronJobParams{ID: r.ObjectID, SiteID: deref(r.SiteID)})
		if err != nil {
			return now, nil, notFoundOr(err)
		}
		now, err = history.Of(jobs.CronInput(row))
		return now, target{state: row}.base(), err
	case history.Stack:
		row, err := s.stack(ctx, s.Store.Queries, r.ObjectID)
		if err != nil {
			return now, nil, err
		}
		now, err = jobs.StackSettings(s.Box, row)
		return now, target{state: stackState(row)}.base(), err
	case history.Settings:
		settings, err := s.settings(ctx)
		if err != nil {
			return now, nil, err
		}
		now, err = history.Of(settings)
		return now, target{state: settings}.base(), err
	case history.Firewall:
		now, err = jobs.FirewallSettings(ctx, s.Store.Queries)
		return now, nil, err
	}
	return now, nil, fmt.Errorf("unknown kind of revision %q", r.Kind)
}

func (s *Server) GetRevision(ctx context.Context, in apigen.GetRevisionRequestObject) (apigen.GetRevisionResponseObject, error) {
	r, err := s.loadRevision(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	out := apigen.GetRevision200JSONResponse{Revision: revisionOut(ctx, r.ListRevisionsRow)}
	fields := shownFields(ctx, r.Kind, r.fields())
	out.Changes = slices.Grow(out.Changes, len(fields)) // never null
	for _, field := range fields {
		before, after, later, err := r.texts(field)
		if err != nil {
			return nil, err
		}
		if len(before)+len(after) == 0 && later == nil && (r.before == nil || r.after == nil) {
			continue // an empty setting of something new
		}
		if r.Kind == history.Site && !seesArguments(ctx) && slices.Contains([]string{"command", "snippet", "workers"}, strings.SplitN(field, ".", 2)[0]) {
			before, after, later = "…", "…", nil // see withoutArguments
		}
		out.Changes = append(out.Changes, struct {
			After  string  `json:"after"`
			Before string  `json:"before"`
			Field  string  `json:"field"`
			Later  *string `json:"later,omitempty"`
		}{Field: field, Before: before, After: after, Later: later})
		out.Revision.Undoable = out.Revision.Undoable && later == nil
	}
	return out, nil
}

func (r revision) texts(field string) (before, after string, later *string, err error) {
	show := func(s *history.State) string {
		if s == nil {
			return ""
		}
		text, failed := s.Text(field)
		err = errors.Join(err, failed)
		return text
	}
	before, after = show(r.before), show(r.after)
	if r.changedSince(field) {
		later = new(show(r.now))
	}
	return before, after, later, err
}

func (s *Server) UndoRevision(ctx context.Context, in apigen.UndoRevisionRequestObject) (apigen.UndoRevisionResponseObject, error) {
	r, err := s.loadRevision(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	from(ctx).siteID = r.SiteID
	note(ctx, "kind", r.Kind)
	note(ctx, "name", r.Name)
	note(ctx, "fields", fromJSON[history.Head](r.Head).Fields)
	if err := undoProblem(who(ctx), r.ListRevisionsRow); err != nil {
		return nil, err
	}
	if slices.ContainsFunc(r.fields(), r.changedSince) {
		return nil, errUndoChanged
	}
	job, err := s.undo(withBase(history.Undo(ctx, r.ID), r.base), r)
	if errors.Is(err, errChangedSince) { // between the look above and the change
		err = errUndoChanged
	}
	if errors.Is(err, history.ErrUndone) { // by somebody else at the same time
		err = errAlreadyUndone
	}
	return apigen.UndoRevision200JSONResponse{JobID: job}, err
}

// undo makes an ordinary change with the old values, so every check of the handlers applies.
func (s *Server) undo(ctx context.Context, r revision) (job *int64, err error) {
	if r.after == nil {
		return s.undoCronDeletion(ctx, r)
	}
	next := r.now.With(r.fields(), *r.before)
	var done any
	switch r.Kind {
	case history.Site:
		done, err = s.undoSite(ctx, r, next)
	case history.Cron:
		var c apigen.CronInput
		if err := next.Into(&c); err != nil {
			return nil, err
		}
		done, err = s.UpdateCron(ctx, apigen.UpdateCronRequestObject{SiteID: deref(r.SiteID), ID: r.ObjectID, Body: &c})
	case history.Stack:
		done, err = s.undoStack(ctx, r, next)
	case history.Settings:
		var settings apigen.PanelSettings
		if err := next.Into(&settings); err != nil {
			return nil, err
		}
		done, err = s.UpdateSettings(ctx, apigen.UpdateSettingsRequestObject{Body: &settings})
	case history.Firewall:
		return s.undoFirewall(ctx, r, next)
	default:
		err = fmt.Errorf("unknown kind of revision %q", r.Kind)
	}
	if err != nil {
		return nil, err
	}
	return jobOf([]byte(toJSON(done))), nil
}

func (s *Server) undoCronDeletion(ctx context.Context, r revision) (*int64, error) {
	var c apigen.CronInput
	if err := r.before.Into(&c); err != nil {
		return nil, err
	}
	done, err := s.CreateCron(ctx, apigen.CreateCronRequestObject{SiteID: deref(r.SiteID), Body: &c})
	if err != nil {
		return nil, err
	}
	return jobOf([]byte(toJSON(done))), nil
}

func (s *Server) undoSite(ctx context.Context, r revision, next history.State) (any, error) {
	c := siteconf.Default()
	if err := next.Into(&c); err != nil {
		return nil, err
	}
	return s.UpdateSite(ctx, apigen.UpdateSiteRequestObject{SiteID: r.ObjectID, Body: &apigen.SitePatch{Config: c}})
}

// undoStack fills in the form of a stack. Passwords and variables that it leaves empty stay as they are.
func (s *Server) undoStack(ctx context.Context, r revision, next history.State) (any, error) {
	in := apigen.StackInput{Name: r.Name}
	if err := next.Into(&in); err != nil {
		return nil, err
	}
	fields := r.fields()
	if !slices.Contains(fields, "compose") {
		in.Compose = nil
	}
	if slices.ContainsFunc(fields, func(f string) bool { return strings.HasPrefix(f, "env.") }) { // only new ones, see undoProblem
		env := []apigen.EnvInput{}
		for _, path := range next.Paths() {
			if name, ok := strings.CutPrefix(path, "env."); ok {
				env = append(env, apigen.EnvInput{Name: name})
			}
		}
		in.Env = &env
	}
	return s.UpdateStack(ctx, apigen.UpdateStackRequestObject{ID: r.ObjectID, Body: &in})
}

func (s *Server) undoFirewall(ctx context.Context, r revision, next history.State) (*int64, error) {
	if !slices.Contains(r.fields(), "rules") {
		var in apigen.BlocksInput
		if err := next.Into(&in); err != nil {
			return nil, err
		}
		return s.undoBlocks(ctx, r, in)
	}
	var wanted struct {
		Rules []apigen.FirewallRuleInput `json:"rules"`
	}
	if err := next.Into(&wanted); err != nil {
		return nil, err
	}
	err := s.changeRules(ctx, func(q *db.Queries) error {
		now, err := jobs.FirewallSettings(ctx, q)
		if err != nil {
			return err
		}
		if now, err = now.Like(s.Box, *r.after); err != nil {
			return err
		}
		if !now.Same("rules", *r.after) {
			return errUndoChanged
		}
		return replaceRules(ctx, q, wanted.Rules)
	})
	if err != nil {
		return nil, err
	}
	return nil, s.firewallChanged(ctx)
}

// undoBlocks leaves the last look to the job, which compares with the settings that in was made from: another change may wait before it.
func (s *Server) undoBlocks(ctx context.Context, r revision, in apigen.BlocksInput) (*int64, error) {
	b, err := cleanBlocks(in)
	if err != nil {
		return nil, err
	}
	var now jobs.Blocks
	if err := r.now.Into(&now); err != nil {
		return nil, err
	}
	ref, err := s.enqueue(ctx, jobs.UndoBlocksSpec(b, now, callerAddress(from(ctx).client.IP), r.ID))
	return &ref.JobID, err
}

// replaceRules leaves those alone that are the same, and the ones of stacks.
func replaceRules(ctx context.Context, q *db.Queries, wanted []apigen.FirewallRuleInput) error {
	rows, err := q.ListFirewallRules(ctx)
	if err != nil {
		return err
	}
	for _, row := range rows {
		if row.FirewallRule.StackID != nil {
			continue
		}
		have := toJSON(jobs.RuleInput(row.FirewallRule))
		if i := slices.IndexFunc(wanted, func(w apigen.FirewallRuleInput) bool { return toJSON(w) == have }); i >= 0 {
			wanted = slices.Delete(wanted, i, i+1)
			continue
		}
		if err := q.DeleteFirewallRule(ctx, row.FirewallRule.ID); err != nil {
			return err
		}
	}
	for _, in := range wanted {
		rule, err := cleanRule(in)
		if err != nil {
			return err
		}
		if _, err := addRule(ctx, q, rule); err != nil {
			return err
		}
	}
	return nil
}
