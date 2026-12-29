package jobs

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/history"
	"bulwarkcp/internal/languages"
	"bulwarkcp/internal/recipes"
	"bulwarkcp/internal/secrets"
	"bulwarkcp/internal/siteconf"
	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
	catalogfiles "bulwarkcp/recipes"
)

// Everything that stores settings with a history goes through here, in a transaction. A test looks for others.

// SiteSettings are the settings of a site as the history knows them.
func SiteSettings(site db.Site) (history.State, error) {
	c, err := siteconf.Parse(site)
	if err != nil {
		return history.State{}, fmt.Errorf("settings of the site %s: %w", site.Name, err)
	}
	c.BasicAuthUsers = nil // only shown there
	return history.Of(c)
}

func recordSite(ctx context.Context, q *db.Queries, box *secrets.Box, site db.Site, before, after *history.State) error {
	return history.Record(ctx, q, box, history.Change{Kind: history.Site, ObjectID: site.ID, Name: site.Name, SiteID: &site.ID, Before: before, After: after})
}

// AddSite returns the error of a name in use as it is.
func AddSite(ctx context.Context, q *db.Queries, box *secrets.Box, p db.CreateSiteParams) (db.Site, error) {
	site, err := q.CreateSite(ctx, p)
	if err != nil {
		return site, err
	}
	now, err := SiteSettings(site)
	if err != nil {
		return site, err
	}
	return site, recordSite(ctx, q, box, site, nil, &now)
}

// StoreSiteConfig changes the settings of a site.
func StoreSiteConfig(ctx context.Context, q *db.Queries, box *secrets.Box, id int64, config string) error {
	site, err := q.GetSite(ctx, id)
	if err != nil {
		return err
	}
	before, err := SiteSettings(site)
	if err != nil {
		return err
	}
	site.Config = config
	after, err := SiteSettings(site)
	if err != nil {
		return err
	}
	if err := q.SetSiteConfig(ctx, db.SetSiteConfigParams{Config: config, ID: id}); err != nil {
		return err
	}
	return recordSite(ctx, q, box, site, &before, &after)
}

func siteToTrash(ctx context.Context, q *db.Queries, box *secrets.Box, site db.Site, p db.MoveSiteToTrashParams) error {
	if err := q.MoveSiteToTrash(ctx, p); err != nil {
		return err
	}
	before, err := SiteSettings(site)
	if err != nil {
		return err
	}
	return recordSite(ctx, q, box, site, &before, nil)
}

func siteFromTrash(ctx context.Context, q *db.Queries, box *secrets.Box, id int64) (db.Site, error) {
	site, err := q.TakeSiteFromTrash(ctx, id)
	if err != nil {
		return site, err
	}
	now, err := SiteSettings(site)
	if err != nil {
		return site, err
	}
	return site, recordSite(ctx, q, box, site, nil, &now)
}

// CronInput is a stored command in the form in which people enter it.
func CronInput(c db.CronJob) apigen.CronInput {
	in := apigen.CronInput{Name: c.Name, Schedule: c.Schedule, Command: []string{}, TimeoutS: int(c.TimeoutS), Enabled: c.Enabled != 0,
		CatchUp: new(c.CatchUp != 0), OnceAt: &c.OnceAt, Alert: new(c.Alert != 0)}
	_ = json.Unmarshal([]byte(c.Command), &in.Command)
	return in
}

func recordCron(ctx context.Context, q *db.Queries, box *secrets.Box, before, after *db.CronJob) error {
	change := history.Change{Kind: history.Cron}
	for _, side := range []struct {
		row  *db.CronJob
		into **history.State
	}{{before, &change.Before}, {after, &change.After}} {
		if side.row == nil {
			continue
		}
		state, err := history.Of(CronInput(*side.row))
		if err != nil {
			return err
		}
		*side.into, change.ObjectID, change.Name, change.SiteID = &state, side.row.ID, side.row.Name, &side.row.SiteID
	}
	return history.Record(ctx, q, box, change)
}

