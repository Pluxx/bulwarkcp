package jobs

import (
	"errors"
	"strings"
	"testing"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/store/db"
)

// brokenServer has one finding for each site until site.apply has run for it, and one on the server until system.repair.
func brokenServer(agent *opsAgent, fixable bool) {
	repaired, applied := false, map[string]bool{}
	agent.on("system.check", func(map[string]any) (any, error) {
		out := ops.SystemCheckOut{Findings: []ops.Finding{{Area: "service", Name: "bulwarkcp-local-ports", Problem: "stopped"}}}
		if !repaired {
			out.Findings = append(out.Findings, ops.Finding{Area: "service", Name: "nginx", Problem: "stopped", Fixable: true})
		}
		return out, nil
	})
	agent.on("system.repair", func(map[string]any) (any, error) {
		repaired = true
		return ops.SystemRepairOut{}, nil
	})
	agent.on("site.check", func(in map[string]any) (any, error) {
		name := in["site"].(map[string]any)["name"].(string)
		if applied[name] {
			return ops.SiteCheckOut{}, nil
		}
		return ops.SiteCheckOut{Findings: []ops.Finding{{Area: "file", Name: "/etc/" + name, Problem: "changed", Fixable: fixable}}}, nil
	})
	agent.on("site.apply", func(in map[string]any) (any, error) {
		name := in["site"].(map[string]any)["name"].(string)
		if name == "bad" {
			return nil, errors.New("nginx does not accept the config")
		}
		applied[name] = true
		return ops.SiteApplyOut{}, nil
	})
}

func states(p RepairReport) string {
	var out []string
	for _, f := range p.Findings {
		out = append(out, f.Site+" "+f.Name+" "+f.State)
	}
	return strings.Join(out, ", ")
}

