package jobs

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/wordfence"
)

func TestWordPressExtensionJob(t *testing.T) {
	r, agent := newRun(t)
	site := newSite(t, r, "blog")
	phpSites(t, r, "")
	active := false
	var actions []any
	agent.on("site.wordpress_extension", func(in map[string]any) (any, error) {
		actions = append(actions, in["action"])
		if in["slug"] == "gone" {
			return nil, proto.Errorf("failed", "WordPress has no such plugin")
		}
		active = in["action"] == "activate"
		return struct{}{}, nil
	})
	agent.on("site.wordpress_extensions", func(map[string]any) (any, error) {
		return ops.SiteWordpressExtensionsOut{Version: "7.2", Extensions: []ops.WordPressExtension{{Kind: "plugin", Slug: "forms", Name: "Forms", Version: "1", Active: active}}}, nil
	})
	breaks := false
	answerPages(t, func(w http.ResponseWriter, _ *http.Request) {
		if breaks && active {
			w.WriteHeader(http.StatusInternalServerError)
		}
	})
	change := func(action, slug string) error {
		return changeWordPressExtension(t.Context(), r, WordPressExtensionArgs{SiteID: site.ID, Action: action, Kind: "plugin", Slug: slug})
	}
	if err := change("look", ""); err != nil || len(actions) != 0 {
		t.Fatal(err)
	}
	row, err := r.Store.GetWordPress(t.Context(), site.ID)
	if err != nil || row.Version != "7.2" || row.ExtensionsAt == 0 || !strings.Contains(row.Extensions, `"forms"`) {
		t.Fatalf("%+v %v", row, err)
	}
	if now, _ := r.Store.GetSite(t.Context(), site.ID); now.App != "wordpress" {
		t.Error("the site isn't noted as WordPress")
	}
	if err := change("activate", "forms"); err != nil || !active {
		t.Error(err)
	}
	active, breaks, actions = false, true, nil
	if err := change("activate", "forms"); err == nil || active || fmt.Sprint(actions) != "[activate deactivate]" {
		t.Errorf("a plugin that breaks the site stays: %v %v", err, actions)
	}
	if err := change("delete", "gone"); err == nil {
		t.Error("an error goes unnoticed")
	}
}

