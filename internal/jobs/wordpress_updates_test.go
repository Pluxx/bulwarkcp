package jobs

import (
	"slices"
	"strings"
	"testing"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/store/db"
)

func TestWordPressUpdates(t *testing.T) {
	r, agent := newRun(t)
	site := newSite(t, r, "blog")
	if _, err := r.Store.DB.ExecContext(t.Context(), "UPDATE sites SET app = 'wordpress', state = 'active'"); err != nil {
		t.Fatal(err)
	}
	out := ops.SiteWordpressUpdatesOut{Version: "7.0.1", Updates: []ops.WordPressUpdate{{Kind: "core", Name: "WordPress", From: "7.0.1", To: "7.1"}}}
	agent.on("site.wordpress_updates", func(map[string]any) (any, error) { return out, nil })
	open := func(kind string) bool {
		_, err := r.Store.OpenAlert(t.Context(), wordPressKey(kind, site.ID))
		return err == nil
	}
	look := func() {
		t.Helper()
		if err := checkWordPress(t.Context(), r, struct{}{}); err != nil {
			t.Fatal(err)
		}
	}
	look()
	state, err := r.Store.GetWordPress(t.Context(), site.ID)
	if err != nil || state.Version != "7.0.1" || !strings.Contains(state.Updates, "7.1") || !open("wordpress") {
		t.Fatalf("%+v %v", state, err)
	}
	if look(); agent.count("site.wordpress_updates") != 1 {
		t.Error("looks again on the same day")
	}
	again := func() {
		t.Helper()
		if err := r.Store.TryWordPress(t.Context(), db.TryWordPressParams{SiteID: site.ID, TriedAt: time.Now().Add(-25 * time.Hour).Unix()}); err != nil {
			t.Fatal(err)
		}
		look()
	}
	if err := r.Store.SetWordPressAuto(t.Context(), db.SetWordPressAutoParams{SiteID: site.ID, AutoUpdate: 1}); err != nil {
		t.Fatal(err)
	}
	if again(); slices.Contains(jobKinds(t, r), wordPressUpdates) {
		t.Error("installs a new branch on its own")
	}
	out.Updates = append(out.Updates, ops.WordPressUpdate{Kind: "plugin", Name: "Forms", From: "1", To: "2"})
	if again(); !slices.Contains(jobKinds(t, r), wordPressUpdates) {
		t.Error("the plugin is not updated")
	}

	update := func() error {
		return updateWordPress(t.Context(), r, WordPressUpdatesArgs{SiteID: site.ID, Install: "minor"})
	}
	out = ops.SiteWordpressUpdatesOut{Version: "7.0.1", Failed: []string{"forms/forms.php"}}
	if err := update(); err != nil || !open("wordpress-failed") || open("wordpress") {
		t.Errorf("a failed plugin: %v", err)
	}
	out.Failed = nil
	if err := update(); err != nil || open("wordpress-failed") {
		t.Errorf("the alert stays: %v", err)
	}
	out.Broken = true
	if err := update(); err == nil || !open("wordpress-failed") {
		t.Error("a broken site goes unnoticed")
	}
}

func TestWordPressFromElsewhere(t *testing.T) {
	r, agent := newRun(t)
	site := newSite(t, r, "moved")
	agent.on("site.wordpress_updates", func(map[string]any) (any, error) {
		return ops.SiteWordpressUpdatesOut{Version: "7.0"}, nil
	})
	if err := updateWordPress(t.Context(), r, WordPressUpdatesArgs{SiteID: site.ID, Install: "none"}); err != nil {
		t.Fatal(err)
	}
	if now, err := r.Store.GetSite(t.Context(), site.ID); err != nil || now.App != "wordpress" {
		t.Errorf("the daily look leaves it out: %q %v", now.App, err)
	}
}

func TestAutoRestart(t *testing.T) {
	r, agent := newRun(t)
	at := time.Date(2026, 12, 24, 3, 10, 0, 0, time.Local)
	planned := int64(0)
	agent.on("system.info", func(map[string]any) (any, error) { return ops.SystemInfoOut{RebootAt: planned}, nil })
	agent.on("system.reboot", func(map[string]any) (any, error) {
		return ops.SystemRebootOut{At: time.Now().Add(autoRestartDelay).Unix()}, nil
	})
	want := func(name string, now time.Time, waiting string, restarts int) {
		t.Helper()
		if err := autoRestart(t.Context(), r.Deps, now, waiting); err != nil {
			t.Fatal(err)
		}
		if got := agent.count("system.reboot"); got != restarts {
			t.Fatalf("%s: %d restarts", name, got)
		}
	}
	want("switched off", at, "6.12.130", 0)
	if err := r.Store.SetSetting(t.Context(), db.SetSettingParams{Key: SettingRestartHour, Value: "3"}); err != nil {
		t.Fatal(err)
	}
	want("nothing waits", at, "", 0)
	want("another hour", at.Add(time.Hour), "6.12.130", 0)
	planned = 1
	want("somebody has planned one", at, "6.12.130", 0)
	planned = 0
	want("a new kernel", at, "6.12.130", 1)
	want("the restart did not help", at.AddDate(0, 0, 1), "6.12.130", 1)
	want("the next kernel", at.AddDate(0, 0, 1), "6.12.140", 2)
	want("other packages", at.AddDate(0, 0, 2), "packages", 3)
	want("the same night", at.AddDate(0, 0, 2).Add(10*time.Minute), "packages", 3)
}
