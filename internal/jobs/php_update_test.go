package jobs

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/store/db"
)

var php8412 = ops.PHPUpdate{PHP: "8.4", From: "8.4.11-1+deb", To: "8.4.12-1+deb", WayBack: true}

func setting(t *testing.T, d *Deps, key, value string) {
	t.Helper()
	if err := d.Store.SetSetting(t.Context(), db.SetSettingParams{Key: key, Value: value}); err != nil {
		t.Fatal(err)
	}
}

func TestCheckPHP(t *testing.T) {
	since := time.Now().Add(-time.Hour)
	bad := []ops.PHPProblem{{Site: "shop", Problem: "crash"}}
	for name, c := range map[string]struct {
		update   ops.PHPUpdate
		version  string
		step     int
		problems []ops.PHPProblem
		change   string // kind of a job of the site since then
		stay     bool
		jobs     string
		alert    string
	}{
		"fine so far":              {update: php8412, jobs: phpCheckKind},
		"fine for an hour":         {update: php8412, step: 3, alert: "info PHP 8.4 was updated to 8.4.12"},
		"only the package changed": {update: ops.PHPUpdate{PHP: "8.4", From: "8.4.12-1", To: "8.4.12-2"}, version: "8.4.12-2", step: 3, alert: "info PHP 8.4 was updated to 8.4.12-2"},
		"changed again":            {update: php8412, version: "8.4.13-1", problems: bad},
		"errors":                   {update: php8412, problems: bad, jobs: "php.rollback"},
		"errors after a deploy":    {update: php8412, problems: bad, change: "site.deploy", jobs: phpCheckKind + " site.deploy"},
		"errors after a backup":    {update: php8412, problems: bad, change: "backup.run", jobs: "php.rollback backup.run"},
		"must stay":                {update: php8412, problems: bad, stay: true, alert: "critical PHP 8.4 causes errors since its update"},
		"no way back":              {update: ops.PHPUpdate{PHP: "8.4", From: "8.4.11", To: "8.4.12-1+deb"}, problems: bad, alert: "critical PHP 8.4 causes errors since its update"},
	} {
		t.Run(name, func(t *testing.T) {
			r, agent := newRun(t)
			site := activeSite(t, r.Deps, "shop")
			if c.version == "" {
				c.version = php8412.To
			}
			agent.on("php.check", func(map[string]any) (any, error) {
				return ops.PHPCheckOut{Version: c.version, Problems: c.problems}, nil
			})
			if c.stay {
				setting(t, r.Deps, SettingPHPWayBack, "0")
			}
			if c.change != "" {
				if _, err := Enqueue(t.Context(), r.Store.Queries, r.Box, Spec{Kind: c.change, SiteID: &site.ID, Args: struct{}{}}); err != nil {
					t.Fatal(err)
				}
			}
			if err := checkPHP(t.Context(), r, phpCheckArgs{Update: c.update, Since: since.Unix(), Step: c.step}); err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(jobKinds(t, r), " "); got != c.jobs && c.alert == "" {
				t.Errorf("jobs %q", got)
			}
			got := ""
			for _, a := range unresolved(t, r.Deps) {
				got += a.Severity + " " + a.Title
			}
			if got != c.alert {
				t.Errorf("alert %q", got)
			}
		})
	}
}

func TestRollBackPHP(t *testing.T) {
	r, agent := newRun(t)
	agent.on("package.list", func(map[string]any) (any, error) { return ops.PackageListOut{}, nil })
	agent.on("software.versions", func(map[string]any) (any, error) { return ops.SoftwareVersionsOut{}, nil })
	agent.on("php.rollback", func(map[string]any) (any, error) { return ops.PHPRollbackOut{Version: "8.4.11-1+deb"}, nil })
	if err := replacePHPAlert(t.Context(), r.Deps, "8.4", Alert{Severity: "critical", Title: "an older one"}); err != nil {
		t.Fatal(err)
	}
	args := phpRollbackArgs{Update: php8412, Sites: []string{"shop"}}
	if err := rollBackPHP(t.Context(), r, args); err != nil {
		t.Fatal(err)
	}
	if a := unresolved(t, r.Deps); len(a) != 1 || a[0].Title != "PHP 8.4 was set back to 8.4.11" || !strings.Contains(a[0].Detail, "8.4.12 at: shop") {
		t.Fatalf("%+v", a)
	}
	agent.on("php.rollback", func(map[string]any) (any, error) { return nil, errors.New("disk full") })
	if err := rollBackPHP(t.Context(), r, args); err == nil {
		t.Fatal("a failure counts as done")
	}
	if a := unresolved(t, r.Deps); len(a) != 1 || a[0].Title != "PHP 8.4 causes errors and could not be set back" {
		t.Fatalf("%+v", a)
	}
}

