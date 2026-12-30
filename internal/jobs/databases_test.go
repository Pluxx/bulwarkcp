package jobs

import (
	"encoding/json"
	"errors"
	"net"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/siteconf"
	"bulwarkcp/internal/store/db"
)

// opsAgent answers agent calls from a table and remembers them. Operations without an entry succeed with an empty result.
type opsAgent struct {
	mu    sync.Mutex
	reply map[string]func(in map[string]any) (any, error)
	line  map[string]string // of progress, before the reply
	calls []proto.Request
}

func (a *opsAgent) on(op string, fn func(in map[string]any) (any, error)) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.reply[op] = fn
}

func (a *opsAgent) count(op string) (n int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, c := range a.calls {
		if c.Op == op {
			n++
		}
	}
	return n
}

// inputs returns one field of all calls of an operation.
func (a *opsAgent) inputs(op, field string) (out []any) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, c := range a.calls {
		in := map[string]any{}
		if c.Op == op && json.Unmarshal(c.Input, &in) == nil {
			out = append(out, in[field])
		}
	}
	return out
}

// errAgentGone as an answer: the agent ends without one.
var errAgentGone = errors.New("gone")

func (a *opsAgent) serve(conn net.Conn) {
	defer conn.Close()
	var req proto.Request
	if proto.Read(conn, &req) != nil {
		return
	}
	a.mu.Lock()
	a.calls = append(a.calls, req)
	fn, line := a.reply[req.Op], a.line[req.Op]
	a.mu.Unlock()
	if line != "" {
		_ = proto.Write(conn, proto.Response{Log: line})
	}
	res := proto.Response{Done: true, Output: json.RawMessage("{}")}
	if fn != nil {
		in := map[string]any{}
		_ = json.Unmarshal(req.Input, &in)
		out, err := fn(in)
		if errors.Is(err, errAgentGone) {
			return
		}
		if err != nil && !errors.As(err, &res.Error) {
			res.Error = proto.Errorf("failed", "%v", err)
		}
		if err == nil {
			res.Output, _ = json.Marshal(out)
		}
	}
	_ = proto.Write(conn, res)
}

func newRun(t *testing.T) (*Run, *opsAgent) {
	t.Helper()
	d := newDeps(t)
	a := &opsAgent{reply: map[string]func(map[string]any) (any, error){}}
	socket := filepath.Join(t.TempDir(), "a.sock")
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go a.serve(conn)
		}
	}()
	d.Agent = &ops.Client{Socket: socket}
	return &Run{Deps: d}, a
}

