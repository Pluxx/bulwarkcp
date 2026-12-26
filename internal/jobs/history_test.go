package jobs

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/history"
	"bulwarkcp/internal/store/db"
)

// Whoever writes these tables elsewhere leaves a gap in the history.
func TestSettingsAreOnlyStoredWithTheirHistory(t *testing.T) {
	writes := regexp.MustCompile(`(?:\bq|Store|Queries|\bst)\.(?:SetSiteConfig|CreateSite|MoveSiteToTrash|TakeSiteFromTrash|CreateCronJob|UpdateCronJob|DeleteCronJob|` +
		`CreateStack|SetStackSpec|DeleteStack|CreateFirewallRule|UpdateFirewallRule|DeleteFirewallRule)\(`)
	allowed := []string{
		"jobs/history.go", "api/firewall.go", "api/revisions.go", "jobs/ssh_move.go", // the rules go through ChangeFirewall there
		"jobs/panel_restore.go", // prepares the database of a panel that moves here
	}
	var files []string
	for _, pattern := range []string{"../*/*.go", "../../cmd/*/*.go"} {
		found, err := filepath.Glob(pattern)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, found...)
	}
	if len(files) < 100 {
		t.Fatalf("only %d files", len(files))
	}
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") || slices.ContainsFunc(allowed, func(name string) bool { return strings.HasSuffix(file, name) }) {
			continue
		}
		text, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if found := writes.FindString(string(text)); found != "" {
			t.Errorf("%s: %s…) leaves no trace in the history, use the functions of history.go", file, found)
		}
	}
}

// The columns of these are named one by one, so a new setting could be forgotten.
func TestHistoryKnowsEverySetting(t *testing.T) {
	for _, form := range []any{CronInput(db.CronJob{}), RuleInput(db.FirewallRule{})} {
		raw, err := json.Marshal(form)
		if err != nil {
			t.Fatal(err)
		}
		var fields map[string]any
		if err := json.Unmarshal(raw, &fields); err != nil {
			t.Fatal(err)
		}
		kind := reflect.TypeOf(form)
		for i := range kind.NumField() {
			name, _, _ := strings.Cut(kind.Field(i).Tag.Get("json"), ",")
			if fields[name] == nil {
				t.Errorf("%s: %s is missing", kind.Name(), name)
			}
		}
	}
}

func revisionsOf(t *testing.T, r *Run, kind string) []db.Revision {
	t.Helper()
	rows, err := r.Store.DB.QueryContext(t.Context(), "SELECT id FROM revisions WHERE kind = ? ORDER BY id", kind)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	var out []db.Revision
	for _, id := range ids {
		row, err := r.Store.GetRevision(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, row)
	}
	return out
}

func TestRefusedSiteChangeIsUndoneInTheHistory(t *testing.T) {
	r, agent := newRun(t)
	agent.reply["site.apply"] = func(map[string]any) (any, error) { return nil, errors.New("nginx refuses it") }
	site := newSite(t, r, "shop")
	next := strings.Replace(site.Config, "{", `{"maintenance":true,`, 1)
	ctx := history.By(t.Context(), "anna")
	err := r.Store.Tx(ctx, func(q *db.Queries) error { return StoreSiteConfig(ctx, q, r.Box, site.ID, next) })
	if err != nil {
		t.Fatal(err)
	}
	if err := applyOrRevert(ctx, r, SiteArgs{SiteID: site.ID, Previous: site.Config}); err == nil {
		t.Fatal("the agent took it")
	}
	rows := revisionsOf(t, r, history.Site)
	if len(rows) != 2 || rows[0].Actor != "anna" || rows[0].UndoneBy != rows[1].ID || rows[1].UndoneBy != 0 {
		t.Errorf("%+v", rows)
	}
}

func TestStackSecretsStayOutOfTheHistory(t *testing.T) {
	r, _ := newRun(t)
	seal := func(label string, v any) []byte {
		raw, err := r.Box.SealJSON(label, v)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	stack := db.Stack{Name: "game", Recipe: "gone-from-the-catalog", Limits: `{"memory_mb":512}`, Ports: `[{"port":1,"releasing":true},{"port":2}]`,
		Modules:   `{"mods":{"notes":"n","env":{"MODS":"hidden-mod"}}}`,
		EnvEnc:    seal(StackEnvLabel("game"), []map[string]string{{"name": "TOKEN", "value": "hidden-env"}, {"name": "MODS", "value": "hidden-mod"}}),
		FieldsEnc: seal(StackFieldsLabel("game"), map[string]string{"motd": "hidden-field"})}
	state, err := StackSettings(r.Box, stack)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(state)
	if err != nil || strings.Contains(string(raw), "hidden") {
		t.Fatalf("%s %v", raw, err)
	}
	if got := strings.Join(state.Paths(), " "); got != "env.TOKEN fields.motd limits.cpu_percent limits.memory_mb limits.tasks modules.mods.MODS ports recipe" {
		t.Error(got)
	}
	var form apigen.StackInput
	if err := state.Into(&form); err != nil || len(form.Ports) != 1 || form.Limits.MemoryMb != 512 {
		t.Errorf("%+v %v", form, err)
	}
}

func TestBlocksGoBackOnlyFromWhatTheyWere(t *testing.T) {
	r, agent := newRun(t)
	agent.reply["firewall.block"] = func(map[string]any) (any, error) { return map[string]any{"ranges": 3}, nil }
	first, second := Blocks{Countries: []string{"AA"}}, Blocks{Countries: []string{"BB"}}
	for _, b := range []Blocks{first, second, second} { // the last one as the weekly refresh does it
		if err := applyBlocks(t.Context(), r, blocksArgs{Blocks: b}); err != nil {
			t.Fatal(err)
		}
	}
	rows := revisionsOf(t, r, history.Firewall)
	if len(rows) != 2 {
		t.Fatalf("%d changes", len(rows))
	}
	if err := applyBlocks(t.Context(), r, UndoBlocksSpec(first, first, "", rows[1].ID).Args.(blocksArgs)); err == nil {
		t.Error("a change that came in between is lost")
	}
	if err := applyBlocks(t.Context(), r, UndoBlocksSpec(first, second, "", rows[1].ID).Args.(blocksArgs)); err != nil {
		t.Fatal(err)
	}
	if rows = revisionsOf(t, r, history.Firewall); len(rows) != 3 || rows[1].UndoneBy != rows[2].ID {
		t.Errorf("%+v", rows)
	}
	calls := len(agent.inputs("firewall.block", "web"))
	if err := applyBlocks(t.Context(), r, UndoBlocksSpec(second, first, "", rows[1].ID).Args.(blocksArgs)); err == nil || len(agent.inputs("firewall.block", "web")) != calls {
		t.Errorf("undone twice: %v", err)
	}
}
