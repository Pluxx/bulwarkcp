package api

import (
	"fmt"
	"testing"

	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/store/db"
)

func TestDNSRecords(t *testing.T) {
	a := newTestAPI(t)
	admin := a.as(auth.RoleAdmin)
	account := admin.want(200, "", "POST", "/dns-accounts", map[string]any{"name": "main", "provider": "hetzner", "credentials": map[string]string{"token": "x"}})
	body := func(domain string) map[string]any {
		return map[string]any{"domain": domain, "dns_account_id": account["id"]}
	}
	a.as(auth.RoleDeveloper).want(403, "forbidden", "POST", "/dns-records", body("www.example.com"))
	admin.want(422, "invalid", "POST", "/dns-records", body("*.example.com"))
	admin.want(422, "invalid", "POST", "/dns-records", body("not a domain"))
	admin.want(422, "invalid", "POST", "/dns-records", map[string]any{"domain": "www.example.com", "dns_account_id": 99})
	admin.want(202, "", "POST", "/dns-records", body("WWW.example.com"))
	admin.want(422, "invalid", "POST", "/dns-records", body("www.example.com"))
	admin.want(409, "in_use", "DELETE", fmt.Sprintf("/dns-accounts/%v", account["id"]), nil)

	list, _ := admin.want(200, "", "GET", "/dns-records", nil)["records"].([]any)
	if len(list) != 1 || list[0].(map[string]any)["domain"] != "www.example.com" {
		t.Fatalf("list: %v", list)
	}
	one := fmt.Sprintf("/dns-records/%v", list[0].(map[string]any)["id"])
	admin.want(409, "running", "POST", one, nil) // the job of the creation still waits
	admin.want(204, "", "DELETE", one, nil)
	admin.want(404, "not_found", "DELETE", one, nil)
	admin.want(204, "", "DELETE", fmt.Sprintf("/dns-accounts/%v", account["id"]), nil)

	admin.want(403, "forbidden", "PUT", "/dns-records/lookup", map[string]any{"enabled": true})
	owner := a.as(auth.RoleOwner)
	owner.want(204, "", "PUT", "/dns-records/lookup", map[string]any{"enabled": true})
	if err := a.Store.SetSetting(t.Context(), db.SetSettingParams{Key: jobs.SettingServerIPs, Value: `["203.0.113.5"]`}); err != nil {
		t.Fatal(err)
	}
	owner.want(409, "in_use", "PUT", "/dns-records/lookup", map[string]any{"enabled": true})
	owner.want(204, "", "PUT", "/dns-records/lookup", map[string]any{"enabled": false})
}
