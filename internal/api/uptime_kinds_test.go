package api

import (
	"testing"

	"bulwarkcp/internal/auth"
)

func TestUptimeKinds(t *testing.T) {
	a := newTestAPI(t)
	a.enable("uptime")
	mine := a.site("mine")
	dev, admin := a.as(auth.RoleDeveloper, mine.ID), a.as(auth.RoleAdmin)
	check := func(kind, url string, site any, options map[string]any) map[string]any {
		return map[string]any{"kind": kind, "url": url, "keyword": "x", "interval_s": 60, "enabled": true, "site_id": site, "options": options, "alert_after": 2}
	}
	for _, bad := range []map[string]any{
		check("tcp", "mine.test", mine.ID, nil), check("tcp", "mine.test:0", mine.ID, nil), check("tcp", "mine.test:70000", mine.ID, nil), check("tcp", "127.0.0.1:22", mine.ID, nil),
		check("tcp", "[::1]:22", mine.ID, nil), check("tcp", "[fe80::1%eth0]:22", mine.ID, nil), check("tcp", "localhost:22", mine.ID, nil), check("tcp", "http://mine.test:80", mine.ID, nil),
		check("tcp", "a.test,b.test:80", mine.ID, nil), check("certificate", "https://mine.test", mine.ID, nil), check("certificate", "*.mine.test", mine.ID, nil),
		check("certificate", "10.0.0.1", mine.ID, nil), check("file", "../x", mine.ID, nil), check("file", "/etc/passwd", mine.ID, nil), check("file", ".", mine.ID, nil),
		check("file", "a.sql", mine.ID, map[string]any{"min_bytes": 9, "max_bytes": 3}), check("file", "a.sql", mine.ID, map[string]any{"max_age_minutes": -1}),
		check("file", "a.sql", mine.ID, map[string]any{"min_bytes": -1}), check("certificate", "mine.test", mine.ID, map[string]any{"warn_days": 0}),
		check("certificate", "mine.test", mine.ID, map[string]any{"warn_days": 91}), check("ping", "mine.test", mine.ID, nil),
	} {
		dev.want(422, "invalid", "POST", "/uptime", bad)
	}
	admin.want(422, "invalid", "POST", "/uptime", check("file", "a.sql", nil, nil))

	id := itoa(int(dev.want(200, "", "POST", "/uptime", check("tcp", "MINE.test:25565", mine.ID, map[string]any{"own_ports": true}))["id"].(float64)))
	dev.want(200, "", "POST", "/uptime", check("certificate", "mine.test", mine.ID, nil))
	dev.want(200, "", "POST", "/uptime", check("certificate", "[2606:4700::1111]:853", mine.ID, map[string]any{"warn_days": 3}))
	dev.want(200, "", "POST", "/uptime", check("file", "backups/a.sql", mine.ID, map[string]any{"max_age_minutes": 60, "warn_days": 9}))
	want := []string{
		`tcp mine.test:25565  {} 2`, `certificate mine.test:443  {"warn_days":14} 2`, `certificate [2606:4700::1111]:853  {"warn_days":3} 2`, `file backups/a.sql  {"max_age_minutes":60} 2`,
	}
	rows, err := a.Store.ListUptimeChecks(t.Context())
	if err != nil || len(rows) != len(want) {
		t.Fatalf("%+v %v", rows, err)
	}
	for _, w := range want {
		if a.number("SELECT count(*) FROM uptime_checks WHERE kind || ' ' || url || ' ' || keyword || ' ' || options || ' ' || alert_after = ?", w) != 1 {
			t.Errorf("missing %s in %+v", w, rows)
		}
	}
	// Only as long as an administrator was the last to save it.
	own := func(want int) {
		t.Helper()
		if got := a.number("SELECT count(*) FROM uptime_checks WHERE id = " + id + " AND options LIKE '%own_ports%'"); got != want {
			t.Errorf("own ports: %d, want %d", got, want)
		}
	}
	admin.want(204, "", "PUT", "/uptime/"+id, check("tcp", "mine.test:25565", mine.ID, nil))
	own(1)
	dev.want(204, "", "PUT", "/uptime/"+id, check("tcp", "mine.test:22", mine.ID, nil))
	own(0)
	for _, row := range dev.list("/uptime") {
		if row["alert_after"] != 2.0 || row["kind"] == nil || row["kind"] == "file" && row["options"].(map[string]any)["max_age_minutes"] != 60.0 {
			t.Errorf("%v", row)
		}
	}
}

func TestPHPSettingsAreChecked(t *testing.T) {
	a := newTestAPI(t)
	site := a.phpSite("shop", "8.4", "")
	admin := a.as(auth.RoleAdmin)
	path := sitePathOf(site, "")
	config := admin.want(200, "", "GET", path, nil)["config"].(map[string]any)
	php := config["php"].(map[string]any)
	for _, zone := range []string{"Europe/Atlantis", "Europe/Berlin\"\nx", "../etc/passwd", "Local"} {
		php["timezone"] = zone
		if got := admin.want(422, "invalid", "PUT", path, map[string]any{"config": config}); got["field"] != "config.php.timezone" && got["field"] != "php.timezone" {
			t.Errorf("%q: %v", zone, got)
		}
	}
	php["timezone"] = ""
	for field, value := range map[string]int{"max_input_vars": -1, "session_minutes": 525601} {
		php[field] = value
		admin.want(422, "invalid", "PUT", path, map[string]any{"config": config})
		php[field] = 0
	}
	php["timezone"], php["max_input_vars"], php["session_minutes"], php["opcache"] = "Europe/Berlin", 5000, 90, false
	admin.want(202, "", "PUT", path, map[string]any{"config": config})
	if got := a.config(site.ID).Php; deref(got.Timezone) != "Europe/Berlin" || deref(got.SessionMinutes) != 90 || got.Opcache == nil || *got.Opcache {
		t.Errorf("%+v", got)
	}
}
