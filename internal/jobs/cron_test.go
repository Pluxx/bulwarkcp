package jobs

import (
	"testing"
	"time"

	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/store/db"
)

func TestRefusedCommandIsUndone(t *testing.T) {
	r, agent := newRun(t)
	site := newSite(t, r, "shop")
	agent.on("cron.apply", func(in map[string]any) (any, error) {
		if in["schedule"] == "never" {
			return nil, proto.Errorf("invalid", "not a schedule")
		}
		return map[string]any{}, nil
	})
	add := func(schedule string) db.CronJob {
		t.Helper()
		id, err := r.Store.CreateCronJob(t.Context(), db.CreateCronJobParams{SiteID: site.ID, Name: "queue", Schedule: schedule, Command: `["true"]`, TimeoutS: 60, Enabled: 1})
		if err != nil {
			t.Fatal(err)
		}
		c, err := r.Store.GetCronJob(t.Context(), db.GetCronJobParams{ID: id, SiteID: site.ID})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	change := func(c db.CronJob, schedule string) db.CronJob {
		t.Helper()
		c.Schedule = schedule
		if _, err := r.Store.UpdateCronJob(t.Context(), db.UpdateCronJobParams{Name: c.Name, Schedule: schedule, Command: c.Command, TimeoutS: c.TimeoutS, Enabled: c.Enabled, ID: c.ID, SiteID: c.SiteID}); err != nil {
			t.Fatal(err)
		}
		return c
	}
	schedules := func() (all []string) {
		t.Helper()
		rows, err := r.Store.ListCronJobs(t.Context(), site.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range rows {
			all = append(all, c.Schedule)
		}
		return all
	}

	bad := add("never")
	if err := applyOrUndoCron(t.Context(), r, site, bad, CronArgs{SiteID: site.ID, ID: bad.ID, New: true}); err == nil || len(schedules()) != 0 || agent.count("cron.delete") != 1 {
		t.Fatalf("a refused new command: %v, %v", err, schedules())
	}

	good := add("daily")
	tried := change(good, "never")
	args := CronArgs{SiteID: site.ID, ID: good.ID, Previous: &good}
	if err := applyOrUndoCron(t.Context(), r, site, tried, args); err == nil || schedules()[0] != "daily" {
		t.Fatalf("a refused change: %v, %v", err, schedules())
	}
	if err := applyAllCron(t.Context(), r, site); err != nil {
		t.Errorf("the site can't change any more: %v", err)
	}

	change(good, "hourly") // saved while the refused one was tried
	if err := applyOrUndoCron(t.Context(), r, site, tried, args); err == nil || schedules()[0] != "hourly" {
		t.Errorf("a newer change was lost: %v, %v", err, schedules())
	}
}

// The site was moved to the trash while the change waited.
func TestCommandOfAGoneSiteIsUndone(t *testing.T) {
	r, agent := newRun(t)
	site := newSite(t, r, "shop")
	add := func(name string) db.CronJob {
		t.Helper()
		id, err := r.Store.CreateCronJob(t.Context(), db.CreateCronJobParams{SiteID: site.ID, Name: name, Schedule: "daily", Command: `["true"]`, TimeoutS: 60, Enabled: 1})
		if err != nil {
			t.Fatal(err)
		}
		c, err := r.Store.GetCronJob(t.Context(), db.GetCronJobParams{ID: id, SiteID: site.ID})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	fresh, old := add("new"), add("old")
	if _, err := r.Store.UpdateCronJob(t.Context(), db.UpdateCronJobParams{Name: old.Name, Schedule: "hourly", Command: old.Command, TimeoutS: 60, Enabled: 1, ID: old.ID, SiteID: site.ID}); err != nil {
		t.Fatal(err)
	}
	if err := r.Store.SetSiteState(t.Context(), db.SetSiteStateParams{State: "trashed", ID: site.ID}); err != nil {
		t.Fatal(err)
	}
	w := &Worker{Deps: r.Deps}
	for _, args := range []CronArgs{{SiteID: site.ID, ID: fresh.ID, New: true}, {SiteID: site.ID, ID: old.ID, Previous: &old}} {
		id := enqueued(t, r, Spec{Kind: "cron.apply", SiteID: &site.ID, Args: args})
		job, err := r.Store.ClaimJob(t.Context(), time.Now().Unix())
		if err != nil {
			t.Fatal(err)
		}
		w.execute(t.Context(), job)
		if job, err = r.Store.GetJob(t.Context(), id); err != nil || job.State != "failed" {
			t.Errorf("%s: %s, %v", job.State, job.Error, err)
		}
	}
	rows, err := r.Store.ListCronJobs(t.Context(), site.ID)
	if err != nil || len(rows) != 1 || rows[0] != old || agent.count("cron.apply") != 0 {
		t.Errorf("%+v, %v", rows, err)
	}
}

func TestOneTimeCommands(t *testing.T) {
	r, agent := newRun(t)
	site := newSite(t, r, "shop")
	now := time.Now()
	add := func(at time.Time) db.CronJob {
		t.Helper()
		id, err := r.Store.CreateCronJob(t.Context(), db.CreateCronJobParams{SiteID: site.ID, Name: "move", OnceAt: at.Unix(), CatchUp: 1, Command: `["true"]`, TimeoutS: 60, Enabled: 1})
		if err != nil {
			t.Fatal(err)
		}
		c, err := r.Store.GetCronJob(t.Context(), db.GetCronJobParams{ID: id, SiteID: site.ID})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	late := add(now.Add(-time.Second)) // the job waited behind others
	if err := applyOrUndoCron(t.Context(), r, site, late, CronArgs{SiteID: site.ID, ID: late.ID, New: true}); err == nil || agent.count("cron.apply") != 0 {
		t.Errorf("a time that has passed: %v", err)
	}
	if _, err := r.Store.GetCronJob(t.Context(), db.GetCronJobParams{ID: late.ID, SiteID: site.ID}); err == nil {
		t.Error("the refused command is still there")
	}

	done, old := add(now.Add(-time.Hour)), add(now.Add(-onceStays-time.Hour))
	renamed := done
	renamed.Name = "moved"
	if err := applyOrUndoCron(t.Context(), r, site, renamed, CronArgs{SiteID: site.ID, ID: done.ID, Previous: &done}); err != nil {
		t.Errorf("a new name for one that has run: %v", err)
	}
	if err := applyAllCron(t.Context(), r, site); err != nil {
		t.Errorf("a finished command keeps the site from changing: %v", err)
	}
	if at := agent.inputs("cron.apply", "once_at"); len(at) != 3 || at[0] != float64(done.OnceAt) || agent.inputs("cron.apply", "catch_up")[0] != true {
		t.Errorf("the server got %v", at)
	}

	if err := dropOldOnce(t.Context(), r.Deps, now); err != nil {
		t.Fatal(err)
	}
	job, err := r.Store.ClaimJob(t.Context(), now.Add(time.Minute).Unix())
	if err != nil {
		t.Fatal(err)
	}
	(&Worker{Deps: r.Deps}).execute(t.Context(), job)
	rows, err := r.Store.ListCronJobs(t.Context(), site.ID)
	if err != nil || len(rows) != 1 || rows[0].ID != done.ID || old.ID == done.ID {
		t.Errorf("%+v %v", rows, err)
	}
}
