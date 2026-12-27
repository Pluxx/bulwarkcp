package siteops

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"bulwarkcp/internal/agent/ops"
)

const (
	testBackup   = "20261227120000"
	testManifest = `{"name":"x/shop","scripts":{"post-update-cmd":"@php bin/tidy"},"config":{"sort-packages":true,"bump-after-update":true},"autoload":{"classmap":["src/","public/old.php"]},
		"repositories":[{"type":"path","url":"packages/*"}],"extra":{"web":"public","require":"7.4.*","patches":{"a/b":{"Fix":"patches/fix.patch"}},"out":["../secret","/etc/passwd","var/x"]}}`
)

func lockOf(version string) string {
	return `{"packages":[{"name":"a/b","version":"` + version + `"},{"name":"a/c","version":"1.0"}],"packages-dev":[{"name":"t/dev","version":"dev-main","dist":{"reference":"0123456789ab"}}]}`
}

func installedList(path string) string {
	return `{"dev":false,"packages":[{"name":"a/b","install-path":"` + path + `"},{"name":"meta/none","install-path":null}]}`
}

// fakeComposer plays Composer on a project in the folder shop.
type fakeComposer struct {
	composerProject
	base  string
	calls []string
	do    map[string]func(dir string) error // by the word after "composer", or the script
}

func newFakeComposer(t *testing.T) *fakeComposer {
	t.Helper()
	root, base := app(t)
	f := &fakeComposer{base: filepath.Join(base, "shop"), do: map[string]func(string) error{}}
	for name, text := range map[string]string{
		"composer.json": testManifest, "composer.lock": lockOf("1.0"), "vendor/composer/installed.json": installedList("../a/b"), "vendor/a/b/old.php": "old",
		"src/A.php": "a", "packages/own/composer.json": "{}", "patches/fix.patch": "p", "public/old.php": "o", "public/uploads/big.jpg": "big", "var/x": "cache", "auth.json": "{}",
	} {
		put(t, filepath.Join(f.base, name), text)
	}
	f.composerProject = composerProject{root: root, dir: "shop", log: func(string) {}, run: func(_ context.Context, dir string, command ...string) (string, string, error) {
		word := command[0]
		if word == "composer" {
			word = command[1]
		}
		f.calls = append(f.calls, strings.TrimPrefix(dir, "shop")+":"+strings.Join(command, " "))
		if fn := f.do[word]; fn != nil {
			return "", "", fn(filepath.Join(base, dir))
		}
		return "", "", nil
	}}
	f.do["update"] = func(dir string) error {
		return errors.Join(os.WriteFile(filepath.Join(dir, "composer.lock"), []byte(lockOf("1.1")), 0o644),
			os.Remove(filepath.Join(dir, "vendor/a/b/old.php")), os.WriteFile(filepath.Join(dir, "vendor/a/b/new.php"), []byte("new"), 0o644))
	}
	if err := f.read(); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *fakeComposer) try() ([]ops.ComposerPackage, error) {
	return f.update(ctx, ComposerIn{Docroot: "public", Backup: testBackup})
}

func there(name string) bool {
	_, err := os.Lstat(name)
	return err == nil
}

// isOld and isNew compare all that belongs together.
func (f *fakeComposer) isOld(t *testing.T) bool {
	t.Helper()
	return there(f.base+"/vendor/a/b/old.php") && !there(f.base+"/vendor/a/b/new.php") && content(t, f.base+"/composer.lock") == lockOf("1.0")
}

func (f *fakeComposer) isNew(t *testing.T) bool {
	t.Helper()
	return !there(f.base+"/vendor/a/b/old.php") && there(f.base+"/vendor/a/b/new.php") && content(t, f.base+"/composer.lock") == lockOf("1.1")
}

