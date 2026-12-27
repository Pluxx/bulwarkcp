package jobs

import (
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"bulwarkcp/internal/store/db"
)

func TestCustomerOverTheStorageLimit(t *testing.T) {
	r, agent := newRun(t)
	site := newSite(t, r, "shop")
	size := 90 << 20
	agent.on("site.disk", func(map[string]any) (any, error) { return map[string]any{"bytes": size}, nil })
	user, err := r.Store.CreateUser(t.Context(), db.CreateUserParams{Email: "k@example.com", Name: "Kunde", Role: "viewer", PasswordHash: "x"})
	if err == nil {
		err = r.Store.SetCustomer(t.Context(), db.SetCustomerParams{UserID: user.ID, MaxSites: 1, DiskMb: 100, MemoryMb: 64, CpuPercent: 5})
	}
	if err == nil {
		err = r.Store.AddGrant(t.Context(), db.AddGrantParams{UserID: user.ID, SiteID: site.ID})
	}
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct{ size, alerts int }{{90 << 20, 0}, {101 << 20, 1}, {90 << 20, 0}} {
		size = step.size
		if err := checkCustomerStorage(t.Context(), r.Deps); err != nil {
			t.Fatal(err)
		}
		if open, err := r.Store.ListAlerts(t.Context(), 1); err != nil || len(open) != step.alerts {
			t.Fatalf("%d bytes: %d alerts, %v", step.size, len(open), err)
		}
	}
}

func TestRoomOfCustomer(t *testing.T) {
	r, _ := newRun(t)
	site, free, own := newSite(t, r, "shop"), newSite(t, r, "free"), newSite(t, r, "own")
	user := customerWith(t, r, "k@example.com", site)
	customerWith(t, r, "nolimit@example.com", free)
	if err := r.Store.SetCustomer(t.Context(), db.SetCustomerParams{UserID: user.ID, MaxSites: 9, DiskMb: 100, MemoryMb: 64, CpuPercent: 5}); err != nil {
		t.Fatal(err)
	}
	for used, want := range map[int64]int64{40 << 20: 60 << 20, 100 << 20: 1, 200 << 20: 1} {
		if _, err := r.Store.DB.ExecContext(t.Context(), "UPDATE sites SET disk_bytes = ?", used); err != nil {
			t.Fatal(err)
		}
		if room, err := roomOfCustomer(t.Context(), r.Store.Queries, site.ID); err != nil || room != want {
			t.Errorf("%d bytes used: %d left, %v", used, room, err)
		}
	}
	for _, unlimited := range []db.Site{free, own} {
		if room, err := roomOfCustomer(t.Context(), r.Store.Queries, unlimited.ID); err != nil || room != 0 {
			t.Errorf("%s: %d, %v", unlimited.Name, room, err)
		}
	}
}

