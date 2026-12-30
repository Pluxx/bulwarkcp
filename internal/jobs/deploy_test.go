package jobs

import (
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"strings"
	"testing"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/store/db"
)

func TestFailedDeployKeepsTheLiveCommit(t *testing.T) {
	d := newDeps(t)
	socket := filepath.Join(t.TempDir(), "a.sock")
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		conn, err := l.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		var req proto.Request
		if proto.Read(conn, &req) == nil {
			_ = proto.Write(conn, proto.Response{Done: true, Error: proto.Errorf("failed", "build failed")})
		}
	}()
	d.Agent = &ops.Client{Socket: socket}
	site, err := d.Store.CreateSite(t.Context(), db.CreateSiteParams{Name: "shop", Config: `{"kind":"static"}`})
	if err != nil {
		t.Fatal(err)
	}
	err = d.Store.SaveGitDeploy(t.Context(), db.SaveGitDeployParams{SiteID: site.ID, Repository: "https://github.com/a/b", Ref: "main", Build: "[]", Shared: "[]", Keep: 3, WebhookEnc: []byte{1}})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Store.SetDeployed(t.Context(), db.SetDeployedParams{LastCommit: "old", SiteID: site.ID}); err != nil {
		t.Fatal(err)
	}
	r := &Run{Deps: d}
	if err := handlers["site.deploy"](t.Context(), r, []byte(`{"site_id":1}`)); err == nil {
		t.Fatal("the failure was lost")
	}
	if _, err := d.Store.OpenAlert(t.Context(), DeployAlertKey(site.ID)); err != nil {
		t.Errorf("nobody hears of a failed push: %v", err)
	}
	if err := reportDeploy(t.Context(), r, site.ID, nil); err != nil {
		t.Fatal(err)
	}
	r.Job.UserID = new(int64)
	if err := reportDeploy(t.Context(), r, site.ID, errors.New("build failed")); err != nil {
		t.Fatal(err)
	}
	if a, err := d.Store.OpenAlert(t.Context(), DeployAlertKey(site.ID)); err == nil {
		t.Errorf("an alert for someone who watches: %+v", a)
	}
	got, err := d.Store.GetGitDeploy(t.Context(), site.ID)
	if err != nil || got.LastCommit != "old" {
		t.Fatalf("commit: %q %v", got.LastCommit, err)
	}
}

func TestFirstDeployMovesTheDocumentRoot(t *testing.T) {
	d := newDeps(t)
	site := staticSite(t, d, "shop")
	r := &Run{Deps: d}
	previous, _, err := recordDeploy(t.Context(), r, site.ID, "abc")
	if err != nil || previous != site.Config {
		t.Fatalf("previous: %q %v", previous, err)
	}
	got, err := d.Store.GetSite(t.Context(), site.ID)
	if err != nil || !strings.Contains(got.Config, `"docroot":"current/public"`) {
		t.Fatalf("config: %s %v", got.Config, err)
	}
	if previous, _, err = recordDeploy(t.Context(), r, site.ID, "def"); err != nil || previous != "" {
		t.Fatalf("second deploy: %q %v", previous, err)
	}
}

// A deploy queued before Git deploy was removed must neither fail nor reach the agent.
func TestDeployAfterRemovalDoesNothing(t *testing.T) {
	d := newDeps(t)
	staticSite(t, d, "shop")
	r := &Run{Deps: d}
	if err := handlers["site.deploy"](t.Context(), r, []byte(`{"site_id":1}`)); err != nil || !strings.Contains(r.Result, "removed") {
		t.Fatalf("%q %v", r.Result, err)
	}
}

func TestDeployKeepsWhatAReleaseWasMadeFrom(t *testing.T) {
	d := newDeps(t)
	site := staticSite(t, d, "shop")
	r := &Run{Deps: d}
	for i := range 45 {
		made := ops.SiteDeployOut{Commit: strings.Repeat("a", 40), Subject: "Fix", Author: "Ada"}
		if err := recordRelease(t.Context(), r, site.ID, fmt.Sprintf("202601010000%02d", i), made); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := d.Store.ListGitReleases(t.Context(), site.ID)
	if err != nil || len(rows) != 40 || rows[0].Subject != "Fix" || rows[0].Author != "Ada" {
		t.Fatalf("%d %v", len(rows), err)
	}
}
