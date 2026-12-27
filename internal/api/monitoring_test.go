package api

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/metrics"
	"bulwarkcp/internal/notify"
	"bulwarkcp/internal/store/db"
	"bulwarkcp/internal/traffic"
)

func column(rows []map[string]any, key string) (out []string) {
	for _, r := range rows {
		s, _ := r[key].(string)
		out = append(out, s)
	}
	return out
}

func TestMetricsAccess(t *testing.T) {
	a := newTestAPI(t)
	mine := a.site("mine")
	a.site("other")
	dev, admin := a.as(auth.RoleDeveloper, mine.ID), a.as(auth.RoleAdmin)

	dev.want(403, "forbidden", "PUT", "/metrics/catalog", map[string]any{"enabled": []string{"load.1"}})
	admin.want(422, "invalid", "PUT", "/metrics/catalog", map[string]any{"enabled": []string{"no.such"}})
	if w := admin.do("PUT", "/metrics/catalog", map[string]any{"enabled": []string{"load.1", "site.mine.memory", "site.other.memory"}}); w.Code != 204 {
		t.Fatalf("select: %d %s", w.Code, w.Body)
	}
	if ids := column(dev.list("/metrics/catalog"), "id"); !slices.Contains(ids, "site.mine.memory") || slices.Contains(ids, "site.other.memory") {
		t.Fatalf("catalog of a developer: %v", ids)
	}

	now := time.Now().Unix()
	a.exec(`INSERT INTO metrics (at, sample) VALUES (?, '{"load.1":1.5,"site.mine.memory":10,"site.other.memory":20}')`, now-30)
	for _, path := range []string{"/metrics?hours=1", "/metrics?hours=1&ids=load.1,site.mine.memory,site.other.memory"} {
		series := dev.want(200, "", "GET", path, nil)["series"].(map[string]any)
		if len(series) != 2 || series["site.other.memory"] != nil || series["load.1"].([]any)[0] != 1.5 {
			t.Fatalf("%s: %v", path, series)
		}
	}
	if values := dev.want(200, "", "GET", "/dashboard", nil)["now"].(map[string]any); len(values) != 2 || values["site.other.memory"] != nil {
		t.Fatalf("dashboard: %v", values)
	}
	if values := admin.want(200, "", "GET", "/dashboard", nil); len(values["now"].(map[string]any)) != 3 || values["sites"] != 2.0 {
		t.Fatalf("dashboard of an admin: %v", values)
	}
}

func TestLimitedAccountsSeeNoDevices(t *testing.T) {
	for id, want := range map[string]bool{
		"disk.read": false, "disk.sda.read": true, "net.in": false, "net.backlog_drops": false, "net.eth0.in": true, "raid.md0.degraded": true,
		"space.root.used": false, "space.mnt_backup.used": true, "cpu.used": false, "site.disk.memory": false, "stack.game.memory": true,
	} {
		if metrics.OfDevice(id) != want {
			t.Errorf("%s: %v", id, !want)
		}
	}
	a := newTestAPI(t)
	devices := func(rows []map[string]any) bool { return slices.ContainsFunc(column(rows, "id"), metrics.OfDevice) }
	if devices(a.as(auth.RoleViewer, a.site("mine").ID).list("/metrics/catalog")) {
		t.Error("the catalog of a limited account names devices")
	}
	if got := withoutDevices(`{"at":5,"values":{"cpu.used":1.5,"disk.sda.read":2,"space.srv.used":3}}`); got != `{"at":5,"values":{"cpu.used":1.5}}` {
		t.Error(got)
	}
}

func TestMetricsOfADeletedSiteAreForgotten(t *testing.T) {
	a := newTestAPI(t)
	a.site("mine")
	a.exec(`INSERT INTO settings (key, value) VALUES ('metrics.enabled', '["site.gone.memory","stack.gone.memory","site.mine.absent","temp.absent"]')`)
	if w := a.as(auth.RoleAdmin).do("PUT", "/metrics/catalog", map[string]any{"enabled": []string{"load.1"}}); w.Code != 204 {
		t.Fatalf("select: %d %s", w.Code, w.Body)
	}
	if kept, err := metrics.Load(t.Context(), a.Store); err != nil || !slices.Equal(kept.Selected, []string{"load.1", "site.mine.absent", "temp.absent"}) {
		t.Fatalf("%v %v", kept.Selected, err)
	}
}

