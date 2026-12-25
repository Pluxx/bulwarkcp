package api

import (
	"encoding/json"
	"maps"
	"strings"
	"testing"

	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/store/db"
)

func TestBackupPlansOfOwnSites(t *testing.T) {
	a := newTestAPI(t)
	target, err := a.Store.CreateBackupTarget(t.Context(), db.CreateBackupTargetParams{Name: "box", Repository: "local:main", PasswordEnc: []byte("x")})
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for _, name := range []string{"one", "two"} {
		site, err := a.Store.CreateSite(t.Context(), db.CreateSiteParams{Name: name, Config: "{}"})
		if err != nil {
			t.Fatal(err)
		}
		if err := a.Store.SetBackupPlan(t.Context(), db.SetBackupPlanParams{SiteID: site.ID, TargetID: target, Format: "snapshots", Hour: 3, KeepDaily: 7, Enabled: 1}); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, site.ID)
	}
	list := func(p *person) (out []struct {
		SiteID int64 `json:"site_id"`
	}) {
		res := p.do("GET", "/backup-plans", nil)
		if res.Code != 200 || json.Unmarshal(res.Body.Bytes(), &out) != nil {
			t.Fatalf("%d %s", res.Code, res.Body)
		}
		return out
	}
	if got := list(a.as(auth.RoleDeveloper, ids[1])); len(got) != 1 || got[0].SiteID != ids[1] {
		t.Errorf("a developer of one site sees %v", got)
	}
	if got := list(a.as(auth.RoleAdmin)); len(got) != 2 {
		t.Errorf("an admin sees %v", got)
	}
	a.as(auth.RoleViewer, ids[0]).want(403, "forbidden", "GET", "/backup-plans", nil)
}

func TestPlanMissingBackups(t *testing.T) {
	a := newTestAPI(t)
	target, err := a.Store.CreateBackupTarget(t.Context(), db.CreateBackupTargetParams{Name: "box", Repository: "local:main", PasswordEnc: []byte("x")})
	if err != nil {
		t.Fatal(err)
	}
	mine, off, trashed, hidden := a.site("mine"), a.site("off"), a.site("trashed"), a.site("hidden")
	if err := a.Store.SetBackupPlan(t.Context(), db.SetBackupPlanParams{SiteID: off.ID, TargetID: target, Format: "snapshots", Hour: 5, KeepDaily: 9}); err != nil {
		t.Fatal(err)
	}
	if err := a.Store.SetSiteState(t.Context(), db.SetSiteStateParams{State: "trashed", ID: trashed.ID}); err != nil {
		t.Fatal(err)
	}
	dev := a.as(auth.RoleDeveloper, mine.ID, off.ID, trashed.ID)
	plan := map[string]any{"target_id": target, "hour": 3, "keep_daily": 7, "keep_weekly": 4, "keep_monthly": 6}
	with := func(field string, value any) map[string]any {
		out := maps.Clone(plan)
		out[field] = value
		return out
	}
	a.as(auth.RoleViewer, mine.ID).want(403, "forbidden", "POST", "/backup-plans", plan)
	dev.want(422, "invalid", "POST", "/backup-plans", with("target_id", 99))
	for field, value := range map[string]any{"hour": 24, "keep_daily": 0, "keep_monthly": 121} {
		if w := dev.do("POST", "/backup-plans", with(field, value)); w.Code < 400 || w.Code >= 500 {
			t.Errorf("%s: %d", field, w.Code)
		}
	}
	if rows, err := a.Store.ListBackupPlans(t.Context()); err != nil || len(rows) != 1 {
		t.Fatalf("a refused request changed something: %v %v", rows, err)
	}

	w := dev.do("POST", "/backup-plans", plan)
	var planned []struct {
		SiteID int64 `json:"site_id"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &planned) != nil || len(planned) != 1 || planned[0].SiteID != mine.ID {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if got, err := a.Store.GetBackupPlan(t.Context(), mine.ID); err != nil || got.Enabled != 1 || got.Hour != 3 {
		t.Fatalf("%+v %v", got, err)
	}
	if kept, err := a.Store.GetBackupPlan(t.Context(), off.ID); err != nil || kept.Enabled != 0 || kept.Hour != 5 {
		t.Fatalf("a plan that somebody switched off was changed: %+v %v", kept, err)
	}
	for _, id := range []int64{trashed.ID, hidden.ID} {
		if _, err := a.Store.GetBackupPlan(t.Context(), id); err == nil {
			t.Fatalf("site %d got a plan", id)
		}
	}
	if w := dev.do("POST", "/backup-plans", plan); w.Code != 200 || strings.TrimSpace(w.Body.String()) != "[]" {
		t.Fatalf("again: %d %s", w.Code, w.Body)
	}
}

func TestSecondBackupStatus(t *testing.T) {
	for name, c := range map[string]struct {
		plan    db.BackupPlan
		running bool
		want    string
	}{
		"added after the first one ran": {db.BackupPlan{LastRunAt: 9, LastOkAt: 9}, false, "never"},
		"its first run failed":          {db.BackupPlan{LastRunAt: 9, SecondRunAt: 9}, false, "failed"},
		"worked":                        {db.BackupPlan{LastRunAt: 9, SecondRunAt: 9, SecondOkAt: 9}, false, "ok"},
		"nothing to save this time":     {db.BackupPlan{LastRunAt: 20, SecondRunAt: 9, SecondOkAt: 9}, false, "failed"},
		"on its way":                    {db.BackupPlan{LastRunAt: 20, SecondRunAt: 20, SecondOkAt: 9}, true, "ok"},
	} {
		if got := secondStatus(c.plan, c.running); string(got.State) != c.want {
			t.Errorf("%s: %s, want %s", name, got.State, c.want)
		}
	}
}
