package api

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/store/db"
)

func TestSiteErrorsAPI(t *testing.T) {
	a := newTestAPI(t)
	mine, other := a.site("mine"), a.site("other")
	viewer, developer := a.as(auth.RoleViewer, mine.ID), a.as(auth.RoleDeveloper, mine.ID)
	path := fmt.Sprintf("/sites/%d/errors", mine.ID)
	viewer.want(403, "feature_off", "GET", path, nil)
	if err := features.Set(t.Context(), a.Store, "errors", true); err != nil {
		t.Fatal(err)
	}
	add := func(site db.Site, at int64) db.SiteError {
		e, err := a.Store.AddSiteError(t.Context(), db.AddSiteErrorParams{SiteID: site.ID, Fingerprint: fmt.Sprint(at), Kind: "php", Level: "fatal", Message: "broken", Place: "a.php:1", Count: 1, FirstAt: at, LastAt: at})
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	old, _, foreign := add(mine, 10), add(mine, 30), add(other, 10)
	if _, err := a.Store.DB.ExecContext(t.Context(), "INSERT INTO git_deploys (site_id, repository, ref, build, shared, keep, webhook_enc, last_deploy_at) VALUES (?, 'x', 'main', '[]', '[]', 3, x'00', 20)", mine.ID); err != nil {
		t.Fatal(err)
	}
	got := viewer.want(200, "", "GET", path, nil)
	list := got["errors"].([]any)
	if len(list) != 2 || got["checked_at"] != 0.0 || list[0].(map[string]any)["since_deploy"] != true || list[1].(map[string]any)["since_deploy"] != false {
		t.Fatalf("%v", got)
	}
	theirs := fmt.Sprintf("/sites/%d/errors", other.ID)
	for _, refused := range []struct {
		who          *person
		method, path string
		body         any
	}{
		{viewer, "GET", theirs, nil}, {developer, "POST", theirs, nil}, {viewer, "POST", path, nil},
		{viewer, "PUT", fmt.Sprintf("%s/%d", path, old.ID), map[string]string{"state": "done"}},
		{developer, "PUT", fmt.Sprintf("%s/%d", theirs, foreign.ID), map[string]string{"state": "done"}},
		{developer, "PUT", fmt.Sprintf("%s/%d", path, foreign.ID), map[string]string{"state": "done"}},
	} {
		if w := refused.who.do(refused.method, refused.path, refused.body); w.Code != 403 && w.Code != 404 {
			t.Errorf("%s %s: %d %s", refused.method, refused.path, w.Code, w.Body)
		}
	}
	key := fmt.Sprintf("%s:%d", jobs.SiteErrorsTopic, mine.ID)
	if err := jobs.RaiseAlert(t.Context(), a.deps(), jobs.Alert{Key: key, Severity: "warning", Title: "x", SiteID: &mine.ID}); err != nil {
		t.Fatal(err)
	}
	open := func() bool { _, err := a.Store.OpenAlert(t.Context(), key); return err == nil }
	developer.want(204, "", "PUT", fmt.Sprintf("%s/%d", path, old.ID), map[string]string{"state": "ignored"})
	if !open() {
		t.Error("the alert is closed although an error is open")
	}
	developer.want(204, "", "PUT", fmt.Sprintf("%s/%d", path, old.ID+1), map[string]string{"state": "done"})
	if open() {
		t.Error("the alert stays")
	}
	if w := developer.do("PUT", fmt.Sprintf("%s/%d", path, old.ID), map[string]string{"state": "gone"}); w.Code/100 != 4 {
		t.Errorf("an unknown state: %d", w.Code)
	}
	developer.want(202, "", "POST", path, nil)
}

func TestSlowParts(t *testing.T) {
	a, agent := newSystemAPI(t)
	mine, other := a.site("mine"), a.site("other")
	viewer, admin := a.as(auth.RoleViewer, mine.ID), a.as(auth.RoleAdmin)
	agent.set("site.slow_pages", ops.SiteSlowPagesOut{Pages: []ops.SlowPage{{Path: "/x", Count: 2, AvgMs: 3, MaxMs: 4}}, Cut: true})
	if got := viewer.want(200, "", "GET", fmt.Sprintf("/sites/%d/slow-pages?hours=48", mine.ID), nil); got["cut"] != true || len(got["pages"].([]any)) != 1 {
		t.Error(got)
	}
	for _, path := range []string{fmt.Sprintf("/sites/%d/slow-pages", other.ID), fmt.Sprintf("/sites/%d/slow-pages?hours=9999", mine.ID)} {
		if w := viewer.do("GET", path, nil); w.Code/100 != 4 {
			t.Errorf("%s: %d", path, w.Code)
		}
	}
	if n := agent.count("site.slow_pages"); n != 1 {
		t.Errorf("the agent was asked %d times", n)
	}

	record := map[string]any{"engine": "postgresql", "minutes": 5, "slower_ms": 100}
	admin.want(403, "feature_off", "PUT", "/databases/slow", record)
	if err := features.Set(t.Context(), a.Store, "databases", true); err != nil {
		t.Fatal(err)
	}
	viewer.want(403, "forbidden", "GET", "/databases/slow", nil)
	viewer.want(403, "forbidden", "PUT", "/databases/slow", record)
	admin.want(204, "", "PUT", "/databases/slow", record)
	record["minutes"] = 0
	admin.want(204, "", "PUT", "/databases/slow", record)
	if agent.count("db.slow_start") != 1 || agent.count("db.slow_stop") != 1 {
		t.Error("the recording was not started and stopped once")
	}
	agent.set("db.slow_report", ops.DBSlowReportOut{Queries: []ops.SlowQuery{{Database: "shop", Query: "SELECT ?", Count: 1}}, Started: 5})
	if got := admin.want(200, "", "GET", "/databases/slow?engine=postgresql", nil); len(got["queries"].([]any)) != 1 || got["started"] != 5.0 {
		t.Error(got)
	}
}

func TestSiteLogsQuestion(t *testing.T) {
	site := db.Site{Name: "shop", CreatedAt: 100}
	ask, err := siteLogsQuestion(site, apigen.GetSiteLogsParams{Log: "access"})
	if want := (ops.SiteLogsIn{Name: "shop", Log: "access", Lines: defaultLines, Since: 100}); err != nil || ask != want {
		t.Errorf("without filters: %+v %v", ask, err)
	}
	ask, err = siteLogsQuestion(site, apigen.GetSiteLogsParams{Log: "access", From: new(int64(5)), Status: new(apigen.GetSiteLogsParamsStatus("5xx")), Search: new(" a ")})
	if err != nil || ask.Since != 100 || ask.Until < time.Now().Unix()-5 || ask.Status != "5xx" || ask.Search != "a" {
		t.Errorf("before the site: %+v %v", ask, err)
	}
	for name, p := range map[string]apigen.GetSiteLogsParams{
		"status elsewhere": {Log: "app", Status: new(apigen.GetSiteLogsParamsStatus("5xx"))}, "backwards": {Log: "app", From: new(int64(300)), To: new(int64(200))},
		"line break": {Log: "app", Search: new("a\nb")}, "long": {Log: "app", Search: new(strings.Repeat("a", 201))}, "before the site": {Log: "app", To: new(int64(50))},
	} {
		if _, err := siteLogsQuestion(site, p); err == nil {
			t.Errorf("%s is accepted", name)
		}
	}
}

// Else a model could find out a masked secret letter by letter.
func TestModelsSearchMaskedLogs(t *testing.T) {
	a, agent := newSystemAPI(t)
	site := a.site("shop")
	owner := a.as(auth.RoleOwner)
	if err := features.Set(t.Context(), a.Store, "agents", true); err != nil {
		t.Fatal(err)
	}
	agent.set("site.logs", ops.SiteLogsOut{Lines: []string{"login password=cinnamonroll7 failed", "ready"}})
	r := owner.robot("reader", `{sites: ["*"], allow: {observe: "*"}}`)
	ask := func(search string) string {
		text, failed := r.use("get_site_logs", map[string]any{"site_id": site.ID, "log": "app", "search": search})
		if failed {
			t.Fatal(text)
		}
		return text
	}
	if text := ask("password=cinn"); strings.Contains(text, "login") {
		t.Error("a guess is confirmed:", text)
	}
	if text := ask("LOGIN"); !strings.Contains(text, "failed") || strings.Contains(text, "cinnamon") || strings.Contains(text, "ready") {
		t.Error(text)
	}
}