func TestLiveMetrics(t *testing.T) {
	a := newTestAPI(t)
	a.exec(`INSERT INTO settings (key, value) VALUES ('metrics.enabled', '["load.1","cpu.used"]')`)
	events, leave := a.Hub.Subscribe()
	defer leave()
	m := &a.monitor
	start := time.Now()
	m.until[usual], m.running = start.Add(3*time.Second), true
	for i := range 2 {
		if !a.sampleOnce(t.Context(), start.Add(time.Duration(i)*2*time.Second)) {
			t.Fatal("stopped although someone watches")
		}
		e := <-events
		var data struct {
			At     int64
			Values map[string]float64
		}
		if err := json.Unmarshal([]byte(e.Data), &data); err != nil || e.Type != "metrics" || e.ID != 0 || data.At == 0 {
			t.Fatalf("%+v %v", e, err)
		}
		if _, ok := data.Values["load.1"]; !ok {
			t.Fatalf("values: %v", data.Values)
		}
	}
	if a.sampleOnce(t.Context(), start.Add(4*time.Second)) || m.running {
		t.Fatal("still sampling although nobody watches")
	}
	clear(m.until[:])
	m.until[10], m.until[3], m.running, m.sampled = start.Add(time.Minute), start.Add(5*time.Second), true, time.Time{}
	sent := []int{}
	for second := range 21 { // two viewers, the faster one leaves after five seconds
		if !a.sampleOnce(t.Context(), start.Add(time.Duration(second)*time.Second)) {
			t.Fatal("stopped although someone watches")
		}
		select {
		case <-events:
			sent = append(sent, second)
		default:
		}
	}
	if !slices.Equal(sent, []int{0, 3, 13}) {
		t.Fatalf("samples after %v seconds", sent)
	}
	clear(m.until[:])
	m.running = false
	viewer := a.as(auth.RoleViewer)
	for range 3 { // three viewers, one sampler
		if w := viewer.do("POST", "/metrics/live", nil); w.Code != 204 {
			t.Fatalf("watch: %d %s", w.Code, w.Body)
		}
	}
	<-events
	select {
	case e := <-events:
		t.Fatalf("a second sampler runs: %+v", e)
	case <-time.After(200 * time.Millisecond):
	}
	m.mu.Lock()
	clear(m.until[:]) // lets the goroutine end
	m.mu.Unlock()
}

func TestAlertAccess(t *testing.T) {
	a := newTestAPI(t)
	mine, other := a.site("mine"), a.site("other")
	for title, site := range map[string]*int64{"mine": &mine.ID, "other": &other.ID, "server": nil} {
		if err := jobs.RaiseAlert(t.Context(), a.deps(), jobs.Alert{Key: title, Severity: "warning", Title: title, SiteID: site}); err != nil {
			t.Fatal(err)
		}
	}
	if got := column(a.as(auth.RoleViewer, mine.ID).list("/alerts?open=true"), "title"); len(got) != 1 || got[0] != "mine" {
		t.Fatalf("viewer: %v", got)
	}
	if err := jobs.ClearAlert(t.Context(), a.deps(), "mine"); err != nil {
		t.Fatal(err)
	}
	admin := a.as(auth.RoleAdmin)
	if open, all := admin.list("/alerts?open=true"), admin.list("/alerts"); len(open) != 2 || len(all) != 3 {
		t.Fatalf("admin: %d open of %d", len(open), len(all))
	}
}