func TestComposerUpdate(t *testing.T) {
	f := newFakeComposer(t)
	real := f.do["update"]
	f.do["update"] = func(dir string) error {
		for name, want := range map[string]bool{
			"src/A.php": true, "packages/own/composer.json": true, "patches/fix.patch": true, "public/old.php": true, "auth.json": true, "vendor/a/b/old.php": true,
			"public/uploads": false, "var": false, "secret": false,
		} {
			if there(filepath.Join(dir, name)) != want {
				t.Errorf("%s in the copy: %v", name, !want)
			}
		}
		if text := content(t, filepath.Join(dir, "composer.json")); strings.Contains(text, "tidy") || strings.Contains(text, "bump") || !strings.Contains(text, "sort-packages") || !strings.Contains(text, `"7.4.*"`) {
			t.Errorf("composer.json of the copy: %s", text)
		}
		if !f.isOld(t) {
			t.Error("the site changes before the update is complete")
		}
		return real(dir)
	}
	changed, err := f.try()
	if err != nil || !slices.Equal(changed, []ops.ComposerPackage{{Name: "a/b", Current: "1.0", Newest: "1.1", Latest: "1.1"}}) || !f.isNew(t) {
		t.Fatalf("%+v %v", changed, err)
	}
	work := "/.bcp-composer/work:composer "
	if want := []string{
		work + "update --no-progress --no-audit --no-dev", work + "check-platform-reqs --no-dev",
		":composer dump-autoload --optimize --no-dev", ":composer run-script post-update-cmd --no-dev",
	}; !slices.Equal(f.calls, want) {
		t.Errorf("%q", f.calls)
	}
	if there(f.base + "/.bcp-composer/work") {
		t.Error("the copy stays")
	}
	if _, err := f.undo(ctx, testBackup); err != nil || !f.isOld(t) || there(f.base+"/.bcp-composer") {
		t.Errorf("undo: %v", err)
	}
	if _, err := f.undo(ctx, testBackup); err != nil || !f.isOld(t) {
		t.Errorf("a second undo: %v", err)
	}
	f.do["update"] = func(string) error { return nil }
	if changed, err := f.try(); err != nil || len(changed) != 0 || there(f.base+"/.bcp-composer/"+testBackup) {
		t.Errorf("without anything new: %v %v", changed, err)
	}
}

func TestComposerUpdateFails(t *testing.T) {
	for word, swapped := range map[string]bool{"update": false, "check-platform-reqs": false, "dump-autoload": true, "run-script": true} {
		f := newFakeComposer(t)
		first := true
		f.do[word] = func(string) error {
			if !first {
				return nil
			}
			first = false
			return errors.New("broken")
		}
		if _, err := f.try(); err == nil || !strings.Contains(err.Error(), "broken") {
			t.Errorf("%s: %v", word, err)
		}
		if f.isNew(t) != swapped {
			t.Errorf("%s: swapped: %v", word, !swapped)
		}
		if _, err := f.undo(ctx, testBackup); err != nil || !f.isOld(t) {
			t.Errorf("%s: undo: %v", word, err)
		}
	}
	f := newFakeComposer(t) // an installer that turns up with the update
	f.do["update"] = func(dir string) error {
		return errors.Join(os.WriteFile(filepath.Join(dir, "composer.lock"), []byte(lockOf("1.1")), 0o644),
			os.WriteFile(filepath.Join(dir, "vendor/composer/installed.json"), []byte(installedList("../../web/core")), 0o644))
	}
	if _, err := f.try(); err == nil || !strings.Contains(err.Error(), "into web/core") || !f.isOld(t) {
		t.Errorf("packages outside: %v", err)
	}
}

