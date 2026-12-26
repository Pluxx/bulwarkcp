package jobs

import (
	"errors"
	"strings"
	"testing"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/sitemail"
	"bulwarkcp/internal/store/db"
)

func openKeys(t *testing.T, r *Run) map[string]bool {
	t.Helper()
	rows, err := r.Store.ListAlerts(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	for _, a := range rows {
		out[a.Key] = true
	}
	return out
}

func TestMailFeature(t *testing.T) {
	r, agent := newRun(t)
	newSite(t, r, "shop")
	var applied []map[string]any
	agent.on("mail.apply", func(in map[string]any) (any, error) {
		applied = append(applied, in)
		return ops.MailApplyOut{Failed: []string{"blog"}}, nil
	})
	counts := []ops.MailCount{{Site: "shop", Failed: 1, Refused: 2, LastError: sitemail.SignInFailed + ": x"}}
	agent.on("mail.status", func(map[string]any) (any, error) { return ops.MailStatusOut{Sites: counts}, nil })

	if err := errors.Join(checkMail(t.Context(), r.Deps), applyMail(t.Context(), r, struct{}{})); err != nil || agent.count("mail.status")+len(applied) != 0 {
		t.Fatalf("something happens although the feature is off: %v", err)
	}
	if err := switchOn(t.Context(), r, "mail"); err != nil || len(applied) != 0 { // nothing is stored yet
		t.Fatal(applied, err)
	}
	if err := r.Store.SetMailRelay(t.Context(), db.SetMailRelayParams{Host: "smtp.example.com", Port: 465, Security: "tls", Username: "me",
		PasswordEnc: r.Box.Seal(MailPasswordLabel, []byte("s3cret")), Sender: "a@example.com", HourlyLimit: 5}); err != nil {
		t.Fatal(err)
	}
	if err := applyMail(t.Context(), r, struct{}{}); err != nil || len(applied) != 1 || applied[0]["password"] != "s3cret" || applied[0]["enabled"] != true || !strings.Contains(r.Result, "blog") {
		t.Fatal(applied, err)
	}
	if err := checkMail(t.Context(), r.Deps); err != nil {
		t.Fatal(err)
	}
	if open := openKeys(t, r); !open["mail:signin"] || !open["mail-limit:shop"] {
		t.Errorf("%v", open)
	}
	counts = []ops.MailCount{{Site: "shop", Sent: 1}}
	if err := checkMail(t.Context(), r.Deps); err != nil || len(openKeys(t, r)) != 0 {
		t.Errorf("the alerts stay: %v", err)
	}
	if err := switchOff(t.Context(), r, "mail"); err != nil || applied[len(applied)-1]["enabled"] != false || features.Enabled(t.Context(), r.Store, "mail") {
		t.Errorf("%v %v", applied, err)
	}
	if _, err := r.Store.GetMailRelay(t.Context()); err != nil {
		t.Error("the settings are gone", err)
	}
}

func TestSenderNamesFollowWhoCanChangeASite(t *testing.T) {
	r, agent := newRun(t)
	agent.on("mail.status", func(map[string]any) (any, error) { return nil, errors.New("the numbers of a site can't be read") })
	broken := newSite(t, r, "broken")
	site := newSite(t, r, "shop")
	if err := features.Set(t.Context(), r.Store, "mail", true); err != nil {
		t.Fatal(err)
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := r.Store.DB.ExecContext(t.Context(), query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`UPDATE sites SET config = json_set(config, '$.mail', json('true'), '$.php_version', '8.4')`)
	exec(`UPDATE sites SET config = '[' WHERE id = ?`, broken.ID)
	var sent []any
	var refused error
	agent.on("site.apply", func(in map[string]any) (any, error) {
		sent, _ = in["site"].(map[string]any)["mail_domains"].([]any)
		return ops.SiteApplyOut{}, refused
	})
	check := func(what string, jobs int) {
		t.Helper()
		for range 2 {
			if err := checkMail(t.Context(), r.Deps); err == nil {
				t.Error("nobody hears about the numbers")
			}
		}
		if kinds := jobKinds(t, r); len(kinds) != jobs {
			t.Errorf("%s: %v", what, kinds)
		}
	}
	apply := func(names int) {
		t.Helper()
		if err := ApplySite(t.Context(), r, site.ID); !errors.Is(err, refused) && err == nil || len(sent) != names {
			t.Errorf("%v %v", sent, err)
		}
	}
	apply(1)
	check("nothing has changed", 0)
	developer := customerWith(t, r, "dev@example.com", site)
	exec("DELETE FROM customers")
	exec("UPDATE users SET role = 'developer' WHERE id = ?", developer.ID)
	check("given to a developer", 1)
	refused = proto.Errorf("failed", "nginx says no")
	apply(0)
	check("it failed a moment ago", 1)
	exec(`UPDATE settings SET value = json_set(value, '$.tried_at', unixepoch() - 90000) WHERE key LIKE 'mail-names:%'`)
	check("it failed a day ago", 2)
	refused = nil
	apply(0)
	check("told", 2)
	exec("DELETE FROM site_grants")
	check("taken away", 3)
}

func TestMailComesBackAfterARestore(t *testing.T) {
	r, agent := newRun(t)
	agent.on("mail.status", func(map[string]any) (any, error) { return ops.MailStatusOut{Sites: []ops.MailCount{}}, nil })
	site := newSite(t, r, "shop")
	if err := errors.Join(features.Set(t.Context(), r.Store, "mail", true),
		r.Store.SetMailRelay(t.Context(), db.SetMailRelayParams{Host: "smtp.example.com", Port: 465, Security: "tls", Sender: "a@example.com", HourlyLimit: 5}),
		checkMail(t.Context(), r.Deps)); err != nil || len(jobKinds(t, r)) != 0 {
		t.Fatal("work for sites that don't send", err)
	}
	if _, err := r.Store.DB.ExecContext(t.Context(), `UPDATE sites SET state = 'active', config = json_set(config, '$.mail', json('true')) WHERE id = ?`, site.ID); err != nil {
		t.Fatal(err)
	}
	told := mailApplied(t.Context(), r.Deps, site.ID, ops.Site{Mail: true, MailDomains: []string{"shop.test"}})
	if err := errors.Join(told, checkMail(t.Context(), r.Deps), checkMail(t.Context(), r.Deps)); err != nil {
		t.Fatal(err)
	}
	if kinds := jobKinds(t, r); len(kinds) != 1 || kinds[0] != mailApplyJob {
		t.Errorf("%v", kinds)
	}
}