func TestLastVisit(t *testing.T) {
	a := newTestAPI(t)
	admin, viewer := a.as(auth.RoleAdmin), a.as(auth.RoleViewer)
	last := func(p *person) any { return p.want(200, "", "GET", "/dashboard", nil)["last_visit"] }
	for range 2 {
		if last(admin) != nil {
			t.Error("the first visit has one before it")
		}
	}
	now := time.Now().Unix()
	a.exec("UPDATE visits SET seen_at = ?", now-7200)
	for _, at := range []int64{now - 9000, now - 60, now - 30} {
		a.exec("INSERT INTO audit (at, actor_type, actor, action, ok) VALUES (?, 'system', 'anonymous', 'Login', 0)", at)
	}
	for range 2 { // it stays the same for the whole visit
		if v, ok := last(admin).(map[string]any); !ok || v["at"] != float64(now-7200) || v["failed_sign_ins"] != 2.0 {
			t.Errorf("%v", v)
		}
	}
	if last(viewer) != nil {
		t.Error("a viewer hears of sign-ins")
	}
}

func TestAlertsRead(t *testing.T) {
	a := newTestAPI(t)
	mine := a.site("mine")
	raise := func(severity string) {
		t.Helper()
		for title, site := range map[string]*int64{"mine": &mine.ID, "server": nil} {
			if err := jobs.RaiseAlert(t.Context(), a.deps(), jobs.Alert{Key: title, Severity: severity, Title: title, SiteID: site}); err != nil {
				t.Fatal(err)
			}
		}
	}
	raise("warning")
	viewer, admin := a.as(auth.RoleViewer, mine.ID), a.as(auth.RoleAdmin)
	read := func(rows []map[string]any) (n int) {
		for _, row := range rows {
			if row["read"] == true {
				n++
			}
		}
		return n
	}
	var ids []any
	for _, row := range admin.list("/alerts") {
		ids = append(ids, row["id"])
	}
	for range 2 {
		viewer.want(204, "", "POST", "/alerts/read", map[string]any{"ids": append(ids, 999)})
	}
	var stored int
	if err := a.Store.DB.QueryRowContext(t.Context(), "SELECT count(*) FROM alert_reads").Scan(&stored); err != nil || stored != 1 {
		t.Errorf("%d are marked, also what the viewer can't see: %v", stored, err)
	}
	if read(viewer.list("/alerts?open=true")) != 1 || read(admin.list("/alerts")) != 0 {
		t.Error("what one has read counts for others, too")
	}
	if raise("warning"); read(viewer.list("/alerts")) != 1 {
		t.Error("the same alert is new again")
	}
	if raise("critical"); read(viewer.list("/alerts")) != 0 {
		t.Error("nobody notices that it got worse")
	}
}

func TestUptimeAccess(t *testing.T) {
	a := newTestAPI(t)
	mine, other := a.site("mine"), a.site("other")
	dev, admin := a.as(auth.RoleDeveloper, mine.ID), a.as(auth.RoleAdmin)
	check := func(url string, site any) map[string]any {
		return map[string]any{"url": url, "keyword": "", "interval_s": 60, "enabled": true, "site_id": site}
	}
	dev.want(403, "feature_off", "POST", "/uptime", check("https://mine.test/", mine.ID))
	a.exec("INSERT INTO settings (key, value) VALUES ('feature.uptime', '1')")
	for _, bad := range []map[string]any{
		check("https://other.test/", other.ID), check("https://mine.test/", nil), check("http://127.0.0.1/", mine.ID), check("http://[::ffff:10.0.0.1]/", mine.ID),
		check("https://mine.test:8443/", mine.ID), check("file:///etc/passwd", mine.ID), check("https://a:b@mine.test/", mine.ID),
	} {
		dev.want(422, "invalid", "POST", "/uptime", bad)
	}
	id := itoa(int(dev.want(200, "", "POST", "/uptime", check("https://mine.test/#x", mine.ID))["id"].(float64)))
	foreign := itoa(int(admin.want(200, "", "POST", "/uptime", check("https://other.test/", nil))["id"].(float64)))
	if got := column(dev.list("/uptime"), "url"); len(got) != 1 || got[0] != "https://mine.test/" {
		t.Fatalf("list: %v", got)
	}
	dev.want(404, "not_found", "PUT", "/uptime/"+foreign, check("https://mine.test/", mine.ID))
	dev.want(404, "not_found", "DELETE", "/uptime/"+foreign, nil)
	dev.want(422, "invalid", "PUT", "/uptime/"+id, check("https://mine.test/", other.ID))
	for range maxUptimePerSite - 1 {
		dev.want(200, "", "POST", "/uptime", check("https://mine.test/", mine.ID))
	}
	dev.want(409, "limit", "POST", "/uptime", check("https://mine.test/", mine.ID))
	admin.want(409, "limit", "PUT", "/uptime/"+foreign, check("https://other.test/", mine.ID)) // nor by moving one over
	dev.want(204, "", "PUT", "/uptime/"+id, check("https://mine.test/", mine.ID))
	admin.want(200, "", "POST", "/uptime", check("https://other.test/", other.ID))
	dev.want(204, "", "DELETE", "/uptime/"+id, nil)
}

