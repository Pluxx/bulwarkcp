package api

import (
	"errors"
	"testing"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/siteconf"
	"bulwarkcp/internal/store/db"
)

func mailInput(change ...any) map[string]any {
	in := map[string]any{"host": "smtp.example.com", "port": 587, "security": "starttls", "username": "me", "password": "s3cret", "sender": "server@example.com", "hourly_limit": 50}
	for i := 0; i+1 < len(change); i += 2 {
		in[change[i].(string)] = change[i+1]
		if change[i+1] == nil {
			delete(in, change[i].(string))
		}
	}
	return in
}

func TestMailSettings(t *testing.T) {
	a, agent := newSystemAPI(t)
	owner, admin := a.as(auth.RoleOwner), a.as(auth.RoleAdmin)
	admin.want(403, "feature_off", "GET", "/mail", nil)
	if err := features.Set(t.Context(), a.Store, "mail", true); err != nil {
		t.Fatal(err)
	}
	site, err := a.Store.CreateSite(t.Context(), db.CreateSiteParams{Name: "shop", Config: "{}"})
	if err != nil {
		t.Fatal(err)
	}
	agent.set("mail.status", ops.MailStatusOut{Sites: []ops.MailCount{{Site: "shop", Sent: 4, Refused: 1}, {Site: "gone", Sent: 9}}})
	if got := admin.want(200, "", "GET", "/mail", nil); got["port"] != 587.0 || got["password_set"] != false || len(got["sites"].([]any)) != 1 {
		t.Errorf("before anything is stored: %v", got)
	}
	put := func(status int, field string, in map[string]any) {
		t.Helper()
		code := ""
		if status == 422 {
			code = "invalid"
		}
		if got := owner.want(status, code, "PUT", "/mail", in); field != "" && got["field"] != field {
			t.Errorf("%v", got)
		}
	}
	password := func() string {
		t.Helper()
		row, err := a.Store.GetMailRelay(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if len(row.PasswordEnc) == 0 {
			return ""
		}
		text, err := a.Box.Open(jobs.MailPasswordLabel, row.PasswordEnc)
		if err != nil {
			t.Fatal(err)
		}
		return string(text)
	}
	put(422, "password", mailInput("password", nil))
	put(202, "", mailInput())
	put(202, "", mailInput("password", nil, "port", 465, "security", "tls"))
	if password() != "s3cret" {
		t.Error("the password was not kept")
	}
	// Whoever may change the server could otherwise have the stored password sent to their own.
	put(422, "password", mailInput("password", nil, "host", "smtp.evil.example"))
	put(422, "password", mailInput("password", nil, "username", "other"))
	for field, value := range map[string]any{"host": "*.example.com", "port": 0, "security": "none", "sender": "me", "hourly_limit": 0, "password": "a\nb", "username": "a\r\nb"} {
		put(422, field, mailInput(field, value))
	}
	got := admin.want(200, "", "GET", "/mail", nil)
	if got["password_set"] != true || got["password"] != nil || got["sites"].([]any)[0].(map[string]any)["site_id"] != float64(site.ID) {
		t.Errorf("%v", got)
	}
	put(202, "", mailInput("password", nil, "username", ""))
	if password() != "" {
		t.Error("the password stays without its user name")
	}
	admin.want(403, "", "PUT", "/mail", mailInput())
}

func TestMailTestGoesToTheOwnerOnly(t *testing.T) {
	a, agent := newSystemAPI(t)
	if err := features.Set(t.Context(), a.Store, "mail", true); err != nil {
		t.Fatal(err)
	}
	owner := a.as(auth.RoleOwner)
	agent.set("mail.test", ops.MailTestOut{})
	owner.want(204, "", "POST", "/mail/test", nil)
	agent.set("mail.test", proto.Errorf("failed", "The name of the mail provider could not be found."))
	if got := owner.want(502, "send_failed", "POST", "/mail/test", nil); got["message"] != "The name of the mail provider could not be found." {
		t.Errorf("%v", got)
	}
	agent.set("mail.test", proto.Errorf("conflict", "x"))
	owner.want(409, "conflict", "POST", "/mail/test", nil)
	owner.want(429, "too_many", "POST", "/mail/test", nil)
	a.as(auth.RoleAdmin).want(403, "", "POST", "/mail/test", nil)
}

func TestOnlyAdminsLetSitesSend(t *testing.T) {
	a := newTestAPI(t)
	c := siteConfigInput("shop.test")
	site, err := a.Store.CreateSite(t.Context(), db.CreateSiteParams{Name: "shop", Config: toJSON(c)})
	if err != nil {
		t.Fatal(err)
	}
	c["mail"] = true
	body := map[string]any{"config": c}
	a.as(auth.RoleDeveloper, site.ID).want(403, "forbidden", "PUT", sitePathOf(site, ""), body)
	admin := a.as(auth.RoleAdmin)
	admin.want(202, "", "PUT", sitePathOf(site, ""), body)
	// Nobody but administrators and customers creates sites. An administrator's agent isn't one.
	agent := toolCaller{who: &auth.Principal{User: admin.user, Token: &db.ApiToken{AgentID: new(int64(1))}}, base: &request{}}.as(t.Context())
	for name, change := range map[string]func(*apigen.SiteConfig){
		"mail": func(c *apigen.SiteConfig) { c.Mail = new(true) }, "limits": func(c *apigen.SiteConfig) { c.Limits.MemoryMb = 9999 },
		"cache": func(c *apigen.SiteConfig) { c.RedisMb = 64 },
	} {
		next := siteconf.Default()
		next.Domains, next.PhpVersion = []string{"new.test"}, "8.4"
		change(&next)
		var refused *Problem
		_, err := a.CreateSite(agent, apigen.CreateSiteRequestObject{Body: &apigen.SiteCreate{Name: "new", Config: next}})
		if !errors.As(err, &refused) || refused.Status != 403 {
			t.Errorf("%s: %v", name, err)
		}
	}
	config := siteconf.Default()
	config.Mail = new(true)
	withoutPerformance(&config)
	if config.Mail != nil {
		t.Error("a copy sends mail, too")
	}
}

func TestQuotaStatus(t *testing.T) {
	a, agent := newSystemAPI(t)
	admin := a.as(auth.RoleAdmin)
	admin.want(403, "feature_off", "GET", "/system/quota", nil)
	if err := features.Set(t.Context(), a.Store, "quota", true); err != nil {
		t.Fatal(err)
	}
	agent.set("quota.status", ops.QuotaStatusOut{Problem: "kernel", Sites: []ops.QuotaUse{}})
	if got := admin.want(200, "", "GET", "/system/quota", nil); got["problem"] != "kernel" || got["active"] != false {
		t.Errorf("%v", got)
	}
}
