package jobs

import (
	"slices"
	"testing"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/store/db"
)

// inTrash puts a site where a finished job leaves it.
func inTrash(t *testing.T, r *Run, agent *opsAgent, site db.Site) {
	t.Helper()
	if err := r.Store.SetTrashID(t.Context(), db.SetTrashIDParams{TrashID: "20260101-abcdefgh", ID: site.ID}); err != nil {
		t.Fatal(err)
	}
	if err := r.Store.MoveSiteToTrash(t.Context(), db.MoveSiteToTrashParams{TrashedAt: 1, ID: site.ID}); err != nil {
		t.Fatal(err)
	}
	agent.on("site.disk", func(map[string]any) (any, error) { return nil, proto.Errorf("not_found", "no folder") })
}

// siteFolder answers like the agent for one site.
type siteFolder struct{ live, trash bool }

func (f *siteFolder) serve(agent *opsAgent) {
	missing := proto.Errorf("not_found", "no folder")
	move := func(from, to *bool) func(map[string]any) (any, error) {
		return func(map[string]any) (any, error) {
			if !*from {
				return nil, missing
			}
			if *to {
				return nil, proto.Errorf("conflict", "in use")
			}
			*from, *to = false, true
			return struct{}{}, nil
		}
	}
	agent.on("site.trash", move(&f.live, &f.trash))
	agent.on("site.restore", move(&f.trash, &f.live))
	agent.on("site.apply", func(map[string]any) (any, error) { f.live = true; return struct{}{}, nil })
	agent.on("site.disk", func(map[string]any) (any, error) {
		if !f.live {
			return nil, missing
		}
		return ops.SiteDiskOut{Bytes: 1}, nil
	})
	agent.on("site.purge", func(map[string]any) (any, error) {
		if !f.trash {
			return nil, missing
		}
		f.trash = false
		return struct{}{}, nil
	})
}

