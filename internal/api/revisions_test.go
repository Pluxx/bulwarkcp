package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/history"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/store/db"
)

// history returns the changes that a person sees, the newest first.
func (p *person) history(query string) []apigen.Revision {
	p.api.t.Helper()
	w := p.do("GET", "/revisions"+query, nil)
	var out []apigen.Revision
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != 200 {
		p.api.t.Fatalf("%s: %d %s", query, w.Code, w.Body)
	}
	return out
}

func (p *person) revision(id int64) apigen.RevisionDetail {
	p.api.t.Helper()
	w := p.do("GET", fmt.Sprintf("/revisions/%d", id), nil)
	var out apigen.RevisionDetail
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != 200 {
		p.api.t.Fatalf("%d: %d %s", id, w.Code, w.Body)
	}
	return out
}

func undoPath(id int64) string { return fmt.Sprintf("/revisions/%d/undo", id) }

func (p *person) changeSite(site db.Site, change func(c *apigen.SiteConfig)) {
	p.api.t.Helper()
	c := p.api.config(site.ID)
	change(&c)
	p.want(202, "", "PUT", fmt.Sprintf("/sites/%d", site.ID), map[string]any{"config": c})
}

func TestUndoSiteChange(t *testing.T) {
	a := newTestAPI(t)
	site := a.phpSite("shop", "8.4", "")
	dev := a.as(auth.RoleDeveloper, site.ID)
	dev.changeSite(site, func(c *apigen.SiteConfig) { c.Maintenance, c.Snippet = true, "# one" })
	dev.changeSite(site, func(c *apigen.SiteConfig) {})
	dev.changeSite(site, func(c *apigen.SiteConfig) { c.RateLimitRps = 7 })
	list := dev.history(fmt.Sprintf("?kind=site&site_id=%d", site.ID))
	if len(list) != 2 || strings.Join(list[1].Fields, " ") != "maintenance snippet" || !list[1].Undoable || list[1].Actor != "developer@example.com" {
		t.Fatalf("%+v", list)
	}
	first := list[1].ID
	if got := dev.revision(first).Changes; len(got) != 2 || got[0].Before != "false" || got[0].After != "true" || got[0].Later != nil {
		t.Errorf("%+v", got)
	}
	if got := dev.want(200, "", "POST", undoPath(first), nil); got["job_id"] == nil {
		t.Errorf("no job: %v", got)
	}
	if c := a.config(site.ID); c.Maintenance || c.Snippet != "" || c.RateLimitRps != 7 {
		t.Errorf("%+v", c)
	}
	list = dev.history("")
	if len(list) != 3 || !list[2].Undone || list[2].Undoable || list[0].Undone {
		t.Errorf("%+v", list)
	}
	dev.want(409, "conflict", "POST", undoPath(first), nil)

	dev.changeSite(site, func(c *apigen.SiteConfig) { c.Snippet = "# two" })
	if got := dev.revision(list[0].ID); got.Revision.Undoable || *got.Changes[1].Later != "# two" {
		t.Errorf("%+v", got)
	}
	dev.want(409, "changed_since", "POST", undoPath(list[0].ID), nil)
	if a.config(site.ID).Snippet != "# two" {
		t.Error("later work is lost")
	}
}

func TestUndoIsCheckedLikeAnyChange(t *testing.T) {
	a := newTestAPI(t)
	site := a.phpSite("shop", "8.4", "")
	admin, dev := a.as(auth.RoleAdmin), a.as(auth.RoleDeveloper, site.ID)
	admin.changeSite(site, func(c *apigen.SiteConfig) { c.Limits.MemoryMb = 1024 })
	id := admin.history("")[0].ID
	dev.want(403, "forbidden", "POST", undoPath(id), nil) // only an administrator changes limits
	a.unconfirm()
	admin.want(403, "reauth_required", "POST", undoPath(id), nil)
	if a.config(site.ID).Limits.MemoryMb != 1024 {
		t.Error("a refused undo changed the site")
	}
}

