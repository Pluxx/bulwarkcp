package jobs

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/store/db"
)

// phpSites turns the sites of a test into PHP sites with the public folder web/public.
func phpSites(t *testing.T, r *Run, app string) {
	t.Helper()
	if _, err := r.Store.DB.ExecContext(t.Context(), `UPDATE sites SET app = ?, config = json_set(config, '$.kind', 'php', '$.docroot', 'web/public')`, app); err != nil {
		t.Fatal(err)
	}
}

func TestComposerJob(t *testing.T) {
	r, agent := newRun(t)
	site := newSite(t, r, "shop")
	phpSites(t, r, "")
	files := []string{"web/composer.json"}
	agent.on("file.read", func(in map[string]any) (any, error) {
		if !slices.Contains(files, in["path"].(string)) {
			return nil, proto.Errorf("not_found", "no such file")
		}
		return ops.FileReadOut{Data: []byte("{"), Size: 1}, nil
	})
	old, renewed := ops.ComposerPackage{Name: "a/b", Current: "1.0", Newest: "1.1", Latest: "2.0"}, []ops.ComposerPackage{{Name: "a/b", Current: "1.0", Newest: "1.1"}, {Name: "n/ew", Newest: "3"}, {Name: "g/one", Current: "4"}}
	agent.on("site.composer_outdated", func(in map[string]any) (any, error) {
		if in["folder"] != "web" {
			t.Errorf("folder %v", in["folder"])
		}
		return ops.SiteComposerOutdatedOut{Packages: []ops.ComposerPackage{old}}, nil
	})
	broken, ctx, cancel := false, t.Context(), context.CancelFunc(func() {})
	agent.on("site.composer_update", func(map[string]any) (any, error) {
		return ops.SiteComposerUpdateOut{Changed: renewed, Backup: "20261227120000"}, nil
	})
	var undone []any
	agent.on("site.composer_finish", func(in map[string]any) (any, error) {
		undone = append(undone, in["undo"])
		return struct{}{}, nil
	})
	answerPages(t, func(w http.ResponseWriter, _ *http.Request) {
		if agent.count("site.composer_update") > 3 {
			cancel()
		}
		if broken || agent.count("site.composer_update") > 1 && len(undone) < 2 {
			w.WriteHeader(http.StatusInternalServerError)
		}
	})
	run := func(install bool) error {
		r.Result = ""
		return runComposer(ctx, r, ComposerArgs{SiteID: site.ID, Install: install})
	}
	if err := r.Store.SetSetting(ctx, db.SetSettingParams{Key: SettingKnownHoles, Value: "1"}); err != nil {
		t.Fatal(err)
	}

	if err := run(false); err != nil || agent.count("site.composer_update") != 0 {
		t.Fatal(err)
	}
	row, err := r.Store.GetComposerProject(ctx, site.ID)
	if err != nil || row.Folder != "web" || !strings.Contains(row.Packages, `"latest":"2.0"`) || row.CheckedAt == 0 {
		t.Fatalf("%+v %v", row, err)
	}
	if err := run(true); err != nil || !slices.Equal(undone, []any{false}) || r.Result != "Changed packages: 3. a/b 1.0 to 1.1, n/ew 3 (new), g/one 4 (removed)" {
		t.Errorf("%v %v %q", err, undone, r.Result)
	}
	if !slices.Contains(jobKinds(t, r), holesKind) {
		t.Error("nobody looks for known holes again")
	}
	if err := run(true); err == nil || !strings.Contains(err.Error(), "has its old ones again") || !slices.Equal(undone, []any{false, true}) {
		t.Errorf("a broken update stays: %v %v", err, undone)
	}
	broken = true // before as well
	if err := run(true); err != nil || !slices.Equal(undone, []any{false, true, false}) {
		t.Errorf("a site that never worked: %v %v", err, undone)
	}
	broken = false
	ctx, cancel = context.WithCancel(t.Context())
	if err := run(true); err == nil || len(undone) != 4 || undone[3] != true {
		t.Errorf("canceled in the middle: %v %v", err, undone)
	}
	ctx, cancel = t.Context(), func() {}
	renewed = nil
	if err := run(true); err != nil || len(undone) != 4 || r.Result != "All packages are up to date." {
		t.Errorf("nothing new: %v %q", err, r.Result)
	}

	files = nil
	if err := run(true); err == nil || !strings.Contains(err.Error(), "no composer.json") {
		t.Errorf("without Composer: %v", err)
	}
	if err := run(false); err != nil {
		t.Error(err)
	}
	if row, err := r.Store.GetComposerProject(ctx, site.ID); err != nil || row.Folder != "" || row.Packages != "[]" {
		t.Errorf("%+v %v", row, err)
	}
}

func TestComposerJobTellsWhenGoingBackDoesNotHelp(t *testing.T) {
	r, agent := newRun(t)
	site := newSite(t, r, "shop")
	phpSites(t, r, "")
	agent.on("file.read", func(map[string]any) (any, error) { return ops.FileReadOut{Data: []byte("{"), Size: 1}, nil })
	agent.on("site.composer_update", func(map[string]any) (any, error) {
		return ops.SiteComposerUpdateOut{Changed: []ops.ComposerPackage{{Name: "a/b"}}, Backup: "20261227120000"}, nil
	})
	agent.on("site.composer_finish", func(map[string]any) (any, error) { return struct{}{}, nil })
	answerPages(t, func(w http.ResponseWriter, _ *http.Request) {
		if agent.count("site.composer_update") > 0 {
			w.WriteHeader(http.StatusInternalServerError)
		}
	})
	err := runComposer(t.Context(), r, ComposerArgs{SiteID: site.ID, Install: true})
	if err == nil || !strings.Contains(err.Error(), "still fails") || agent.count("site.composer_finish") != 1 {
		t.Error(err)
	}
}

func TestComposerJobRefuses(t *testing.T) {
	r, agent := newRun(t)
	agent.on("file.read", func(map[string]any) (any, error) { return ops.FileReadOut{Data: []byte("{"), Size: 1}, nil })
	for name, c := range map[string]struct{ change, want string }{
		"suspended": {`UPDATE sites SET state = 'suspended' WHERE name = 'suspended'`, "is suspended"},
		"git":       {`INSERT INTO git_deploys (site_id, repository, ref, webhook_enc) SELECT id, 'https://git.test/x', 'main', x'00' FROM sites WHERE name = 'git'`, "from Git"},
	} {
		site := newSite(t, r, name)
		if _, err := r.Store.DB.ExecContext(t.Context(), `UPDATE sites SET config = json_set(config, '$.kind', 'php') WHERE id = ?`, site.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := r.Store.DB.ExecContext(t.Context(), c.change); err != nil {
			t.Fatal(name, err)
		}
		if err := runComposer(t.Context(), r, ComposerArgs{SiteID: site.ID, Install: true}); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if agent.count("site.composer_update") != 0 {
		t.Error("the agent was asked")
	}
	raw, _ := json.Marshal(ComposerSpec(db.Site{ID: 7, Name: "x"}, true, "/a").Args)
	if string(raw) != `{"site_id":7,"install":true,"check_path":"/a"}` {
		t.Errorf("%s", raw)
	}
}
