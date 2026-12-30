package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/siteconf"
	"bulwarkcp/internal/store/db"
)

func customerSite(name string, change func(*apigen.SiteConfig)) map[string]any {
	c := siteconf.Default()
	c.Kind, c.Domains, c.PhpVersion = "static", []string{name + ".customer.test"}, ""
	if change != nil {
		change(&c)
	}
	return map[string]any{"name": name, "config": c, "certificate": false}
}

func TestCustomerReachesOnlyWhatIsMarked(t *testing.T) {
	a := newTestAPI(t)
	own, foreign := a.site("own"), a.site("foreign")
	p := a.as(auth.RoleCustomer, own.ID)
	for name, op := range permissions {
		if op.Role == auth.RolePublic || op.Customer {
			continue
		}
		method, path, _ := strings.Cut(op.Route, " ")
		path = strings.NewReplacer("{site_id}", fmt.Sprint(own.ID), "{id}", "1", "{name}", "x", "{minutes}", "1").Replace(path)
		if strings.Contains(path, "{") {
			path = strings.NewReplacer("{", "", "}", "").Replace(path)
		}
		var body any
		if op.Body != nil {
			body = map[string]any{}
		}
		if code := p.do(method, path, body).Code; code != http.StatusForbidden && code != http.StatusUnprocessableEntity {
			t.Errorf("%s: %d", name, code)
		} else if code == http.StatusUnprocessableEntity && op.Body == nil {
			t.Errorf("%s was let in: %d", name, code)
		}
	}
	for _, id := range []int64{foreign.ID} {
		for _, path := range []string{"", "/files", "/env", "/ssh-keys", "/cron", "/logs", "/backups"} {
			if code := p.do("GET", fmt.Sprintf("/sites/%d%s", id, path), nil).Code; code != http.StatusNotFound {
				t.Errorf("foreign site%s: %d", path, code)
			}
		}
	}
}

