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