func customerWith(t *testing.T, r *Run, email string, sites ...db.Site) db.User {
	t.Helper()
	user, err := r.Store.CreateUser(t.Context(), db.CreateUserParams{Email: email, Name: email, Role: "viewer", PasswordHash: "x"})
	if err == nil {
		err = r.Store.SetCustomer(t.Context(), db.SetCustomerParams{UserID: user.ID, MaxSites: 9, MaxDatabases: 1, MemoryMb: 64, CpuPercent: 5})
	}
	for _, site := range sites {
		if err == nil {
			err = r.Store.AddGrant(t.Context(), db.AddGrantParams{UserID: user.ID, SiteID: site.ID})
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	return user
}

func TestCustomersDontBlockTheQueue(t *testing.T) {
	r, _ := newRun(t)
	a1, a2, b, c, own := newSite(t, r, "aone"), newSite(t, r, "atwo"), newSite(t, r, "bsite"), newSite(t, r, "csite"), newSite(t, r, "own")
	customerWith(t, r, "a@example.com", a1, a2)
	customerWith(t, r, "b@example.com", b)
	customerWith(t, r, "c@example.com", c)
	add := func(kind string, site db.Site) int64 {
		id, err := Enqueue(t.Context(), r.Store.Queries, r.Box, Spec{Kind: kind, Title: kind, Lock: SiteLock(site.ID), Actor: "x", SiteID: &site.ID, Args: SiteArgs{SiteID: site.ID}})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	first, waits, second, third, ours := add("site.scan", a1), add("site.scan", a2), add("site.scan", b), add("site.scan", c), add("site.scan", own)
	suspend := add("site.suspend", a2)
	var got []int64
	for {
		job, err := r.Store.ClaimJob(t.Context(), 1<<40)
		if err != nil {
			break
		}
		got = append(got, job.ID)
	}
	if !slices.Equal(got, []int64{first, second, ours}) {
		t.Fatalf("started %v; waiting should be %d, %d and %d", got, waits, third, suspend)
	}
	if err := CancelJobsOfSite(t.Context(), r.Store.Queries, a2.ID); err != nil {
		t.Fatal(err)
	}
	if job, err := r.Store.ClaimJob(t.Context(), 1<<40); err != nil || job.ID != suspend {
		t.Fatal("the suspension has to wait for the customers:", job.ID, err)
	}
}

func TestCertificateLimitHoldsInJobs(t *testing.T) {
	r, _ := newRun(t)
	site := newSite(t, r, "shop")
	user := customerWith(t, r, "k@example.com", site)
	r.Job.UserID = &user.ID
	for range CustomerCertificates {
		if _, err := Enqueue(t.Context(), r.Store.Queries, r.Box, Spec{Kind: "certificate.issue", UserID: &user.ID}); err != nil {
			t.Fatal(err)
		}
	}
	if err := certificateForNewSite(t.Context(), r, site, SiteCreateArgs{SiteID: site.ID, Certificate: true}); err != nil {
		t.Fatal(err)
	}
	if n := len(jobKinds(t, r)); n != CustomerCertificates {
		t.Errorf("%d jobs", n)
	}
	if site, err := r.Store.GetSite(t.Context(), site.ID); err != nil || site.CertificateID != nil {
		t.Errorf("the site waits for a certificate that nobody requests: %v", err)
	}
}

func TestDatabaseLimitHoldsInJobs(t *testing.T) {
	r, agent := newRun(t)
	site := newSite(t, r, "shop")
	user := customerWith(t, r, "k@example.com", site)
	r.Job.UserID = &user.ID
	agent.on("db.create", func(map[string]any) (any, error) { return map[string]any{}, nil })
	if _, err := addSiteDatabase(t.Context(), r, site, "mariadb"); err != nil {
		t.Fatal(err)
	}
	if _, err := addSiteDatabase(t.Context(), r, site, "mariadb"); !errors.Is(err, ErrDatabaseLimit) {
		t.Fatal("a second database:", err)
	}
}

func TestSuspendingKeepsCleanupAndBackup(t *testing.T) {
	r, _ := newRun(t)
	site := newSite(t, r, "shop")
	user := customerWith(t, r, "k@example.com", site)
	newPlan(t, r, site)
	now := time.Now()
	if err := enqueueDueBackups(t.Context(), r.Deps, now); err != nil {
		t.Fatal(err)
	}
	for kind, after := range map[string]time.Time{"site.cleanup": now.Add(time.Hour), "site.scan": {}} {
		enqueued(t, r, Spec{Kind: kind, SiteID: &site.ID, UserID: &user.ID, After: after, Args: struct{}{}})
	}
	if n, err := r.Store.CountQueuedJobsOfUser(t.Context(), &user.ID); err != nil || n != 1 {
		t.Errorf("%d jobs count towards the limit, %v", n, err)
	}
	for _, kind := range unstoppable {
		enqueued(t, r, Spec{Kind: kind, SiteID: &site.ID, Args: struct{}{}})
	}
	if err := CancelJobsOfSite(t.Context(), r.Store.Queries, site.ID); err != nil {
		t.Fatal(err)
	}
	if n := len(jobsIn(t, r.Deps, "queued")); n != len(unstoppable)+1 {
		t.Errorf("%d jobs go on: not what has to finish", n)
	}
	execSQL(t, r.Deps, "DELETE FROM jobs WHERE state = 'queued' AND kind <> 'site.cleanup'")
	if left := jobsIn(t, r.Deps, "queued"); len(left) != 1 || left[0].Kind != "site.cleanup" || len(left[0].ArgsEnc) == 0 {
		t.Fatalf("left: %+v", left)
	}
	for _, j := range jobsIn(t, r.Deps, "canceled") {
		if len(j.ArgsEnc) != 0 {
			t.Errorf("%s keeps its arguments", j.Kind)
		}
	}
	r.Job.CreatedAt = now.Unix()
	if err := call(t, r, "site.suspend", SiteArgs{SiteID: site.ID}); err != nil {
		t.Fatal(err)
	}
	if err := enqueueDueBackups(t.Context(), r.Deps, now); err != nil {
		t.Fatal(err)
	}
	if left := jobsIn(t, r.Deps, "queued"); len(left) != 2 || left[0].Kind != "backup.run" {
		t.Errorf("no backup tonight: %+v", left)
	}
}

func TestPreviewsUseTheStorageOfTheOriginalsCustomer(t *testing.T) {
	r, _ := newRun(t)
	site, preview := newSite(t, r, "shop"), newSite(t, r, "shop-new")
	user := customerWith(t, r, "k@example.com", site)
	if err := r.Store.SetCustomer(t.Context(), db.SetCustomerParams{UserID: user.ID, MaxSites: 9, DiskMb: 100, MemoryMb: 64, CpuPercent: 5}); err != nil {
		t.Fatal(err)
	}
	for _, change := range []string{
		fmt.Sprintf("INSERT INTO previews (site_id, parent_id, branch, password_enc, pushed_at) VALUES (%d, %d, 'new', x'00', 1)", preview.ID, site.ID),
		"UPDATE sites SET disk_bytes = 30 << 20",
	} {
		if _, err := r.Store.DB.ExecContext(t.Context(), change); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []int64{site.ID, preview.ID} {
		if room, err := roomOfCustomer(t.Context(), r.Store.Queries, id); err != nil || room != 40<<20 {
			t.Errorf("site %d: %d left, %v", id, room, err)
		}
	}
	if used, err := r.Store.CustomerUsage(t.Context(), user.ID); err != nil || used.Sites != 1 {
		t.Errorf("%d sites, %v: a preview is not one of the customer's sites", used.Sites, err)
	}
}