func AddCron(ctx context.Context, q *db.Queries, box *secrets.Box, p db.CreateCronJobParams) (db.CronJob, error) {
	id, err := q.CreateCronJob(ctx, p)
	if err != nil {
		return db.CronJob{}, err
	}
	now, err := q.GetCronJob(ctx, db.GetCronJobParams{ID: id, SiteID: p.SiteID})
	if err != nil {
		return now, err
	}
	return now, recordCron(ctx, q, box, nil, &now)
}

func ChangeCron(ctx context.Context, q *db.Queries, box *secrets.Box, p db.UpdateCronJobParams) error {
	before, err := q.GetCronJob(ctx, db.GetCronJobParams{ID: p.ID, SiteID: p.SiteID})
	if err != nil {
		return err
	}
	if _, err := q.UpdateCronJob(ctx, p); err != nil {
		return err
	}
	after, err := q.GetCronJob(ctx, db.GetCronJobParams{ID: p.ID, SiteID: p.SiteID})
	if err != nil {
		return err
	}
	return recordCron(ctx, q, box, &before, &after)
}

func RemoveCron(ctx context.Context, q *db.Queries, box *secrets.Box, p db.DeleteCronJobParams) error {
	before, err := q.GetCronJob(ctx, db.GetCronJobParams(p))
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := q.DeleteCronJob(ctx, p); err != nil {
		return err
	}
	return recordCron(ctx, q, box, &before, nil)
}

type firewallSettings struct {
	Rules     []apigen.FirewallRuleInput `json:"rules"`
	Countries []string                   `json:"countries"`
	Networks  []string                   `json:"networks"`
	Allow     []string                   `json:"allow"`
	Web       bool                       `json:"web"`
}

// RuleInput is a stored rule in the form in which people enter it.
func RuleInput(r db.FirewallRule) apigen.FirewallRuleInput {
	in := apigen.FirewallRuleInput{Port: int(r.Port), PortEnd: int(r.PortEnd), Protocol: apigen.FirewallRuleInputProtocol(r.Protocol), Sources: []string{},
		RatePerMinute: int(r.RatePerMinute), Comment: r.Comment, Enabled: r.Enabled != 0}
	_ = json.Unmarshal([]byte(r.Sources), &in.Sources)
	return in
}

// FirewallSettings are the rules that people made, whatever their numbers, and what is blocked. Ports of stacks belong to their stack.
func FirewallSettings(ctx context.Context, q *db.Queries) (history.State, error) {
	rows, err := q.ListFirewallRules(ctx)
	if err != nil {
		return history.State{}, err
	}
	blocks, err := ActiveBlocks(ctx, &store.Store{Queries: q})
	if err != nil {
		return history.State{}, err
	}
	s := firewallSettings{Rules: []apigen.FirewallRuleInput{}, Countries: blocks.Countries, Networks: blocks.Networks, Allow: blocks.Allow, Web: blocks.Web}
	for _, row := range rows {
		if row.FirewallRule.StackID == nil {
			s.Rules = append(s.Rules, RuleInput(row.FirewallRule))
		}
	}
	slices.SortStableFunc(s.Rules, compareRules)
	return history.Of(s)
}

func compareRules(a, b apigen.FirewallRuleInput) int {
	if a.Port != b.Port {
		return a.Port - b.Port
	}
	first, _ := json.Marshal(a)
	second, _ := json.Marshal(b)
	return bytes.Compare(first, second)
}

// ChangeFirewall records what change does to the rules and blocks.
func ChangeFirewall(ctx context.Context, q *db.Queries, box *secrets.Box, change func() error) error {
	before, err := FirewallSettings(ctx, q)
	if err != nil {
		return err
	}
	if err := change(); err != nil {
		return err
	}
	after, err := FirewallSettings(ctx, q)
	if err != nil {
		return err
	}
	return history.Record(ctx, q, box, history.Change{Kind: history.Firewall, Name: "Firewall", Before: &before, After: &after})
}

