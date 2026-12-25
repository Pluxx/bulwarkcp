package policy

import (
	"testing"
	"time"
)

const sample = `
sites: [shop]
allow:
  observe: "*"
  reversible: [restart_site, run_*]
  change: {tools: [deploy_site], approval: none}
  destructive: "*"
deny: [run_cron]
expires: 2027-03-31
`

func TestDecide(t *testing.T) {
	p, err := Parse(sample)
	if err != nil {
		t.Fatal(err)
	}
	empty, err := Parse("")
	if err != nil {
		t.Fatal(err)
	}
	asking, err := Parse("allow: {change: {tools: [deploy_site]}}")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		name   string
		policy Policy
		tool   string
		tier   Tier
		at     time.Time
		want   Verdict
	}{
		{"empty policy", empty, "list_sites", Observe, now, Deny},
		{"empty policy, change", empty, "deploy_site", Change, now, Deny},
		{"observe", p, "list_sites", Observe, now, Run},
		{"reversible", p, "restart_site", Reversible, now, Run},
		{"pattern", p, "run_backup", Reversible, now, Run},
		{"denied beats allowed", p, "run_cron", Reversible, now, Deny},
		{"not listed", p, "scan_site", Reversible, now, Deny},
		{"change the owner allowed", p, "deploy_site", Change, now, Run},
		{"other change", p, "create_cron", Change, now, Deny},
		{"destructive always asks", p, "drop_database", Destructive, now, Ask},
		{"change asks by default", asking, "deploy_site", Change, now, Ask},
		{"unknown tier", p, "x", "other", now, Deny},
		{"expired", p, "list_sites", Observe, now.AddDate(1, 0, 0), Deny},
		{"assistant looks", Assistant, "list_sites", Observe, now, Run},
		{"assistant asks", Assistant, "restart_site", Reversible, now, Ask},
	} {
		if got := c.policy.Decide(c.tool, c.tier, c.at); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestParseRefuses(t *testing.T) {
	for _, text := range []string{
		"owner: me", "allow: {destructive: {tools: \"*\", approval: none}}", "allow: {root: \"*\"}", "allow: {observe: all}", "allow: {observe: {tools: \"*\", approval: required}}", "allow: {change: {tools: [x], approval: maybe}}", "allow: {change: {tool: [x]}}",
		"allow: {change: {tools: {a: b}}}", "budget: {calls_per_minute: 100000}", "token_minutes: 100000", "allow: {observe: [\"[\"]}", "sites: {a: b}",
	} {
		if _, err := Parse(text); err == nil {
			t.Errorf("%s was accepted", text)
		}
	}
}

func TestWithoutSite(t *testing.T) {
	for text, want := range map[string]string{
		"{sites: [shop, blog], files: true}":            "{sites: [blog], files: true}\n",
		"# mine\nsites:\n    - shop # old\nfiles: true": "# mine\nsites: []\nfiles: true\n",
		`{sites: ["*", "shop"]}`:                        "{sites: [\"*\"]}\n",
		"{sites: [shopping]}":                           "{sites: [shopping]}",
		"":                                              "",
	} {
		if got, err := WithoutSite(text, "shop"); err != nil || got != want {
			t.Errorf("%q: %q, %v", text, got, err)
		}
	}
	if text, err := WithoutSite("{deny: &x [shop], sites: *x}", "shop"); err == nil {
		t.Errorf("a list behind an alias: %q", text)
	}
}

func TestHash(t *testing.T) {
	base := Proposal{AgentID: 1, UserID: 2, Tool: "deploy_site", Tier: Change, Input: []byte(`{"site_id":1}`)}
	seen := map[string]bool{string(base.Hash()): true}
	for _, change := range []func(*Proposal){
		func(p *Proposal) { p.AgentID = 3 }, func(p *Proposal) { p.UserID = 3 }, func(p *Proposal) { p.Tool = "deploy_sit" },
		func(p *Proposal) { p.Tier = Observe }, func(p *Proposal) { p.Input = []byte(`{"site_id":2}`) },
	} {
		p := base
		change(&p)
		if seen[string(p.Hash())] {
			t.Errorf("same hash for %+v", p)
		}
		seen[string(p.Hash())] = true
	}
}
