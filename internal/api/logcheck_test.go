package api

import (
	"strings"
	"testing"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/store/db"
)

func logSettings(ai bool) map[string]any {
	return map[string]any{"every": "day", "ai": ai, "provider": "google", "model": "gemini-helium", "consent": ai}
}

func TestLogCheckPage(t *testing.T) {
	a := newTestAPI(t)
	pack := a.withPack(answers("{}"))
	owner, site := a.as(auth.RoleOwner), a.site("shop")
	owner.want(403, "feature_off", "GET", "/log-check", nil) // off by default
	a.enable("logcheck")
	if got := owner.want(200, "", "GET", "/log-check", nil); got["last"] != nil || got["ai_ready"] != false || got["running"] != false || got["module"] != "ready" {
		t.Errorf("empty: %v", got)
	}
	id, err := a.Store.CreateLogCheck(t.Context(), db.CreateLogCheckParams{
		At: 100, Hours: 24, Days: 5, Verdict: "critical", Rules: "suspicious", AiState: "done",
		Counts: `[{"what":"requests","site_id":1,"now":5,"usual":4},{"what":"ssh_busiest_source_percent","now":90},{"what":"attack_hidden_files_ok","site_id":9,"now":2,"rule":"suspicious"}]`,
		Ai:     `{"provider":"google","model":"m","verdict":"critical","findings":[{"rows":[{"what":"requests","site_id":1,"now":5}],"note":"Look."}],"tries":1}`,
	})
	if err != nil || id != 1 || site.ID != 1 {
		t.Fatal(id, err)
	}
	body := owner.do("GET", "/log-check", nil).Body.String()
	for _, want := range []string{`"verdict":"critical"`, `"rules":"suspicious"`, `"note":"Look."`, `"site":"shop"`, `"site":""`, `"percent":true`, `"usual":4`, `"ai_state":"done"`, `"earlier":[]`} {
		if !strings.Contains(body, want) {
			t.Errorf("no %s in %s", want, body)
		}
	}
	if strings.Index(body, "attack_hidden_files_ok") > strings.Index(body, "ssh_busiest_source_percent") {
		t.Error("the finding isn't first")
	}
	owner.want(202, "", "POST", "/log-check", nil)
	owner.want(409, "busy", "POST", "/log-check", nil)
	owner.want(429, "too_many", "POST", "/log-check", nil)
	if len(pack.Requests()) != 0 {
		t.Error("a page asked the AI")
	}
}

func TestLogCheckIsForAdmins(t *testing.T) {
	a := newTestAPI(t)
	site, admin := a.site("shop"), a.as(auth.RoleAdmin)
	if body := a.as(auth.RoleOwner).do("GET", "/features", nil).Body.String(); !strings.Contains(body, `"logcheck"`) {
		t.Errorf("an owner can't switch it on: %s", body)
	}
	a.enable("logcheck")
	admin.want(200, "", "GET", "/log-check", nil)
	admin.want(403, "forbidden", "PUT", "/log-check/settings", logSettings(false))
	for _, role := range []auth.Role{auth.RoleCustomer, auth.RoleDeveloper, auth.RoleViewer} {
		p := a.as(role, site.ID)
		p.want(403, "forbidden", "GET", "/log-check", nil)
		p.want(403, "forbidden", "POST", "/log-check", nil)
		if body := p.do("GET", "/features", nil).Body.String(); strings.Contains(body, "logcheck") {
			t.Errorf("%s hears of it: %s", role, body)
		}
		if body := p.do("GET", "/session", nil).Body.String(); !strings.Contains(body, `"features"`) || strings.Contains(body, "logcheck") {
			t.Errorf("the session of %s: %s", role, body)
		}
	}
	if body := admin.do("GET", "/features", nil).Body.String(); !strings.Contains(body, `"logcheck"`) {
		t.Errorf("an admin doesn't: %s", body)
	}
	if body := admin.do("GET", "/session", nil).Body.String(); !strings.Contains(body, `"logcheck"`) {
		t.Errorf("the session of an admin: %s", body)
	}
}

func TestLogCheckHasItsOwnConsent(t *testing.T) {
	a, _, owner := assistantAPI(t, answers("hi"))
	a.enable("logcheck")
	own := logSettings(true)
	own["provider"], own["model"], own["consent"] = "anthropic", "claude-haiku-5-5", false
	owner.want(422, "invalid", "PUT", "/log-check/settings", own) // that of the assistant doesn't count
	owner.want(422, "invalid", "PUT", "/log-check/settings", logSettings(true))
	owner.want(204, "", "PUT", "/ai/providers/google", map[string]any{"api_key": testKey})
	owner.want(204, "", "PUT", "/log-check/settings", logSettings(true))
	if got := owner.want(200, "", "GET", "/log-check", nil); got["ai_ready"] != true {
		t.Errorf("%v", got)
	}
	google := aiSettings(1000)
	google["provider"], google["model"], google["consent"] = "google", "gemini-helium", false
	owner.want(422, "invalid", "PUT", "/ai/settings", google)
	every := logSettings(false)
	every["every"] = "hour"
	owner.want(422, "invalid", "PUT", "/log-check/settings", every)
	withAgent(t, a) // the module is gone
	a.ai.module = &jobs.Module{}
	owner.want(204, "", "PUT", "/log-check/settings", logSettings(false))
	owner.want(409, "module_missing", "PUT", "/log-check/settings", logSettings(true))
	if n := a.number("SELECT count(*) FROM ai_consents WHERE purpose = 'logcheck'"); n != 0 {
		t.Error("the consent wasn't taken back")
	}
}

func TestPacks(t *testing.T) {
	a := newTestAPI(t)
	a.enable("logcheck")
	agent, owner := withAgent(t, a), a.as(auth.RoleOwner)
	if body := owner.do("GET", "/packs", nil).Body.String(); !strings.Contains(body, `"state":"missing"`) {
		t.Errorf("missing: %s", body)
	}
	agent.packs = []ops.Pack{{Name: "llm", Version: "1.0.0", AvailableVersion: "1.1.0", State: "unfit"}, {Name: "other", Version: "1", State: "ready"}}
	if body := owner.do("GET", "/packs", nil).Body.String(); !strings.Contains(body, `"available_version":"1.1.0"`) || !strings.Contains(body, `"unfit"`) || strings.Contains(body, "other") {
		t.Errorf("unfit: %s", body)
	}
	for _, method := range []string{"PUT", "DELETE"} {
		if w := owner.do(method, "/packs/evil", nil); w.Code < 400 || w.Code >= 500 {
			t.Errorf("%s of an unknown pack: %d", method, w.Code)
		}
	}
	owner.want(202, "", "PUT", "/packs/llm", nil)
	owner.want(202, "", "DELETE", "/packs/llm?conversations=true", nil)
	if queued(t, a, "pack.install") != 1 || queued(t, a, "pack.remove") != 1 {
		t.Error("no jobs")
	}
	for key, want := range map[string]string{"pack:llm": "/system/components", "logcheck:server": "/monitoring/log-check", "logcheck:ai": "/monitoring/log-check"} {
		a.exec("INSERT INTO alerts (key, severity, title, detail, opened_at) VALUES (?, 'warning', 'x', 'x', 1)", key)
		if body := owner.do("GET", "/alerts", nil).Body.String(); !strings.Contains(body, want) {
			t.Errorf("%s leads nowhere: %s", key, body)
		}
	}
}
