package jobs

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/store/db"
)

// runCanceled lets a worker run jobs that were canceled while they waited.
func runCanceled(t *testing.T, r *Run, ids ...int64) (last db.Job) {
	t.Helper()
	w := &Worker{Deps: r.Deps}
	for _, id := range ids {
		job, err := r.Store.GetJob(t.Context(), id)
		if err == nil && !MayCancel(job) {
			t.Fatalf("%s can't be canceled", job.Kind)
		}
		if err == nil {
			err = Cancel(t.Context(), r.Store.Queries, job)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	for range ids {
		job, err := r.Store.ClaimJob(t.Context(), time.Now().Unix())
		if err != nil {
			t.Fatal(err)
		}
		w.execute(t.Context(), job)
		if last, err = r.Store.GetJob(t.Context(), job.ID); err != nil {
			t.Fatal(err)
		}
	}
	return last
}

func wantCanceled(t *testing.T, j db.Job) {
	t.Helper()
	if j.State != "canceled" || len(j.ArgsEnc) != 0 {
		t.Errorf("%s is %s: %s", j.Kind, j.State, j.Error)
	}
}

func TestCanceledStackComesBack(t *testing.T) {
	r, agent := newRun(t)
	env := r.Box.Seal(StackEnvLabel("web"), []byte("[]"))
	other := r.Box.Seal(StackEnvLabel("web"), []byte(`[{"name":"NEW","value":"x"}]`))
	stack, err := r.Store.CreateStack(t.Context(), db.CreateStackParams{Name: "web", Compose: "old", EnvEnc: env, Limits: "{}", Ports: "[]", CreatedAt: 1})
	if err != nil {
		t.Fatal(err)
	}
	stack.State = StackActive
	update := func(kind string, a StackArgs) db.Stack {
		t.Helper()
		if err := r.Store.SetStackSpec(t.Context(), db.SetStackSpecParams{Compose: "new", EnvEnc: other, Limits: "{}", Ports: "[]", State: StackPending, ID: stack.ID}); err != nil {
			t.Fatal(err)
		}
		a.StackID = stack.ID
		wantCanceled(t, runCanceled(t, r, enqueued(t, r, Spec{Kind: kind, Lock: StackLock(stack.ID), StackID: &stack.ID, Args: a})))
		row, err := r.Store.GetStack(t.Context(), stack.ID)
		if err != nil {
			t.Fatal(err)
		}
		return row
	}
	if got := update("stack.apply", StackArgs{Previous: &stack}); got.Compose != "old" || got.State != StackActive || !bytes.Equal(got.EnvEnc, env) {
		t.Errorf("an update: %+v", got)
	}
	for _, kind := range []string{"stack.apply", "stack.delete"} {
		if got := update(kind, StackArgs{}); got.State != StackFailed || got.LastError == "" {
			t.Errorf("%s: %+v", kind, got)
		}
	}
	if n := agent.count("stack.apply") + agent.count("stack.delete"); n != 0 {
		t.Errorf("%d canceled changes reached the server", n)
	}
}

func TestCanceledCommandComesBack(t *testing.T) {
	r, agent := newRun(t)
	site := newSite(t, r, "shop")
	add := func(schedule string) db.CronJob {
		t.Helper()
		id, err := r.Store.CreateCronJob(t.Context(), db.CreateCronJobParams{SiteID: site.ID, Name: "queue", Schedule: schedule, Command: `["true"]`, TimeoutS: 60, Enabled: 1})
		if err != nil {
			t.Fatal(err)
		}
		return db.CronJob{ID: id, SiteID: site.ID, Name: "queue", Schedule: schedule, Command: `["true"]`, TimeoutS: 60, Enabled: 1}
	}
	change := func(c db.CronJob, schedule string) (db.CronJob, int64) {
		t.Helper()
		next := c
		next.Schedule = schedule
		if _, err := r.Store.UpdateCronJob(t.Context(), db.UpdateCronJobParams{Name: c.Name, Schedule: schedule, Command: c.Command, TimeoutS: c.TimeoutS, Enabled: c.Enabled, ID: c.ID, SiteID: c.SiteID}); err != nil {
			t.Fatal(err)
		}
		return next, enqueued(t, r, Spec{Kind: "cron.apply", Lock: SiteLock(site.ID), SiteID: &site.ID, Args: CronArgs{SiteID: site.ID, ID: c.ID, Previous: &c}})
	}
	schedule := func(c db.CronJob) string {
		row, err := r.Store.GetCronJob(t.Context(), db.GetCronJobParams{ID: c.ID, SiteID: site.ID})
		if err != nil {
			return ""
		}
		return row.Schedule
	}

	fresh := add("daily")
	wantCanceled(t, runCanceled(t, r, enqueued(t, r, Spec{Kind: "cron.apply", Lock: SiteLock(site.ID), SiteID: &site.ID, Args: CronArgs{SiteID: site.ID, ID: fresh.ID, New: true}})))
	if got := schedule(fresh); got != "" || agent.count("cron.apply") != 0 {
		t.Errorf("a new command stays: %q", got)
	}

	// Two waiting changes of one command: canceling both, or the first one alone.
	old := add("daily")
	second, one := change(old, "hourly")
	_, two := change(second, "weekly")
	wantCanceled(t, runCanceled(t, r, one, two))
	if got := schedule(old); got != "daily" {
		t.Errorf("two canceled changes left %q", got)
	}
	second, one = change(old, "hourly")
	_, two = change(second, "never")
	wantCanceled(t, runCanceled(t, r, one))
	if got := schedule(old); got != "never" {
		t.Errorf("the later change is lost: %q", got)
	}
	agent.on("cron.apply", func(in map[string]any) (any, error) {
		if in["schedule"] == "never" {
			return nil, proto.Errorf("invalid", "not a schedule")
		}
		return map[string]any{}, nil
	})
	job, err := r.Store.ClaimJob(t.Context(), time.Now().Unix())
	if err != nil || job.ID != two {
		t.Fatal(job.ID, err)
	}
	(&Worker{Deps: r.Deps}).execute(t.Context(), job)
	if got := schedule(old); got != "daily" {
		t.Errorf("the refused change went back to %q, which never ran", got)
	}

	// In the trash, no command may start again.
	_, one = change(old, "hourly")
	execSQL(t, r.Deps, "UPDATE sites SET state = 'trashed'")
	before := agent.count("cron.apply")
	wantCanceled(t, runCanceled(t, r, one))
	if got := schedule(old); got != "daily" || agent.count("cron.apply") != before {
		t.Errorf("a trashed site: %q", got)
	}
}

func TestCanceledInstallationsComeBack(t *testing.T) {
	r, agent := newRun(t)
	site := newSite(t, r, "shop")
	applied := strings.Replace(site.Config, "public", "web", 1)
	for kind, args := range map[string]any{
		"site.app":       AppArgs{SiteID: site.ID, Previous: site.Config, Applied: applied},
		"site.wordpress": WordPressArgs{SiteID: site.ID, Previous: site.Config, Applied: applied},
	} {
		if err := r.Store.SetSiteConfig(t.Context(), db.SetSiteConfigParams{Config: applied, ID: site.ID}); err != nil {
			t.Fatal(err)
		}
		before := agent.count("site.apply")
		wantCanceled(t, runCanceled(t, r, enqueued(t, r, Spec{Kind: kind, Lock: SiteLock(site.ID), SiteID: &site.ID, Args: args})))
		if got, err := r.Store.GetSite(t.Context(), site.ID); err != nil || got.Config != site.Config || agent.count("site.apply") != before+1 {
			t.Errorf("%s: %s, %v", kind, got.Config, err)
		}
	}

	d := newDatabase(t, r, site, "shop_db", DatabaseCreating)
	execSQL(t, r.Deps, "UPDATE sites SET state = 'pending'")
	wantCanceled(t, runCanceled(t, r, enqueued(t, r, Spec{Kind: "site.clone", Lock: SiteLock(site.ID), SiteID: &site.ID, Args: CloneArgs{SiteID: site.ID, Databases: []DatabaseCopy{{To: d.ID}}}})))
	copied, err := r.Store.GetSite(t.Context(), site.ID)
	if err != nil || copied.State != "failed" || copied.LastError == "" {
		t.Errorf("the copy: %+v, %v", copied, err)
	}
	if d, err := r.Store.GetDatabase(t.Context(), d.ID); err != nil || d.State != DatabaseFailed {
		t.Errorf("its database is %s, %v", d.State, err)
	}
}

func TestFailedWayBackIsReported(t *testing.T) {
	r, agent := newRun(t)
	site := newSite(t, r, "shop")
	agent.on("site.apply", func(map[string]any) (any, error) { return nil, proto.Errorf("failed", "nginx is broken") })
	applied, err := json.Marshal(map[string]any{"kind": "static", "domains": []string{"shop.test"}, "docroot": "web"})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Store.SetSiteConfig(t.Context(), db.SetSiteConfigParams{Config: string(applied), ID: site.ID}); err != nil {
		t.Fatal(err)
	}
	job := runCanceled(t, r, enqueued(t, r, Spec{Kind: "site.app", SiteID: &site.ID, Args: AppArgs{SiteID: site.ID, Previous: site.Config, Applied: string(applied)}}))
	if job.State != "failed" || !strings.Contains(job.Error, "could not be taken back") || !strings.Contains(job.Error, "nginx is broken") {
		t.Errorf("%s: %s", job.State, job.Error)
	}
}

func TestCanceledDatabaseIsForgotten(t *testing.T) {
	r, agent := newRun(t)
	site := newSite(t, r, "shop")
	add := func() db.Database {
		t.Helper()
		d, err := AddDatabase(t.Context(), r.Store.Queries, r.Box, site.ID, "mariadb", "shop_db")
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	job := func(d db.Database) int64 {
		return enqueued(t, r, Spec{Kind: "database.create", SiteID: &site.ID, Args: DatabaseArgs{DatabaseID: d.ID}})
	}
	d := add()
	wantCanceled(t, runCanceled(t, r, job(d)))
	d = add() // the name is free again
	if _, err := r.Store.DB.ExecContext(t.Context(), "UPDATE databases SET state = 'active'"); err != nil {
		t.Fatal(err)
	}
	wantCanceled(t, runCanceled(t, r, job(d)))
	if _, err := r.Store.GetDatabase(t.Context(), d.ID); err != nil {
		t.Errorf("a database that exists is forgotten: %v", err)
	}
	if n := agent.count("database.create"); n != 0 {
		t.Errorf("%d calls of the agent", n)
	}
}