func newSite(t *testing.T, r *Run, name string) db.Site {
	t.Helper()
	s, err := r.Store.CreateSite(t.Context(), db.CreateSiteParams{
		Name: name, Config: `{"kind":"static","domains":["` + name + `.test"],"docroot":"public"}`, CreatedAt: 1,
	})
	if err == nil {
		err = r.Store.SetSiteState(t.Context(), db.SetSiteStateParams{State: "active", ID: s.ID})
		s.State = "active"
	}
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func newDatabase(t *testing.T, r *Run, site db.Site, name, state string) db.Database {
	t.Helper()
	d, err := AddDatabase(t.Context(), r.Store.Queries, r.Box, site.ID, "mariadb", name)
	if err == nil {
		err = r.Store.SetDatabaseState(t.Context(), db.SetDatabaseStateParams{State: state, ID: d.ID})
		d.State = state
	}
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func dumpsTo(file string) func(map[string]any) (any, error) {
	return func(in map[string]any) (any, error) {
		return ops.DBDumpOut{File: "backups/" + in["name"].(string) + file}, nil
	}
}

func envOf(t *testing.T, r *Run, site int64) map[string]string {
	t.Helper()
	rows, err := r.Store.ListEnv(t.Context(), site)
	if err != nil {
		t.Fatal(err)
	}
	env := map[string]string{}
	for _, e := range rows {
		v, err := r.Box.Open(siteconf.EnvLabel(site, e.Name), e.ValueEnc)
		if err != nil {
			t.Fatal(err)
		}
		env[e.Name] = string(v)
	}
	return env
}

func TestWizardDatabase(t *testing.T) {
	r, agent := newRun(t)
	site := newSite(t, r, "shop")
	args := SiteCreateArgs{SiteID: site.ID, Database: "mariadb"}
	if err := createSiteDatabase(t.Context(), r, site, args); err == nil {
		t.Fatal("created a database although the feature is off")
	}
	if err := features.Set(t.Context(), r.Store, "databases", true); err != nil {
		t.Fatal(err)
	}
	agent.on("db.create", func(in map[string]any) (any, error) {
		if in["name"] == "shop" { // somebody created this one by hand
			return nil, proto.Errorf("conflict", "a database named shop exists already")
		}
		return struct{}{}, nil
	})
	if err := createSiteDatabase(t.Context(), r, site, args); err != nil {
		t.Fatal(err)
	}
	rows, err := r.Store.ListDatabases(t.Context())
	if err != nil || len(rows) != 1 || !strings.HasPrefix(rows[0].Name, "shop_") || rows[0].State != DatabaseActive {
		t.Fatalf("databases: %+v %v", rows, err)
	}
	env := envOf(t, r, site.ID)
	if env["DB_NAME"] != rows[0].Name || env["DB_PASSWORD"] != agent.inputs("db.create", "password")[1] || agent.count("site.apply") != 1 {
		t.Fatalf("environment: %v", env)
	}

	previous := env["DB_PASSWORD"]
	if err := resetDatabasePassword(t.Context(), r, DatabaseArgs{DatabaseID: rows[0].ID, Password: "a-new-password-0123"}); err != nil {
		t.Fatal(err)
	}
	if env = envOf(t, r, site.ID); env["DB_PASSWORD"] != "a-new-password-0123" || previous == env["DB_PASSWORD"] || agent.count("site.apply") != 2 {
		t.Fatalf("the site keeps the old password: %v", env)
	}
}

func TestCreateDatabaseFailures(t *testing.T) {
	r, agent := newRun(t)
	site := newSite(t, r, "shop")
	for _, c := range []struct {
		err   *proto.Error
		state string // empty: the row is gone
	}{{proto.Errorf("not_found", "mariadb is not installed"), ""}, {proto.Errorf("failed", "disk full"), DatabaseFailed}} {
		d := newDatabase(t, r, site, "shop", DatabasePending)
		agent.on("db.create", func(map[string]any) (any, error) { return nil, c.err })
		if err := createDatabase(t.Context(), r, d); ops.ErrorCode(err) != c.err.Code {
			t.Fatalf("error: %v", err)
		}
		got, _ := r.Store.GetDatabase(t.Context(), d.ID)
		if got.State != c.state {
			t.Errorf("%s: state %q, want %q", c.err.Code, got.State, c.state)
		}
	}
}

func TestTrialDatabaseIsTaken(t *testing.T) {
	r, _ := newRun(t)
	site := newSite(t, r, "shop")
	if _, err := AddDatabase(t.Context(), r.Store.Queries, r.Box, site.ID, "mariadb", "bulwarkcp_backup_trial"); !errors.Is(err, ErrDatabaseName) {
		t.Fatalf("a check of backups would remove it: %v", err)
	}
}

func TestDropDatabase(t *testing.T) {
	r, agent := newRun(t)
	site := newSite(t, r, "shop")
	d := newDatabase(t, r, site, "shop", DatabaseActive)
	agent.on("db.list", func(map[string]any) (any, error) {
		return ops.DBListOut{Databases: []ops.DBInfo{{Name: "shop", Size: 5}}}, nil
	})
	agent.on("db.dump", func(map[string]any) (any, error) { return nil, errors.New("disk full") })
	drop := func() error { return dropDatabaseJob(t.Context(), r, DatabaseArgs{DatabaseID: d.ID}) }
	if err := drop(); err == nil || agent.count("db.drop") != 0 {
		t.Fatalf("dropped without a dump: %v", err)
	}
	agent.on("db.dump", dumpsTo("-1.sql.gz"))
	if err := drop(); err != nil || agent.count("db.drop") != 1 || !strings.Contains(r.Result, "backups/shop-1.sql.gz") {
		t.Fatalf("drop: %v, %q", err, r.Result)
	}
	// This one never reached the server, where the name may belong to somebody else.
	d = newDatabase(t, r, site, "foreign", DatabasePending)
	if err := drop(); err != nil || agent.count("db.drop") != 1 {
		t.Fatalf("drop of a pending database: %v", err)
	}
	if rows, _ := r.Store.ListDatabases(t.Context()); len(rows) != 0 {
		t.Fatalf("rows left: %v", rows)
	}
}

func TestImportDumpsFirst(t *testing.T) {
	r, agent := newRun(t)
	d := newDatabase(t, r, newSite(t, r, "shop"), "shop", DatabaseActive)
	args := DatabaseArgs{DatabaseID: d.ID, Path: "app/new.sql"}
	agent.on("db.dump", func(map[string]any) (any, error) { return nil, errors.New("disk full") })
	if err := importDatabase(t.Context(), r, args); err == nil || agent.count("db.import") != 0 {
		t.Fatalf("imported without a dump: %v", err)
	}
	agent.on("db.dump", dumpsTo("-1.sql.gz"))
	agent.on("db.import", func(map[string]any) (any, error) { return nil, errors.New("syntax error") })
	if err := importDatabase(t.Context(), r, args); err == nil || !strings.Contains(err.Error(), "backups/shop-1.sql.gz") {
		t.Fatalf("the error must name the dump: %v", err)
	}
	if got, err := r.Store.GetDatabase(t.Context(), d.ID); err != nil || got.State != DatabaseActive {
		t.Fatalf("state after a failed import: %+v %v", got, err)
	}
}

func TestPurgeDropsDatabases(t *testing.T) {
	r, agent := newRun(t)
	site := newSite(t, r, "shop")
	newDatabase(t, r, site, "shop", DatabaseActive)
	newDatabase(t, r, newSite(t, r, "other"), "other", DatabaseActive)
	for _, step := range duringPurge {
		if err := step(t.Context(), r, site); err != nil {
			t.Fatal(err)
		}
	}
	if got := agent.inputs("db.drop", "name"); !slices.Equal(got, []any{"shop"}) {
		t.Fatalf("dropped: %v", got)
	}
}

func jobCount(t *testing.T, r *Run) (n int) {
	t.Helper()
	if err := r.Store.DB.QueryRowContext(t.Context(), "SELECT count(*) FROM jobs").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