// A killed process leaves any of these states behind.
func TestComposerInterrupted(t *testing.T) {
	prepare := func() (*fakeComposer, string) {
		f := newFakeComposer(t)
		work, err := f.copyProject(ctx, "public")
		if err == nil {
			err = errors.Join(f.do["update"](filepath.Join(f.base, composerFolder, "work")), f.swap(work, testBackup))
		}
		if err != nil {
			t.Fatal(err)
		}
		return f, filepath.Join(f.base, composerFolder, testBackup)
	}
	for name, change := range map[string]func(f *fakeComposer, kept string) error{
		"after the swap": func(*fakeComposer, string) error { return nil },
		"before composer.lock": func(f *fakeComposer, kept string) error {
			return os.WriteFile(f.base+"/composer.lock", []byte(lockOf("1.0")), 0o644)
		},
		"before the packages": func(f *fakeComposer, kept string) error {
			return errors.Join(exchange(f.root, "shop/vendor", "shop/"+composerFolder+"/"+testBackup+"/vendor"), os.WriteFile(f.base+"/composer.lock", []byte(lockOf("1.0")), 0o644))
		},
		"during the notes": func(f *fakeComposer, kept string) error {
			return errors.Join(exchange(f.root, "shop/vendor", "shop/"+composerFolder+"/"+testBackup+"/vendor"), os.WriteFile(f.base+"/composer.lock", []byte(lockOf("1.0")), 0o644),
				os.Truncate(kept+"/state.json", 5))
		},
		"on the way back": func(f *fakeComposer, kept string) error {
			return exchange(f.root, "shop/vendor", "shop/"+composerFolder+"/"+testBackup+"/vendor")
		},
		"without packages": func(f *fakeComposer, kept string) error { return os.RemoveAll(f.base + "/vendor") },
	} {
		f, kept := prepare()
		if err := change(f, kept); err != nil {
			t.Fatal(name, err)
		}
		if _, err := f.recover(ctx); err != nil || !f.isOld(t) || there(kept) {
			t.Errorf("%s: %v", name, err)
		}
	}
	f, kept := prepare()
	put(t, f.base+"/composer.lock", lockOf("2.0"))
	if _, err := f.recover(ctx); err != nil || content(t, f.base+"/composer.lock") != lockOf("2.0") || there(f.base+"/vendor/a/b/old.php") || there(kept) {
		t.Errorf("somebody updated since: %v", err)
	}
}

// The website can write its caches, and the scripts of the project may write everything.
func TestComposerEmptiesCaches(t *testing.T) {
	const planted = "var/cache/prod/App_KernelProdContainer.php"
	for name, c := range map[string]struct {
		writable  []string
		prepare   func(base string) error
		runs, err bool
	}{
		"writable parent":       {writable: []string{"shop/var"}},
		"the cache itself":      {writable: []string{"shop/var/cache"}},
		"a folder in the cache": {writable: []string{"shop/var/cache/prod/"}},
		"everything":            {writable: []string{"."}},
		"open code":             {runs: true},
		"not writable":          {writable: []string{"shop/variable", "var"}, runs: true},
		"a link instead": {writable: []string{"shop/var"}, prepare: func(base string) error {
			return errors.Join(os.Rename(base+"/var/cache", base+"/var/elsewhere"), os.Symlink("elsewhere", base+"/var/cache"))
		}},
		"the writable folder is a link": {writable: []string{"shop/var/cache"}, prepare: func(base string) error {
			return errors.Join(os.Rename(base+"/var/cache", base+"/var/elsewhere"), os.Symlink("elsewhere", base+"/var/cache"))
		}, err: true, runs: true},
	} {
		f := newFakeComposer(t)
		put(t, filepath.Join(f.base, planted), "planted")
		if c.prepare != nil {
			if err := c.prepare(f.base); err != nil {
				t.Fatal(err)
			}
		}
		f.writable = c.writable
		check := func(string) error {
			if there(filepath.Join(f.base, planted)) != c.runs {
				t.Errorf("%s: a script finds the file: %v", name, !c.runs)
			}
			return nil
		}
		f.do["dump-autoload"], f.do["run-script"] = check, check
		if _, err := f.try(); (err != nil) != c.err {
			t.Errorf("%s: %v", name, err)
		}
		if c.err && slices.ContainsFunc(f.calls, func(call string) bool { return strings.Contains(call, "run-script") }) {
			t.Errorf("%s: the scripts run", name)
		}
		if !there(f.base+"/var/x") || there(f.base+"/.bcp-composer/caches") {
			t.Errorf("%s: other files", name)
		}
		if name == "a folder in the cache" && !there(f.base+"/var/cache/prod") {
			t.Error("the writable folder is gone, so the website won't start")
		}
	}
}