// RecordSettings takes the settings of the panel in the form of the API. What after leaves out has not changed.
func RecordSettings(ctx context.Context, q *db.Queries, box *secrets.Box, before, after any) error {
	was, err := history.Of(before)
	if err != nil {
		return err
	}
	is, err := history.Of(after)
	if err != nil {
		return err
	}
	is = was.With(is.Paths(), is)
	return history.Record(ctx, q, box, history.Change{Kind: history.Settings, Name: "Panel", Before: &was, After: &is})
}

// ChangeSetup records what change does to the settings that the setup on the command line asks for.
func ChangeSetup(ctx context.Context, q *db.Queries, box *secrets.Box, change func() error) error {
	before, err := setupSettings(ctx, q)
	if err != nil {
		return err
	}
	if err := change(); err != nil {
		return err
	}
	after, err := setupSettings(ctx, q)
	if err != nil {
		return err
	}
	return RecordSettings(ctx, q, box, before, after)
}

func setupSettings(ctx context.Context, q *db.Queries) (map[string]any, error) {
	st := &store.Store{Queries: q}
	optional, err1 := st.Setting(ctx, SettingOptional2FA)
	confirm, err2 := st.Setting(ctx, SettingConfirmActions)
	updates, err3 := st.Setting(ctx, SettingAutoUpdates)
	return map[string]any{
		"require_2fa": optional != "1", "confirm_actions": confirm != "0", "auto_security_updates": updates == "1", "languages": languages.Enabled(ctx, st),
	}, errors.Join(err1, err2, err3)
}

type stackSettings struct {
	Recipe  string            `json:"recipe,omitempty"`
	Compose string            `json:"compose,omitempty"` // a recipe writes its own
	Limits  ops.Limits        `json:"limits"`
	Ports   []StackPort       `json:"ports"`
	Fields  map[string]string `json:"fields,omitempty"`
}

// StackSettings are the settings of a stack without its passwords and variables. Of those it only tells whether they are still the same.
func StackSettings(box *secrets.Box, stack db.Stack) (history.State, error) {
	state, err := stackState(box, stack)
	if err != nil {
		return state, fmt.Errorf("settings of the stack %s: %w", stack.Name, err)
	}
	return state, nil
}

func stackState(box *secrets.Box, stack db.Stack) (state history.State, err error) {
	s := stackSettings{Recipe: stack.Recipe, Ports: StackPorts(stack.Ports), Fields: map[string]string{}}
	if stack.Recipe == "" {
		s.Compose = stack.Compose
	}
	if err := json.Unmarshal([]byte(stack.Limits), &s.Limits); err != nil {
		return state, fmt.Errorf("stored limits: %w", err)
	}
	recipe, _, err := recipes.Find(catalogfiles.Files, stack.Recipe)
	if err != nil {
		return state, err
	}
	hidden, err := stackSecrets(box, stack, recipe, s.Fields)
	if err != nil {
		return state, err
	}
	if state, err = history.Of(s); err != nil {
		return state, err
	}
	for path, value := range hidden {
		if err := state.AddSecret(box, path, value); err != nil {
			return state, err
		}
	}
	return state, nil
}

// stackSecrets returns the values that must not be kept, and puts those that may into fields. An app that the catalog doesn't know any
// more can't say what is a password, so all of it counts as one.
func stackSecrets(box *secrets.Box, stack db.Stack, recipe recipes.Recipe, fields map[string]string) (map[string]string, error) {
	var env []ops.Env
	values := map[string]string{}
	if err := errors.Join(box.OpenJSON(StackEnvLabel(stack.Name), stack.EnvEnc, &env), box.OpenJSON(StackFieldsLabel(stack.Name), stack.FieldsEnc, &values)); err != nil {
		return nil, err
	}
	modules, err := StackModules(stack.Modules)
	if err != nil {
		return nil, err
	}
	hidden := map[string]string{}
	for _, name := range slices.Sorted(maps.Keys(values)) {
		i := slices.IndexFunc(recipe.Fields, func(f recipes.Field) bool { return f.Name == name })
		if i < 0 || recipe.Fields[i].Type == "password" || recipe.Fields[i].Internal {
			hidden["fields."+name] = values[name]
			continue
		}
		fields[name] = values[name]
	}
	for _, e := range env {
		if _, own := recipe.Env[e.Name]; !own { // the others follow from the form
			hidden["env."+e.Name] = e.Value
		}
	}
	for module, set := range modules {
		for name, value := range set.Env {
			hidden["modules."+module+"."+name] = value
			delete(hidden, "env."+name)
		}
	}
	return hidden, nil
}

