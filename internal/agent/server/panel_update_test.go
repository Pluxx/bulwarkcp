package server

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/panelupdate"
)

func TestParsePanelReleases(t *testing.T) {
	record := func(version, more string) string {
		return "Package: bulwarkcp\nVersion: " + version + "\nFilename: pool/x.deb\nSHA256: ab\nDescription: Panel\n Bulwarkcp-Security: yes\n" + more
	}
	text := strings.Join([]string{
		record("0.4.0", "Bulwarkcp-Rollout: 25\n"),
		record("0.3.0", "Bulwarkcp-Security: yes\nBulwarkcp-Rollout: 0\n"),
		record("0.2.0", ""),
		record("0.1.9", "Bulwarkcp-Rollout: 400\n"),
		record("0.1.8", "Bulwarkcp-Rollout: all\n"),
		record("0.1.7;reboot", ""),
		"Package: bulwarkcp\nStatus: install ok installed\nVersion: 0.1.0\n",
		"Package: other\nVersion: 9\nFilename: pool/y.deb\n",
	}, "\n")
	want := []panelRelease{
		{"0.4.0", "ab", 25, false}, {"0.3.0", "ab", 0, true}, {"0.2.0", "ab", 100, false}, {"0.1.9", "ab", 0, false}, {"0.1.8", "ab", 0, false},
	}
	if got := parsePanelReleases(text); !slices.Equal(got, want) {
		t.Errorf("%+v", got)
	}
	if got := parsePanelReleases(""); len(got) != 0 {
		t.Errorf("%+v", got)
	}
}

func TestJudgePanelIndex(t *testing.T) {
	now := time.Date(2026, 12, 24, 4, 0, 0, 0, time.UTC)
	index := func(suite, codename, until string) string {
		return "Origin: BulwarkCP\nSuite: " + suite + "\nCodename: " + codename + "\nValid-Until: " + until + "\nSHA256:\n ab 1 main/Suite:\n"
	}
	for _, c := range []struct{ name, text, want string }{
		{"valid", index("stable", "stable", "Thu, 07 Jan 2027 04:00:00 UTC"), ""},
		{"numeric zone", index("stable", "stable", "Thu, 07 Jan 2027 04:00:00 +0000"), ""},
		{"past its end", index("stable", "stable", "Thu, 24 Dec 2026 03:59:59 UTC"), panelupdate.StaleIndex},
		{"no end", index("stable", "stable", ""), panelupdate.StaleIndex},
		{"beta as stable", index("beta", "beta", "Thu, 07 Jan 2027 04:00:00 UTC"), panelupdate.WrongIndex},
		{"half beta", index("stable", "beta", "Thu, 07 Jan 2027 04:00:00 UTC"), panelupdate.WrongIndex},
		{"empty", "", panelupdate.WrongIndex},
	} {
		if got := judgePanelIndex(c.text, "stable", now); got != c.want {
			t.Errorf("%s: %q", c.name, got)
		}
	}
}

func TestOnlySignedTextCounts(t *testing.T) {
	const (
		begin = "-----BEGIN PGP SIGNED MESSAGE-----\n"
		body  = "Suite: stable\nSHA256:\n ab 1 main/x"
		end   = "\n-----BEGIN PGP SIGNATURE-----\n\niQ==\n-----END PGP SIGNATURE-----\n"
	)
	for _, good := range []string{begin + "Hash: SHA512\n\n" + body + end, begin + "Hash: SHA512\nHash: SHA256\n\n" + body + end + "\n"} {
		if got, ok := signedText(good); !ok || got != body {
			t.Errorf("%q gives %q", good, got)
		}
	}
	good := begin + "Hash: SHA512\n\n" + body + end
	for name, text := range map[string]string{
		"text before":        "Suite: beta\n" + good,
		"empty line before":  "\n" + good,
		"text after":         good + "Suite: beta\n",
		"second block":       good + good,
		"second signature":   good + end[1:],
		"unknown header":     begin + "Hash: SHA512\nSuite: beta\n\n" + body + end,
		"no header":          begin + "\n" + body + end,
		"line with a space":  begin + "Hash: SHA512\n \nSuite: beta\n\n" + body + end,
		"dash":               begin + "Hash: SHA512\n\n" + body + "\n- Suite: beta" + end,
		"no signature":       begin + "Hash: SHA512\n\n" + body,
		"no end":             begin + "Hash: SHA512\n\n" + body + "\n-----BEGIN PGP SIGNATURE-----\n\niQ==\n",
		"text without frame": body,
		"empty":              "",
	} {
		if got, ok := signedText(text); ok {
			t.Errorf("%s: accepted as %q", name, got)
		}
	}
}

