package api

import (
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/jobs"
)

func TestAttacks(t *testing.T) {
	a, agent := newSystemAPI(t)
	agent.set("logs.attacks", func(in map[string]any) any {
		time.Sleep(20 * time.Millisecond)
		return ops.LogsAttacksOut{
			Countries: []ops.AttackCountry{{Code: "DE", SSH: int64(in["hours"].(float64)), Web: 2}, {}}, Home: "NL", Web: true,
			Sources: []ops.AttackSource{{Address: "203.0.113.7", Code: "DE", Kind: "ssh", Count: 3}},
		}
	})
	admin := a.as(auth.RoleAdmin)
	admin.want(403, "feature_off", "GET", "/security/attacks", nil)
	admin.want(403, "feature_off", "PUT", "/security/attacks/place", map[string]any{"lat": 1, "lon": 1})
	a.enable("attackmap")

	var pages sync.WaitGroup
	for range 10 {
		pages.Go(func() {
			if w := admin.do("GET", "/security/attacks?hours=24", nil); w.Code != http.StatusOK {
				t.Errorf("%d %s", w.Code, w.Body)
			}
		})
	}
	pages.Wait()
	got := admin.want(200, "", "GET", "/security/attacks", nil)
	if n := agent.count("logs.attacks"); n != 1 {
		t.Errorf("ten pages caused %d counts", n)
	}
	first := got["countries"].([]any)[0].(map[string]any)
	if first["code"] != "DE" || first["ssh"] != 24.0 || got["home"] != "NL" || got["web"] != true || got["place"] != nil || len(got["sources"].([]any)) != 1 {
		t.Errorf("%v", got)
	}
	admin.want(200, "", "GET", "/security/attacks?hours=1", nil)
	admin.want(200, "", "GET", "/security/attacks?hours=168", nil)
	if n := agent.count("logs.attacks"); n != 3 {
		t.Errorf("%d counts for three periods", n)
	}
	for _, bad := range []string{"0", "2", "-1", "x", "999999999999999999999"} {
		if w := admin.do("GET", "/security/attacks?hours="+bad, nil); w.Code < 400 || w.Code >= 500 {
			t.Errorf("hours=%s: %d", bad, w.Code)
		}
	}
	a.attacks.day.at = time.Now().Add(-attacksAge)
	if admin.want(200, "", "GET", "/security/attacks", nil); agent.count("logs.attacks") != 4 {
		t.Error("an old answer is shown")
	}

	for _, bad := range []map[string]any{{"lat": 85, "lon": 0}, {"lat": -61, "lon": 0}, {"lat": 0, "lon": 180.5}, {"lat": 0, "lon": -181}} {
		admin.want(422, "invalid", "PUT", "/security/attacks/place", bad)
	}
	admin.want(204, "", "PUT", "/security/attacks/place", map[string]any{"lat": 52.52, "lon": 13.4})
	if place, _ := admin.want(200, "", "GET", "/security/attacks", nil)["place"].(map[string]any); place["lat"] != 52.52 || place["lon"] != 13.4 {
		t.Errorf("%v", place)
	}
	if n := a.number(`SELECT count(*) FROM audit WHERE action = 'SetAttackPlace' AND ok = 1 AND detail LIKE '%52.52%'`); n != 1 {
		t.Errorf("%d entries about the place", n)
	}

	for _, role := range []auth.Role{auth.RoleDeveloper, auth.RoleViewer, auth.RoleCustomer} {
		p := a.as(role)
		p.want(403, "forbidden", "GET", "/security/attacks", nil)
		p.want(403, "forbidden", "PUT", "/security/attacks/place", map[string]any{"lat": 1, "lon": 1})
		if body := p.do("GET", "/features", nil).Body.String() + p.do("GET", "/session", nil).Body.String(); strings.Contains(body, "attackmap") {
			t.Errorf("%s hears of it", role)
		}
	}
	a.as(auth.RoleOwner).want(202, "", "PUT", "/features/attackmap", map[string]any{"enabled": false})
	admin.want(403, "feature_off", "GET", "/security/attacks", nil)
}