// recordStack leaves out apps in containers: they have a history of their own, their releases.
func recordStack(ctx context.Context, q *db.Queries, box *secrets.Box, before, after *db.Stack) error {
	if before != nil && before.Recipe == AppRecipe || after != nil && after.Recipe == AppRecipe {
		return nil
	}
	change := history.Change{Kind: history.Stack}
	for _, side := range []struct {
		row  *db.Stack
		into **history.State
	}{{before, &change.Before}, {after, &change.After}} {
		if side.row == nil {
			continue
		}
		state, err := StackSettings(box, *side.row)
		if err != nil {
			return err
		}
		*side.into, change.ObjectID, change.Name = &state, side.row.ID, side.row.Name
	}
	return history.Record(ctx, q, box, change)
}

// AddStack returns the error of a name in use as it is.
func AddStack(ctx context.Context, q *db.Queries, box *secrets.Box, p db.CreateStackParams) (db.Stack, error) {
	stack, err := q.CreateStack(ctx, p)
	if err != nil {
		return stack, err
	}
	return stack, recordStack(ctx, q, box, nil, &stack)
}

// StoreStack writes a version of a stack as a whole. Whoever changes a part of it starts from the row, so nothing gets lost on the way.
func StoreStack(ctx context.Context, q *db.Queries, box *secrets.Box, s db.Stack) error {
	before, err := q.GetStack(ctx, s.ID)
	if errors.Is(err, sql.ErrNoRows) { // deleted meanwhile
		return nil
	}
	if err != nil {
		return err
	}
	if s.Modules, err = withoutNewTicks(before.Modules, s.Modules); err != nil {
		return err
	}
	err = q.SetStackSpec(ctx, db.SetStackSpecParams{
		Recipe: s.Recipe, Compose: s.Compose, FieldsEnc: s.FieldsEnc, EnvEnc: s.EnvEnc, Limits: s.Limits, Ports: s.Ports, Modules: s.Modules,
		Background: backgroundOf(s.Modules), State: s.State, LastError: s.LastError, ID: s.ID,
	})
	if err == nil && before.Modules != s.Modules {
		err = forgetMemos(ctx, q, s)
	}
	if err != nil {
		return err
	}
	if sameSpec(before, s) { // only the state or reserved ports
		return nil
	}
	return recordStack(ctx, q, box, &before, &s)
}

func sameSpec(a, b db.Stack) bool {
	ports := func(s db.Stack) string {
		text, _ := encodePorts(StackPorts(s.Ports))
		return text
	}
	return a.Recipe == b.Recipe && a.Compose == b.Compose && bytes.Equal(a.FieldsEnc, b.FieldsEnc) && bytes.Equal(a.EnvEnc, b.EnvEnc) &&
		a.Limits == b.Limits && a.Modules == b.Modules && ports(a) == ports(b)
}

// storeStackAlone is StoreStack in a transaction of its own.
func storeStackAlone(ctx context.Context, d *Deps, s db.Stack) error {
	return d.Store.Tx(ctx, func(q *db.Queries) error { return StoreStack(ctx, q, d.Box, s) })
}

func removeStack(ctx context.Context, q *db.Queries, box *secrets.Box, stack db.Stack) error {
	if err := errors.Join(q.DeleteStack(ctx, stack.ID), q.ForgetSettings(ctx, memoKey(stack.ID, ""))); err != nil {
		return err
	}
	return recordStack(ctx, q, box, &stack, nil)
}
