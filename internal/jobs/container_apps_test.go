package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"bulwarkcp/internal/agent/ops"

	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/store/db"
)

const (
	appSecret      = "token-of-the-shop"
	appSecretNext  = "token-of-next-year"
	appRegistryKey = "registry-password-1"
	appDBPassword  = "0123456789abcdef0123456789abcdef"
)

// appServer is a server with one app. It writes down what happens to it, in short steps.
type appServer struct {
	t     *testing.T
	r     *Run
	agent *opsAgent
	site  db.Site
	app   db.App

	mu      sync.Mutex
	steps   []string
	fail    map[string]error  // for the step of this name
	during  map[string]func() // runs before the step is answered
	sick    map[int]bool      // slots whose app answers with 500
	noDB    bool              // the database never gets healthy
	imageID string
	hosts   []string

	snapshots []string
}

func (s *appServer) step(name string) error {
	s.mu.Lock()
	s.steps = append(s.steps, name)
	err, fn := s.fail[name], s.during[name]
	delete(s.during, name)
	s.mu.Unlock()
	if fn != nil {
		fn()
	}
	return err
}

func (s *appServer) want(steps ...string) {
	s.t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if !slices.Equal(s.steps, steps) {
		s.t.Errorf("got  %q\nwant %q", s.steps, steps)
	}
	s.steps = nil
}

// servicesIn shows a Compose file as "a:r1 database".
func servicesIn(t *testing.T, compose string) string {
	t.Helper()
	if err := validate.ComposeFile(compose); err != nil {
		t.Errorf("the linter refuses the project: %v\n%s", err, compose)
	}
	var p composeProject
	if err := yaml.Unmarshal([]byte(compose), &p); err != nil {
		t.Fatal(err)
	}
	var out []string
	for name, service := range p.Services {
		if name != AppDatabase {
			_, image, _ := strings.Cut(service.Image, ":")
			name = strings.TrimPrefix(name, "app-") + ":" + image
		}
		out = append(out, name)
	}
	slices.Sort(out)
	return strings.Join(out, " ")
}

func newAppServer(t *testing.T, change func(*apigen.AppConfig)) *appServer {
	t.Helper()
	r, agent := newRun(t)
	s := &appServer{t: t, r: r, agent: agent, fail: map[string]error{}, during: map[string]func(){}, sick: map[int]bool{}, imageID: "sha256:new"}
	r.Job.UserID, r.Job.Actor = new(int64(1)), "dana@example.com"
	for _, v := range []*time.Duration{&appPause, &appDrain} {
		original := *v
		*v = time.Millisecond
		t.Cleanup(func() { *v = original })
	}
	for _, v := range []*time.Duration{&appHealthWait, &appDatabaseWait} {
		original := *v
		*v = 5 * time.Millisecond
		t.Cleanup(func() { *v = original })
	}
	s.serve()
	s.create(change)
	return s
}

func (s *appServer) ports() (ports [2]int) {
	for slot := range ports {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			s.mu.Lock()
			defer s.mu.Unlock()
			s.hosts = append(s.hosts, r.Host+r.URL.EscapedPath())
			if s.sick[slot] {
				w.WriteHeader(http.StatusInternalServerError)
			}
		}))
		s.t.Cleanup(srv.Close)
		u, err := url.Parse(srv.URL)
		if err != nil {
			s.t.Fatal(err)
		}
		ports[slot], _ = strconv.Atoi(u.Port())
	}
	return ports
}

func appConfig(change func(*apigen.AppConfig)) apigen.AppConfig {
	c := apigen.AppConfig{
		Source: apigen.AppConfigSourceImage, Image: "ghcr.io/me/shop:1", RegistryUser: "robot-of-the-shop", Port: 8080, HealthPath: "/health", ReadOnly: true, UploadMb: 256,
		Limits: apigen.Limits{MemoryMb: 512, CPUPercent: 100, Tasks: 500}, Build: apigen.AppBuildLimits{Minutes: 10, MemoryMb: 1024},
	}
	if change != nil {
		change(&c)
	}
	return c
}

func withDatabase(c *apigen.AppConfig) {
	c.Database, c.Commands.Migrate = true, []string{"/app", "migrate"}
}