func TestCustomerCreatesSitesWithinTheLimits(t *testing.T) {
	a := newTestAPI(t)
	a.site("foreign")
	p := a.as(auth.RoleCustomer)
	refused := map[string]func(*apigen.SiteConfig){
		"snippet":  func(c *apigen.SiteConfig) { c.Snippet = "add_header X-A b;" },
		"proxy":    func(c *apigen.SiteConfig) { c.Kind, c.Port = "proxy", 9000 },
		"app":      func(c *apigen.SiteConfig) { c.Kind, c.Port, c.Command = "app", 9000, []string{"node", "x.js"} },
		"redis":    func(c *apigen.SiteConfig) { c.RedisMb = 64 },
		"wildcard": func(c *apigen.SiteConfig) { c.Domains = []string{"*.customer.test"} },
	}
	for name, change := range refused {
		if res := p.do("POST", "/sites", customerSite("bad", change)); res.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s: %d %s", name, res.Code, res.Body)
		}
	}
	for i, name := range []string{"one", "two", "three"} {
		res := p.do("POST", "/sites", customerSite(name, func(c *apigen.SiteConfig) { c.Limits.MemoryMb = 9999 }))
		if want := map[bool]int{true: http.StatusAccepted, false: http.StatusForbidden}[i < 2]; res.Code != want {
			t.Fatalf("site %d: %d %s", i, res.Code, res.Body)
		}
	}
	var sites []apigen.SiteSummary
	if err := json.Unmarshal(p.do("GET", "/sites", nil).Body.Bytes(), &sites); err != nil || len(sites) != 2 {
		t.Fatal(sites, err)
	}
	stored, err := a.Store.GetSite(t.Context(), sites[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	c, err := siteconf.Parse(stored)
	if err != nil || c.Limits.MemoryMb != 256 || c.Limits.CPUPercent != 50 {
		t.Fatal(c.Limits, err)
	}
	c.Limits.MemoryMb = 1024
	if code := p.do("PUT", fmt.Sprintf("/sites/%d", stored.ID), map[string]any{"config": c}).Code; code != http.StatusForbidden {
		t.Errorf("a customer raised a limit: %d", code)
	}
	c.Limits.MemoryMb, c.Kind, c.Port = 256, "proxy", 9000
	if code := p.do("PUT", fmt.Sprintf("/sites/%d", stored.ID), map[string]any{"config": c}).Code; code != http.StatusUnprocessableEntity {
		t.Errorf("a customer made a proxy: %d", code)
	}
	for field, change := range map[string]func(c *apigen.SiteConfig){
		"upload_mb": func(c *apigen.SiteConfig) { c.UploadMb = new(10240) }, "streaming": func(c *apigen.SiteConfig) { c.Streaming = new(true) },
	} {
		body := customerSite("own", change)
		if out := p.want(422, "invalid", "PUT", fmt.Sprintf("/sites/%d", stored.ID), body); out["field"] != field {
			t.Errorf("%s: %v", field, out)
		}
	}
}

func TestPanelNameBelongsToNoSite(t *testing.T) {
	a := newTestAPI(t)
	if err := a.Store.SetSetting(t.Context(), db.SetSettingParams{Key: "hostname", Value: "panel.host.test"}); err != nil {
		t.Fatal(err)
	}
	named := func(name string) map[string]any {
		return customerSite("site", func(c *apigen.SiteConfig) { c.Domains = []string{name} })
	}
	if res := a.as(auth.RoleAdmin).do("POST", "/sites", named("panel.host.test")); res.Code != http.StatusUnprocessableEntity {
		t.Error("the panel's own name", res.Code, res.Body)
	}
	p := a.as(auth.RoleCustomer)
	for _, name := range []string{"host.test", "x.panel.host.test"} {
		if res := p.do("POST", "/sites", named(name)); res.Code != http.StatusUnprocessableEntity {
			t.Error(name, res.Code, res.Body)
		}
	}
}

func TestCustomerStorageCountsBackups(t *testing.T) {
	a := newTestAPI(t)
	site := a.site("own")
	p := a.as(auth.RoleCustomer, site.ID)
	a.exec("UPDATE sites SET disk_bytes = ? WHERE id = ?", 60<<20, site.ID)
	if res := p.do("POST", "/sites", customerSite("fits", nil)); res.Code != http.StatusAccepted {
		t.Fatal(res.Code, res.Body)
	}
	a.exec("INSERT INTO backup_targets (id, name, repository, password_enc, created_at) VALUES (1, 'local', 'local:x', x'00', 1)")
	a.exec("INSERT INTO backup_plans (site_id, target_id, stored_bytes) VALUES (?, 1, ?)", site.ID, 40<<20)
	res := p.do("POST", fmt.Sprintf("/sites/%d/backups", site.ID), nil)
	if res.Code != http.StatusForbidden || !strings.Contains(res.Body.String(), "customer_limit") {
		t.Fatal(res.Code, res.Body)
	}
	for path, body := range map[string]any{"/composer": map[string]any{"install": true}, "/wordpress/updates": map[string]any{"install": "all"}} { // each one leaves more files
		if res := p.do("POST", fmt.Sprintf("/sites/%d%s", site.ID, path), body); res.Code != http.StatusForbidden || !strings.Contains(res.Body.String(), "customer_limit") {
			t.Error(path, res.Code, res.Body)
		}
	}
	rollBack := func(wanted int) {
		t.Helper()
		if res := p.do("POST", fmt.Sprintf("/sites/%d/git/rollback", site.ID), map[string]any{"release": "20260101000000"}); res.Code != wanted {
			t.Error("rollback", res.Code, res.Body)
		}
	}
	rollBack(http.StatusAccepted)
	a.exec("INSERT INTO settings (key, value) VALUES ('back_up_first', '1')")
	rollBack(http.StatusForbidden) // it would save a backup first
	var d apigen.Dashboard
	if err := json.Unmarshal(p.do("GET", "/dashboard", nil).Body.Bytes(), &d); err != nil || d.Customer == nil || d.Customer.DiskBytes != 100<<20 || d.Customer.BackupBytes != 40<<20 || d.Now != nil {
		t.Fatalf("%+v %v", d, err)
	}
}

func TestOwnerManagesCustomer(t *testing.T) {
	a := newTestAPI(t)
	site, special := a.site("own"), a.site("special")
	c := siteconf.Default()
	c.Kind, c.Domains = "static", []string{"own.test"}
	c.Limits = customerLimits(db.Customer{MemoryMb: 256, CpuPercent: 50})
	a.exec("UPDATE sites SET config = ? WHERE id = ?", toJSON(c), site.ID)
	owner, p := a.as(auth.RoleOwner), a.as(auth.RoleCustomer, site.ID, special.ID)
	limits := map[string]any{"sites": 3, "databases": 3, "disk_mb": 0, "memory_mb": 512, "cpu_percent": 50, "shell": false}
	change := func(body map[string]any) int {
		return owner.do("PUT", fmt.Sprintf("/users/%d", p.user.ID), body).Code
	}
	if code := change(map[string]any{"role": "customer", "disabled": false, "site_ids": []int64{site.ID, special.ID}}); code != http.StatusUnprocessableEntity {
		t.Error("a customer without limits", code)
	}
	if code := change(map[string]any{"role": "customer", "disabled": true, "site_ids": []int64{site.ID, special.ID}, "customer": limits}); code != http.StatusNoContent {
		t.Fatal(code)
	}
	if n := a.number("SELECT count(*) FROM jobs WHERE kind = 'site.suspend'"); n != 2 {
		t.Error("suspended sites:", n)
	}
	if n := a.number("SELECT count(*) FROM jobs WHERE kind = 'site.apply' AND site_id = ?", site.ID); n != 1 {
		t.Error("the new memory limit reached no site")
	}
	if n := a.number("SELECT count(*) FROM jobs WHERE kind = 'site.apply' AND site_id = ?", special.ID); n != 0 {
		t.Error("a limit that an admin chose was replaced")
	}
	if code := p.do("GET", "/sites", nil).Code; code != http.StatusUnauthorized {
		t.Error("a disabled customer is still signed in", code)
	}
	if code := change(map[string]any{"role": "viewer", "disabled": false, "site_ids": []int64{site.ID}}); code != http.StatusNoContent {
		t.Fatal(code)
	}
	if n := a.number("SELECT count(*) FROM customers"); n != 0 {
		t.Error("the limits stayed after the change of the role")
	}
}

func TestCustomerKeepsNoRightsOfOthers(t *testing.T) {
	a := newTestAPI(t)
	site := a.site("own")
	customer, err := a.Auth.PrincipalFor(t.Context(), a.user(auth.RoleCustomer, site.ID).ID)
	if err != nil {
		t.Fatal(err)
	}
	owner, err := a.Auth.PrincipalFor(t.Context(), a.user(auth.RoleOwner).ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []*auth.Principal{customer, owner.Within(customer), customer.Within(owner), customer.Limited([]int64{site.ID})} {
		if p.Role() != auth.RoleCustomer || p.Role().Has(auth.RoleViewer) || p.AllSites() {
			t.Error("a customer counts as", p.Role())
		}
	}
	if mayReceive(customer, db.Event{Type: "metrics"}) || !mayReceive(customer, db.Event{Type: "site", SiteID: &site.ID}) {
		t.Error("events of the server reach a customer")
	}
}

func TestCustomerCannotUndoWhatAnAdminDid(t *testing.T) {
	a := newTestAPI(t)
	site := a.site("own")
	admin, p := a.as(auth.RoleAdmin), a.as(auth.RoleCustomer, site.ID)
	for range 3 {
		p.want(202, "", "POST", fmt.Sprintf("/sites/%d/scan", site.ID), nil)
	}
	admin.want(202, "", "POST", fmt.Sprintf("/sites/%d/suspend", site.ID), nil)
	if n := a.number("SELECT count(*) FROM jobs WHERE state = 'queued'"); n != 1 {
		t.Error("jobs that delay the suspension:", n-1)
	}
	a.exec("UPDATE sites SET state = 'suspended' WHERE id = ?", site.ID)
	p.want(409, "conflict", "DELETE", fmt.Sprintf("/sites/%d", site.ID), nil)
	var jobs []apigen.Job
	if err := json.Unmarshal(p.do("GET", "/jobs", nil).Body.Bytes(), &jobs); err != nil || len(jobs) != 4 || jobs[0].Actor != "Administrator" || jobs[3].Actor != p.user.Email {
		t.Fatal(jobs, err)
	}
}

func TestCustomerDomains(t *testing.T) {
	a := newTestAPI(t)
	other := a.site("other")
	a.exec(`UPDATE sites SET config = '{"kind":"static","domains":["shop.victim.co.uk"]}' WHERE id = ?`, other.ID)
	a.exec("INSERT INTO retired_names (name) VALUES ('former')")
	p := a.as(auth.RoleCustomer)
	for name, domain := range map[string]string{"ending": "co.uk", "hosted": "github.io", "sibling": "mail.victim.co.uk", "former": "free.example"} {
		body := customerSite(name, func(c *apigen.SiteConfig) { c.Domains = []string{domain} })
		p.want(422, "invalid", "POST", "/sites", body)
	}
	p.want(202, "", "POST", "/sites", customerSite("fine", func(c *apigen.SiteConfig) { c.Domains = []string{"other.co.uk", "www.other.co.uk"} }))
	p.want(202, "", "POST", "/sites", customerSite("fine2", func(c *apigen.SiteConfig) { c.Domains = []string{"blog.other.co.uk"} }))
}

func TestCustomerQueueIsLimited(t *testing.T) {
	a := newTestAPI(t)
	site := a.site("own")
	p := a.as(auth.RoleCustomer, site.ID)
	for range customerJobs {
		p.want(202, "", "POST", fmt.Sprintf("/sites/%d/scan", site.ID), nil)
	}
	p.want(429, "too_many", "POST", fmt.Sprintf("/sites/%d/scan", site.ID), nil)
}

func TestNewSitesCountTowardsTheCertificatesOfADay(t *testing.T) {
	a := newTestAPI(t)
	p := a.as(auth.RoleCustomer)
	for range jobs.CustomerCertificates {
		a.exec("INSERT INTO jobs (kind, title, args_enc, state, user_id, actor, created_at) VALUES ('certificate.issue', '', x'', 'done', ?, '', unixepoch())", p.user.ID)
	}
	site := customerSite("one", nil)
	site["certificate"] = true
	if got := p.want(422, "invalid", "POST", "/sites", site); got["field"] != "certificate" {
		t.Errorf("%v", got)
	}
	site["certificate"] = false
	p.want(202, "", "POST", "/sites", site)
}

// A change of the customer that fails later must not bring the old limits back.
func TestLoweredLimitsHaveNoWayBack(t *testing.T) {
	a := newTestAPI(t)
	site := a.site("shop")
	owner, p := a.as(auth.RoleOwner), a.as(auth.RoleCustomer, site.ID)
	a.exec("UPDATE sites SET state = 'active', config = json_set(config, '$.limits', json(?))", toJSON(customerLimits(db.Customer{MemoryMb: 256, CpuPercent: 50})))
	a.exec("UPDATE customers SET memory_mb = 256, cpu_percent = 50")
	worker := map[string]any{"name": "mails", "command": []string{"php", "work.php"}, "count": 1, "memory_mb": 100}
	big := map[string]any{"name": "images", "command": []string{"php", "work.php"}, "count": 1, "memory_mb": 156}
	a.exec("UPDATE sites SET config = json_set(config, '$.workers', json(?))", toJSON([]any{worker, big}))
	path := fmt.Sprintf("/users/%d", p.user.ID)
	owner.want(204, "", "PUT", path, map[string]any{"role": "customer", "disabled": false, "site_ids": []int64{site.ID},
		"customer": map[string]any{"sites": 2, "databases": 1, "disk_mb": 100, "memory_mb": 128, "cpu_percent": 25, "shell": false}})
	if n := a.number("SELECT count(*) FROM jobs WHERE kind = 'site.apply'"); n != 1 {
		t.Fatal("jobs that apply the limits:", n)
	}
	if left := a.number("SELECT json_array_length(config, '$.workers') FROM sites"); left != 1 {
		t.Error("workers that fit into the lower limits:", left)
	}
	var sealed []byte
	if err := a.Store.DB.QueryRowContext(t.Context(), "SELECT args_enc FROM jobs WHERE kind = 'site.apply'").Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	var args jobs.SiteArgs
	if err := a.Box.OpenJSON("job", sealed, &args); err != nil || args.Previous != "" {
		t.Error("it can go back to the old limits:", args, err)
	}
}

func TestSitesFollowTheCustomer(t *testing.T) {
	a := newTestAPI(t)
	running, stopped := a.site("running"), a.site("stopped")
	a.exec("UPDATE sites SET state = 'suspended' WHERE id = ?", stopped.ID)
	a.exec("UPDATE sites SET state = 'active' WHERE id = ?", running.ID)
	owner, p := a.as(auth.RoleOwner), a.as(auth.RoleCustomer, running.ID, stopped.ID)
	path := fmt.Sprintf("/users/%d", p.user.ID)
	body := map[string]any{"role": "customer", "disabled": true, "site_ids": []int64{running.ID, stopped.ID},
		"customer": map[string]any{"sites": 2, "databases": 1, "disk_mb": 100, "memory_mb": 256, "cpu_percent": 50, "shell": false}}
	owner.want(204, "", "PUT", path, body)
	a.exec("UPDATE sites SET state = 'suspended'")
	body["disabled"] = false
	owner.want(204, "", "PUT", path, body)
	if n := a.number("SELECT count(*) FROM jobs WHERE kind = 'site.resume' AND site_id = ?", running.ID); n != 1 {
		t.Error("the site of the customer stayed offline")
	}
	if n := a.number("SELECT count(*) FROM jobs WHERE kind = 'site.resume' AND site_id = ?", stopped.ID); n != 0 {
		t.Error("a site that an admin suspended came back")
	}
	a.exec("DELETE FROM jobs")
	a.exec("UPDATE sites SET state = 'active'")
	owner.want(204, "", "DELETE", path, nil)
	if n := a.number("SELECT count(*) FROM jobs WHERE kind = 'site.suspend'"); n != 2 {
		t.Error("sites without a customer stay online:", n)
	}
}

func TestAccountBecomesDisabledCustomer(t *testing.T) {
	a := newTestAPI(t)
	site := a.site("own")
	a.exec("UPDATE sites SET state = 'active'")
	owner, p := a.as(auth.RoleOwner), a.as(auth.RoleDeveloper, site.ID)
	path := fmt.Sprintf("/users/%d", p.user.ID)
	body := map[string]any{"role": "customer", "disabled": true, "site_ids": []int64{site.ID},
		"customer": map[string]any{"sites": 2, "databases": 1, "disk_mb": 100, "memory_mb": 256, "cpu_percent": 50, "shell": false}}
	a.exec("INSERT INTO ai_agents (name, owner_id, policy, created_at) VALUES ('app', ?, '', 1)", p.user.ID)
	if err := a.Store.CreateAgentConnection(t.Context(), db.CreateAgentConnectionParams{AgentID: int64(a.number("SELECT max(id) FROM ai_agents")), UserID: p.user.ID, CodeHash: []byte{}}); err != nil {
		t.Fatal(err)
	}
	owner.want(204, "", "PUT", path, body)
	if n := a.number("SELECT count(*) FROM jobs WHERE kind = 'site.suspend'"); n != 1 {
		t.Error("the site stays online:", n)
	}
	if n := a.number("SELECT count(*) FROM agent_connections"); n != 0 {
		t.Error("a connected AI app outlives the role")
	}
	body["disabled"] = false
	owner.want(204, "", "PUT", path, body)
	p.want(401, "", "GET", "/sites", nil) // the session from before must not come back
}

func TestCustomerSeesInstalledDatabases(t *testing.T) {
	a, agent := newSystemAPI(t)
	agent.set("service.list", map[string]any{"services": []map[string]any{{"name": "mariadb", "active": "active", "installed": true}}})
	for _, c := range a.as(auth.RoleCustomer).want(200, "", "GET", "/system", nil)["components"].([]any) {
		if c := c.(map[string]any); c["installed"] != (c["id"] == "mariadb") {
			t.Error(c)
		}
	}
}