func TestChannels(t *testing.T) {
	a := newTestAPI(t)
	admin := a.as(auth.RoleAdmin)
	input := func(config map[string]string) map[string]any {
		return map[string]any{"name": "Ops", "kind": "webhook", "config": config, "min_severity": "warning", "enabled": true}
	}
	a.as(auth.RoleDeveloper).want(403, "forbidden", "GET", "/channels", nil)
	admin.want(422, "invalid", "POST", "/channels", input(map[string]string{"url": "https://192.168.1.1/x"}))
	id := int64(admin.want(200, "", "POST", "/channels", input(map[string]string{"url": "https://example.com/s3cret", "secret": "key"}))["id"].(float64))
	path := "/channels/" + itoa(int(id))

	c, err := a.Store.GetChannel(t.Context(), id)
	if err != nil || strings.Contains(string(c.ConfigEnc), "s3cret") {
		t.Fatalf("stored readable: %v", err)
	}
	if w := admin.do("GET", "/channels", nil); strings.Contains(w.Body.String(), "s3cret") {
		t.Fatalf("shown: %s", w.Body)
	}

	var sent notify.Config
	var failure error
	original := sendMessage
	t.Cleanup(func() { sendMessage = original })
	sendMessage = func(_ context.Context, _ string, c notify.Config, _ notify.Message) error {
		sent = c
		return failure
	}
	admin.want(204, "", "PUT", path, input(map[string]string{})) // keeps the settings
	admin.want(204, "", "POST", path+"/test", nil)
	if sent["secret"] != "key" {
		t.Fatalf("settings after a change of the name: %v", sent)
	}
	admin.want(204, "", "PUT", path, input(map[string]string{"url": "https://evil.example/"}))
	failure = errors.New("There was no answer in time.") //nolint:staticcheck // a sentence for the user
	admin.want(502, "send_failed", "POST", path+"/test", nil)
	if sent["secret"] != "" {
		t.Fatal("an old secret went to a new address")
	}
	if got := column(admin.list("/channels"), "last_error"); got[0] != failure.Error() {
		t.Fatalf("last error: %v", got)
	}
	admin.want(204, "", "DELETE", path, nil)
	admin.want(404, "not_found", "DELETE", path, nil)
}

func TestLimitHoldsForRequestsAtOnce(t *testing.T) {
	a := newTestAPI(t)
	admin := a.as(auth.RoleAdmin)
	for range maxChannels - 1 {
		a.exec("INSERT INTO channels (name, kind, config_enc) VALUES ('x', 'webhook', x'')")
	}
	var asking sync.WaitGroup
	for range 8 {
		asking.Go(func() {
			admin.do("POST", "/channels", map[string]any{"name": "Ops", "kind": "webhook", "config": map[string]string{"url": "https://example.com/"}, "min_severity": "info", "enabled": true})
		})
	}
	asking.Wait()
	if n := a.number("SELECT count(*) FROM channels"); n != maxChannels {
		t.Errorf("%d channels", n)
	}
}

