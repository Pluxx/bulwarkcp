package api

import (
	"encoding/json"
	"strings"
	"testing"

	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/store/db"
)

func TestBenchmark(t *testing.T) {
	a := newTestAPI(t)
	admin := a.as(auth.RoleAdmin)
	if w := admin.do("POST", "/system/benchmarks", json.RawMessage(`{"disk":false,"network":false,"processor":false}`)); w.Code != 422 && w.Code != 400 {
		t.Errorf("a benchmark without a test: %d %s", w.Code, w.Body)
	}
	if w := admin.do("POST", "/system/benchmarks", json.RawMessage(`{"disk":true,"network":false,"processor":false}`)); w.Code != 202 {
		t.Errorf("start: %d %s", w.Code, w.Body)
	}
	if w := a.as(auth.RoleDeveloper).do("POST", "/system/benchmarks", json.RawMessage(`{"disk":true,"network":false,"processor":false}`)); w.Code != 403 {
		t.Errorf("a developer may start it: %d", w.Code)
	}
	if w := admin.do("GET", "/system/benchmarks", nil); strings.TrimSpace(w.Body.String()) != "[]" {
		t.Errorf("no result yet: %s", w.Body)
	}
	kept := `[{"at":5,"disk":[{"block":"4k","read":1,"read_ops":2,"write":3,"write_ops":4}],"processor":{"single":6,"multi":7,"url":"https://browser.geekbench.com/v6/cpu/1"}}]`
	if err := a.Store.SetSetting(t.Context(), db.SetSettingParams{Key: "benchmarks", Value: kept}); err != nil {
		t.Fatal(err)
	}
	var got []map[string]any
	if w := admin.do("GET", "/system/benchmarks", nil); json.Unmarshal(w.Body.Bytes(), &got) != nil || len(got) != 1 || got[0]["network"] == nil || got[0]["processor"] == nil {
		t.Errorf("result: %s", w.Body)
	}
}

func TestProbe(t *testing.T) {
	a := newTestAPI(t)
	admin := a.as(auth.RoleAdmin)
	plan := func(hours, days int, disk bool) map[string]any {
		return map[string]any{"every_hours": hours, "days": days, "disk": disk, "network": false}
	}
	if got := admin.want(200, "", "GET", "/system/probe", nil); got["plan"] != nil || len(got["results"].([]any)) != 0 {
		t.Fatalf("%v", got)
	}
	a.as(auth.RoleDeveloper).want(403, "forbidden", "PUT", "/system/probe", plan(1, 1, true))
	for _, bad := range []map[string]any{plan(2, 1, true), plan(1, 31, true), plan(1, 0, true), plan(1, 1, false)} {
		admin.want(422, "invalid", "PUT", "/system/probe", bad)
	}
	if w := admin.do("PUT", "/system/probe", plan(3, 7, true)); w.Code != 204 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if got := admin.want(200, "", "GET", "/system/probe", nil)["plan"].(map[string]any); got["next_at"] == 0.0 || got["ends_at"].(float64)-got["started_at"].(float64) != 7*86400 {
		t.Fatalf("%v", got)
	}
	if w := admin.do("DELETE", "/system/probe", nil); w.Code != 204 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if got := admin.want(200, "", "GET", "/system/probe", nil)["plan"].(map[string]any); got["next_at"] != 0.0 {
		t.Fatalf("%v", got)
	}
}