func TestAutoUpdate(t *testing.T) {
	for name, c := range map[string]struct {
		on, want bool
		security int
		stale    []string
	}{
		"off":                        {security: 2},
		"nothing to do":              {on: true},
		"a hole":                     {on: true, security: 1, want: true},
		"a site runs replaced PHP":   {on: true, stale: []string{"shop"}, want: true},
		"replaced, but switched off": {stale: []string{"shop"}},
	} {
		t.Run(name, func(t *testing.T) {
			r, agent := newRun(t)
			agent.on("system.info", func(map[string]any) (any, error) { return ops.SystemInfoOut{SitesToRestart: c.stale}, nil })
			if c.on {
				setting(t, r.Deps, SettingAutoUpdates, "1")
			}
			if err := autoUpdate(t.Context(), r.Deps, Updates{Security: c.security}); err != nil {
				t.Fatal(err)
			}
			if got := len(jobKinds(t, r)) == 1; got != c.want {
				t.Fatalf("started: %v", got)
			}
		})
	}
}

func TestUpgradeTellsWhatFailed(t *testing.T) {
	r, agent := newRun(t)
	agent.on("package.list", func(map[string]any) (any, error) { return ops.PackageListOut{}, nil })
	agent.on("software.versions", func(map[string]any) (any, error) { return ops.SoftwareVersionsOut{}, nil })
	reply := ops.PackageUpgradeOut{PHP: []ops.PHPUpdate{php8412}, SitesFailed: []string{"shop"}}
	var failure error
	agent.on("package.upgrade", func(map[string]any) (any, error) { return reply, failure })
	if err := upgrade(t.Context(), r, UpgradeArgs{SecurityOnly: true}); err != nil {
		t.Fatal(err)
	}
	rows, err := r.Store.ListJobs(t.Context(), db.ListJobsParams{})
	if err != nil || len(rows) < 1 || unresolved(t, r.Deps)[0].Key != updatesFailed {
		t.Fatalf("%v %+v", err, rows)
	}
	for _, j := range rows {
		if j.Kind == phpCheckKind && j.RunAfter > time.Now().Unix() {
			t.Fatal("the check waits, although a site is down")
		}
	}
	reply = ops.PackageUpgradeOut{}
	if err := upgrade(t.Context(), r, UpgradeArgs{SecurityOnly: true}); err != nil || len(unresolved(t, r.Deps)) != 0 {
		t.Fatalf("%v: the alert stays", err)
	}
	failure = errors.New("no space")
	if err := upgrade(t.Context(), r, UpgradeArgs{SecurityOnly: true}); err == nil || len(unresolved(t, r.Deps)) != 1 {
		t.Fatalf("%v: nobody hears of it", err)
	}
}

func TestFailedPHPCheckIsRepeated(t *testing.T) {
	r, agent := newRun(t)
	agent.on("php.check", func(map[string]any) (any, error) { return nil, errors.New("no answer") })
	a := phpCheckArgs{Update: php8412, Since: time.Now().Unix(), Step: 2}
	for a.Tries = range phpTries {
		if len(unresolved(t, r.Deps)) != 0 {
			t.Fatal("an alert too early")
		}
		if err := checkPHP(t.Context(), r, a); err == nil {
			t.Fatal("the failure is lost")
		}
	}
	if n := len(jobKinds(t, r)); n != phpTries-1 {
		t.Errorf("repeated %d times", n)
	}
	if open := unresolved(t, r.Deps); len(open) != 1 || open[0].Severity != "warning" || !strings.Contains(open[0].Detail, "no answer") {
		t.Errorf("%+v", open)
	}
	a.Tries = 0
	canceled, cancel := context.WithCancelCause(t.Context())
	cancel(errCanceled)
	if err := checkPHP(canceled, r, a); err == nil || len(jobKinds(t, r)) != phpTries-1 {
		t.Errorf("goes on although a person canceled it: %v", err)
	}
	stopped, stop := context.WithCancel(t.Context())
	stop()
	if err := checkPHP(stopped, r, a); err == nil || len(jobKinds(t, r)) != phpTries {
		t.Errorf("ends with the worker: %v", err)
	}
}

func TestWhatExplainsNewErrors(t *testing.T) {
	for _, c := range []struct {
		kind, actor string
		want        bool
	}{
		{"site.apply", "a@example.com", true}, {"site.apply", "system", false}, {wordPressUpdates, "system", true}, {"backup.run", "a@example.com", false},
	} {
		if got := explainsErrors(db.Job{Kind: c.kind, Actor: c.actor}); got != c.want {
			t.Errorf("%s by %s: %v", c.kind, c.actor, got)
		}
	}
}
