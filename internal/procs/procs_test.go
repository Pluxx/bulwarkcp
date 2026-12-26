package procs

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
)

func fake(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "proc/7")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestRead(t *testing.T) {
	const rest = " S 1 7 7 0 -1 4194560 1 2 3 4 5 6 7 8 20 0 1 0 4711 9 9\n"
	status := "Name:\tx\\nUid:\\t0\nUid:\t20000\t20000\t0\t20000\n"
	p, err := Read(fake(t, map[string]string{"stat": "7 (a) R 9 (b)" + rest, "status": status, "cgroup": "0::/system.slice/x.service\n"}), 7)
	if err != nil || p.Name != "a) R 9 (b" || p.Parent != 1 || p.Started != 4711 || !slices.Equal(p.UIDs, []int{20000, 20000, 0, 20000}) || p.Cgroup != "/system.slice/x.service" {
		t.Fatalf("%+v %v", p, err)
	}
	for name, files := range map[string]map[string]string{
		"gone":      {},
		"no name":   {"stat": "7" + rest, "status": status, "cgroup": ""},
		"short":     {"stat": "7 (a) S 1", "status": status, "cgroup": ""},
		"no user":   {"stat": "7 (a)" + rest, "status": "Name:\tx\n", "cgroup": ""},
		"few users": {"stat": "7 (a)" + rest, "status": "Uid:\t20000\n", "cgroup": ""},
	} {
		if p, err := Read(fake(t, files), 7); err == nil {
			t.Errorf("%s: %+v", name, p)
		}
	}
}

func TestNeeded(t *testing.T) {
	const docker = "/user.slice/user-70000.slice/user@70000.service"
	const site = "/bulwarkcpsite.slice/bulwarkcpsite-shop.slice/"
	for _, c := range []struct {
		cgroup       string
		main, needed bool
	}{
		{site + "bulwarkcp-site-shop.service", true, true},
		{site + "bulwarkcp-site-shop.service", false, false}, // a worker of PHP
		{site + "bulwarkcp-cron-shop-3.service", true, false},
		{"/system.slice/bulwarkcp-agent.service", false, true},
		{"/system.slice/bulwarkcp-job-0011.service", false, true},
		{docker + "/init.scope", false, true},
		{docker + "/app.slice/bulwarkcp-docker.service", false, true},
		{docker + "/app.slice/bulwarkcp-docker.service/inner", false, true},
		{docker + "/session.slice/dbus.service", false, true},
		{docker + "/user.slice/docker-0011.scope", false, false},
		// A stack names its own groups, and must not protect a process with that.
		{docker + "/app.slice/x.service/bulwarkcp-agent.service", false, false},
		{docker + "/user.slice/docker-0011.scope/init.scope", false, false},
		{docker + "/bulwarkcp-job-1.service", false, false},
		{"/system.slice/ssh.service", false, false}, // a session over SFTP
		{"", true, false},
	} {
		if got := (Process{Cgroup: c.cgroup}).Needed(c.main); (got != "") != c.needed {
			t.Errorf("%s %v: %q", c.cgroup, c.main, got)
		}
	}
}

func TestLooksMain(t *testing.T) {
	const cgroup = "/bulwarkcpsite.slice/bulwarkcp-site-shop.service"
	root := t.TempDir()
	write := func(name, text string) {
		file := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	all := map[int]Process{}
	for pid, p := range map[int]struct{ parent, started string }{40: {"1", "100"}, 41: {"40", "101"}, 42: {"1", "200"}} { // 42 lost its parent
		dir := filepath.Join("proc", strconv.Itoa(pid))
		write(dir+"/stat", strconv.Itoa(pid)+" (php) S "+p.parent+" 7 7 0 -1 0 1 2 3 4 5 6 7 8 20 0 1 0 "+p.started+" 9\n")
		write(dir+"/status", "Uid:\t9\t9\t9\t9\n")
		write(dir+"/cgroup", "0::"+cgroup+"\n")
		var err error
		if all[pid], err = Read(root, pid); err != nil {
			t.Fatal(err)
		}
	}
	write("sys/fs/cgroup"+cgroup+"/cgroup.procs", "40\n41\n42\n")
	for pid, p := range all {
		if got := LooksMain(root, pid, p); got != (pid == 40) {
			t.Errorf("%d: %v", pid, got)
		}
	}
}
