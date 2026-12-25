package server

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestParseInstalledPHP(t *testing.T) {
	got := parseInstalledPHP("installed php8.4-common 8.4.11-1\ninstalled php8.4-redis 6.2+8.4\nconfig-files php8.3-common 8.3.1\nnot-installed php8.2-fpm \n" +
		"installed php8.5-cli 8.5.1\ninstalled php8.4 8.4.11-1\ninstalled php-common 96\n")
	want := map[string]phpSet{"8.4": {"php8.4": "8.4.11-1", "php8.4-common": "8.4.11-1", "php8.4-redis": "6.2+8.4"}} // 8.5 is incomplete
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%v", got)
	}
}

func TestSkipVersions(t *testing.T) {
	folder := t.TempDir()
	for _, name := range []string{"php8.4-fpm_8.4.11_amd64.deb", "php8.4-redis_1%3a6.2_amd64.deb"} {
		if err := os.WriteFile(filepath.Join(folder, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got := skipVersions(phpSet{"php8.4-fpm": "8.4.12", "php8.4-redis": "1:6.2"}, folder)
	if !strings.Contains(got, "Package: php8.4-fpm\nPin: version 8.4.12\nPin-Priority: -1\n") || strings.Contains(got, "redis") {
		t.Fatal(got)
	}
}

func TestNewPHPErrors(t *testing.T) {
	fatal := func(text string) string { return "PHP Fatal error:  " + text + "\n" }
	undefined := fatal(`Uncaught Error: Call to undefined function a() in /srv/sites/shop/app/x.php:5`)
	crash := "[WARNING] [pool shop] child 271 exited on signal 11 (SIGSEGV) after 0.02 seconds from start\n"
	for name, c := range map[string]struct{ before, after, want string }{
		"nothing":                 {"", "", ""},
		"new and repeated":        {"", strings.Repeat(undefined, 3), "error"},
		"only once":               {"", undefined, ""},
		"known before":            {undefined, strings.Repeat(undefined, 9), ""},
		"differs in details only": {fatal(`Class "A" not found in /x.php:1`), strings.Repeat(fatal(`Class "B" not found in /x.php:2`), 3), ""},
		"another file":            {fatal(`Class "A" not found in /x.php:1`), strings.Repeat(fatal(`Class "A" not found in /y.php:1`), 3), "error"},
		"crashes":                 {undefined, strings.Repeat(crash, 3), "crash"},
		"workers that end":        {"", strings.Repeat("[WARNING] [pool shop] child 9 exited with code 70 after 0.004 seconds from start\n", 3), "crash"},
		"normal end":              {"", strings.Repeat("[NOTICE] [pool shop] child 9 exited with code 0 after 9 seconds from start\n", 3), ""},
		"crashed before":          {crash, strings.Repeat(crash, 30), ""},
		"limits":                  {"", strings.Repeat(fatal("Allowed memory size of 1 bytes exhausted")+fatal("Maximum execution time of 30 seconds exceeded"), 9), ""},
		"warnings":                {"", strings.Repeat("PHP Warning:  Undefined variable $a\n", 9), ""},
	} {
		if got := newPHPErrors(c.before, c.after); got != c.want {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
		}
	}
}

func TestOldestFolder(t *testing.T) {
	dir := t.TempDir()
	for name, age := range map[string]time.Duration{"a": time.Hour, "b": 3 * time.Hour, "c": 2 * time.Hour} {
		at := time.Now().Add(-age)
		if err := errors.Join(os.Mkdir(filepath.Join(dir, name), 0o755), os.Chtimes(filepath.Join(dir, name), at, at)); err != nil {
			t.Fatal(err)
		}
	}
	if got := oldestFolder([]string{filepath.Join(dir, "a"), filepath.Join(dir, "b"), filepath.Join(dir, "c")}); filepath.Base(got) != "b" {
		t.Fatal(got)
	}
	if got := oldestFolder(nil); got != "" {
		t.Fatal(got)
	}
}
