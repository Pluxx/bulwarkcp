package jobs

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/store/db"
)

func newStack(t *testing.T, r *Run, name, state string) db.Stack {
	t.Helper()
	env, err := r.Box.SealJSON(StackEnvLabel(name), nil)
	if err != nil {
		t.Fatal(err)
	}
	s, err := r.Store.CreateStack(t.Context(), db.CreateStackParams{Name: name, EnvEnc: env, Limits: "{}", Ports: "[]", CreatedAt: 1})
	if err == nil {
		err = r.Store.SetStackState(t.Context(), db.SetStackStateParams{State: state, ID: s.ID})
	}
	if err == nil {
		err = r.Store.AddStackRule(t.Context(), db.AddStackRuleParams{StackID: &s.ID, Port: 1000 + s.ID, Protocol: "tcp", Sources: "[]", Enabled: flagOf(state == StackActive)})
	}
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func flagOf(on bool) int64 {
	if on {
		return 1
	}
	return 0
}

func stackStates(t *testing.T, r *Run) string {
	t.Helper()
	rows, err := r.Store.ListStacks(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, s := range rows {
		out = append(out, s.Name+"="+s.State)
	}
	return strings.Join(out, " ")
}

func openStackPorts(t *testing.T, r *Run) (n int) {
	t.Helper()
	rows, err := r.Store.ListFirewallRules(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return len(EnabledRules(rows))
}

func (a *opsAgent) forget() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.calls = nil
}

func stackActions(a *opsAgent) string {
	var out []string
	for i, name := range a.inputs("stack.control", "name") {
		out = append(out, name.(string)+":"+a.inputs("stack.control", "action")[i].(string))
	}
	return strings.Join(out, " ")
}

func TestDockerOffStopsAllAndOnStartsWhatRan(t *testing.T) {
	r, agent := newRun(t)
	newStack(t, r, "game", StackActive)
	newStack(t, r, "idle", StackStopped)
	newStack(t, r, "wiki", StackActive)
	newStack(t, r, "zero", StackPending)
	if err := features.Set(t.Context(), r.Store, "docker", true); err != nil {
		t.Fatal(err)
	}
	broken := true
	agent.on("stack.control", func(in map[string]any) (any, error) {
		switch {
		case in["name"] == "zero":
			return nil, proto.Errorf("not_found", "there is no stack zero")
		case in["name"] == "wiki" && broken:
			return nil, errors.New("processes stay")
		}
		return struct{}{}, nil
	})
	off, on := FeatureArgs{Name: "docker"}, FeatureArgs{Name: "docker", Enabled: true}

	err := switchFeature(t.Context(), r, off)
	if err == nil || !strings.Contains(err.Error(), "wiki: processes stay") || !features.Enabled(t.Context(), r.Store, "docker") {
		t.Fatalf("a stack still runs, but Docker counts as off: %v", err)
	}
	if got := stackStates(t, r); got != "game=stopped idle=stopped wiki=active zero=pending" {
		t.Fatal(got)
	}

	broken = false
	if err := switchFeature(t.Context(), r, off); err != nil {
		t.Fatal(err)
	}
	if got := stackStates(t, r); got != "game=stopped idle=stopped wiki=stopped zero=pending" || features.Enabled(t.Context(), r.Store, "docker") || openStackPorts(t, r) != 0 {
		t.Fatalf("%s, %d open ports", got, openStackPorts(t, r))
	}

	agent.on("stack.control", func(in map[string]any) (any, error) {
		if in["name"] == "wiki" {
			return nil, errors.New("port in use")
		}
		return struct{}{}, nil
	})
	agent.forget()
	err = switchFeature(t.Context(), r, on)
	if err == nil || !strings.Contains(err.Error(), "wiki: port in use") || !features.Enabled(t.Context(), r.Store, "docker") {
		t.Fatalf("switched on: %v", err)
	}
	if got := stackActions(agent); got != "game:start wiki:start" {
		t.Fatal(got)
	}
	if got := stackStates(t, r); got != "game=active idle=stopped wiki=stopped zero=pending" || openStackPorts(t, r) != 1 {
		t.Fatalf("%s, %d open ports", got, openStackPorts(t, r))
	}
	if ids, err := stacksToResume(t.Context(), r.Store.Queries); err != nil || len(ids) != 0 {
		t.Fatalf("still remembered: %v %v", ids, err)
	}
}

func TestAPersonsChoiceReplacesTheRememberedState(t *testing.T) {
	r, _ := newRun(t)
	game := newStack(t, r, "game", StackActive)
	if err := stopStacks(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"start", "stop"} {
		if err := controlStack(t.Context(), r, StackControlArgs{StackID: game.ID, Action: action}); err != nil {
			t.Fatal(err)
		}
	}
	if ids, err := stacksToResume(t.Context(), r.Store.Queries); err != nil || len(ids) != 0 {
		t.Fatalf("a stopped stack would start again: %v %v", ids, err)
	}
}

func TestDatabasesStayOnWhileOneIsLeft(t *testing.T) {
	r, agent := newRun(t)
	site := newSite(t, r, "shop")
	if err := features.Set(t.Context(), r.Store, "databases", true); err != nil {
		t.Fatal(err)
	}
	enabled := func() bool { return features.Enabled(t.Context(), r.Store, "databases") }
	off := FeatureArgs{Name: "databases"}

	d := newDatabase(t, r, site, "shop", DatabaseFailed)
	if err := switchFeature(t.Context(), r, off); err == nil || strings.Contains(err.Error(), "shop") || agent.count("db.power") != 0 || !enabled() {
		t.Fatalf("switched off with a database: %v", err)
	}
	if err := r.Store.DeleteDatabase(t.Context(), d.ID); err != nil {
		t.Fatal(err)
	}

	agent.on("db.power", func(map[string]any) (any, error) {
		return nil, proto.Errorf("conflict", "mariadb still has the database x")
	})
	if err := switchFeature(t.Context(), r, off); err == nil || !enabled() {
		t.Fatalf("the server runs, but counts as off: %v", err)
	}

	// A database appears while the servers stop: they must come back.
	agent.on("db.power", func(in map[string]any) (any, error) {
		if in["on"] == false {
			_, err := AddDatabase(t.Context(), r.Store.Queries, r.Box, site.ID, "mariadb", "late")
			return struct{}{}, err
		}
		return struct{}{}, nil
	})
	agent.forget()
	if err := switchFeature(t.Context(), r, off); err == nil || !enabled() || !slices.Equal(agent.inputs("db.power", "on"), []any{false, true}) {
		t.Fatalf("%v, calls %v", err, agent.inputs("db.power", "on"))
	}
	rows, err := r.Store.ListDatabases(t.Context())
	if err != nil || len(rows) != 1 {
		t.Fatalf("%v %v", rows, err)
	}
	if err := r.Store.DeleteDatabase(t.Context(), rows[0].ID); err != nil {
		t.Fatal(err)
	}

	agent.on("db.power", nil)
	if err := switchFeature(t.Context(), r, off); err != nil || enabled() {
		t.Fatal(err)
	}
	if err := switchFeature(t.Context(), r, FeatureArgs{Name: "databases", Enabled: true}); err != nil || !enabled() {
		t.Fatal(err)
	}
}

func TestStacksAndFeaturesWaitForEachOther(t *testing.T) {
	r, _ := newRun(t)
	game, wiki := newStack(t, r, "game", StackActive), newStack(t, r, "wiki", StackActive)
	add := func(kind, lock string, stack *int64) {
		if _, err := Enqueue(t.Context(), r.Store.Queries, r.Box, Spec{Kind: kind, Lock: lock, StackID: stack}); err != nil {
			t.Fatal(err)
		}
	}
	add("stack.apply", StackLock(game.ID), &game.ID)
	add("feature.set", SystemLock, nil)
	add("stack.control", StackLock(wiki.ID), &wiki.ID)
	add("site.apply", SiteLock(1), nil)
	claim := func() db.Job {
		j, err := r.Store.ClaimJob(t.Context(), time.Now().Unix())
		if err != nil {
			return db.Job{}
		}
		return j
	}
	finish := func(j db.Job) {
		if err := r.Store.FinishJob(t.Context(), db.FinishJobParams{State: "done", FinishedAt: 1, ID: j.ID}); err != nil {
			t.Fatal(err)
		}
	}
	apply, site := claim(), claim()
	if apply.Kind != "stack.apply" || site.Kind != "site.apply" || claim().ID != 0 {
		t.Fatalf("started %s and %s, or more", apply.Kind, site.Kind)
	}
	finish(apply)
	feature := claim()
	if feature.Kind != "feature.set" || claim().ID != 0 {
		t.Fatalf("started %q, or a stack while a feature is switched", feature.Kind)
	}
	finish(feature)
	if last := claim(); last.Kind != "stack.control" {
		t.Fatalf("started %q", last.Kind)
	}
}

func TestSuspendedSiteRunsNothingUntilItIsResumed(t *testing.T) {
	r, agent := newRun(t)
	site := newSite(t, r, "shop")
	for _, enabled := range []int64{1, 0} {
		if _, err := r.Store.CreateCronJob(t.Context(), db.CreateCronJobParams{SiteID: site.ID, Name: "x", Schedule: "daily", Command: `["true"]`, TimeoutS: 5, Enabled: enabled, CreatedAt: 1}); err != nil {
			t.Fatal(err)
		}
	}
	args, err := json.Marshal(SiteArgs{SiteID: site.ID})
	if err != nil {
		t.Fatal(err)
	}
	if err := handlers["site.suspend"](t.Context(), r, args); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"site.deploy", "cron.run"} {
		if err := handlers[kind](t.Context(), r, args); err == nil || !strings.Contains(err.Error(), "suspended") {
			t.Errorf("%s on a suspended site: %v", kind, err)
		}
	}
	if agent.count("site.deploy")+agent.count("cron.run")+agent.count("cron.apply") != 0 {
		t.Fatal("the agent was asked to run something")
	}
	if err := handlers["site.resume"](t.Context(), r, args); err != nil {
		t.Fatal(err)
	}
	if got := agent.inputs("cron.apply", "enabled"); !slices.Equal(got, []any{true, false}) {
		t.Fatalf("timers after resuming: %v", got)
	}
}