func TestTraffic(t *testing.T) {
	a := newTestAPI(t)
	mine := a.site("mine")
	hour := time.Now().Unix() / 3600 * 3600
	for _, h := range []int64{hour, hour - 30*3600} {
		if err := a.Store.AddTraffic(t.Context(), db.AddTrafficParams{SiteID: mine.ID, Hour: h, Requests: 4, S5xx: 1, MsTotal: 100}); err != nil {
			t.Fatal(err)
		}
	}
	for i, domain := range []string{"a.test", "b.test", "a.test"} {
		at := hour - int64(i)*traffic.Fine
		if err := a.Store.AddRequests(t.Context(), db.AddRequestsParams{SiteID: mine.ID, Step: traffic.Fine, At: at, Domain: domain, Requests: 2, S4xx: 1, MsTotal: 100}); err != nil {
			t.Fatal(err)
		}
	}
	viewer := a.as(auth.RoleViewer, mine.ID)
	path := "/sites/" + itoa(int(mine.ID)) + "/traffic"
	viewer.want(403, "feature_off", "GET", path, nil)
	if got := viewer.list("/sites")[0]["requests_24h"]; got != 0.0 {
		t.Fatalf("with the feature off: %v", got)
	}
	a.exec("INSERT INTO settings (key, value) VALUES ('feature.traffic', '1')")
	if got := viewer.list("/sites")[0]; got["requests_24h"] != 4.0 || got["errors_24h"] != 1.0 {
		t.Fatalf("list: %v", got)
	}
	byDomain := "/sites/" + itoa(int(mine.ID)) + "/requests"
	if got := viewer.want(200, "", "GET", byDomain, nil); len(got["points"].([]any)) != 3 || len(got["domains"].([]any)) != 2 || got["step"] != 300.0 {
		t.Fatalf("requests: %v", got)
	}
	if got := viewer.want(200, "", "GET", byDomain+"?domain=b.test", nil); len(got["points"].([]any)) != 1 || len(got["domains"].([]any)) != 2 {
		t.Fatalf("one domain: %v", got)
	}
	a.as(auth.RoleCustomer).want(404, "not_found", "GET", byDomain, nil)
	if hours := viewer.want(200, "", "GET", path, nil)["hours"].([]any); len(hours) != 1 || hours[0].(map[string]any)["avg_ms"] != 25.0 {
		t.Fatalf("hours: %v", hours)
	}
}

func TestUptimeAddressIsAName(t *testing.T) {
	for target, want := range map[string]string{
		"https://Example.COM/A?b=1#c":             "https://example.com/A?b=1",
		"http://9.9.9.9/":                         "http://9.9.9.9/",
		"https://Security\u00a0notice.evil.test/": "",
		"https://a%E2%80%AEb.test/":               "",
		"https://<b>.test/":                       "",
	} {
		if got, err := uptimeAddress(target); got != want || (err != nil) != (want == "") {
			t.Errorf("%q: %q, %v", target, got, err)
		}
	}
}

func TestServerTraffic(t *testing.T) {
	a := newTestAPI(t)
	admin := a.as(auth.RoleAdmin)
	if got := admin.want(200, "", "GET", "/metrics/traffic", nil); got["used"] != 0.0 || got["plan"].(map[string]any)["enabled"] != false || len(got["months"].([]any)) != 0 {
		t.Fatalf("%v", got)
	}
	plan := map[string]any{"enabled": true, "limit_gb": 1000, "received": true, "start_day": 15}
	a.as(auth.RoleDeveloper).want(403, "forbidden", "PUT", "/metrics/traffic", plan)
	admin.want(422, "invalid", "PUT", "/metrics/traffic", map[string]any{"enabled": true, "limit_gb": 1, "received": true, "start_day": 31})
	if w := admin.do("PUT", "/metrics/traffic", plan); w.Code != 204 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	a.exec(`INSERT INTO settings (key, value) VALUES ('server_traffic.months', '{"cards":{},"months":[{"start":1,"since":1,"received":9,"sent":9},{"start":2,"since":3,"received":10,"sent":5}]}')`)
	got := admin.want(200, "", "GET", "/metrics/traffic", nil)
	if first := got["months"].([]any)[0].(map[string]any); got["used"] != 15.0 || first["start"] != 2.0 || first["since"] != 3.0 || got["plan"].(map[string]any)["start_day"] != 15.0 {
		t.Fatalf("%v", got)
	}
}
