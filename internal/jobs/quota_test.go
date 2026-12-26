package jobs

import (
	"errors"
	"strings"
	"testing"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/store/db"
)

func TestQuotaFor(t *testing.T) {
	for _, c := range []struct {
		note       quotaNote
		room, want int64
	}{
		{quotaNote{Used: 5}, 0, 0}, {quotaNote{Used: 5}, 1, 5}, {quotaNote{}, 1, 1}, {quotaNote{Used: 5, Limit: 9}, 100, 105},
		{quotaNote{Used: 5, Limit: 9}, 1, 5}, {quotaNote{Used: 20, Limit: 9}, 1, 9}, // written while a restore had raised the limit
	} {
		if got := quotaFor(c.note, c.room); got != c.want {
			t.Errorf("%+v: %d", c, got)
		}
	}
	if quotaDiffers(5<<20, 5<<20+9) || !quotaDiffers(0, 1) || !quotaDiffers(1, 0) || !quotaDiffers(5<<20, 7<<20) {
		t.Error("differences")
	}
}

// fakeQuotas is a server whose sites use as much in their folder, and in all, as the test says.
type fakeQuotas struct {
	active               bool
	folder, used, limits map[string]int64
}

func newQuotas(t *testing.T, agent *opsAgent) *fakeQuotas {
	t.Helper()
	f := &fakeQuotas{active: true, folder: map[string]int64{}, used: map[string]int64{}, limits: map[string]int64{}}
	agent.on("quota.switch", func(map[string]any) (any, error) { return ops.QuotaSwitchOut{}, nil })
	agent.on("quota.status", func(map[string]any) (any, error) {
		out := ops.QuotaStatusOut{Active: f.active, Sites: []ops.QuotaUse{}}
		for name, used := range f.used {
			out.Sites = append(out.Sites, ops.QuotaUse{Site: name, Used: used, Limit: f.limits[name]})
		}
		return out, nil
	})
	agent.on("quota.set", func(in map[string]any) (any, error) {
		f.limits[in["site"].(string)] = int64(in["limit_bytes"].(float64))
		return ops.QuotaSetOut{}, nil
	})
	agent.on("site.disk", func(in map[string]any) (any, error) {
		return ops.SiteDiskOut{Bytes: f.folder[in["name"].(string)]}, nil
	})
	return f
}

func limitedCustomer(t *testing.T, r *Run, mb int64, sites ...db.Site) {
	t.Helper()
	user := customerWith(t, r, "k@example.com", sites...)
	if err := r.Store.SetCustomer(t.Context(), db.SetCustomerParams{UserID: user.ID, MaxSites: 9, DiskMb: mb, MemoryMb: 64, CpuPercent: 5}); err != nil {
		t.Fatal(err)
	}
}

func TestStorageLimits(t *testing.T) {
	r, agent := newRun(t)
	limitedCustomer(t, r, 100, newSite(t, r, "shop"))
	newSite(t, r, "free")
	server := newQuotas(t, agent)
	server.folder["shop"], server.used["shop"], server.used["free"] = 30<<20, 40<<20, 7
	server.limits["free"] = 9 << 30 // of an earlier customer
	if err := syncQuotas(t.Context(), r.Deps); err != nil || agent.count("quota.status") != 0 {
		t.Fatal("work although the feature is off", err)
	}
	if err := switchOn(t.Context(), r, "quota"); err != nil {
		t.Fatal(err)
	}
	if server.limits["shop"] != 100<<20 || server.limits["free"] != 0 { // the 10 MB outside of the folder count, too
		t.Errorf("%v", server.limits)
	}
	sets := agent.count("quota.set")
	if err := syncQuotas(t.Context(), r.Deps); err != nil || agent.count("quota.set") != sets {
		t.Errorf("the same limits are set again: %v", err)
	}
	server.active = false
	if err := syncQuotas(t.Context(), r.Deps); err != nil || !openKeys(t, r)[quotaAlert] {
		t.Error("nobody hears that the limits are gone", err)
	}
	if err := switchOff(t.Context(), r, "quota"); err != nil || len(openKeys(t, r)) != 0 {
		t.Error(err)
	}
	if note, err := readQuotaNote(t.Context(), r.Store.Queries, 1); err != nil || note.Measured {
		t.Error("the numbers stay for the next time", note, err)
	}
}