func TestWordPressHoles(t *testing.T) {
	r, agent := newRun(t)
	blog, shop := newSite(t, r, "blog"), newSite(t, r, "shop")
	phpSites(t, r, "wordpress")
	version := "1.0"
	agent.on("site.wordpress_extensions", func(in map[string]any) (any, error) {
		slug := map[any]string{"blog": "forms", "shop": "cart"}[in["name"]]
		return ops.SiteWordpressExtensionsOut{Version: "7.2", Extensions: []ops.WordPressExtension{{Kind: "plugin", Slug: slug, Version: version}}}, nil
	})
	status, asked, conditional := 200, 0, ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		asked++
		conditional = q.Header.Get("If-None-Match")
		if q.Header.Get("Authorization") != "Bearer the-key" {
			t.Error("no key")
		}
		w.Header().Set("ETag", `"v1"`)
		w.Header().Set("Retry-After", "3600")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, `{"x":{"id":"x","title":"Bad","software":[{"type":"plugin","slug":"forms","affected_versions":{"a":{"from_version":"*","to_version":"1.0","to_inclusive":true}},"patched_versions":["1.1"]}],"copyrights":{"defiant":{"notice":"Copyright Someone"}},"cvss":{"rating":"High"}}}`)
	}))
	defer server.Close()
	wordfenceAPI = wordfence.Client{Address: server.URL}
	defer func() { wordfenceAPI = wordfence.Client{} }()
	look := func() error { return lookForWordPressHoles(t.Context(), r, struct{}{}) }
	open := func(key string) bool {
		_, err := r.Store.OpenAlert(t.Context(), key)
		return err == nil
	}
	due := func() bool {
		t.Helper()
		due, err := wordPressHolesDue(t.Context(), r.Deps)
		if err != nil {
			t.Fatal(err)
		}
		return due
	}

	if err := look(); err != nil || asked != 0 || due() {
		t.Fatal("it is off by default", err)
	}
	if err := setSetting(t.Context(), r.Deps, SettingWordPressHoles, "1"); err != nil {
		t.Fatal(err)
	}
	if err := look(); err == nil || asked != 0 {
		t.Error("asks without a key")
	}
	if err := SetWordfenceKey(t.Context(), r.Deps, "the-key"); err != nil {
		t.Fatal(err)
	}
	if raw, _ := r.Store.Setting(t.Context(), settingWordfenceKey); raw == "" || strings.Contains(raw, "the-key") {
		t.Errorf("the key is not sealed: %q", raw)
	}
	if err := look(); err != nil || !open(wordPressHolesKey(blog.ID)) || open(wordPressHolesKey(shop.ID)) || due() {
		t.Fatal(err)
	}
	notices := func() string {
		notices, err := WordPressHolesNotices(t.Context(), r.Deps)
		return fmt.Sprint(notices, err)
	}
	if notices() != "[{Copyright Someone  }] <nil>" {
		t.Error(notices())
	}
	stored := func() string {
		row, err := r.Store.GetWordPress(t.Context(), blog.ID)
		if err != nil {
			t.Fatal(err)
		}
		return row.Holes
	}
	if !strings.Contains(stored(), `"fixed_in":"1.1"`) || !strings.Contains(stored(), `"plugin/forms"`) {
		t.Error(stored())
	}
	status = 304
	if err := look(); err != nil || conditional != `"v1"` || !open(wordPressHolesKey(blog.ID)) || !strings.Contains(stored(), "plugin/forms") || !strings.Contains(notices(), "Someone") {
		t.Errorf("the same list: %v %q", err, conditional)
	}

	agent.on("site.wordpress_updates", func(map[string]any) (any, error) { return ops.SiteWordpressUpdatesOut{Version: "7.2"}, nil })
	version = "1.0.9" // still open
	if err := updateWordPress(t.Context(), r, WordPressUpdatesArgs{SiteID: blog.ID, Install: "all"}); err != nil || !open(wordPressHolesKey(blog.ID)) || !strings.Contains(stored(), `"version":"1.0.9"`) {
		t.Errorf("an update that doesn't close it: %v %s", err, stored())
	}
	version = "1.1" // the list has to be read again, though it is the same
	if err := updateWordPress(t.Context(), r, WordPressUpdatesArgs{SiteID: blog.ID, Install: "all"}); err != nil || open(wordPressHolesKey(blog.ID)) || stored() != "[]" {
		t.Errorf("the hole of the old version stays: %v", err)
	}
	status = 429
	if err := look(); !errors.As(err, new(*wordfence.Busy)) || conditional != "" || due() {
		t.Errorf("%v %q", err, conditional)
	}
	before := asked
	if err := look(); !errors.As(err, new(*wordfence.Busy)) || asked != before {
		t.Error("asks again at once", err)
	}
	if err := errors.Join(setSettingTime(t.Context(), r.Store, settingWordfenceTried, time.Now().Add(-2*time.Hour)), setSettingTime(t.Context(), r.Store, settingWordfenceWait, time.Now().Add(-time.Minute))); err != nil || !due() {
		t.Error("doesn't ask again after the wait", err)
	}
	status = 401
	if err := look(); !errors.Is(err, wordfence.ErrKey) || !open(wordfenceKeyAlert) {
		t.Error(err)
	}
	status, version = 200, "1.0"
	if err := look(); err != nil || open(wordfenceKeyAlert) || !open(wordPressHolesKey(blog.ID)) {
		t.Error(err)
	}
	if err := StopWordPressHoles(t.Context(), r.Deps); err != nil || open(wordPressHolesKey(blog.ID)) || stored() != "[]" || notices() != "[] <nil>" {
		t.Error("old results stay", err)
	}
	if err := SetWordfenceKey(t.Context(), r.Deps, ""); err != nil {
		t.Fatal(err)
	}
	if key, err := WordfenceKey(t.Context(), r.Deps); key != "" || err != nil {
		t.Errorf("%q %v", key, err)
	}
}