func reportOf(t *testing.T, r *Run) RepairReport {
	t.Helper()
	p, err := LoadRepairReport(t.Context(), r.Store)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestRepairLooksWithoutChanges(t *testing.T) {
	r, agent := newRun(t)
	if p := reportOf(t, r); p.CheckedAt != 0 || p.Findings == nil {
		t.Errorf("before the first look: %+v", p)
	}
	brokenServer(agent, true)
	newSite(t, r, "shop")
	newSite(t, r, "waiting")
	newSite(t, r, "thrown")
	execSQL(t, r.Deps, "UPDATE sites SET state = 'pending' WHERE name = 'waiting'")
	execSQL(t, r.Deps, "UPDATE sites SET trash_id = 'x' WHERE name = 'thrown'")
	if err := repairJob(t.Context(), r, RepairArgs{}); err != nil {
		t.Fatal(err)
	}
	if agent.count("system.repair")+agent.count("site.apply") > 0 || agent.count("site.check") != 1 {
		t.Error("changed something, or looked at a site that is not there")
	}
	p := reportOf(t, r)
	if got := states(p); got != " bulwarkcp-local-ports by_hand,  nginx open, shop /etc/shop open" || p.Fixed || p.CheckedAt == 0 {
		t.Errorf("%s %+v", got, p)
	}
}

// workOnSites does what the worker would do with the jobs of the sites.
func workOnSites(t *testing.T, r *Run) (failed int) {
	t.Helper()
	queued, err := r.Store.ListJobs(t.Context(), db.ListJobsParams{State: "queued"})
	if err != nil {
		t.Fatal(err)
	}
	for _, job := range queued {
		if job.Kind != repairSiteKind {
			continue
		}
		if job.LockKey != SiteLock(*job.SiteID) {
			t.Errorf("the job has the lock %q, so another one can change the site meanwhile", job.LockKey)
		}
		if repairSite(t.Context(), r, SiteArgs{SiteID: *job.SiteID}) != nil {
			failed++
		}
		execSQL(t, r.Deps, "UPDATE jobs SET state = 'done' WHERE id = ?", job.ID)
	}
	return failed
}

func TestRepairGoesOnAfterAFailure(t *testing.T) {
	r, agent := newRun(t)
	brokenServer(agent, true)
	newSite(t, r, "bad")
	newSite(t, r, "good")
	var seen string
	_, err := repairer{r, r.Printf}.repair(t.Context(), true, func(p RepairReport) {
		seen = states(p)
		if agent.count("system.repair")+agent.count("site.apply") > 0 || states(reportOf(t, r)) != seen {
			t.Error("changed something before the report was stored")
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(seen, "fixed") || !strings.Contains(seen, "bad /etc/bad open") {
		t.Errorf("shown before: %s", seen)
	}
	if p := reportOf(t, r); !p.Fixed || states(p) != " bulwarkcp-local-ports by_hand,  nginx fixed, bad /etc/bad open, good /etc/good open" || agent.count("site.apply") > 0 {
		t.Errorf("before the sites had their turn: %s", states(p))
	}
	for _, fix := range []bool{true, false} { // sites that wait hold up a repair, but no look
		if runs, err := RepairRuns(t.Context(), r.Store.Queries, fix); err != nil || runs != fix {
			t.Errorf("fix %v: runs %v, %v", fix, runs, err)
		}
	}
	if failed := workOnSites(t, r); failed != 1 {
		t.Errorf("%d jobs failed", failed)
	}
	p := reportOf(t, r)
	if states(p) != " bulwarkcp-local-ports by_hand,  nginx fixed, bad /etc/bad by_hand, good /etc/good fixed" || p.Left() != 2 || !p.Fixed {
		t.Errorf("afterwards: %s", states(p))
	}
}

func TestRepairLeavesASiteInTheTrash(t *testing.T) {
	r, agent := newRun(t)
	brokenServer(agent, true)
	site := newSite(t, r, "shop")
	if err := repairJob(t.Context(), r, RepairArgs{Fix: true}); err != nil {
		t.Fatal(err)
	}
	execSQL(t, r.Deps, "UPDATE sites SET state = 'trashed', trash_id = 'x'") // while the job of the site waits for its turn
	if failed := workOnSites(t, r); failed > 0 || agent.count("site.apply") > 0 {
		t.Error("brought a site back from the trash")
	}
	if now, err := r.Store.GetSite(t.Context(), site.ID); err != nil || now.State != "trashed" {
		t.Errorf("%s %v", now.State, err)
	}
	execSQL(t, r.Deps, "DELETE FROM sites")
	if err := repairSite(t.Context(), r, SiteArgs{SiteID: site.ID}); err != nil {
		t.Errorf("a site that was deleted: %v", err)
	}
}

func TestCommandLineWaitsForTheSites(t *testing.T) {
	r, agent := newRun(t)
	brokenServer(agent, true)
	newSite(t, r, "shop")
	said := ""
	c := repairer{&Run{Deps: r.Deps, quiet: true}, func(format string, _ ...any) { said += format }}
	if _, err := c.repair(t.Context(), true, func(RepairReport) {}); err != nil {
		t.Fatal(err)
	}
	execSQL(t, r.Deps, "INSERT INTO jobs (kind, title, args_enc, lock_key, actor, state, created_at) SELECT 'site.apply', 'x', x'', lock_key, 'x', 'queued', 1 FROM jobs")
	if err := c.waitForSites(t.Context(), 0); err != nil || !strings.Contains(said, "left as it is") {
		t.Errorf("without a worker: %v %q", err, said)
	}
	open, err := r.Store.ListJobs(t.Context(), db.ListJobsParams{State: "queued"})
	if err != nil || len(open) != 1 || open[0].Kind != "site.apply" {
		t.Errorf("still waiting: %v %v", open, err)
	}
	if runs, err := RepairRuns(t.Context(), r.Store.Queries, true); err != nil || runs {
		t.Errorf("the next repair can't start: %v", err)
	}
	if !strings.Contains(states(reportOf(t, r)), "shop /etc/shop open") {
		t.Error("the report hides that the site was left: ", states(reportOf(t, r)))
	}
}

func TestRepairLeavesWhatNeedsAPerson(t *testing.T) {
	r, agent := newRun(t)
	brokenServer(agent, false)
	newSite(t, r, "shop")
	if err := repairJob(t.Context(), r, RepairArgs{Fix: true}); err != nil {
		t.Fatal(err)
	}
	if agent.count("site.apply") > 0 || !strings.Contains(states(reportOf(t, r)), "shop /etc/shop by_hand") {
		t.Error("applied a site for nothing: ", states(reportOf(t, r)))
	}
}

func TestRepairReportsMissingDatabases(t *testing.T) {
	r, agent := newRun(t)
	site := newSite(t, r, "shop")
	newDatabase(t, r, site, "there", DatabaseActive)
	newDatabase(t, r, site, "gone", DatabaseActive)
	newDatabase(t, r, site, "coming", "pending")
	agent.on("db.list", func(map[string]any) (any, error) {
		return ops.DBListOut{Databases: []ops.DBInfo{{Name: "there"}}}, nil
	})
	for range 2 { // also after a repair
		if err := repairJob(t.Context(), r, RepairArgs{Fix: true}); err != nil {
			t.Fatal(err)
		}
		if got := states(reportOf(t, r)); got != "shop gone by_hand" {
			t.Error(got)
		}
	}
	if agent.count("db.create")+agent.count("site.apply") > 0 {
		t.Error("made the database or the site anew")
	}
	agent.on("db.list", fails("no server"))
	if err := repairJob(t.Context(), r, RepairArgs{}); err != nil {
		t.Fatal(err)
	}
	if p := reportOf(t, r); len(p.Findings) != 1 || p.Findings[0].Problem != "unreadable" || p.Findings[0].Name != "mariadb" {
		t.Errorf("%+v", p)
	}
}

func TestRepairReportsWhatItCannotRead(t *testing.T) {
	r, agent := newRun(t)
	newSite(t, r, "shop")
	agent.on("system.check", fails("away"))
	agent.on("site.check", fails("away"))
	if err := repairJob(t.Context(), r, RepairArgs{Fix: true}); err != nil {
		t.Fatal(err)
	}
	p := reportOf(t, r)
	if len(p.Findings) != 2 || p.Findings[0].Problem != "unreadable" || p.Findings[1].Area != "site" || agent.count("site.apply") > 0 {
		t.Errorf("%+v", p)
	}
}

func TestRepairOnTheCommandLineWaitsForTheJob(t *testing.T) {
	r, agent := newRun(t)
	if _, err := Enqueue(t.Context(), r.Store.Queries, r.Box, RepairSpec(false)); err != nil {
		t.Fatal(err)
	}
	nothing := func(string, ...any) {}
	if _, err := Repair(t.Context(), r.Deps, true, nothing, func(RepairReport) {}); !errors.Is(err, ErrRepairRuns) || agent.count("system.check") > 0 {
		t.Errorf("ran beside a job: %v", err)
	}
}