func TestComposerRefuses(t *testing.T) {
	for want, change := range map[string]func(base string) error{
		"outside of the project": func(b string) error {
			return os.WriteFile(b+"/composer.json", []byte(`{"config":{"vendor-dir":"../../vendor"}}`), 0o644)
		},
		"no composer.json": func(b string) error { return os.Remove(b + "/composer.json") },
		"no composer.lock": func(b string) error { return os.Remove(b + "/composer.lock") },
		"not valid JSON":   func(b string) error { return os.WriteFile(b+"/composer.json", []byte("null"), 0o644) },
		"missing or a link": func(b string) error {
			return errors.Join(os.Rename(b+"/vendor", b+"/other"), os.Symlink("other", b+"/vendor"))
		},
		"Composer 1": func(b string) error { return os.WriteFile(b+"/vendor/composer/installed.json", []byte("[]"), 0o644) },
	} {
		f := newFakeComposer(t)
		if err := change(f.base); err != nil {
			t.Fatal(err)
		}
		if err := f.read(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
	f := newFakeComposer(t)
	put(t, f.base+"/vendor/composer/installed.json", installedList("../../web/modules/contrib/a"))
	if _, err := f.try(); err == nil || len(f.calls) != 0 {
		t.Errorf("Drupal: %v %q", err, f.calls)
	}
	for _, id := range []string{"", "..", "work", "../../x"} {
		if _, err := f.undo(ctx, id); err == nil || f.drop(id) == nil {
			t.Errorf("takes %q as a backup", id)
		}
	}
}

func TestComposerOutdated(t *testing.T) {
	plan := "Lock file operations: 0 installs, 2 updates, 0 removals\n  - Upgrading a/b (v1.0.0 => v1.2.0)\n  - Upgrading in/direct (dev-main 0123456 => dev-main 89abcde)\n" +
		"Package operations: 1 install\n  - Upgrading a/b (v1.0.0 => v1.2.0): Extracting archive\n  - Installing n/ew (1.0)\n"
	latest := `{"installed":[{"name":"a/b","version":"v1.0.0","latest":"v2.0.0"},{"name":"ma/jor","version":"3.0","latest":"4.0"},{"name":"up/date","version":"1","latest":"1"}]}`
	got, err := mergeOutdated(plan, latest)
	if err != nil || !slices.Equal(got, []ops.ComposerPackage{
		{Name: "a/b", Current: "v1.0.0", Newest: "v1.2.0", Latest: "v2.0.0"}, {Name: "in/direct", Current: "dev-main 0123456", Newest: "dev-main 89abcde", Latest: "dev-main 89abcde"},
		{Name: "ma/jor", Current: "3.0", Newest: "3.0", Latest: "4.0"},
	}) {
		t.Errorf("%+v %v", got, err)
	}
	if _, err := mergeOutdated("", "{broken"); err == nil {
		t.Error("takes any answer")
	}
	if got, err := mergeOutdated("", "[]"); err != nil || len(got) != 0 {
		t.Errorf("no packages: %v %v", got, err)
	}
	hostile := ComposerReply{Packages: []ops.ComposerPackage{{Name: "<b>x"}, {Name: "a/b", Current: "1\n2" + strings.Repeat("x", 500)}}}
	if clean := hostile.Clean(); len(clean) != 1 || strings.Contains(clean[0].Current, "\n") || len([]rune(clean[0].Current)) != maxWordPressText+1 {
		t.Errorf("%+v", clean)
	}
}

func TestComposerSandbox(t *testing.T) {
	writes := func(props []string) bool {
		return slices.ContainsFunc(props, func(p string) bool { return strings.HasPrefix(p, "ReadWritePaths=/srv/sites/shop/app") })
	}
	if writes(ComposerSandbox("shop", false)) || !writes(ComposerSandbox("shop", true)) {
		t.Error("only an update may write to the app folder")
	}
	confined := ConfinedSandbox("shop", []string{"/srv/sites/shop/tmp", "/srv/sites/shop/app/up loads"})
	if writes(confined) || !slices.Contains(confined, `ReadWritePaths="-/srv/sites/shop/tmp" "-/srv/sites/shop/app/up loads"`) {
		t.Errorf("%q", confined)
	}
	if env := composerEnv([]string{"COMPOSER_VENDOR_DIR=/x", "COMPOSER_AUTH={}", "COMPOSER=other.json"}); !slices.Equal(env, []string{"COMPOSER_AUTH={}"}) {
		t.Error(env)
	}
}
