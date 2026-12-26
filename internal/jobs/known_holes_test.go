package jobs

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"bulwarkcp/internal/advisories"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/siteconf"
	"bulwarkcp/internal/store/db"
)

func TestKnownHoles(t *testing.T) {
	r, agent := newRun(t)
	shop, blog := newSite(t, r, "shop"), newSite(t, r, "blog")
	if _, err := r.Store.DB.ExecContext(t.Context(), `UPDATE sites SET state = 'active', config = json_set(config, '$.kind', 'php', '$.docroot', 'current/public')`); err != nil {
		t.Fatal(err)
	}
	installed := `{"packages":[{"name":"typo3/cms-core","version":"v14.3.13","notification-url":"https://packagist.org/downloads/"},{"name":"acme/private","version":"1.0.0"}]}`
	files := map[string]*string{"shop/current/vendor/composer/installed.json": &installed, "blog/current/public/wp-includes/version.php": new("<?php")}
	agent.on("file.read", func(in map[string]any) (any, error) {
		text := files[in["site"].(string)+"/"+in["path"].(string)]
		if text == nil {
			return nil, proto.Errorf("not_found", "no such file")
		}
		rest := (*text)[int(in["offset"].(float64)):]
		return ops.FileReadOut{Data: []byte(rest[:min(len(rest), 100)]), Size: int64(len(*text)), ETag: "x"}, nil // in several parts
	})
	asked := ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		_ = q.ParseForm()
		asked = strings.Join(q.PostForm["packages[]"], " ")
		_, _ = w.Write([]byte(`{"advisories":{"typo3/cms-core":[{"advisoryId":"PKSA-1","title":"Bad","affectedVersions":">=14.0.0,<14.3.14","severity":"high"}]}}`))
	}))
	defer server.Close()
	packagist = advisories.Client{Address: server.URL}
	defer func() { packagist = advisories.Client{} }()
	look := func() {
		t.Helper()
		if err := lookForHoles(t.Context(), r, struct{}{}); err != nil {
			t.Fatal(err)
		}
	}
	open := func() bool {
		a, err := r.Store.OpenAlert(t.Context(), holesKey(shop.ID))
		return err == nil && a.Severity == "critical" && strings.Contains(a.Detail, "typo3/cms-core")
	}
	if look(); agent.count("file.read") != 0 || asked != "" {
		t.Fatal("it is off by default")
	}
	if err := r.Store.SetSetting(t.Context(), db.SetSettingParams{Key: SettingKnownHoles, Value: "1"}); err != nil {
		t.Fatal(err)
	}
	if look(); asked != "typo3/cms-core" || !open() {
		t.Fatalf("asked for %q", asked)
	}
	rows, err := r.Store.ListKnownHoles(t.Context())
	if err != nil || len(rows) != 1 || rows[0].Name != "shop" || rows[0].Packages != 1 || !strings.Contains(rows[0].Holes, `"fixed_in":"14.3.14"`) {
		t.Fatalf("%+v %v", rows, err)
	}
	if now, err := r.Store.GetSite(t.Context(), blog.ID); err != nil || now.App != "wordpress" {
		t.Errorf("WordPress is not recognized: %q %v", now.App, err)
	}
	installed = strings.Replace(installed, "14.3.13", "14.3.14", 1)
	if look(); open() {
		t.Error("the alert stays after the update")
	}
	installed = "{"
	if err := lookForHoles(t.Context(), r, struct{}{}); err == nil {
		t.Error("a broken list goes unnoticed")
	}
	installed = strings.Repeat(" ", maxPackageList+1)
	if err := lookForHoles(t.Context(), r, struct{}{}); err == nil {
		t.Error("reads a huge list")
	}
	if err := StopKnownHoles(t.Context(), r.Deps); err != nil {
		t.Fatal(err)
	}
	if rows, _ := r.Store.ListKnownHoles(t.Context()); len(rows) != 0 {
		t.Error("old results stay")
	}
}

func TestProtectWordPressSites(t *testing.T) {
	r, _ := newRun(t)
	blog, shop := newSite(t, r, "blog"), newSite(t, r, "shop")
	if err := r.Store.SetSiteApp(t.Context(), db.SetSiteAppParams{App: "wordpress", ID: blog.ID}); err != nil {
		t.Fatal(err)
	}
	args := protectWordPressArgs{SiteIDs: []int64{blog.ID, shop.ID, 999}}
	for range 2 { // the second time there is nothing left to do
		if err := protectWordPressSites(t.Context(), r, args); err != nil {
			t.Fatal(err)
		}
	}
	kinds := jobKinds(t, r)
	if n := len(slices.DeleteFunc(kinds, func(k string) bool { return k != "site.apply" })); n != 1 {
		t.Errorf("%d sites are applied", n)
	}
	now, err := r.Store.GetSite(t.Context(), blog.ID)
	if err != nil {
		t.Fatal(err)
	}
	c, err := siteconf.Parse(now)
	if err != nil || c.LoginLimit == nil || !strings.Contains(c.Snippet, "wp-content") {
		t.Errorf("%+v %v", c, err)
	}
}
