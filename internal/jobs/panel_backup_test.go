package jobs

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/panelrestore"
	"bulwarkcp/internal/secrets"
	"bulwarkcp/internal/store/db"
)

func planPanel(t *testing.T, r *Run, enabled int64) db.BackupTarget {
	t.Helper()
	target := newTarget(t, r, "vault", "rest:https://backup.example.com/panel")
	err := r.Store.SetPanelBackupPlan(t.Context(), db.SetPanelBackupPlanParams{TargetID: target.ID, PasswordEnc: SealPanelPassword(r.Box, "only for the panel"), Hour: 0, KeepDaily: 7, Enabled: enabled})
	if err != nil {
		t.Fatal(err)
	}
	return target
}

func panelPlan(t *testing.T, r *Run) db.PanelBackupPlan {
	t.Helper()
	p, err := r.Store.GetPanelBackupPlan(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestPanelBackup(t *testing.T) {
	r, agent := newRun(t)
	agent.on("component.install", func(map[string]any) (any, error) { return nil, nil })
	if err := backUpPanel(t.Context(), r, struct{}{}); err == nil || !strings.Contains(err.Error(), "no backup target") {
		t.Fatal(err)
	}
	planPanel(t, r, 1)
	if err := r.Store.SetSetting(t.Context(), db.SetSettingParams{Key: settingBackupHost, Value: "bulwarkcp-0a0b0c0d"}); err != nil {
		t.Fatal(err)
	}
	agent.on("panel.backup", func(map[string]any) (any, error) { return nil, errors.New("connection to backup.example.com refused") })
	if err := backUpPanel(t.Context(), r, struct{}{}); err == nil || !slices.Equal(alertKeys(t, r), []string{panelBackupAlertKey}) {
		t.Fatal(err, alertKeys(t, r))
	}
	agent.on("panel.backup", func(in map[string]any) (any, error) {
		if in["keep_daily"] != 7.0 || in["password"] != "only for the panel" || in["host"] != "bulwarkcp-0a0b0c0d" {
			t.Errorf("input: %v", in)
		}
		return ops.PanelBackupOut{Snapshot: newSnapshot, Stored: 4096}, nil
	})
	if err := backUpPanel(t.Context(), r, struct{}{}); err != nil {
		t.Fatal(err)
	}
	if p := panelPlan(t, r); p.LastOkAt == 0 || p.StoredBytes != 4096 || len(alertKeys(t, r)) != 0 {
		t.Fatalf("%+v, alerts %v", p, alertKeys(t, r))
	}
}

func TestPanelBackupSchedule(t *testing.T) {
	r, _ := newRun(t)
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.Local)
	check := func(want int, what string) {
		t.Helper()
		if err := enqueueDuePanelBackup(t.Context(), r.Deps, now); err != nil {
			t.Fatal(err)
		}
		if n := jobCount(t, r); n != want {
			t.Fatalf("%s: %d jobs", what, n)
		}
	}
	check(0, "no plan")
	target := planPanel(t, r, 0)
	check(0, "switched off")
	planOn := db.SetPanelBackupPlanParams{TargetID: target.ID, PasswordEnc: SealPanelPassword(r.Box, "only for the panel"), KeepDaily: 7, Enabled: 1}
	if err := r.Store.SetPanelBackupPlan(t.Context(), planOn); err != nil {
		t.Fatal(err)
	}
	check(1, "due")
	check(1, "queued already")

	if err := r.Store.SetPanelBackupOk(t.Context(), db.SetPanelBackupOkParams{LastOkAt: now.Add(-3 * 24 * time.Hour).Unix(), TargetID: target.ID}); err != nil {
		t.Fatal(err)
	}
	now = now.Add(3 * time.Hour)
	check(1, "late")
	if !slices.Equal(alertKeys(t, r), []string{panelBackupAlertKey}) {
		t.Fatal("no alert for a backup that never gets to run")
	}
}

func rebuildStates(t *testing.T, q *db.Queries) map[string]string {
	t.Helper()
	rows, err := q.ListRebuildItems(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	states := map[string]string{}
	for _, i := range rows {
		states[i.Kind+" "+i.Name] = i.State
		if (i.State == RebuildFailed || i.State == RebuildSkipped) != (i.Error != "") {
			t.Errorf("%s %s is %s: %q", i.Kind, i.Name, i.State, i.Error)
		}
	}
	return states
}

func TestRebuildGoesOnAfterAFailure(t *testing.T) {
	r, agent := newRun(t)
	shop, bare := newSite(t, r, "shop"), newSite(t, r, "bare")
	newPlan(t, r, shop)
	d := newDatabase(t, r, shop, "shop", DatabasePending)
	for _, s := range []db.Site{shop, bare} {
		if err := r.Store.SetSiteState(t.Context(), db.SetSiteStateParams{State: "pending", ID: s.ID}); err != nil {
			t.Fatal(err)
		}
	}
	for _, i := range []db.AddRebuildItemParams{{Kind: "component", Name: "php8.4"}, {Kind: "component", Name: "redis"}, {Kind: "site", Name: "shop"}, {Kind: "site", Name: "bare"}, {Kind: "site", Name: "gone"}} {
		if err := r.Store.AddRebuildItem(t.Context(), i); err != nil {
			t.Fatal(err)
		}
	}
	broken := true
	agent.on("component.install", func(in map[string]any) (any, error) {
		if broken && in["component"] == "redis" {
			return nil, errors.New("no such package")
		}
		return nil, nil
	})
	agent.on("db.list", func(map[string]any) (any, error) { return ops.DBListOut{}, nil })
	agent.on("backup.list", func(map[string]any) (any, error) {
		return ops.BackupListOut{Snapshots: []ops.Snapshot{snapshotAt(oldSnapshot, time.Now().Add(-time.Hour)), snapshotAt(newSnapshot, time.Now())}}, nil
	})
	agent.on("file.list", func(in map[string]any) (any, error) {
		return ops.FileListOut{Entries: []ops.FileEntry{{Name: "shop-20260509T030000Z.sql.gz"}, {Name: "shop-20260510T030000Z.sql.gz"}, {Name: "shop-eu-20260511T030000Z.sql.gz"}}}, nil
	})
	err := rebuildPanel(t.Context(), r, struct{}{})
	if err == nil || !strings.HasPrefix(err.Error(), "2 of 5") {
		t.Fatal(err)
	}
	states := rebuildStates(t, r.Store.Queries)
	for item, want := range map[string]string{"component php8.4": RebuildDone, "component redis": RebuildFailed, "site shop": RebuildDone, "site bare": RebuildSkipped, "site gone": RebuildFailed} {
		if states[item] != want {
			t.Errorf("%s is %s instead of %s", item, states[item], want)
		}
	}
	password, err := DatabasePassword(r.Box, d)
	if err != nil || !slices.Equal(agent.inputs("db.create", "password"), []any{password}) {
		t.Errorf("the database has another password than the site's settings: %v", err)
	}
	if got := agent.inputs("db.import", "path"); len(got) != 1 || !strings.HasSuffix(got[0].(string), "/backups/shop-20260510T030000Z.sql.gz") {
		t.Errorf("imported %v", got)
	}
	if got := agent.inputs("backup.restore", "in_place"); !slices.Equal(got, []any{false, true}) {
		t.Errorf("restored %v", got)
	}
	if row, err := r.Store.GetDatabase(t.Context(), d.ID); err != nil || row.State != DatabaseActive {
		t.Errorf("the database is %s: %v", row.State, err)
	}

	broken = false
	agent.forget()
	if n, err := r.Store.RetryRebuildItems(t.Context()); err != nil || n != 2 {
		t.Fatal(n, err)
	}
	if err := rebuildPanel(t.Context(), r, struct{}{}); err == nil || agent.count("component.install") != 1 || agent.count("backup.restore") != 0 {
		t.Fatalf("the second round did more than what had failed: %v", err)
	}
}

// A database of the same name can belong to somebody else on this server.
func TestRebuildLeavesForeignDatabasesAlone(t *testing.T) {
	r, agent := newRun(t)
	site := newSite(t, r, "shop")
	d := newDatabase(t, r, site, "shop", DatabasePending)
	agent.on("db.list", func(map[string]any) (any, error) {
		return ops.DBListOut{Databases: []ops.DBInfo{{Name: d.Name}}}, nil
	})
	if err := rebuildDatabase(t.Context(), r, d); err == nil || agent.count("db.create")+agent.count("db.drop")+agent.count("db.password") != 0 {
		t.Fatalf("%v, agent: %v", err, agent.count("db.drop"))
	}
	if row, _ := r.Store.GetDatabase(t.Context(), d.ID); row.State != DatabasePending {
		t.Fatalf("state %s: the next try would delete it", row.State)
	}
}

func newMove(t *testing.T, r *Run, facts panelrestore.Facts) *Move {
	t.Helper()
	st, box := openPanel(t, "here.db", 9)
	return &Move{From: PanelCopy{r.Store, r.Box}, Here: PanelCopy{st, box}, Facts: facts}
}

func TestMoveToAnotherServer(t *testing.T) {
	r, _ := newRun(t)
	ctx := t.Context()
	stays, shop := newSite(t, r, "stays"), newSite(t, r, "shop")
	d := newDatabase(t, r, shop, "shop", DatabaseActive)
	kept := newDatabase(t, r, stays, "stays", DatabaseActive)
	newStack(t, r, "app", StackActive)
	newStack(t, r, "idle", StackStopped)
	enqueued(t, r, PanelBackupSpec())
	if err := RaiseAlert(ctx, r.Deps, Alert{Key: "disk", Severity: "critical", Title: "full"}); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(
		r.Store.SetSiteState(ctx, db.SetSiteStateParams{State: "suspended", ID: shop.ID}),
		r.Store.SetSetting(ctx, db.SetSettingParams{Key: SettingHostname, Value: "old.example.com"}),
		r.Store.SetSetting(ctx, db.SetSettingParams{Key: SettingServerIPs, Value: "192.0.2.1"}),
		r.Store.SetSetting(ctx, db.SetSettingParams{Key: SettingACMEEmail, Value: "me@example.com"}),
		second(r.Store.CreateFirewallRule(ctx, db.CreateFirewallRuleParams{Port: 9999, PortEnd: 9999, Protocol: "tcp", Sources: "[]", Enabled: 1})),
	); err != nil {
		t.Fatal(err)
	}
	m := newMove(t, r, panelrestore.Facts{
		Backup:     panelrestore.Manifest{Components: []string{"mariadb", "fail2ban", "ldb", "node24"}, PHPExtensions: map[string][]string{"8.4": {"imagick"}}},
		Components: []string{"node24"}, Sites: []string{"stays", "stranger"},
	})
	if err := errors.Join(
		m.Here.SetSetting(ctx, db.SetSettingParams{Key: SettingHostname, Value: "new.example.com"}),
		saveNames(ctx, m.Here.Queries, settingFormerNames, []string{"was-here.example.com"}),
		saveNames(ctx, r.Store.Queries, settingFormerNames, []string{"older.example.com", "new.example.com", "192.0.2.7"}),
		second(m.Here.CreateFirewallRule(ctx, db.CreateFirewallRuleParams{Port: 2222, PortEnd: 2222, Protocol: "tcp", Sources: "[]", Enabled: 1})),
	); err != nil {
		t.Fatal(err)
	}
	newWorkspace(t, r, "there")
	own, err := m.Here.CreateWorkspace(ctx, db.CreateWorkspaceParams{Name: "here", CreatedAt: 1})
	if err == nil {
		_, err = m.Here.CreateConsole(ctx, db.CreateConsoleParams{WorkspaceID: own.ID, Tool: "shell", Folder: "."})
	}
	if err == nil {
		err = m.Here.SetReviewer(ctx, db.SetReviewerParams{WorkspaceID: own.ID, Tool: "pi", Provider: "deepseek", Model: "deepseek-flash", KeyEnc: m.Here.Box.Seal(ReviewerLabel(own.ID), []byte("sk-here")), Daily: 5})
	}
	const helpers = `[{"name":"review","tool":"codex","model":"","when":"x"}]`
	if err == nil {
		err = m.Here.SetHelpers(ctx, db.SetHelpersParams{Helpers: helpers, ID: own.ID})
	}
	source := db.CodingSource{WorkspaceID: own.ID, Kind: "gitlab", Host: "git.example.com", Project: "a/b", Folder: "shop"}
	if err == nil {
		source, err = m.Here.CreateSource(ctx, db.CreateSourceParams{WorkspaceID: own.ID, Kind: source.Kind, Host: source.Host, Project: source.Project, Folder: source.Folder, KeyEnc: m.Here.Box.Seal(SourceLabel(source), []byte("key-here"))})
	}
	if err == nil {
		_, err = m.Here.CreateCard(ctx, db.CreateCardParams{WorkspaceID: own.ID, Title: "Cart", Text: "wrong", Tool: "pi", Folder: "shop", SourceID: source.ID, CreatedAt: 1})
	}
	if err == nil {
		err = m.Here.SetBoard(ctx, db.SetBoardParams{Board: 1, ID: own.ID})
	}
	if err != nil {
		t.Fatal(err)
	}
	if err := m.From.CheckKey(ctx); err == nil {
		t.Error("the database of a panel without a backup passed")
	}
	if err := m.Adapt(ctx); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{SettingHostname: "new.example.com", SettingServerIPs: "", SettingACMEEmail: "me@example.com"} {
		if got, err := r.Store.Setting(ctx, key); err != nil || got != want {
			t.Errorf("%s is %q: %v", key, got, err)
		}
	}
	if rules, err := r.Store.ListFirewallRules(ctx); err != nil || len(rules) != 3 || rules[2].FirewallRule.Port != 2222 {
		t.Errorf("firewall: %+v %v", rules, err)
	} else if rules[0].FirewallRule.Enabled+rules[1].FirewallRule.Enabled != 0 {
		t.Error("ports of stacks are open before anything answers there")
	}
	if names, err := namesIn(ctx, r.Store, settingFormerNames); err != nil || !slices.Equal(names, []string{"was-here.example.com", "old.example.com", "older.example.com"}) {
		t.Errorf("former names %v, %v", names, err)
	}
	if host, err := r.Store.Setting(ctx, settingBackupHost); err != nil || host == firstBackupHost || validate.BackupHost(host) != nil {
		t.Errorf("host %q, %v", host, err)
	}
	if found, err := m.Prepared(ctx); err != nil || !slices.Equal(found.Taken, []string{"stays"}) {
		t.Errorf("taken over: %v, %v", found.Taken, err)
	}
	workspaces, err1 := r.Store.ListWorkspaces(ctx)
	consoles, err2 := r.Store.ListConsoles(ctx)
	if err := errors.Join(err1, err2); err != nil || len(workspaces) != 1 || workspaces[0].Name != "here" || workspaces[0].Helpers != helpers || len(consoles) != 1 || consoles[0].WorkspaceID != workspaces[0].ID {
		t.Errorf("workspaces %+v, consoles %+v, %v", workspaces, consoles, err)
	}
	if reviewer, err := r.Store.GetReviewer(ctx, workspaces[0].ID); err != nil {
		t.Error("the reviewer is gone", err)
	} else if key, err := m.From.Box.Open(ReviewerLabel(reviewer.WorkspaceID), reviewer.KeyEnc); err != nil || string(key) != "sk-here" || reviewer.Provider != "deepseek" {
		t.Errorf("the key of the reviewer: %q, provider %q, %v", key, reviewer.Provider, err)
	}
	cards, err := r.Store.ListCards(ctx, workspaces[0].ID)
	if err != nil || workspaces[0].Board != 1 || len(cards) != 1 || cards[0].Text != "wrong" {
		t.Errorf("the board: %+v, %v", cards, err)
	} else if kept, err := r.Store.GetSource(ctx, cards[0].SourceID); err != nil {
		t.Error("the connection is gone", err)
	} else if key, err := m.From.Box.Open(SourceLabel(kept), kept.KeyEnc); err != nil || string(key) != "key-here" {
		t.Errorf("the key of the connection: %q, %v", key, err)
	}
	if n := openAlerts(t, r); n != 0 || len(jobsIn(t, r.Deps, "queued")) != 0 {
		t.Errorf("%d alerts, jobs %v", n, jobsIn(t, r.Deps, "queued"))
	}
	states := rebuildStates(t, r.Store.Queries)
	for _, want := range []string{"component mariadb", "component ldb", "component docker", "site shop", "stack app", "stack idle"} {
		if states[want] != RebuildWaiting {
			t.Errorf("%s is missing in %v", want, states)
		}
	}
	for _, not := range []string{"component fail2ban", "component node24", "site stays", "site stranger"} {
		if states[not] != "" {
			t.Errorf("%s is in the list", not)
		}
	}
	notes, err := readRebuildNotes(ctx, r.Store)
	if err != nil || !slices.Equal(notes.Suspended, []string{"shop"}) || !slices.Equal(notes.Running, []string{"app"}) || len(notes.PHPExtensions["8.4"]) != 1 {
		t.Errorf("notes %+v, %v", notes, err)
	}
	for id, want := range map[int64]string{d.ID: DatabasePending, kept.ID: DatabaseActive} {
		if row, err := r.Store.GetDatabase(ctx, id); err != nil || row.State != want {
			t.Errorf("database %s is %s: %v", row.Name, row.State, err)
		}
	}
}

// The backup of a server that was never completely set up: its states say less than its notes.
func TestSecondReturn(t *testing.T) {
	r, _ := newRun(t)
	ctx := t.Context()
	for _, name := range []string{"closed", "open", "done", "here"} {
		newSite(t, r, name)
	}
	newStack(t, r, "ran", StackPending)
	newStack(t, r, "stood", StackPending)
	notes, err := json.Marshal(rebuildNotes{
		Suspended: []string{"closed", "done"}, Running: []string{"ran"},
		Hosts:         map[string]string{"site closed": "bulwarkcp-11111111"},
		PHPExtensions: map[string][]string{"8.3": {"imagick"}, "8.4": {"redis"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	err = errors.Join(
		r.Store.SetSetting(ctx, db.SetSettingParams{Key: settingRebuild, Value: string(notes)}),
		r.Store.SetSetting(ctx, db.SetSettingParams{Key: settingBackupHost, Value: "bulwarkcp-22222222"}),
	)
	for _, i := range []db.AddRebuildItemParams{{Kind: "component", Name: "php8.3"}, {Kind: "site", Name: "closed"}, {Kind: "site", Name: "open"}, {Kind: "stack", Name: "ran"}, {Kind: "stack", Name: "stood"}} {
		err = errors.Join(err, r.Store.AddRebuildItem(ctx, i))
	}
	m := newMove(t, r, panelrestore.Facts{
		Backup: panelrestore.Manifest{PHPExtensions: map[string][]string{"8.4": {"apcu", "redis"}}},
		Sites:  []string{"closed", "here", "done"},
	})
	// This server got the folder of "here" from a return that didn't get further.
	err = errors.Join(err, m.Here.AddRebuildItem(ctx, db.AddRebuildItemParams{Kind: "site", Name: "here"}), m.Adapt(ctx))
	if err != nil {
		t.Fatal(err)
	}
	states := rebuildStates(t, r.Store.Queries)
	for item, there := range map[string]bool{"component php8.3": true, "site closed": true, "site open": true, "site here": true, "stack ran": true, "stack stood": true, "site done": false} {
		if (states[item] == RebuildWaiting) != there {
			t.Errorf("%s: %q", item, states[item])
		}
	}
	got, err := readRebuildNotes(ctx, r.Store)
	if err != nil || !slices.Equal(got.Suspended, []string{"closed"}) || !slices.Equal(got.Running, []string{"ran"}) {
		t.Errorf("%+v %v", got, err)
	}
	if !slices.Equal(got.PHPExtensions["8.3"], []string{"imagick"}) || !slices.Equal(got.PHPExtensions["8.4"], []string{"apcu", "redis"}) {
		t.Errorf("extensions %v", got.PHPExtensions)
	}
	for item, host := range map[string]string{"site closed": "bulwarkcp-11111111", "site open": firstBackupHost, "site here": "bulwarkcp-22222222"} {
		if got.Hosts[item] != host {
			t.Errorf("%s has its backups from %s", item, got.Hosts[item])
		}
	}
}

func TestRebuildTakesNoHalfData(t *testing.T) {
	s := rebuildSource{from: "bulwarkcp", own: "bulwarkcp-0a0b0c0d"}
	for _, c := range []struct {
		list []string
		want string
	}{
		{[]string{"bulwarkcp-0a0b0c0d", "bulwarkcp-ffffffff", "bulwarkcp"}, "bulwarkcp"},
		{[]string{"bulwarkcp-0a0b0c0d", "bulwarkcp-ffffffff"}, "bulwarkcp-ffffffff"},
		{[]string{"bulwarkcp-0a0b0c0d"}, ""},
		{nil, ""},
	} {
		if got, ok := newest(s, c.list, func(h string) string { return h }); got != c.want || ok != (c.want != "") {
			t.Errorf("%v: %q", c.list, got)
		}
	}
}

func TestRebuildTakesTheNewestOfBothPlaces(t *testing.T) {
	r, agent := newRun(t)
	site := newSite(t, r, "shop")
	planBoth(t, r, site, FormatSnapshots, "", newTarget(t, r, "disk", "local:main"), newTarget(t, r, "drive", "gdrive:x"))
	unreachable := ""
	agent.on("backup.list", func(in map[string]any) (any, error) {
		repository, _ := in["repository"].(string)
		if repository == unreachable {
			return nil, errors.New("no answer")
		}
		at := time.Now()
		if repository == "local:main" { // it stopped weeks ago
			at = at.Add(-30 * 24 * time.Hour)
		}
		return ops.BackupListOut{Snapshots: []ops.Snapshot{snapshotAt(newer(repository), at)}}, nil
	})
	from := rebuildSource{from: "bulwarkcp", own: "bulwarkcp-0a0b0c0d"}
	for _, c := range []struct{ unreachable, want string }{{"", "gdrive:x"}, {"local:main", "gdrive:x"}, {"gdrive:x", "local:main"}} {
		unreachable = c.unreachable
		place, _, doubt, err := newestBackup(t.Context(), r, site, from)
		if err != nil || place.Target.Repository != c.want || (doubt != nil) != (c.unreachable != "") {
			t.Errorf("without %q: %+v, doubt %v, %v", c.unreachable, place, doubt, err)
		}
	}
	var doubt remark
	if err := rebuildFiles(t.Context(), r, site, nil, from); !errors.As(err, &doubt) {
		t.Errorf("nobody is told that the newer backup could not be read: %v", err)
	}
}

func TestOnlyOwnFilesAreRemoved(t *testing.T) {
	r, _ := newRun(t)
	files := []db.BackupFile{{ID: 2, CreatedAt: 200}, {ID: 1, CreatedAt: 100}}
	if own, err := ownFiles(t.Context(), r.Store, files); err != nil || len(own) != 2 {
		t.Fatal(own, err)
	}
	if err := r.Store.SetSetting(t.Context(), db.SetSettingParams{Key: settingReturnedAt, Value: "150"}); err != nil {
		t.Fatal(err)
	}
	if own, err := ownFiles(t.Context(), r.Store, files); err != nil || len(own) != 1 || own[0].ID != 2 || len(files) != 2 {
		t.Fatal(own, err)
	}
}

func second[T any](_ T, err error) error { return err }

func TestKeyMustFitTheDatabase(t *testing.T) {
	r, _ := newRun(t)
	planPanel(t, r, 1)
	other, err := secrets.New(bytes.Repeat([]byte{9}, 32))
	if err != nil {
		t.Fatal(err)
	}
	if err := (PanelCopy{r.Store, r.Box}).CheckKey(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := (PanelCopy{r.Store, other}).CheckKey(t.Context()); err == nil {
		t.Fatal("a foreign key passed")
	}
}

func TestPanelCertificateIsSealedAgain(t *testing.T) {
	r, _ := newRun(t)
	m := newMove(t, r, panelrestore.Facts{})
	ctx := t.Context()
	cert, err := m.Here.CreateCertificate(ctx, db.CreateCertificateParams{Name: "panel", Domains: `["new.example.com"]`, Kind: "acme", Challenge: "http-01", ChainPem: "chain", KeyEnc: m.Here.Box.Seal(CertificateKeyLabel("panel"), []byte("private"))})
	if err != nil {
		t.Fatal(err)
	}
	applied, _ := json.Marshal(map[string]string{"hostname": "new.example.com", "certificate": cert.Name})
	if err := m.Here.SetSetting(ctx, db.SetSettingParams{Key: settingPanelApplied, Value: string(applied)}); err != nil {
		t.Fatal(err)
	}
	if err := m.Adapt(ctx); err != nil {
		t.Fatal(err)
	}
	moved, err := r.Store.GetCertificateByName(ctx, "panel")
	if err != nil {
		t.Fatal(err)
	}
	if key, err := r.Box.Open(CertificateKeyLabel("panel"), moved.KeyEnc); err != nil || string(key) != "private" {
		t.Fatalf("%q %v", key, err)
	}
}