// create stores an app like the API does.
func (s *appServer) create(change func(*apigen.AppConfig)) {
	s.t.Helper()
	ctx, q, box := s.t.Context(), s.r.Store.Queries, s.r.Box
	config, ports := appConfig(change), s.ports()
	raw, _ := json.Marshal(map[string]any{"kind": "proxy", "domains": []string{"shop.test"}, "port": ports[0], "upload_mb": 256, "streaming": false})
	site, err := AddSite(ctx, q, box, db.CreateSiteParams{Name: "shop", Config: string(raw), CreatedAt: 1})
	if err != nil {
		s.t.Fatal(err)
	}
	env := []ops.Env{{Name: "TOKEN", Value: appSecret}}
	row, err := AppStack(box, db.Stack{Name: "shop"}, AppPlan{
		Name: "shop", Ports: ports, Limits: config.Limits, Volumes: config.Volumes, Database: config.Database, Password: appDBPassword,
		Versions: []AppVersion{{Image: 1, Config: config, Env: env}},
	})
	if err != nil {
		s.t.Fatal(err)
	}
	stack, err := AddStack(ctx, q, box, db.CreateStackParams{Name: "shop", Recipe: AppRecipe, Compose: row.Compose, EnvEnc: row.EnvEnc, Limits: row.Limits, Ports: row.Ports, CreatedAt: 1})
	if err != nil {
		s.t.Fatal(err)
	}
	stored, _ := json.Marshal(config)
	sealed, _ := box.SealJSON(AppEnvLabel(site.ID), env)
	password := ""
	if config.Database {
		password = appDBPassword
	}
	err = q.CreateApp(ctx, db.CreateAppParams{
		SiteID: site.ID, StackID: stack.ID, Config: string(stored), EnvEnc: sealed, RegistryEnc: SealAppText(box, AppRegistryLabel(site.ID), appRegistryKey),
		DatabaseEnc: SealAppText(box, AppDatabaseLabel(site.ID), password), CreatedAt: 1,
	})
	if err != nil {
		s.t.Fatal(err)
	}
	if config.Source == apigen.AppConfigSourceGit {
		if err := q.SaveGitDeploy(ctx, db.SaveGitDeployParams{SiteID: site.ID, Repository: "git@example.com:me/shop.git", Ref: "main", Build: "[]", Shared: "[]", Keep: 5, WebhookEnc: []byte{}}); err != nil {
			s.t.Fatal(err)
		}
	}
	s.site = site
	s.app, _ = q.GetApp(ctx, site.ID)
}