func TestStableHasNoPreviews(t *testing.T) {
	releases := []panelRelease{{version: "0.3.0~beta1"}, {version: "0.2.0"}, {version: "0.1.0"}}
	if r := newestRelease(releases, "stable"); r == nil || r.version != "0.2.0" {
		t.Errorf("stable: %+v", r)
	}
	if r := newestRelease(releases, "beta"); r == nil || r.version != "0.3.0~beta1" {
		t.Errorf("beta: %+v", r)
	}
	if r := newestRelease(releases[:1], "stable"); r != nil {
		t.Errorf("only a preview: %+v", r)
	}
}

func TestKeepPackages(t *testing.T) {
	old := panelupdate.Dir
	panelupdate.Dir = t.TempDir()
	t.Cleanup(func() { panelupdate.Dir = old })
	for _, name := range []string{"bulwarkcp_0.1.0.deb", "bulwarkcp_0.2.0.deb", "bulwarkcp_0.2.0~beta1.deb", "plan.json"} {
		if err := os.WriteFile(filepath.Join(panelupdate.Dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := keepPackages("0.2.0"); err != nil {
		t.Fatal(err)
	}
	if left, _ := filepath.Glob(filepath.Join(panelupdate.Dir, "*")); len(left) != 2 {
		t.Errorf("%v", left)
	}
}

func TestPackageNeedsAChecksum(t *testing.T) {
	if err := fetchPackage(t.Context(), "0.2.0", ""); err == nil || !strings.Contains(err.Error(), "no checksum") {
		t.Error(err)
	}
}

func TestReasonKeepsTheEnd(t *testing.T) {
	got := reason(errors.New(strings.Repeat("ä", 2000) + "the cause\xff\n"))
	if !strings.HasPrefix(got, "…") || !strings.HasSuffix(got, "the cause?") || len([]rune(got)) != 701 {
		t.Errorf("%q", got)
	}
}

func TestOnlyAClashIsTriedAgain(t *testing.T) {
	for _, c := range []struct {
		err  error
		want bool
	}{
		{nil, false}, {errors.New("no space"), false}, {exec.ErrLeft, false}, {&exec.Error{Name: "apt-get", Code: 100}, false},
		{fmt.Errorf("start apt-get: %w", &exec.Error{Name: "systemd-run", Code: 1}), true},
		{&exec.Error{Name: "dpkg", Code: 2, Output: "dpkg: error: dpkg frontend lock was locked by another process with pid 7\n"}, true},
		{&exec.Error{Name: "apt-get", Code: 100, Output: "E: Could not get lock /var/lib/dpkg/lock-frontend. It is held by process 7 (apt-get)\n"}, true},
		{&exec.Error{Name: "dpkg", Code: 1, Output: "dpkg: error processing package bulwarkcp (--install)"}, false},
	} {
		if got := otherWasFaster(c.err); got != c.want {
			t.Errorf("%v: %v", c.err, got)
		}
	}
}

func TestReadDownload(t *testing.T) {
	dir := t.TempDir()
	good, large, link, pipe := dir+"/good", dir+"/large", dir+"/link", dir+"/pipe"
	if err := errors.Join(os.WriteFile(good, []byte("12345678"), 0o600), os.WriteFile(large, []byte("123456789"), 0o600), os.Symlink(good, link), syscall.Mkfifo(pipe, 0o600)); err != nil {
		t.Fatal(err)
	}
	if data, err := readDownload(good, 8); err != nil || string(data) != "12345678" {
		t.Errorf("%q %v", data, err)
	}
	for _, bad := range []string{large, link, pipe, dir, dir + "/missing"} {
		if data, err := readDownload(bad, 8); err == nil {
			t.Errorf("%s was read: %q", bad, data)
		}
	}
}
