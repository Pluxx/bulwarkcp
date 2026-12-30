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
	foreign := a.site("foreign")
	a.exec("UPDATE change_sets SET site_id = ?", foreign.ID)
	p := auth.Principal{User: db.User{ID: owner.user.ID}}
	if maySeeChange(&p, db.ChangeSet{UserID: owner.user.ID, SiteID: &foreign.ID}) {
		t.Error("a change of a site that the person lost is still shown")
	}
	dev := a.as(auth.RoleDeveloper, foreign.ID)
	a.exec("UPDATE change_sets SET user_id = ?", dev.user.ID)
	shown := func() int {
		list, err := a.Store.ListChangeSets(t.Context(), db.ListChangeSetsParams{AllSites: 0, UserID: dev.user.ID})
		if err != nil {
			t.Fatal(err)
		}
		return len(list)
	}
	if shown() == 0 {
		t.Error("the list is empty although the person has the site")
	}
	a.exec("DELETE FROM site_grants")
	if n := shown(); n != 0 {
		t.Errorf("the list shows %d changes of a site that the person lost", n)
	}
}
