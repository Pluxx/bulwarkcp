package jobs

import (
	"errors"
	"testing"

	"bulwarkcp/internal/store/db"
)

func TestCommandsFollowThePHP(t *testing.T) {
	r, agent := newRun(t)
	site := newSite(t, r, "shop")
	const (
		fpm83     = `{"kind":"php","domains":["shop.test"],"docroot":"public","php_version":"8.3"}`
		fpm85     = `{"kind":"php","domains":["shop.test"],"docroot":"public","php_version":"8.5"}`
		franken85 = `{"kind":"php","domains":["shop.test"],"docroot":"public","php_version":"8.5","php":{"runtime":"frankenphp"}}`
		locked85  = `{"kind":"php","domains":["shop.test"],"docroot":"public","php_version":"8.5","lock_code":true}`
	)
	if _, err := r.Store.CreateCronJob(t.Context(), db.CreateCronJobParams{SiteID: site.ID, Name: "queue", Schedule: "hourly", Command: `["php","bin/run"]`, TimeoutS: 60, Enabled: 1}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		before, now string
		moved       int
	}{{fpm83, fpm85, 1}, {fpm85, franken85, 1}, {franken85, fpm85, 1}, {fpm85, locked85, 0}, {"", fpm85, 0}} {
		if err := r.Store.SetSiteConfig(t.Context(), db.SetSiteConfigParams{Config: c.now, ID: site.ID}); err != nil {
			t.Fatal(err)
		}
		was := agent.count("cron.apply")
		if err := applyOrRevert(t.Context(), r, SiteArgs{SiteID: site.ID, Previous: c.before}); err != nil {
			t.Fatal(err)
		}
		if got := agent.count("cron.apply") - was; got != c.moved {
			t.Errorf("%s to %s: %d commands applied", c.before, c.now, got)
		}
	}
	// A failed push to live left the site suspended on the server: applying the same settings brings its commands back, too.
	if err := SetSiteState(t.Context(), r.Deps, site.ID, "failed", "stopped halfway"); err != nil {
		t.Fatal(err)
	}
	agent.reply["site.apply"] = func(map[string]any) (any, error) { return nil, errors.New("still broken") }
	was := agent.count("cron.apply")
	if err := applyOrRevert(t.Context(), r, SiteArgs{SiteID: site.ID, Previous: fpm85}); err == nil || err.Error() != "still broken" {
		t.Errorf("a failed site that fails again: %v", err)
	}
	delete(agent.reply, "site.apply")
	if err := applyOrRevert(t.Context(), r, SiteArgs{SiteID: site.ID, Previous: fpm85}); err != nil || agent.count("cron.apply")-was != 1 {
		t.Errorf("commands of a site that had failed: %v, %d applied", err, agent.count("cron.apply")-was)
	}
}

func TestFailedChangeLeavesNewerSettings(t *testing.T) {
	r, agent := newRun(t)
	site := newSite(t, r, "shop")
	const newer = `{"kind":"static","domains":["newer.test"]}`
	if err := r.Store.SetSiteConfig(t.Context(), db.SetSiteConfigParams{Config: newer, ID: site.ID}); err != nil {
		t.Fatal(err)
	}
	agent.reply["site.apply"] = func(map[string]any) (any, error) { return nil, errors.New("no such PHP") }
	if err := applyOrRevert(t.Context(), r, SiteArgs{SiteID: site.ID, Previous: site.Config, Applied: `{"kind":"php"}`}); err == nil {
		t.Fatal("no error")
	}
	if now, err := r.Store.GetSite(t.Context(), site.ID); err != nil || now.Config != newer {
		t.Error("a change that somebody else made is gone:", now.Config, err)
	}
}

// The settings before a refused change may never have reached the server, if the change before was refused as well.
func TestRefusedChangeBringsTheServerBack(t *testing.T) {
	const refused = `{"kind":"static","domains":["refused.test"]}`
	for name, c := range map[string]struct {
		takesOld bool
		taken    string // a domain of the site before, which another site has now
		state    string
	}{
		"takes the old settings": {takesOld: true, state: "active"},
		"refuses them, too":      {state: "failed"},
		"old domain is gone":     {takesOld: true, taken: "old.test", state: "failed"},
	} {
		t.Run(name, func(t *testing.T) {
			r, agent := newRun(t)
			site, other := newSite(t, r, "shop"), newSite(t, r, "other")
			if c.taken != "" {
				if err := r.Store.AddSiteDomain(t.Context(), db.AddSiteDomainParams{Domain: c.taken, SiteID: other.ID}); err != nil {
					t.Fatal(err)
				}
			}
			if err := r.Store.SetSiteConfig(t.Context(), db.SetSiteConfigParams{Config: refused, ID: site.ID}); err != nil {
				t.Fatal(err)
			}
			tries := 0
			agent.reply["site.apply"] = func(map[string]any) (any, error) {
				if tries++; tries == 1 || !c.takesOld {
					return nil, errors.New("nginx refuses it")
				}
				return map[string]any{}, nil
			}
			if err := applyOrRevert(t.Context(), r, SiteArgs{SiteID: site.ID, Previous: `{"kind":"static","domains":["old.test"]}`, Applied: refused}); err == nil {
				t.Fatal("no error")
			}
			now, err := r.Store.GetSite(t.Context(), site.ID)
			if err != nil || now.State != c.state || (now.LastError != "") != (c.state == "failed") {
				t.Errorf("%s %q %v", now.State, now.LastError, err)
			}
			if c.taken == "" && tries != 2 {
				t.Errorf("applied %d times", tries)
			}
		})
	}
}

func TestFailedChangeKeepsSuspension(t *testing.T) {
	r, agent := newRun(t)
	site := newSite(t, r, "shop")
	for _, c := range []struct{ state, failed, applied string }{{"suspended", "suspended", "suspended"}, {"active", "failed", "active"}} {
		if err := SetSiteState(t.Context(), r.Deps, site.ID, c.state, ""); err != nil {
			t.Fatal(err)
		}
		state := func() string {
			s, err := r.Store.GetSite(t.Context(), site.ID)
			if err != nil {
				t.Fatal(err)
			}
			return s.State
		}
		agent.reply["site.apply"] = func(map[string]any) (any, error) { return nil, errors.New("file exists") }
		if err := applyOrRevert(t.Context(), r, SiteArgs{SiteID: site.ID}); err == nil || state() != c.failed {
			t.Errorf("%s: %s after a failed change", c.state, state())
		}
		delete(agent.reply, "site.apply")
		if err := applyOrRevert(t.Context(), r, SiteArgs{SiteID: site.ID}); err != nil || state() != c.applied {
			t.Errorf("%s: %s after the next one, %v", c.state, state(), err)
		}
	}
}