func (s *appServer) serve() {
	on := func(op string, name func(in map[string]any) string, answer any) {
		s.agent.on(op, func(in map[string]any) (any, error) { return answer, s.step(name(in)) })
	}
	text := func(v any) string { return strings.Trim(strings.ReplaceAll(fmt.Sprint(v), "<nil>", ""), "[]") }
	s.agent.on("stack.apply", func(in map[string]any) (any, error) {
		if services := servicesIn(s.t, in["compose"].(string)); in["start"] == true {
			return nil, s.step("start " + services)
		} else {
			return nil, s.step("write " + services)
		}
	})
	s.agent.on("site.apply", func(in map[string]any) (any, error) {
		site := in["site"].(map[string]any)
		ports, err := appPorts(s.stack())
		if err != nil {
			return nil, err
		}
		slot := "a"
		if int(site["port"].(float64)) == ports[1] {
			slot = "b"
		}
		switch {
		case site["suspended"] == true:
			slot = "suspended"
		case site["maintenance"] == true:
			slot = "maintenance"
		}
		return nil, s.step("site " + slot)
	})
	s.agent.on("stack.status", func(map[string]any) (any, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		status := "Up 2 seconds (healthy)"
		if s.noDB {
			status = "Restarting (1)"
		}
		return ops.StackStatusOut{Containers: []ops.Container{{Name: "shop-database-1", Status: status}}}, nil
	})
	s.agent.on("stack.fetch_image", func(in map[string]any) (any, error) {
		if in["password"] != appRegistryKey || in["username"] != "robot-of-the-shop" {
			s.t.Errorf("the registry got %v", in)
		}
		return ops.StackFetchImageOut{Digest: "sha256:" + strings.Repeat("d", 64), ImageID: s.imageID, Size: 5}, s.step("fetch " + text(in["number"]))
	})
	s.agent.on("stack.build", func(in map[string]any) (any, error) {
		return ops.StackBuildOut{Commit: "c0ffee", ImageID: s.imageID, Size: 5}, s.step(text(map[bool]any{true: "fresh "}[in["fresh"] == true]) + "build " + text(in["number"]) + " of " + text(in["ref"]))
	})
	s.agent.on("stack.run", func(in map[string]any) (any, error) {
		name := "run " + strings.TrimPrefix(in["service"].(string), "app-") + " " + text(in["command"])
		err := s.step(name)
		if failed, ok := errors.AsType[exitCode](err); ok {
			lines := []string{"cannot use " + appSecret + " and " + appRegistryKey}
			if len(s.app.DatabaseEnc) > 0 {
				lines = append(lines, appDBPassword)
			}
			return ops.StackRunOut{ExitCode: int(failed), Lines: lines}, nil
		}
		return ops.StackRunOut{Lines: []string{}}, err
	})
	on("stack.dump", func(in map[string]any) string { return "dump " + text(in["number"]) }, ops.StackDumpOut{Size: 7})
	on("stack.load_dump", func(in map[string]any) string { return "load " + text(in["number"]) }, nil)
	on("stack.prune", func(in map[string]any) string {
		name := "prune " + text(in["keep"])
		if forgotten := text(in["forget_dumps"]); forgotten != "" {
			name += " without dump " + forgotten
		}
		if in["drop_dumps"] == true {
			name += " and all dumps"
		}
		return name
	}, nil)
	on("stack.control", func(in map[string]any) string { return text(in["action"]) }, nil)
	on("stack.delete", func(map[string]any) string { return "delete" }, nil)
	s.agent.on("stack.backup", func(map[string]any) (any, error) {
		if err := s.step("backup"); err != nil {
			return nil, err
		}
		s.snapshots = append(s.snapshots, fmt.Sprintf("%064d", len(s.snapshots)+1))
		return ops.StackBackupOut{Snapshot: s.snapshots[len(s.snapshots)-1]}, nil
	})
	on("site.trash", func(map[string]any) string { return "trash" }, nil)
	on("site.restore", func(map[string]any) string { return "untrash" }, nil)
	on("site.purge", func(map[string]any) string { return "purge" }, nil)
	s.agent.on("stack.logs", func(map[string]any) (any, error) {
		return ops.StackLogsOut{Lines: []string{"app-a-1  | " + appSecret}}, nil
	})
	s.agent.on("stack.backup_list", func(in map[string]any) (any, error) { return snapshotsAt(s.snapshots...)(in) })
}

type exitCode int

func (e exitCode) Error() string { return "exit code " + strconv.Itoa(int(e)) }

func (s *appServer) job(kind string, args any) error {
	s.t.Helper()
	s.r.Job.Kind = kind
	return call(s.t, s.r, kind, args)
}

// cancelable runs a release that somebody cancels at a step.
func (s *appServer) canceledAt(step, kind string, args AppReleaseArgs) error {
	ctx, cancel := context.WithCancelCause(s.t.Context())
	s.during[step] = func() { cancel(errCanceled) }
	raw, _ := json.Marshal(args)
	s.r.Job.Kind = kind
	return handlers[kind](ctx, s.r, raw)
}

// live starts the first release and forgets the steps.
func (s *appServer) live() {
	s.t.Helper()
	if err := s.job(AppCreate, AppReleaseArgs{SiteID: s.site.ID}); err != nil {
		s.t.Fatal(err)
	}
	s.state(1, StackActive, "live")
	s.mu.Lock()
	defer s.mu.Unlock()
	s.steps, s.imageID = nil, "sha256:newer"
}

func (s *appServer) stack() db.Stack {
	s.t.Helper()
	stack, err := s.r.Store.GetStack(s.t.Context(), s.app.StackID)
	if err != nil {
		s.t.Error(err)
	}
	return stack
}