func stateOf(t *testing.T, r *Run, site db.Site) db.Site {
	t.Helper()
	s, err := r.Store.GetSite(t.Context(), site.ID)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func execSQL(t *testing.T, d *Deps, query string, args ...any) {
	t.Helper()
	if _, err := d.Store.DB.ExecContext(t.Context(), query, args...); err != nil {
		t.Fatal(err)
	}
}

// diskFull makes changes of a table fail that match a condition, until the returned function is called.
func diskFull(t *testing.T, d *Deps, change, when string) (free func()) {
	t.Helper()
	execSQL(t, d, "CREATE TRIGGER full BEFORE "+change+" WHEN "+when+" BEGIN SELECT RAISE(ABORT, 'database or disk is full'); END")
	return func() { execSQL(t, d, "DROP TRIGGER full") }
}

func TestInterruptedTripToTheTrashAndBack(t *testing.T) {
	r, agent := newRun(t)
	site := newSite(t, r, "shop")
	newDatabase(t, r, site, "shop", DatabaseActive)
	f := &siteFolder{live: true}
	f.serve(agent)
	job := func(kind string) error { return call(t, r, kind, SiteArgs{SiteID: site.ID}) }

	free := diskFull(t, r.Deps, "UPDATE OF state ON sites", "NEW.state = 'trashed'")
	if err := job("site.trash"); err == nil || !f.trash || stateOf(t, r, site).State != "active" {
		t.Fatalf("the lost write is not simulated: %v %+v", err, f)
	}
	free()
	if err := job("site.trash"); err != nil || stateOf(t, r, site).State != "trashed" {
		t.Fatalf("the second try: %v", err)
	}

	free = diskFull(t, r.Deps, "UPDATE OF state ON sites", "OLD.state = 'trashed'")
	if err := job("site.restore"); err == nil || !f.live {
		t.Fatalf("the lost write is not simulated: %v %+v", err, f)
	}
	free()
	if err := job("site.purge"); err == nil || agent.count("site.purge") != 0 || agent.count("db.drop") != 0 {
		t.Fatalf("a live site was purged: %v", err)
	}
	if err := job("site.restore"); err != nil || stateOf(t, r, site).State != "active" || stateOf(t, r, site).TrashID != "" {
		t.Fatalf("the second try: %v %+v", err, stateOf(t, r, site))
	}
	if err := job("site.trash"); err != nil {
		t.Fatal(err)
	}
	agent.on("site.disk", func(map[string]any) (any, error) { return nil, proto.Errorf("failed", "input/output error") })
	if err := job("site.purge"); err == nil || agent.count("db.drop") != 0 {
		t.Fatalf("purged without knowing whether the site is live: %v", err)
	}
}

// Applying a site whose folder is in the trash would make a new, empty one.
func TestApplyBringsFilesBackFromAnInterruptedTrash(t *testing.T) {
	r, agent := newRun(t)
	site := newSite(t, r, "shop")
	if err := r.Store.SetTrashID(t.Context(), db.SetTrashIDParams{TrashID: "20260101-abcdefgh", ID: site.ID}); err != nil {
		t.Fatal(err)
	}
	f := &siteFolder{trash: true}
	f.serve(agent)
	if err := call(t, r, "site.apply", SiteArgs{SiteID: site.ID}); err != nil || f.trash || !f.live || stateOf(t, r, site).TrashID != "" {
		t.Fatalf("%v %+v", err, f)
	}
	if agent.count("site.ssh_keys") != 1 {
		t.Error("the trash had removed its keys")
	}
}

// The next job of a site may be any, and has to repair everything the trash took away.
func TestAnyJobRepairsAnInterruptedTrash(t *testing.T) {
	r, agent := newRun(t)
	site := newSite(t, r, "shop")
	if err := r.Store.SetTrashID(t.Context(), db.SetTrashIDParams{TrashID: "20260101-abcdefgh", ID: site.ID}); err != nil {
		t.Fatal(err)
	}
	f := &siteFolder{trash: true}
	f.serve(agent)
	if _, err := liveSite(t.Context(), r, site.ID); err != nil || !f.live || agent.count("site.apply") != 1 || agent.count("site.ssh_keys") != 1 {
		t.Fatalf("%v %+v: applied %d times, keys %d times", err, f, agent.count("site.apply"), agent.count("site.ssh_keys"))
	}
	if _, err := liveSite(t.Context(), r, site.ID); err != nil || agent.count("site.apply") != 1 {
		t.Errorf("a healthy site was applied again: %v", err)
	}
}

func TestApplyLeavesTheTrashAlone(t *testing.T) {
	r, agent := newRun(t)
	site := newSite(t, r, "shop")
	(&siteFolder{live: true}).serve(agent)
	for _, kind := range []string{"site.trash", "site.apply"} { // both were waiting
		if err := call(t, r, kind, SiteArgs{SiteID: site.ID}); err != nil {
			t.Fatal(err)
		}
	}
	if agent.count("site.apply") != 0 || agent.count("site.ssh_keys") != 0 || stateOf(t, r, site).State != "trashed" {
		t.Error("a site in the trash got its keys back")
	}
}

func TestTrashOfASiteWithoutFolder(t *testing.T) {
	r, agent := newRun(t)
	made, never := newSite(t, r, "made"), newSite(t, r, "never")
	(&siteFolder{}).serve(agent)
	if err := r.Store.SetSiteState(t.Context(), db.SetSiteStateParams{State: "failed", ID: never.ID}); err != nil {
		t.Fatal(err)
	}
	for range 2 { // no folder of an active site: perhaps its disk is missing
		if err := call(t, r, "site.trash", SiteArgs{SiteID: made.ID}); err == nil || stateOf(t, r, made).State != "active" {
			t.Fatalf("%v", err)
		}
	}
	if err := call(t, r, "site.trash", SiteArgs{SiteID: never.ID}); err != nil || stateOf(t, r, never).State != "trashed" {
		t.Fatalf("a site that was never created can't be deleted: %v", err)
	}
}

func TestSuspensionSurvivesTheTrash(t *testing.T) {
	for name, c := range map[string]struct {
		jobs []string
		want string
	}{
		"suspended before":            {[]string{"site.suspend", "site.trash", "site.restore"}, "suspended"},
		"suspended in the trash":      {[]string{"site.trash", "site.suspend", "site.restore"}, "suspended"},
		"twice":                       {[]string{"site.suspend", "site.trash", "site.restore", "site.trash", "site.restore"}, "suspended"},
		"resumed in the trash":        {[]string{"site.suspend", "site.trash", "site.resume", "site.restore"}, "active"},
		"resumed after the trash":     {[]string{"site.suspend", "site.trash", "site.restore", "site.resume"}, "active"},
		"not for the next trip there": {[]string{"site.suspend", "site.trash", "site.restore", "site.resume", "site.trash", "site.restore"}, "active"},
	} {
		t.Run(name, func(t *testing.T) {
			r, agent := newRun(t)
			site := newSite(t, r, "shop")
			if _, err := r.Store.CreateCronJob(t.Context(), db.CreateCronJobParams{SiteID: site.ID, Name: "x", Schedule: "daily", Command: `["true"]`, TimeoutS: 5, Enabled: 1}); err != nil {
				t.Fatal(err)
			}
			f := &siteFolder{live: true}
			f.serve(agent)
			for _, kind := range c.jobs {
				applied := agent.count("site.apply")
				if err := call(t, r, kind, SiteArgs{SiteID: site.ID}); err != nil {
					t.Fatalf("%s: %v", kind, err)
				}
				if f.trash && (stateOf(t, r, site).State != "trashed" || agent.count("site.apply") != applied) {
					t.Fatalf("%s took a site out of the trash", kind)
				}
			}
			if got := stateOf(t, r, site).State; got != c.want {
				t.Errorf("%s, want %s", got, c.want)
			}
			offline := agent.inputs("site.apply", "site")
			if got := offline[len(offline)-1].(map[string]any)["suspended"] == true; got != (c.want == "suspended") {
				t.Errorf("on the server suspended: %v", got)
			}
			if c.want == "suspended" && slices.Contains(agent.inputs("cron.apply", "enabled"), any(true)) {
				t.Error("the timers of a suspended site run")
			}
		})
	}
}
