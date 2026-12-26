package api

import (
	"os"
	"path/filepath"
	"testing"

	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/sshports"
	"bulwarkcp/internal/store/db"
)

func TestPortsAreShared(t *testing.T) {
	a := newTestAPI(t)
	ctx := t.Context()
	usual := sshports.File
	t.Cleanup(func() { sshports.File = usual })
	sshports.File = filepath.Join(t.TempDir(), "ports")
	if err := os.WriteFile(sshports.File, []byte(sshports.Format([]int{22, 9002})), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Store.CreateStack(ctx, db.CreateStackParams{Name: "web", Limits: "{}", Ports: `[{"port":9000,"protocol":"tcp"},{"port":9001,"protocol":"udp"}]`}); err != nil {
		t.Fatal(err)
	}
	app, err := a.Store.CreateSite(ctx, db.CreateSiteParams{Name: "node", Config: `{"kind":"app","port":3000}`})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		site int64
		kind apigen.SiteConfigKind
		port int
		ok   bool
	}{
		{0, "app", 3000, false}, {app.ID, "app", 3000, true}, {0, "app", 9000, false}, {0, "app", 9001, true},
		{0, "app", panelPort, false}, {0, "proxy", 9000, true}, {0, "proxy", panelPort, false}, {0, "static", 0, true},
		{0, "app", validate.CrowdSecPort, false}, {0, "proxy", validate.CrowdSecPort, false}, {0, "app", 3306, false}, {0, "proxy", 5432, false}, {0, "app", 8080, true},
		{0, "app", 9002, false}, {0, "proxy", 9002, false},
	} {
		if err := checkSitePort(ctx, a.Store.Queries, c.site, apigen.SiteConfig{Kind: c.kind, Port: c.port}); (err == nil) != c.ok {
			t.Errorf("%+v: %v", c, err)
		}
	}
	if port, err := freeSitePort(ctx, a.Store.Queries, 8999); err != nil || port != 9001 {
		t.Errorf("free port: %d %v", port, err)
	}
	if port, err := freeSitePort(ctx, a.Store.Queries, 9001); err != nil || port != 9003 {
		t.Errorf("a port of SSH was given away: %d %v", port, err)
	}
	if err := reservePorts(ctx, a.Store.Queries, 1, []jobs.StackPort{{Port: 9002, Protocol: "tcp"}}); err == nil {
		t.Error("a stack got the port of SSH")
	}
	// A site that forwards to the stack must not stop the stack from being updated.
	if _, err := a.Store.CreateSite(ctx, db.CreateSiteParams{Name: "front", Config: `{"kind":"proxy","port":9000}`}); err != nil {
		t.Fatal(err)
	}
	if err := reservePorts(ctx, a.Store.Queries, 1, []jobs.StackPort{{Port: 9000, Protocol: "tcp"}}); err != nil {
		t.Error(err)
	}
}
