package jobs

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"testing"

	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/store/db"
)

func TestRefreshSitesAfterAnUpdate(t *testing.T) {
	updateState(t)
	r, agent := newRun(t)
	var ids []int64
	for name, state := range map[string]string{"one": "active", "bad": "active", "off": "suspended", "broken": "failed", "new": "pending"} {
		site := newSite(t, r, name)
		execSQL(t, r.Deps, "UPDATE sites SET state = ? WHERE id = ?", state, site.ID)
		if state == "active" || state == "suspended" {
			ids = append(ids, site.ID)
		}
	}
	slices.Sort(ids)
	var applied []string
	refused := true
	agent.on("site.apply", func(in map[string]any) (any, error) {
		name := in["site"].(map[string]any)["name"].(string)
		applied = append(applied, name)
		if name == "bad" && refused {
			return nil, proto.Errorf("invalid", "snippet: refused")
		}
		return struct{}{}, nil
	})
	queued := func() []db.Job {
		t.Helper()
		jobs, err := r.Store.ListJobs(t.Context(), db.ListJobsParams{State: "queued"})
		if err != nil {
			t.Fatal(err)
		}
		return slices.DeleteFunc(jobs, func(j db.Job) bool { return j.Kind != refreshKind })
	}
	next := func(agent string) {
		t.Helper()
		if err := refreshNext(t.Context(), r.Deps, agent); err != nil {
			t.Fatal(err)
		}
	}
	next("a")
	next("a") // the schedule looks again while the job waits
	for _, id := range ids {
		jobs := queued()
		if len(jobs) != 1 || *jobs[0].SiteID != id || jobs[0].LockKey != SiteLock(id) {
			t.Fatalf("want one job for site %d, got %+v", id, jobs)
		}
		stopped, cancel := context.WithCancel(t.Context())
		cancel()
		if refreshSite(stopped, r, SiteArgs{SiteID: id}) == nil {
			t.Error("a stopped job counts as done")
		}
		execSQL(t, r.Deps, "UPDATE jobs SET state = 'done' WHERE id = ?", jobs[0].ID)
		_ = refreshSite(t.Context(), r, SiteArgs{SiteID: id})
	}
	if len(queued()) != 0 {
		t.Error("a job is left")
	}
	slices.Sort(applied)
	if !slices.Equal(slices.Compact(applied), []string{"bad", "off", "one"}) {
		t.Errorf("applied %v", applied)
	}
	var name, state string
	var alerts int
	if err := r.Store.DB.QueryRowContext(t.Context(), "SELECT max(s.name), max(s.state), count(*) FROM alerts a JOIN sites s ON s.id = a.site_id WHERE a.resolved_at = 0").Scan(&name, &state, &alerts); err != nil {
		t.Fatal(err)
	}
	if name != "bad" || state != "active" || alerts != 1 {
		t.Errorf("%d alerts, for %q, which is %q", alerts, name, state)
	}
	next("a")
	if len(queued()) != 0 {
		t.Error("it starts again although all are done")
	}
	refused = false
	var id int64
	if err := r.Store.DB.QueryRowContext(t.Context(), "SELECT id FROM sites WHERE name = 'bad'").Scan(&id); err != nil {
		t.Fatal(err)
	}
	if err := ApplySite(t.Context(), r, id); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Store.OpenAlert(t.Context(), refreshAlertKey(id)); !errors.Is(err, sql.ErrNoRows) {
		t.Error("the alert stays after the site was applied:", err)
	}
	next("b")
	if len(queued()) != 1 {
		t.Error("the next version starts no new round")
	}
	_ = refreshSite(t.Context(), r, SiteArgs{SiteID: ids[2]}) // left over from the round before
	if p, err := loadRefresh(t.Context(), r.Deps); err != nil || p.LastSite != 0 || p.Agent != "b" {
		t.Errorf("an old job skips sites of the new round: %+v, %v", p, err)
	}
}