func TestAttacksWithoutTheList(t *testing.T) {
	a, agent := newSystemAPI(t)
	a.enable("attackmap")
	admin := a.as(auth.RoleAdmin)
	agent.set("logs.attacks", proto.Errorf("not_loaded", "x"))
	if m := admin.want(409, "not_loaded", "GET", "/security/attacks", nil)["message"].(string); !strings.Contains(m, "could not be loaded") {
		t.Error(m)
	}
	if _, err := jobs.Enqueue(t.Context(), a.Store.Queries, a.Box, jobs.Spec{Kind: "countries.sync", Title: "x", Actor: "system"}); err != nil {
		t.Fatal(err)
	}
	if m := admin.want(409, "not_loaded", "GET", "/security/attacks", nil)["message"].(string); !strings.Contains(m, "still being loaded") {
		t.Error(m)
	}
	agent.set("logs.attacks", ops.LogsAttacksOut{Countries: []ops.AttackCountry{}, Sources: []ops.AttackSource{}})
	if got := admin.want(200, "", "GET", "/security/attacks", nil); got["countries"] == nil || got["sources"] == nil { // at once, not a minute later
		t.Errorf("%v", got)
	}
	agent.set("logs.attacks", proto.Errorf("failed", "x"))
	before := agent.count("logs.attacks")
	for range 3 {
		admin.want(502, "failed", "GET", "/security/attacks?hours=1", nil)
	}
	if n := agent.count("logs.attacks") - before; n != 1 {
		t.Errorf("a failure was repeated %d times", n)
	}
}

func TestAuditShowsCountries(t *testing.T) {
	a, agent := newSystemAPI(t)
	admin := a.as(auth.RoleAdmin)
	a.exec("DELETE FROM audit")
	for _, ip := range []string{"203.0.113.7", "::ffff:203.0.113.7", "2001:db8::1", "", "console", "203.0.113.7"} {
		a.exec("INSERT INTO audit (at, actor_type, actor, action, target, detail, ip, ok) VALUES (1, 'user', 'x', 'Login', '', '{}', ?, 1)", ip)
	}
	var asked []any
	agent.set("countries.find", func(in map[string]any) any {
		asked = in["addresses"].([]any)
		codes := make([]string, len(asked))
		for i, address := range asked {
			codes[i] = map[any]string{"203.0.113.7": "DE"}[address]
		}
		return map[string]any{"codes": codes}
	})
	shown := func() (codes []any) {
		t.Helper()
		for _, e := range admin.list("/audit") {
			codes = append(codes, e["country"])
		}
		return codes
	}
	if got := shown(); slices.ContainsFunc(got, func(c any) bool { return c != nil }) || agent.count("countries.find") != 0 {
		t.Errorf("off: %v", got)
	}
	a.enable("attackmap")
	if got := shown(); !slices.Equal(got, []any{"DE", nil, nil, nil, "DE", "DE"}) || len(asked) != 3 || agent.count("countries.find") != 1 {
		t.Errorf("%v after asking for %v", got, asked)
	}
	for name, answer := range map[string]any{"an error": proto.Errorf("failed", "x"), "too few": map[string]any{"codes": []string{"DE"}}} {
		agent.set("countries.find", answer)
		if got := shown(); len(got) != 6 || slices.ContainsFunc(got, func(c any) bool { return c != nil }) {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func TestAttackAnswersForget(t *testing.T) {
	a, agent := newSystemAPI(t)
	agent.set("logs.attacks", ops.LogsAttacksOut{Sources: []ops.AttackSource{{Address: "203.0.113.7"}}})
	var answer attackAnswer
	on := true
	allowed := func() bool { return on }
	if _, err := answer.get(t.Context(), a.Agent, 24, allowed); err != nil {
		t.Fatal(err)
	}
	old := answer.at.Add(-time.Second)
	if answer.forgetOf(&old); len(answer.out.Sources) != 1 {
		t.Error("a newer answer was forgotten")
	}
	if answer.forgetOf(&answer.at); len(answer.out.Sources) != 0 {
		t.Error("addresses stay in memory")
	}
	on = false
	if _, err := answer.get(t.Context(), a.Agent, 24, allowed); err == nil || len(answer.out.Sources) != 0 {
		t.Error("counted although it is off")
	}
}
