package jobs

import (
	"context"
	"strings"
	"testing"
	"time"

	"bulwarkcp/internal/store/db"
)

func openTitles(t *testing.T, d *Deps) string {
	t.Helper()
	rows, err := d.Store.ListAlerts(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, a := range rows {
		out = append(out, a.Severity+" "+a.Title)
	}
	return strings.Join(out, ";")
}

func TestRenewalAlert(t *testing.T) {
	d := newDeps(t)
	cert := func(left time.Duration) db.Certificate {
		return db.Certificate{ID: 1, Kind: "acme", Domains: `["shop.test"]`, NotAfter: time.Now().Add(left).Unix()}
	}
	day := 24 * time.Hour
	for _, c := range []struct {
		name     string
		cert     db.Certificate
		failures int64
		want     string
	}{
		{"plenty of time", cert(30 * day), 2, ""},
		{"never issued", db.Certificate{ID: 1, Kind: "acme"}, 5, ""},
		{"third failure", cert(30 * day), 3, "warning The certificate for shop.test could not be renewed"},
		{"expires soon", cert(2 * day), 4, "critical The certificate for shop.test could not be renewed"},
	} {
		if err := alertRenewal(t.Context(), d, c.cert, c.failures); err != nil {
			t.Fatal(err)
		}
		if got := openTitles(t, d); got != c.want {
			t.Errorf("%s: %q", c.name, got)
		}
	}
}

func TestRenewalAlertOfAnAddress(t *testing.T) {
	d := newDeps(t)
	const title = " The certificate for 203.0.113.5 could not be renewed"
	for _, c := range []struct {
		hours, failures int64
		want            string
	}{{80, 1, ""}, {79, 2, "warning" + title}, {30, 5, "critical" + title}} {
		cert := db.Certificate{ID: 1, Kind: "acme", Domains: `["203.0.113.5"]`, NotAfter: time.Now().Add(time.Duration(c.hours) * time.Hour).Unix()}
		if err := alertRenewal(t.Context(), d, cert, c.failures); err != nil {
			t.Fatal(err)
		}
		if got := openTitles(t, d); got != c.want {
			t.Errorf("%d hours left: %q", c.hours, got)
		}
		if soon := RunsOutSoon(cert, time.Now(), renewalAlertBefore); soon != (c.hours < 60) {
			t.Errorf("%d hours left: runs out soon: %v", c.hours, soon)
		}
	}
}

func TestUploadedCertificateAlert(t *testing.T) {
	r, _ := newRun(t)
	site := newSite(t, r, "shop")
	cert := requested(t, r, "shop.test")
	set := func(left time.Duration) {
		t.Helper()
		if _, err := r.Store.DB.ExecContext(t.Context(), "UPDATE certificates SET kind = 'custom', not_after = ? WHERE id = ?", time.Now().Add(left).Unix(), cert.ID); err != nil {
			t.Fatal(err)
		}
		if err := alertUploaded(t.Context(), r.Deps); err != nil {
			t.Fatal(err)
		}
	}
	severity := func() string {
		t.Helper()
		s, _, _ := strings.Cut(openTitles(t, r.Deps), " ")
		return s
	}
	day := 24 * time.Hour
	set(2 * day) // nobody uses it
	if got := severity(); got != "" {
		t.Fatalf("unused: %q", got)
	}
	if err := r.Store.SetSiteCertificate(t.Context(), db.SetSiteCertificateParams{CertificateID: &cert.ID, ID: site.ID}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		left time.Duration
		want string
	}{{30 * day, ""}, {20 * day, "warning"}, {2 * day, "critical"}, {90 * day, ""}, {-day, "critical"}} {
		set(c.left)
		if got := severity(); got != c.want {
			t.Errorf("%v left: %q", c.left, got)
		}
	}
	if err := r.Store.SetSiteState(t.Context(), db.SetSiteStateParams{State: "trashed", ID: site.ID}); err != nil {
		t.Fatal(err)
	}
	set(2 * day)
	if got := severity(); got != "" {
		t.Errorf("only a trashed site: %q", got)
	}
}

func TestInterruptedBackupAlert(t *testing.T) {
	r, _ := newRun(t)
	site := newSite(t, r, "shop")
	for _, kind := range []string{"backup.run", "site.apply"} {
		if _, err := Enqueue(t.Context(), r.Store.Queries, r.Box, Spec{Kind: kind, Title: kind, Actor: "system", SiteID: &site.ID}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.Store.DB.ExecContext(t.Context(), "UPDATE jobs SET state = 'running'"); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(t.Context())
	stop()
	// A person who cancels needs no alert.
	job := func() (id int64) {
		if err := r.Store.DB.QueryRowContext(t.Context(), "SELECT id FROM jobs WHERE kind = 'backup.run'").Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}()
	if err := r.Store.RequestJobCancel(t.Context(), job); err != nil {
		t.Fatal(err)
	}
	r.Job.ID = job
	if err := backupStopped(context.WithoutCancel(ctx), r, site.ID); err != nil || openTitles(t, r.Deps) != "" {
		t.Fatalf("canceled by a person: %v %q", err, openTitles(t, r.Deps))
	}
	if err := alertInterruptedBackups(t.Context(), r.Deps); err != nil {
		t.Fatal(err)
	}
	if got := openTitles(t, r.Deps); got != "critical Backup of shop was interrupted" {
		t.Errorf("after a restart: %q", got)
	}
}

func TestDecidedChangeAlertsClose(t *testing.T) {
	d := newDeps(t)
	if err := RaiseAlert(t.Context(), d, Alert{Key: ChangeAlertKey(99), Severity: "info", Title: "waiting"}); err != nil {
		t.Fatal(err)
	}
	if err := clearDecidedChangeAlerts(t.Context(), d); err != nil || openTitles(t, d) != "" {
		t.Errorf("%v %q", err, openTitles(t, d))
	}
}