// A limit that followed the present use would give the same room again with each look.
func TestSitesCannotFillTheirWayUp(t *testing.T) {
	r, agent := newRun(t)
	one, two := newSite(t, r, "one"), newSite(t, r, "two")
	limitedCustomer(t, r, 100, one, two)
	server := newQuotas(t, agent)
	server.folder["one"], server.used["one"], server.folder["two"], server.used["two"] = 10<<20, 10<<20, 10<<20, 10<<20
	if err := switchOn(t.Context(), r, "quota"); err != nil || server.limits["one"] != 90<<20 {
		t.Fatal(server.limits, err)
	}
	check := func(what string, one, two int64) {
		t.Helper()
		if server.limits["one"] != one<<20 || server.limits["two"] != two<<20 {
			t.Errorf("%s: %d and %d MB", what, server.limits["one"]>>20, server.limits["two"]>>20)
		}
	}
	server.used["one"], server.used["two"] = 90<<20, 90<<20 // both at once, and in /tmp
	if err := syncQuotas(t.Context(), r.Deps); err != nil {
		t.Fatal(err)
	}
	check("without a new measurement", 90, 90)
	measureAfter(t.Context(), r.Deps, db.Job{State: "done", Kind: "site.deploy", SiteID: &two.ID})
	check("after a job of the other site", 10, 90)
	for range 3 {
		if err := checkCustomerStorage(t.Context(), r.Deps); err != nil {
			t.Fatal(err)
		}
	}
	check("after the count", 10, 90)
	server.limits["two"], server.used["two"] = 270<<20, 270<<20 // a restore, and the agent was killed before its end
	if err := checkCustomerStorage(t.Context(), r.Deps); err != nil {
		t.Fatal(err)
	}
	check("after a raised limit", 10, 90)
	server.used["one"], server.used["two"] = 10<<20, 20<<20
	if err := checkCustomerStorage(t.Context(), r.Deps); err != nil {
		t.Fatal(err)
	}
	check("after deleting", 80, 90)
}

func TestSitesWithTooManyFiles(t *testing.T) {
	r, agent := newRun(t)
	one, two := newSite(t, r, "one"), newSite(t, r, "two")
	limitedCustomer(t, r, 100, one, two)
	server := newQuotas(t, agent)
	server.folder["two"], server.used["one"], server.used["two"] = 10<<20, 30<<20, 10<<20
	agent.on("site.disk", func(in map[string]any) (any, error) {
		if in["name"] == "one" {
			return nil, proto.Errorf("canceled", "the time is up")
		}
		return ops.SiteDiskOut{Bytes: server.folder["two"]}, nil
	})
	if err := switchOn(t.Context(), r, "quota"); err != nil || server.limits["one"] != 90<<20 || server.limits["two"] != 70<<20 {
		t.Fatalf("one of them stops all: %v %v", server.limits, err)
	}
	server.used["one"] = 60 << 20
	if err := checkCustomerStorage(t.Context(), r.Deps); err == nil {
		site, err := r.Store.GetSite(t.Context(), one.ID)
		if err != nil || site.DiskBytes != 60<<20 || server.limits["two"] != 40<<20 {
			t.Errorf("the customer keeps an old number: %d, %v, %v", site.DiskBytes, server.limits, err)
		}
	} else {
		t.Fatal(err)
	}
	if text := uncountedError("one", proto.Errorf("failed", "du is missing")).Error(); !strings.Contains(text, "problem of the server") {
		t.Error(text)
	}
}

func TestQuotaStaysOffWhenItCannotWork(t *testing.T) {
	r, agent := newRun(t)
	agent.on("quota.switch", func(map[string]any) (any, error) { return nil, proto.Errorf("conflict", "no module") })
	if err := switchOn(t.Context(), r, "quota"); err == nil || features.Enabled(t.Context(), r.Store, "quota") {
		t.Error("the feature is on", err)
	}
	id, err := EnqueueQuotas(t.Context(), r.Store.Queries, func(Spec) (int64, error) { return 0, errors.New("asked") })
	if id != 0 || err != nil {
		t.Error("a change of a customer starts a job although the feature is off", err)
	}
}
