package api

import (
	"fmt"
	"testing"
	"time"

	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/store/db"
)

func TestAlertPages(t *testing.T) {
	a := newTestAPI(t)
	site := a.site("shop")
	stack, err := a.Store.CreateStack(t.Context(), db.CreateStackParams{Name: "game", Limits: "{}", Ports: "[]", CreatedAt: 1})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"docker", "mail", "quota"} {
		if err := features.Set(t.Context(), a.Store, name, true); err != nil {
			t.Fatal(err)
		}
	}
	cases := map[string]struct {
		siteID *int64
		admin  string
		viewer string
	}{
		"service:nginx":                   {nil, "/system?service=nginx", ""},
		"reboot:late":                     {nil, "/system", ""},
		"panel-update:waiting":            {nil, "/system/updates", ""},
		"php-update:8.4":                  {nil, "/system/updates", ""},
		"updates:failed":                  {nil, "/system/updates", ""},
		"certificate:4":                   {nil, "/certificates", ""},
		"certificate:5":                   {&site.ID, fmt.Sprintf("/certificates?site=%d", site.ID), fmt.Sprintf("/certificates?site=%d", site.ID)},
		"uptime:1":                        {nil, "/monitoring/uptime", ""},
		"uptime:2":                        {&site.ID, fmt.Sprintf("/sites/%d/logs?log=error", site.ID), fmt.Sprintf("/sites/%d/logs?log=error", site.ID)},
		"metric:space.root.used":          {nil, "/monitoring", ""},
		"metric:temp.cpu":                 {nil, "/monitoring", ""},
		"metric:memory.used":              {nil, "/system/processes", ""},
		"metric:pressure.io.full":         {nil, "/system/processes", ""},
		"metric:site.shop.oom_kills":      {nil, fmt.Sprintf("/sites/%d/settings", site.ID), ""},
		"metric:site.gone.oom_kills":      {nil, "", ""},
		"metric:stack.game.oom_kills":     {nil, fmt.Sprintf("/docker/%d", stack.ID), ""},
		"metric:service.nginx.oom_kills":  {nil, "/system", ""},
		fmt.Sprintf("backup:%d", site.ID): {&site.ID, fmt.Sprintf("/backups?site=%d", site.ID), ""}, // viewers have no backups page
		"changeset:9":                     {nil, "/agents", ""},
		"mail:signin":                     {nil, "/system/mail", ""},
		"mail-limit:shop":                 {&site.ID, "/system/mail", ""},
		"quota:off":                       {nil, "/system/storage-limits", ""},
		"something:else":                  {nil, "", ""},
	}
	for key, c := range cases {
		if err := jobs.RaiseAlert(t.Context(), a.deps(), jobs.Alert{Key: key, Severity: "warning", Title: key, SiteID: c.siteID}); err != nil {
			t.Fatal(err)
		}
	}
	pages := func(p *person) map[string]string {
		out := map[string]string{}
		for _, alert := range p.list("/alerts?open=true") {
			page, _ := alert["page"].(string)
			out[alert["title"].(string)] = page
		}
		return out
	}
	admin, viewer := pages(a.as(auth.RoleAdmin)), pages(a.as(auth.RoleViewer, site.ID))
	for key, c := range cases {
		if admin[key] != c.admin || viewer[key] != c.viewer {
			t.Errorf("%s: %q for an admin, %q for a viewer", key, admin[key], viewer[key])
		}
	}
}

func TestAlertOfChange(t *testing.T) {
	a := newTestAPI(t)
	owner := a.as(auth.RoleOwner)
	set := func(state string, expires time.Duration) int64 {
		t.Helper()
		id, err := a.Store.CreateChangeSet(t.Context(), db.CreateChangeSetParams{UserID: owner.user.ID, Tool: "run_backup", Tier: "reversible", Hash: []byte("x"), Base: []byte("x"), ExpiresAt: time.Now().Add(expires).Unix(), CreatedAt: 1})
		if err == nil {
			_, err = a.Store.DB.ExecContext(t.Context(), "UPDATE change_sets SET state = ? WHERE id = ?", state, id)
		}
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	set("pending", -time.Minute)
	set("rejected", time.Minute)
	set("pending", time.Hour)
	first := set("pending", time.Minute)
	if err := jobs.RaiseAlert(t.Context(), a.deps(), jobs.Alert{Key: jobs.ChangeAlertKey(owner.user.ID), Severity: "info", Title: "waiting"}); err != nil {
		t.Fatal(err)
	}
	got := owner.list("/alerts?open=true")
	if want := fmt.Sprintf("/agents?change=%d", first); len(got) != 1 || got[0]["page"] != want {
		t.Fatalf("%v, want %s", got, want)
	}
}