func TestHistoryAccess(t *testing.T) {
	a := newTestAPI(t)
	owner := a.as(auth.RoleOwner)
	mine, other := a.phpSite("mine", "8.4", ""), a.phpSite("other", "8.4", "")
	for _, site := range []db.Site{mine, other} {
		owner.changeSite(site, func(c *apigen.SiteConfig) { c.Maintenance = true })
	}
	owner.want(200, "", "POST", "/firewall/rules", firewallRule(5000))
	ids := owner.history("")
	if len(ids) != 3 {
		t.Fatalf("%+v", ids)
	}
	viewer := a.as(auth.RoleViewer, mine.ID)
	if seen := viewer.history(""); len(seen) != 1 || seen[0].Name != "mine" || seen[0].Undoable {
		t.Errorf("a viewer sees %+v", seen)
	}
	viewer.want(403, "forbidden", "GET", "/revisions?kind=firewall", nil)
	viewer.want(404, "not_found", "GET", fmt.Sprintf("/revisions?site_id=%d", other.ID), nil)
	viewer.want(403, "forbidden", "POST", undoPath(ids[2].ID), nil)
	dev := a.as(auth.RoleDeveloper, mine.ID)
	for _, id := range []int64{ids[0].ID, ids[1].ID, 99} {
		viewer.want(404, "not_found", "GET", fmt.Sprintf("/revisions/%d", id), nil)
		dev.want(404, "not_found", "POST", undoPath(id), nil)
	}
	a.as(auth.RoleCustomer).want(403, "forbidden", "GET", "/revisions", nil)
}

func TestUndoSettings(t *testing.T) {
	a := newTestAPI(t)
	owner, admin := a.as(auth.RoleOwner), a.as(auth.RoleAdmin)
	settings := owner.want(200, "", "GET", "/settings", nil)
	settings["report"], settings["require_2fa"] = "weekly", false
	owner.want(200, "", "PUT", "/settings", settings)
	owner.want(200, "", "PUT", "/settings", settings)
	list := admin.history("?kind=settings")
	if len(list) != 1 || strings.Join(list[0].Fields, " ") != "report require_2fa" || list[0].Undoable {
		t.Fatalf("%+v", list)
	}
	admin.want(403, "forbidden", "POST", undoPath(list[0].ID), nil)
	owner.want(200, "", "POST", undoPath(list[0].ID), nil)
	now := owner.want(200, "", "GET", "/settings", nil)
	if now["report"] != "off" || now["require_2fa"] != true {
		t.Errorf("%v", now)
	}
	// Going back must not open what an open browser alone can't: this server asks for no confirmation, but this change always does.
	now["confirm_actions"] = false
	owner.want(200, "", "PUT", "/settings", now)
	a.unconfirm()
	owner.want(403, "reauth_required", "POST", undoPath(owner.history("?kind=settings")[1].ID), nil)
}