// state checks which release is live, the state of the stack and those of the releases, oldest first.
func (s *appServer) state(release int64, stack string, releases ...string) {
	s.t.Helper()
	app, err := s.r.Store.GetApp(s.t.Context(), s.site.ID)
	if err != nil {
		s.t.Fatal(err)
	}
	rows, err := s.r.Store.ListAppReleases(s.t.Context(), s.site.ID)
	if err != nil {
		s.t.Fatal(err)
	}
	var states []string
	for _, row := range slices.Backward(rows) {
		states = append(states, row.State)
	}
	if got := s.stack(); app.Release != release || got.State != stack || !slices.Equal(states, releases) {
		s.t.Errorf("release %d, stack %s (%s), releases %v; want %d, %s, %v", app.Release, got.State, got.LastError, states, release, stack, releases)
	}
	s.app = app
}

// noSecrets looks at everything that people can read.
func (s *appServer) noSecrets(err error) {
	s.t.Helper()
	s.r.mu.Lock()
	text := strings.Join(s.r.lines, "\n") + s.r.Result + s.stack().LastError + fmt.Sprint(err)
	s.r.mu.Unlock()
	rows, _ := s.r.Store.ListAppReleases(s.t.Context(), s.site.ID)
	for _, row := range rows {
		text += row.Error
	}
	audit, listErr := s.r.Store.ListAudit(s.t.Context(), db.ListAuditParams{})
	if listErr != nil {
		s.t.Fatal(listErr)
	}
	for _, entry := range audit {
		text += entry.Detail
	}
	for _, secret := range []string{appSecret, appSecretNext, appDBPassword, appRegistryKey} {
		if strings.Contains(text, secret) {
			s.t.Errorf("%s can be read: %s", secret, text)
		}
	}
}

func wantError(t *testing.T, err error, parts ...string) {
	t.Helper()
	if err == nil {
		t.Fatalf("no error, want one about %q", parts)
	}
	for _, part := range parts {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("%q says nothing about %q", err, part)
		}
	}
}

func TestFirstReleaseOfAnApp(t *testing.T) {
	s := newAppServer(t, nil)
	if err := s.job(AppCreate, AppReleaseArgs{SiteID: s.site.ID}); err != nil {
		t.Fatal(err)
	}
	s.want("site maintenance", "write a:r1", "fetch 1", "write a:r1", "start a:r1", "site a", "prune 1")
	s.state(1, StackActive, "live")
	row, _ := s.r.Store.GetAppRelease(t.Context(), db.GetAppReleaseParams{SiteID: s.site.ID, Number: 1})
	if row.Digest == "" || row.ImageID != "sha256:new" || row.Actor != "dana@example.com" || row.LiveAt == 0 {
		t.Errorf("%+v", row)
	}
	if !slices.Contains(s.hosts, "shop.test/health") {
		t.Errorf("the health check asked %q", s.hosts)
	}
	audit, _ := s.r.Store.ListAudit(t.Context(), db.ListAuditParams{})
	if len(audit) != 1 || audit[0].Action != "app-release" || audit[0].Ok != 1 || audit[0].ActorType != "system" || !strings.Contains(audit[0].Detail, `"release":1`) {
		t.Errorf("audit: %+v", audit)
	}
}

func TestGoLimits(t *testing.T) {
	for _, c := range []struct {
		memory, cpu, cores int
		limit, procs       string
	}{
		{256, 100, 8, "230MiB", "2"}, {256, 250, 8, "230MiB", "3"}, {1024, 400, 2, "921MiB", "2"}, {128, 100, 1, "115MiB", "1"},
	} {
		got := goLimits(c.memory, c.cpu, c.cores)
		if got["GOMEMLIMIT"] != c.limit || got["GOMAXPROCS"] != c.procs {
			t.Errorf("%+v: %v", c, got)
		}
	}
	// What somebody sets for the app wins.
	config := apigen.AppConfig{Port: 8080, Limits: apigen.Limits{MemoryMb: 512, CPUPercent: 100, Tasks: 512}}
	plan := AppPlan{Name: "demo", Ports: [2]int{1024, 1025}, Limits: config.Limits, Versions: []AppVersion{{Image: 1, Config: config, Env: []ops.Env{{Name: "GOMEMLIMIT", Value: "off"}}}}}
	in, err := plan.Render(true)
	if err != nil || !strings.Contains(in.Compose, "GOMEMLIMIT: ${A_GOMEMLIMIT}") || strings.Contains(in.Compose, "MiB") {
		t.Errorf("%v\n%s", err, in.Compose)
	}
}
