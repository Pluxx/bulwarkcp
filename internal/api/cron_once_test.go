package api

import (
	"testing"
	"time"

	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/store/db"
)

func TestOneTimeCommand(t *testing.T) {
	a := newTestAPI(t)
	site := a.site("shop")
	dev := a.as(auth.RoleDeveloper, site.ID)
	command := func(schedule string, once int64, enabled bool) map[string]any {
		return map[string]any{"name": "move", "schedule": schedule, "once_at": once, "catch_up": true, "command": []string{"true"}, "timeout_s": 60, "enabled": enabled}
	}
	now := time.Now()
	soon, past := now.Add(time.Hour).Unix(), now.Add(-time.Hour).Unix()
	path := sitePathOf(site, "/cron")
	for _, bad := range []map[string]any{
		command("", 0, true), command("daily", soon, true), command("", past, true), command("", past, false), command("", now.Add(30*time.Second).Unix(), true),
		command("", now.AddDate(1, 0, 2).Unix(), true), command("", -5, true),
	} {
		dev.want(422, "invalid", "POST", path, bad)
	}
	dev.want(202, "", "POST", path, command("", soon, true))
	rows, err := a.Store.ListCronJobs(t.Context(), site.ID)
	if err != nil || len(rows) != 1 || rows[0].OnceAt != soon || rows[0].CatchUp != 1 || rows[0].Schedule != "" {
		t.Fatalf("%+v %v", rows, err)
	}
	if got := dev.list(path)[0]; int64(got["once_at"].(float64)) != soon || got["catch_up"] != true {
		t.Errorf("%v", got)
	}

	one := path + "/" + itoa(int(rows[0].ID))
	set := func(once, enabled int64) {
		t.Helper()
		_, err := a.Store.UpdateCronJob(t.Context(), db.UpdateCronJobParams{Name: "move", OnceAt: once, Command: `["true"]`, TimeoutS: 60, Enabled: enabled, ID: rows[0].ID, SiteID: site.ID})
		if err != nil {
			t.Fatal(err)
		}
	}
	set(past, 1) // it has run
	dev.want(202, "", "PUT", one, command("", past, true))
	dev.want(422, "invalid", "PUT", one, command("", past-1, true))
	set(past, 0) // switching it on would run nothing
	dev.want(422, "invalid", "PUT", one, command("", past, true))
	dev.want(202, "", "PUT", one, command("daily", 0, true))
}