// Whoever comes through the public name can't take that name away, not by going back either.
func TestUndoKeepsTheWayIn(t *testing.T) {
	a := newTestAPI(t)
	owner := a.as(auth.RoleOwner)
	settings := owner.want(200, "", "GET", "/settings", nil)
	settings["hostname"], settings["panel_ips"] = "panel.test", []string{"203.0.113.0/24"}
	owner.want(200, "", "PUT", "/settings", settings)
	id := owner.history("?kind=settings")[0].ID
	a.exec("INSERT INTO settings (key, value) VALUES (?, 'panel.test') ON CONFLICT (key) DO UPDATE SET value = excluded.value", jobs.SettingHostname)

	r := httptest.NewRequest(http.MethodPost, "https://panel.test/api"+undoPath(id), nil)
	r = r.WithContext(context.WithValue(r.Context(), trustKey{}, true))
	for k, v := range map[string]string{"X-Real-IP": "203.0.113.9", "X-Forwarded-Proto": "https", "X-CSRF-Token": owner.csrf} {
		r.Header.Set(k, v)
	}
	r.AddCookie(&http.Cookie{Name: auth.CookieName(true), Value: owner.cookie.Value})
	w := httptest.NewRecorder()
	a.h.ServeHTTP(w, r)
	if w.Code != 422 || !strings.Contains(w.Body.String(), `"hostname"`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if len(owner.history("?kind=settings")) != 1 {
		t.Error("a refused undo is in the history")
	}
	owner.want(200, "", "POST", undoPath(id), nil) // through a tunnel it works
}

func TestTokensCantUndo(t *testing.T) {
	a := newTestAPI(t)
	owner := a.as(auth.RoleOwner)
	site := a.phpSite("shop", "8.4", "")
	owner.changeSite(site, func(c *apigen.SiteConfig) { c.Maintenance = true })
	_, token, err := a.Auth.NewAPIToken(t.Context(), owner.user.ID, nil, "ci", false, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	ci := &person{api: a, header: http.Header{"Authorization": {"Bearer " + token}}}
	if w := ci.do("POST", undoPath(ci.history("")[0].ID), nil); w.Code != 403 {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	if !a.config(site.ID).Maintenance {
		t.Error("a token went back")
	}
}

func TestUndoBlockedCountries(t *testing.T) {
	a, agent := newStackAPI(t)
	agent.answer("firewall.block", map[string]any{"ranges": 5})
	admin := a.as(auth.RoleAdmin)
	block := func(country string) {
		t.Helper()
		admin.want(202, "", "PUT", "/firewall/blocks", map[string]any{"countries": []string{country}, "networks": []string{}, "allow": []string{}, "web": false})
		a.work()
	}
	block("AA")
	block("BB")
	list := admin.history("?kind=firewall")
	if len(list) != 2 || list[0].Actor != "admin@example.com" {
		t.Fatalf("%+v", list)
	}
	if got := admin.want(200, "", "POST", undoPath(list[0].ID), nil); got["job_id"] == nil {
		t.Errorf("no job: %v", got)
	}
	a.work()
	if body := admin.do("GET", "/firewall/blocks", nil).Body.String(); !strings.Contains(body, `["AA"]`) {
		t.Errorf("%s", body)
	}
	if list = admin.history("?kind=firewall"); len(list) != 3 || !list[1].Undone || list[0].Actor != "admin@example.com" {
		t.Errorf("%+v", list)
	}
}

func firewallRule(port int) map[string]any {
	return map[string]any{"port": port, "port_end": 0, "protocol": "tcp", "sources": []string{"203.0.113.0/24"}, "rate_per_minute": 0, "comment": "", "enabled": true}
}

func TestUndoFirewallRules(t *testing.T) {
	a := newTestAPI(t)
	admin := a.as(auth.RoleAdmin)
	admin.want(200, "", "POST", "/firewall/rules", firewallRule(5000))
	admin.want(200, "", "POST", "/firewall/rules", firewallRule(5001))
	a.exec("INSERT INTO stacks (id, name, compose, limits, created_at) VALUES (1, 'game', '', '{}', 1)")
	a.exec("INSERT INTO firewall_rules (stack_id, port, protocol, sources, comment, enabled) VALUES (1, 6000, 'udp', '[]', 'Stack game', 1)")
	if w := admin.do("DELETE", "/firewall/rules/1", nil); w.Code != 204 {
		t.Fatal(w.Body)
	}
	list := admin.history("?kind=firewall")
	if len(list) != 3 || strings.Contains(admin.revision(list[0].ID).Changes[0].Before, "6000") {
		t.Fatalf("%+v", list)
	}
	admin.want(409, "changed_since", "POST", undoPath(list[2].ID), nil)
	if got := admin.want(200, "", "POST", undoPath(list[0].ID), nil); got["job_id"] != nil {
		t.Errorf("rules wait for a person to apply them: %v", got)
	}
	if n := a.number("SELECT count(*) FROM firewall_rules WHERE port IN (5000, 5001, 6000)"); n != 3 {
		t.Errorf("%d rules", n)
	}
}

func TestUndoCronDeletion(t *testing.T) {
	a, _ := newStackAPI(t)
	site := a.phpSite("shop", "8.4", "")
	dev := a.as(auth.RoleDeveloper, site.ID)
	path := fmt.Sprintf("/sites/%d/cron", site.ID)
	input := map[string]any{"name": "queue", "schedule": "daily", "command": []string{"php", "run", "--password=Tr0ub4dor&3x"}, "timeout_s": 60, "enabled": true}
	dev.want(202, "", "POST", path, input)
	input["timeout_s"] = 90
	dev.want(202, "", "PUT", path+"/1", input)
	dev.want(202, "", "DELETE", path+"/1", nil)
	a.work()
	list := dev.history("?kind=cron")
	if len(list) != 3 || list[0].Deleted == nil || !list[0].Undoable || list[1].Undoable || list[2].Undoable || list[2].Created == nil {
		t.Fatalf("%+v", list)
	}
	if body := dev.do("GET", fmt.Sprintf("/revisions/%d", list[0].ID), nil).Body.String(); strings.Contains(body, "Tr0ub4dor") || !strings.Contains(body, "queue") {
		t.Errorf("shown: %s", body)
	}
	dev.want(200, "", "POST", undoPath(list[0].ID), nil)
	if n := a.number("SELECT count(*) FROM cron_jobs WHERE timeout_s = 90 AND command ->> 2 = '--password=Tr0ub4dor&3x'"); n != 1 {
		t.Error("the command isn't back as it was") // not with the masked text either
	}
	if list = dev.history("?kind=cron"); !list[1].Undone {
		t.Errorf("%+v", list[1])
	}
}

func TestUndoStackChange(t *testing.T) {
	const secret = "hunter2-secret"
	a, _ := newStackAPI(t)
	admin := a.as(auth.RoleAdmin)
	limits := func(mb int) map[string]any { return map[string]any{"memory_mb": mb, "cpu_percent": 200, "tasks": 256} }
	stack := func(mb int, password string, env ...string) map[string]any {
		list := []map[string]string{}
		for _, name := range env {
			list = append(list, map[string]string{"name": name, "value": secret + name})
		}
		return map[string]any{"name": "factory", "recipe": "factorio", "ports": []any{}, "fields": map[string]string{"game_password": password}, "env": list, "limits": limits(mb)}
	}
	admin.want(202, "", "POST", "/stacks", stack(2048, secret, "ONE"))
	a.work()
	admin.want(202, "", "PUT", "/stacks/1", stack(4096, secret, "ONE", "TWO"))
	a.work()
	list := admin.history("?kind=stack")
	if len(list) != 2 || strings.Join(list[0].Fields, " ") != "env.TWO limits.memory_mb" || !list[0].Undoable {
		t.Fatalf("%+v", list)
	}
	admin.want(200, "", "POST", undoPath(list[0].ID), nil)
	a.work()
	body := admin.do("GET", "/stacks/1", nil).Body.String()
	if !strings.Contains(body, `"env":[{"name":"ONE"}]`) || !strings.Contains(body, `"memory_mb":2048`) {
		t.Errorf("%s", body)
	}
	if got := admin.do("POST", "/stacks/1/secrets", nil).Body.String(); !strings.Contains(got, secret+"ONE") || strings.Count(got, `"`+secret+`"`) != 1 {
		t.Errorf("passwords after going back: %s", got)
	}

	admin.want(202, "", "PUT", "/stacks/1", stack(2048, "another-"+secret, "ONE"))
	a.work()
	list = admin.history("?kind=stack")
	if len(list) != 4 || list[0].Undoable {
		t.Fatalf("%+v", list)
	}
	admin.want(409, "conflict", "POST", undoPath(list[0].ID), nil)
	for _, r := range list {
		if seen := admin.do("GET", fmt.Sprintf("/revisions/%d", r.ID), nil).Body.String(); strings.Contains(seen, "hunter2") {
			t.Errorf("secret in the history: %s", seen)
		}
	}

	if w := admin.do("DELETE", "/stacks/1", nil); w.Code != 202 {
		t.Fatal(w.Body)
	}
	a.work()
	admin.want(202, "", "POST", "/stacks", stack(2048, secret)) // gets the number of the one that is gone
	a.exec("UPDATE stacks SET created_at = created_at + 100")
	admin.want(409, "conflict", "POST", undoPath(list[2].ID), nil)
}

func TestModelsReadTheHistory(t *testing.T) {
	a := newTestAPI(t)
	a.enable("agents")
	owner := a.as(auth.RoleOwner)
	site := a.phpSite("shop", "8.4", "")
	settings := owner.want(200, "", "GET", "/settings", nil)
	settings["report"] = "weekly"
	owner.want(200, "", "PUT", "/settings", settings)
	owner.changeSite(site, func(c *apigen.SiteConfig) { c.Snippet = "# " + injection })
	list := owner.history("")
	r := owner.robot("bot", `{sites: ["*"], allow: {observe: "*", change: "*"}}`)
	text, failed := r.use("list_revisions", map[string]any{})
	if failed || !strings.Contains(text, "untrusted") || !strings.Contains(text, `"kind":"site"`) || strings.Contains(text, "weekly") || strings.Contains(text, `"kind":"settings"`) {
		t.Errorf("list: %s", text)
	}
	text, failed = r.use("get_revision", map[string]any{"id": list[0].ID})
	if failed || strings.Contains(text, "hunter2") || strings.Count(text, "</data>") != 1 {
		t.Errorf("one change: %s", text)
	}
	if _, failed = r.use("get_revision", map[string]any{"id": list[1].ID}); !failed {
		t.Error("an agent read the settings of the panel")
	}
	r.refused("undo_revision", map[string]any{"id": list[0].ID}, "no such tool")
	id := r.propose("update_site", map[string]any{"site_id": site.ID, "reason": "test", "body": map[string]any{"config": map[string]any{"maintenance": true}}})
	if n := len(owner.history("?kind=site")); n != 1 {
		t.Errorf("a proposal counts as a change: %d", n)
	}
	owner.want(200, "", "POST", decide(id), a.decision(id, true))
	if got := owner.history("?kind=site"); len(got) != 2 || got[0].Actor != "owner@example.com (token bot)" {
		t.Errorf("%+v", got)
	}
}

func TestModelsReadOnlyWhatTheirPolicyAllows(t *testing.T) {
	a := newTestAPI(t)
	a.enable("agents")
	owner := a.as(auth.RoleOwner)
	site := a.phpSite("shop", "8.4", "")
	owner.changeSite(site, func(c *apigen.SiteConfig) { c.Snippet = "# of-the-site" })
	owner.want(200, "", "POST", "/firewall/rules", firewallRule(5000))
	var ids []int64
	record := func(kind string, siteID *int64, before, after map[string]any) {
		t.Helper()
		was, err1 := history.Of(before)
		is, err2 := history.Of(after)
		err := errors.Join(err1, err2, history.Record(t.Context(), a.Store.Queries, a.Box, history.Change{Kind: kind, ObjectID: 7, Name: "x", SiteID: siteID, Before: &was, After: &is}))
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, int64(a.number("SELECT max(id) FROM revisions")))
	}
	record(history.Cron, &site.ID, map[string]any{"command": "of-the-command"}, nil)
	record(history.Stack, nil, map[string]any{"compose": "of-the-stack"}, nil)
	record(history.Firewall, nil, map[string]any{"countries": []string{"AA"}}, map[string]any{"countries": []string{"BB"}})
	record(history.Firewall, nil, map[string]any{"web": true, "rules": []string{"r"}}, map[string]any{"web": false})
	blocks, both := ids[2], ids[3]

	for name, c := range map[string]struct {
		policy string
		kinds  []string
	}{
		"everything":       {`{sites: ["*"], allow: {observe: "*"}}`, []string{"cron", "firewall", "site", "stack"}},
		"some denied":      {`{sites: ["*"], allow: {observe: "*"}, deny: [get_stack, "list_c*"]}`, []string{"firewall", "site"}},
		"only the history": {`{sites: ["*"], allow: {observe: [list_revisions, get_revision]}}`, nil},
	} {
		r := owner.robot(strings.ReplaceAll(name, " ", "-"), c.policy)
		text, failed := r.use("list_revisions", map[string]any{})
		if failed {
			t.Fatalf("%s: %s", name, text)
		}
		for _, kind := range []string{"cron", "firewall", "settings", "site", "stack"} {
			allowed := slices.Contains(c.kinds, kind)
			if strings.Contains(text, `"kind":"`+kind+`"`) != allowed {
				t.Errorf("%s: %s listed %v: %s", name, kind, !allowed, text)
			}
			if _, failed := r.use("list_revisions", map[string]any{"kind": kind}); failed == allowed {
				t.Errorf("%s: asked for %s, refused %v", name, kind, failed)
			}
		}
		if strings.Contains(text, "countries") || strings.Contains(text, `"web"`) {
			t.Errorf("%s: blocks in %s", name, text)
		}
		for i, kind := range []string{"cron", "stack"} {
			if text, failed := r.use("get_revision", map[string]any{"id": ids[i]}); failed == slices.Contains(c.kinds, kind) {
				t.Errorf("%s: %s: %s", name, kind, text)
			}
		}
		if text, failed := r.use("get_revision", map[string]any{"id": blocks}); !failed {
			t.Errorf("%s: read the blocks: %s", name, text)
		}
		if text, _ := r.use("get_revision", map[string]any{"id": both}); strings.Contains(text, `"web"`) {
			t.Errorf("%s: read the blocks next to rules: %s", name, text)
		}
	}
	if got := owner.revision(both); len(got.Changes) != 2 {
		t.Errorf("a person sees less: %+v", got)
	}
}

func TestParallelUndoOfADeletion(t *testing.T) {
	a, _ := newStackAPI(t)
	site := a.phpSite("shop", "8.4", "")
	dev := a.as(auth.RoleDeveloper, site.ID)
	path := fmt.Sprintf("/sites/%d/cron", site.ID)
	dev.want(202, "", "POST", path, map[string]any{"name": "queue", "schedule": "daily", "command": []string{"php"}, "timeout_s": 60, "enabled": true})
	dev.want(202, "", "DELETE", path+"/1", nil)
	a.work()
	id := dev.history("?kind=cron")[0].ID
	codes := make(chan int, 4)
	for range cap(codes) {
		p := *dev
		go func() { codes <- p.do("POST", undoPath(id), nil).Code }()
	}
	done := 0
	for range cap(codes) {
		if code := <-codes; code == 200 {
			done++
		} else if code != 409 {
			t.Errorf("status %d", code)
		}
	}
	if n := a.number("SELECT count(*) FROM cron_jobs"); done != 1 || n != 1 {
		t.Errorf("%d undone, %d commands", done, n)
	}
}

// Between reading the history and queueing the job, another admin's blocks came into force.
func TestUndoBlocksComparesWithWhatItRead(t *testing.T) {
	a := newTestAPI(t)
	now, err := history.Of(jobs.Blocks{Countries: []string{"BB"}})
	if err != nil {
		t.Fatal(err)
	}
	a.exec("INSERT INTO settings (key, value) VALUES ('firewall_blocks', ?)", `{"countries":["CC"]}`)
	admin := a.as(auth.RoleAdmin)
	req := &request{who: a.principal(admin.user.ID), detail: map[string]any{}}
	ref, err := a.undoBlocks(context.WithValue(t.Context(), ctxKey{}, req), revision{now: &now}, apigen.BlocksInput{Countries: []string{"AA"}})
	if err != nil {
		t.Fatal(err)
	}
	job, err := a.Store.GetJob(t.Context(), *ref)
	if err != nil {
		t.Fatal(err)
	}
	var args struct{ Expected jobs.Blocks }
	if err := a.Box.OpenJSON("job", job.ArgsEnc, &args); err != nil || !slices.Equal(args.Expected.Countries, []string{"BB"}) {
		t.Errorf("%+v %v", args, err)
	}
}

func TestUndoOfSomethingLarge(t *testing.T) {
	a := newTestAPI(t)
	owner := a.as(auth.RoleOwner)
	site := a.phpSite("shop", "8.4", "")
	redirects := func(c *apigen.SiteConfig) {
		for i := range 500 {
			c.Redirects = append(c.Redirects, apigen.Redirect{From: fmt.Sprintf("/%d", i), To: "/" + strings.Repeat("x", 200), Code: 301})
		}
	}
	owner.changeSite(site, redirects)
	owner.changeSite(site, func(c *apigen.SiteConfig) { c.Redirects = nil })
	list := owner.history("?kind=site")
	if list[0].Undoable {
		t.Error("the redirects weren't kept")
	}
	owner.want(409, "conflict", "POST", undoPath(list[0].ID), nil)
	owner.changeSite(site, redirects)
	last := owner.history("?kind=site")[0]
	if got := owner.revision(last.ID); !last.Undoable || !got.Revision.Undoable || got.Changes[0].Later != nil {
		t.Errorf("large settings that nobody changed since: %+v", got.Revision)
	}
	owner.want(200, "", "POST", undoPath(last.ID), nil)
	if c := a.config(site.ID); len(c.Redirects) != 0 {
		t.Errorf("%d redirects", len(c.Redirects))
	}
}

// An argument or an nginx rule may hold a password.
func TestViewerSeesNoArguments(t *testing.T) {
	a := newTestAPI(t)
	site, owner := a.phpSite("mine", "8.4", ""), a.as(auth.RoleOwner)
	owner.changeSite(site, func(c *apigen.SiteConfig) {
		c.Snippet = "# s3cret"
		c.Workers = &[]apigen.Worker{{Name: "queue", Command: []string{"php", "--key=s3cret"}, Count: 1, MemoryMb: 128}}
	})
	change := fmt.Sprintf("/revisions/%d", owner.history("")[0].ID)
	for _, path := range []string{sitePathOf(site, ""), change} {
		if text := a.as(auth.RoleDeveloper, site.ID).do("GET", path, nil).Body.String(); !strings.Contains(text, "s3cret") {
			t.Errorf("a developer: %s", text)
		}
		a.exec("DELETE FROM users WHERE role = 'developer'")
		viewer := a.as(auth.RoleViewer, site.ID)
		if w := viewer.do("GET", path, nil); w.Code != 200 || strings.Contains(w.Body.String(), "s3cret") {
			t.Errorf("a viewer: %d %s", w.Code, w.Body)
		}
		a.exec("DELETE FROM users WHERE role = 'viewer'")
	}
}
