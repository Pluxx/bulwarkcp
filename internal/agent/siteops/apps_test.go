package siteops

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func siteWith(t *testing.T, files map[string]string) *os.Root {
	t.Helper()
	dir := t.TempDir()
	for name, text := range files {
		file := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	return root
}

func TestPrepareApp(t *testing.T) {
	for name, test := range map[string]struct {
		files       map[string]string
		ours, fails bool
	}{
		"own files":      {files: map[string]string{".bcp-trash/x": "", "var/.bcp-old": ""}, fails: true},
		"marked":         {files: map[string]string{setupMark: `{"database":"shop"}`}, ours: true},
		"other database": {files: map[string]string{setupMark: `{"database":"blog"}`}},
		"broken mark":    {files: map[string]string{setupMark: `{`}},
		"in use":         {files: map[string]string{"public/index.html": ""}, fails: true},
	} {
		root := siteWith(t, test.files)
		if err := root.MkdirAll("public/fileadmin", 0o755); err != nil { // the panel creates writable folders
			t.Fatal(err)
		}
		ours, err := PrepareApp(t.Context(), root, "shop")
		if ours != test.ours || (err != nil) != test.fails {
			t.Errorf("%s: %v %v", name, ours, err)
		}
	}
}

func TestMarkApp(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "victim")
	if err := os.WriteFile(outside, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	root := siteWith(t, nil)
	if err := root.Symlink(outside, setupMark); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := MarkApp(root, "shop"); err != nil {
			t.Fatal(err)
		}
	}
	if ours, err := PrepareApp(t.Context(), root, "shop"); err != nil || !ours {
		t.Errorf("%v %v", ours, err)
	}
	if text, _ := os.ReadFile(outside); string(text) != "keep" {
		t.Error("followed a link")
	}
}

func TestActivateApp(t *testing.T) {
	site := siteWith(t, map[string]string{
		"install/composer.json": "{}", "install/web/index.php": "front", "install/web/core/x.php": "", "install/web/sites/default/settings.php": "s",
		"install/web/sites/default/files/a.txt": "a", "app/" + setupMark: "{}",
	})
	if err := site.MkdirAll("app/web/sites/default/files", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := site.Chmod("install/web/sites/default", 0o555); err != nil { // as Drupal does
		t.Fatal(err)
	}
	if err := ActivateApp(site, "web"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"composer.json", "web/index.php", "web/core/x.php", "web/sites/default/settings.php", "web/sites/default/files/a.txt"} {
		if _, err := site.Lstat("app/" + name); err != nil {
			t.Error(err)
		}
	}
	if st, err := site.Stat("app/web/sites/default"); err != nil || st.Mode().Perm() != 0o555 {
		t.Errorf("%v %v", st.Mode(), err)
	}
	if _, err := site.Lstat("app/" + setupMark); err == nil {
		t.Error("the mark stayed")
	}
	if err := DiscardApp(site); err != nil {
		t.Fatal(err)
	}
	if left, err := fs.ReadDir(site.FS(), installDir); err != nil || len(left) != 0 {
		t.Errorf("%v %v", left, err)
	}
	_ = site.Chmod("app/web/sites/default", 0o755) // for the end of the test
}

func TestActivateAppTakesBack(t *testing.T) {
	for name, files := range map[string]map[string]string{
		"a file is in the way": {"install/a": "1", "install/public/index.php": "", "install/public/z": "new", "app/public/z": "old"},
		"no front controller":  {"install/a": "1", "install/public/z": "new"},
	} {
		site := siteWith(t, files)
		if err := site.MkdirAll("app", 0o755); err != nil {
			t.Fatal(err)
		}
		if ActivateApp(site, "public") == nil {
			t.Errorf("%s: accepted", name)
		}
		if _, err := site.Lstat("app/a"); err == nil {
			t.Errorf("%s: files stayed", name)
		}
		if _, err := site.Lstat("app/public/index.php"); err == nil {
			t.Errorf("%s: the site is reachable", name)
		}
	}
}

func TestAppSandboxes(t *testing.T) {
	fetch := strings.Join(AppFetchSandbox("shop", []string{"10.0.0.2"}), "\n")
	setup := strings.Join(AppSetupSandbox("shop"), "\n")
	for name, props := range map[string]string{"fetch": fetch, "setup": setup} {
		for _, want := range []string{"User=s_shop", "TemporaryFileSystem=/srv/sites:ro", "BindPaths=/srv/sites/shop/install:/srv/sites/shop/app", "MemoryMax=", "TasksMax=", "RuntimeMaxSec=", hiddenSettings} {
			if !strings.Contains(props, want) {
				t.Errorf("%s: no %s", name, want)
			}
		}
		if strings.Contains(props, "EnvironmentFile") {
			t.Errorf("%s gets the environment of the site", name)
		}
	}
	if !strings.Contains(fetch, "IPAddressDeny=") || strings.Contains(fetch, "localhost") || !strings.Contains(setup, "IPAddressDeny=any\nIPAddressAllow=localhost") {
		t.Errorf("network:\n%s\n%s", fetch, setup)
	}
}

func TestFetchSteps(t *testing.T) {
	for id, want := range map[string]int{"typo3": 2, "drupal": 1, "symfony": 2, "astro": 3} {
		steps := fetchSteps(AppFetchIn{App: id, Constraint: "^14", Webapp: true})
		if len(steps) != want {
			t.Errorf("%s: %v", id, steps)
		}
	}
	if steps := fetchSteps(AppFetchIn{App: "typo3", Constraint: "^14"}); steps[0][len(steps[0])-2] != "typo3/cms-base-distribution:^14" {
		t.Errorf("%v", steps[0])
	}
}

func TestAppVersion(t *testing.T) {
	root := siteWith(t, map[string]string{
		"vendor/composer/installed.json":  `{"packages":[{"name":"a/b","version":"1"},{"name":"symfony/framework-bundle","version":"v8.2.1"}]}`,
		"node_modules/astro/package.json": `{"name":"astro","version":"7.5.3"}`,
	})
	for id, want := range map[string]string{"symfony": "8.2.1", "astro": "7.5.3", "typo3": ""} {
		if got, err := appVersion(root, id); got != want || (err != nil) != (want == "") {
			t.Errorf("%s: %q %v", id, got, err)
		}
	}
}

func TestHide(t *testing.T) {
	if got := hide("no a1b2 for x9", "a1b2", "", "x9"); got != "no ••• for •••" {
		t.Error(got)
	}
}
