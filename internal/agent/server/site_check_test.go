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

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/render"
)

func problems(found []ops.Finding) string {
	var out []string
	for _, f := range found {
		text := filepath.Base(f.Name) + " " + f.Problem
		if !f.Fixable {
			text += " by hand"
		}
		out = append(out, text)
	}
	return strings.Join(out, ", ")
}

func write(t *testing.T, path, text string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil { // the umask took some away
		t.Fatal(err)
	}
}

func TestFileFindings(t *testing.T) {
	dir := t.TempDir()
	at := func(name string) string { return filepath.Join(dir, name) }
	write(t, at("same"), "a", 0o644)
	write(t, at("edited"), "b", 0o644)
	write(t, at("open"), "a", 0o666)
	write(t, at("target"), "a", 0o644)
	if err := os.Symlink(at("target"), at("link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(at("folder"), 0o755); err != nil {
		t.Fatal(err)
	}
	var files []expectedFile
	for _, name := range []string{"same", "edited", "open", "link", "folder", "gone"} {
		files = append(files, expectedFile{at(name), []byte("a"), 0o644, os.Getgid()})
	}
	found, err := fileFindings(files)
	if got := problems(found); err != nil || got != "edited changed, open wrong_rights, link changed by hand, folder changed by hand, gone missing" {
		t.Errorf("%s, %v", got, err)
	}
	foreign, err := fileFindings([]expectedFile{{at("same"), []byte("a"), 0o644, os.Getgid() + 1}})
	if err != nil || len(foreign) != 1 || foreign[0].Area != "rights" {
		t.Errorf("another group: %v %v", foreign, err)
	}
}

func TestAnotherNodeIsNoChange(t *testing.T) {
	const node, system = "/opt/bulwarkcp/runtimes/node/", "/usr/local/bin:/usr/bin\"\n"
	unit := func(path string) string {
		return "[Service]\nEnvironment=\"PATH=" + path + system + "ExecStart=/usr/bin/php\n"
	}
	for _, c := range []struct {
		written, wanted, problem string
	}{
		{unit(""), unit(node + "24/bin:"), ""},
		{unit(node + "24/bin:"), unit(""), ""},
		{unit(node + "24/bin:" + node + "24/bin:"), unit(node + "24/bin:" + node + "26/bin:"), ""},
		{unit(node + "24/bin:" + node + "26/bin:"), unit(node + "26/bin:" + node + "26/bin:"), "changed"}, // the version of the site
		{unit("/tmp/bin:"), unit(""), "changed"},
		{unit(node + "../../../../tmp/bin:"), unit(""), "changed"},
		{unit("") + "PATH=" + node + "24/bin:/usr/local/bin:\n", unit(""), "changed"},
	} {
		file := filepath.Join(t.TempDir(), "unit")
		write(t, file, c.written, 0o644)
		if got, err := (expectedFile{file, []byte(c.wanted), 0o644, os.Getgid()}).problem(); got != c.problem || err != nil {
			t.Errorf("%q for %q: %q, %v", c.written, c.wanted, got, err)
		}
	}
}

func TestFolderFindings(t *testing.T) {
	dir := t.TempDir()
	folder := func(name string, mode os.FileMode, lax bool) folderRights {
		path := filepath.Join(dir, name)
		if err := os.Mkdir(path, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
		return folderRights{path: path, mode: 0o750, uid: os.Getuid(), gid: os.Getgid(), lax: lax}
	}
	foreign := folder("foreign", 0o750, true)
	foreign.uid++
	folders := []folderRights{
		folder("fine", 0o750, false), folder("closed", 0o700, false), folder("own-choice", 0o700, true), folder("open", 0o751, true),
		folder("group", 0o770, true), folder("locked", 0o500, true), foreign, {path: filepath.Join(dir, "gone")},
	}
	found, err := folderFindings(folders)
	if got := problems(found); err != nil || got != "closed wrong_rights, open wrong_rights, group wrong_rights, locked wrong_rights, foreign wrong_rights, gone missing" {
		t.Errorf("%s, %v", got, err)
	}
	if err := setRights(folders[:4]); err != nil {
		t.Fatal(err)
	}
	if found, err := folderFindings(folders[:4]); err != nil || len(found) > 0 {
		t.Errorf("after setting the rights: %v %v", found, err)
	}
}

func TestTakenBackFoldersLeadNowhere(t *testing.T) {
	dir := t.TempDir()
	logs, outside := dir+"/logs", dir+"/outside"
	if err := os.MkdirAll(logs+"/old", 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, outside, "secret", 0o600)
	write(t, logs+"/error.log", "x", 0o666)
	if err := os.MkdirAll(logs+"/other.log/full", 0o755); err != nil {
		t.Fatal(err)
	}
	for i := range 600 { // more than one batch
		if err := os.Symlink(outside, fmt.Sprintf("%s/many-%d", logs, i)); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(os.Symlink(outside, logs+"/access.log"), os.Symlink(dir, logs+"/dir"), os.Link(outside, logs+"/second"), syscall.Mkfifo(logs+"/pipe", 0o600)); err != nil {
		t.Fatal(err)
	}
	folder := folderRights{path: logs, mode: 0o750, uid: os.Getuid(), gid: os.Getgid(), guarded: true}
	if err := setRights([]folderRights{folder}); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(logs)
	if err != nil || len(entries) != 2 || entries[0].Name() != "error.log" || entries[1].Name() != "old" {
		t.Errorf("%v %v", entries, err)
	}
	if st, err := os.Stat(logs + "/error.log"); err != nil || st.Mode() != 0o644 {
		t.Errorf("others can still write the log: %v", err)
	}
	if text, err := os.ReadFile(outside); err != nil || string(text) != "secret" {
		t.Errorf("changed what a link led to: %v", err)
	}
	if problem, err := folder.problem(); problem != "" || err != nil {
		t.Errorf("%s %v", problem, err)
	}
}

func TestLostFoldersAreNeverMadeAnew(t *testing.T) {
	dir := t.TempDir()
	write(t, dir+"/file", "", 0o600)
	for path, want := range map[string]string{dir: "", dir + "/gone": "gone missing by hand", dir + "/file": "file changed by hand"} {
		found, err := lostFolders(dir, path)
		if got := problems(found); err != nil || got != want {
			t.Errorf("%s: %q %v", path, got, err)
		}
	}
	if _, lost, err := lostSite("nobody-has-this"); err != nil || problems(lost) != "s_nobody-has-this missing by hand" {
		t.Errorf("%v %v", lost, err)
	}
}

func unitIs(load, active, sub, result, file string) map[string]string {
	return map[string]string{"LoadState": load, "ActiveState": active, "SubState": sub, "Result": result, "UnitFileState": file}
}

func TestJudgeSiteUnits(t *testing.T) {
	runs := unitIs("loaded", "active", "running", "success", "enabled")
	idle := unitIs("loaded", "inactive", "dead", "success", "disabled")
	gaveUp := unitIs("loaded", "failed", "failed", "exit-code", "enabled")
	crashes := unitIs("loaded", "activating", "auto-restart", "exit-code", "enabled")
	again := unitIs("loaded", "activating", "auto-restart", "success", "enabled")
	const main, socket, redis, worker = "bulwarkcp-site-a.service", "bulwarkcp-site-a.socket", "bulwarkcp-site-a-redis.service", "bulwarkcp-site-a-worker-q@1.service"
	all := []string{main, socket, redis, worker}
	for name, c := range map[string]struct {
		site           ops.Site
		wanted         []string
		states         map[string]map[string]string
		want, needCode string
	}{
		"PHP waits for a visitor": {ops.Site{Kind: "php"}, all[:2], map[string]map[string]string{main: idle, socket: runs}, "", ""},
		"PHP failed":              {ops.Site{Kind: "php"}, all[:2], map[string]map[string]string{main: gaveUp, socket: idle}, main + " failed by hand, " + socket + " stopped", ""},
		"app stopped":             {ops.Site{Kind: "app"}, all[:1], map[string]map[string]string{main: idle}, "", main + " stopped"},
		"app gave up":             {ops.Site{Kind: "app"}, all[:1], map[string]map[string]string{main: gaveUp}, main + " failed", ""},
		"crashes":                 {ops.Site{Kind: "app"}, all, map[string]map[string]string{main: crashes, socket: nil, redis: crashes, worker: runs}, main + " failed by hand, " + redis + " failed by hand", ""},
		"worker ends as planned":  {ops.Site{Kind: "php"}, []string{worker}, map[string]map[string]string{worker: again}, "", ""},
		"left over":               {ops.Site{Kind: "static"}, nil, map[string]map[string]string{redis: runs, worker: idle}, redis + " changed", ""},
		"suspended":               {ops.Site{Kind: "php", Suspended: true}, all, map[string]map[string]string{main: idle, socket: runs, worker: idle}, socket + " changed", ""},
		"not after a restart":     {ops.Site{Kind: "php"}, all, map[string]map[string]string{redis: unitIs("loaded", "active", "running", "success", "disabled")}, redis + " changed", ""},
	} {
		c.site.Name = "a"
		found, needCode := judgeSiteUnits(c.site, all, c.wanted, c.states)
		if problems(found) != c.want || problems(needCode) != c.needCode {
			t.Errorf("%s: %q and %q", name, problems(found), problems(needCode))
		}
	}
}

func TestJudgePanelUnits(t *testing.T) {
	runs, off := unitIs("loaded", "active", "running", "success", "enabled"), unitIs("loaded", "inactive", "dead", "success", "disabled")
	stopped, gone := unitIs("loaded", "inactive", "dead", "success", "enabled"), unitIs("not-found", "inactive", "dead", "success", "")
	masked := unitIs("masked", "inactive", "dead", "success", "masked")
	units := []panelUnit{
		{name: "nginx.service"}, {name: "worker.service"}, {name: "api.socket"}, {name: "update.service", idle: true}, {name: "restore.service", idle: true},
		{name: render.FirewallUnit, idle: true, guarded: true}, {name: "crowdsec.service", optional: true}, {name: "fail2ban.service", optional: true}, {name: "mariadb.service", optional: true},
	}
	found := judgePanelUnits(units, map[string]map[string]string{
		"nginx.service": stopped, "worker.service": gone, "api.socket": masked, "update.service": stopped, "restore.service": off,
		render.FirewallUnit: off, "crowdsec.service": off, "fail2ban.service": gone, "mariadb.service": stopped,
		"postgresql.service":         runs,
		"postgresql@17-main.service": unitIs("loaded", "failed", "failed", "exit-code", "enabled-runtime"), "postgresql@16-old.service": off,
	})
	firewall := strings.TrimSuffix(render.FirewallUnit, ".service")
	want := "nginx stopped, worker missing by hand, api.socket changed, restore changed, " + firewall + " changed by hand, mariadb stopped, postgresql@17-main failed"
	if got := problems(found); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	failed := unitIs("loaded", "failed", "failed", "exit-code", "enabled-runtime")
	if found := judgePanelUnits(nil, map[string]map[string]string{"postgresql.service": off, "postgresql@17-main.service": failed}); len(found) > 0 {
		t.Errorf("wants to start databases that are switched off: %v", found)
	}
	if found := judgePanelUnits(units[:1], map[string]map[string]string{"nginx.service": runs}); len(found) > 0 {
		t.Error(found)
	}
}

func TestSecretRights(t *testing.T) {
	dir := t.TempDir()
	mine := func(name string) secret {
		return secret{path: filepath.Join(dir, name), mode: 0o600, uid: os.Getuid(), gid: os.Getgid(), needed: true}
	}
	write(t, dir+"/fine", "", 0o600)
	write(t, dir+"/open", "", 0o644)
	write(t, dir+"/shared", "", 0o644)
	if err := os.Link(dir+"/shared", dir+"/second"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir+"/fine", dir+"/link"); err != nil {
		t.Fatal(err)
	}
	maybe := mine("absent")
	maybe.needed = false
	var found []ops.Finding
	for _, s := range []secret{mine("fine"), mine("open"), mine("link"), mine("gone"), maybe} {
		f, err := s.finding()
		if err != nil {
			t.Fatal(err)
		}
		if f != nil {
			found = append(found, *f)
		}
	}
	if got := problems(found); got != "open wrong_rights, link changed by hand, gone missing by hand" {
		t.Error(got)
	}
	if err := mine("open").takeBack(); err != nil {
		t.Error(err)
	}
	if st, err := os.Stat(dir + "/open"); err != nil || st.Mode() != 0o600 {
		t.Error("the file is still open to others")
	}
	for _, name := range []string{"link", "second"} { // the panel's user could have made it
		if mine(name).takeBack() == nil {
			t.Errorf("%s: changed the rights of a file that has another name", name)
		}
	}
}

func TestPanelFoldersComeAfterTheirParents(t *testing.T) {
	folders := panelFolders()
	for i, f := range folders {
		if j := slices.IndexFunc(folders, func(o folderRights) bool { return o.path == filepath.Dir(f.path) }); j > i {
			t.Errorf("%s comes before its parent", f.path)
		}
	}
}

func TestFindingsHaveOneOrder(t *testing.T) {
	found := []ops.Finding{{Area: "unit", Name: "a", Problem: "stopped"}, {Area: "file", Name: "b", Problem: "missing"}, {Area: "file", Name: "a", Problem: "missing"}, {Area: "file", Name: "a", Problem: "changed"}}
	sortFindings(found)
	if got := problems(found); got != "a changed by hand, a missing by hand, b missing by hand, a stopped by hand" {
		t.Error(got)
	}
}
