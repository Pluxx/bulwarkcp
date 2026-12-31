package server

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/siteops"
)

func TestWorkspacesAreTenants(t *testing.T) {
	passwd := "a_demo:x:65600:65600::/srv/agents/demo:/usr/sbin/nologin\na_miller:x:1004:1004::/home/a_miller:/bin/bash\ns_shop:x:20000:20000::/srv/sites/shop:/usr/sbin/nologin\n"
	all, err := parseTenants(passwd, "")
	if err != nil || len(all) != 2 || !all[0].workspace || all[0].String() != "the workspace demo" {
		t.Fatalf("%+v, %v", all, err)
	}
	rules := localPorts(portClaims{}, all, nil, 0)
	if !reflect.DeepEqual(rules.Workspaces, []int{65600}) || len(rules.Sites) != 1 {
		t.Errorf("%+v", rules)
	}
	if workspaceNumbers.highestOf(all) != 65600 || siteNumbers.highestOf(all) != 20000 {
		t.Error("the numbers of workspaces and sites are mixed up")
	}
}

func TestConsoleRoom(t *testing.T) {
	const gb = int64(1) << 30
	for name, c := range map[string]struct {
		memory memoryRoom
		awake  int
		want   string
	}{
		"fits":         {memoryRoom{8 * gb, 4 * gb}, 1, ""},
		"small server": {memoryRoom{gb, gb}, 0, "at least 2 GB"},
		"too many":     {memoryRoom{8 * gb, 6 * gb}, 2, "Put one to sleep"},
		"memory short": {memoryRoom{8 * gb, gb}, 0, "only 1024 MB"},
	} {
		_, err := consoleRoom(c.memory, c.awake)
		if (err == nil) != (c.want == "") || err != nil && !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestAwakeConsoles(t *testing.T) {
	slice := t.TempDir()
	for group, stat := range map[string]string{
		"bulwarkcpcoding-my.demo_1.slice/bulwarkcp-coding-7.service": "anon 104857600\nfile 999999999\nkernel 5242880\nshmem 0\n",
		"bulwarkcpcoding-demo.slice/bulwarkcp-terminal-3.service":    "anon 1\n",
		"bulwarkcpcoding-demo.slice/bulwarkcp-coding-x.service":      "anon 1\n",
		"bulwarkcpcoding-other.slice/bulwarkcp-coding-12.service.d/": "",
	} {
		dir := filepath.Join(slice, group)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "memory.stat"), []byte(stat), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got, err := consolesBelow(slice)
	if want := []ops.CodingConsole{{ID: 7, Workspace: "my-demo_1", MemoryMB: 105}}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("%+v, %v", got, err)
	}
	if none, err := consolesBelow(filepath.Join(slice, "missing")); err != nil || none == nil || len(none) != 0 {
		t.Errorf("without the slice: %v, %v", none, err)
	}
}

// The server's sshd reads authorized_keys in the same folder, so the user of the workspace must not be able to make one.
func TestSSHFolderOfAWorkspaceBelongsToRoot(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root")
	}
	w := workspace{dir: t.TempDir(), uid: 65600, gid: 65600}
	if err := errors.Join(os.MkdirAll(w.dir+"/home/.ssh", 0o700), os.Symlink("home/.ssh", w.dir+"/.ssh")); err != nil { // as 0.1.14 left it
		t.Fatal(err)
	}
	for range 2 {
		if err := w.leadToKeys(); err != nil {
			t.Fatal(err)
		}
	}
	st, err := os.Lstat(w.dir + "/.ssh")
	if err != nil || !st.IsDir() || st.Mode().Perm() != 0o750 || st.Sys().(*syscall.Stat_t).Uid != 0 {
		t.Fatalf("%v %v", st, err)
	}
	if to, err := os.Readlink(w.dir + "/.ssh/id_ed25519"); err != nil || to != "../home/.ssh/id_ed25519" {
		t.Errorf("%q %v", to, err)
	}
	if config, err := os.ReadFile(w.dir + "/.ssh/config"); err != nil || !strings.Contains(string(config), w.dir+"/home/.ssh/known_hosts") {
		t.Errorf("%s %v", config, err)
	}
}

// Whoever may only look must not get at sign-ins, keys or running consoles by a filter that a project names.
func TestWorkspaceReading(t *testing.T) {
	props := strings.Join(siteops.WorkspaceReading("demo", consoleLimits(t)), "\n") + "\n"
	for _, want := range []string{"User=a_demo\n", "TemporaryFileSystem=/srv:ro\n", "BindReadOnlyPaths=/srv/agents/demo/work\n", "PrivateNetwork=yes\n", "CapabilityBoundingSet=\n", "AmbientCapabilities=\n", "NoNewPrivileges=yes\n"} {
		if !strings.Contains(props, want) {
			t.Errorf("%s is missing", want)
		}
	}
	for _, not := range []string{"ReadWritePaths=", "BindPaths=", "CAP_"} {
		if strings.Contains(props, not) {
			t.Errorf("%s is there", not)
		}
	}
}

// What a hijacked agent must not get at.
func TestWorkspaceSandbox(t *testing.T) {
	props := strings.Join(siteops.WorkspaceSandbox("demo", consoleLimits(t)), "\n")
	for _, want := range []string{
		"User=a_demo", "TemporaryFileSystem=/srv:ro", "BindPaths=/srv/agents/demo\n", "InaccessiblePaths=-/etc/bulwarkcp", "NoNewPrivileges=yes", "ProtectHome=yes",
		"ProtectSystem=strict", "RestrictNamespaces=yes", "PrivateDevices=yes", "ProtectProc=invisible", "MemoryMax=",
	} {
		if !strings.Contains(props, want) {
			t.Errorf("%s is missing", want)
		}
	}
}

func TestOldAndUnfinishedVersionsGo(t *testing.T) {
	base := t.TempDir()
	for _, name := range []string{"1.0", "1.1", ".new-123"} {
		if err := os.MkdirAll(filepath.Join(base, name, "bin"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	names := func() string {
		entries, err := os.ReadDir(base)
		if err != nil {
			t.Fatal(err)
		}
		var all []string
		for _, e := range entries {
			all = append(all, e.Name())
		}
		return strings.Join(all, " ")
	}
	if err := dropOtherVersions(base, "1.1", &toolInUse{filepath.Join(base, "1.0")}); err != nil || !strings.Contains(names(), "1.0") {
		t.Errorf("a review lost its program: %s %v", names(), err)
	}
	if err := errors.Join(switchTool(base, "1.1"), dropOtherVersions(base, "1.1", nil)); err != nil || names() != ".new-123 1.1 current" {
		t.Errorf("%s %v", names(), err)
	}
	if err := dropUnfinished(base, ".new-"); err != nil || names() != "1.1 current" {
		t.Errorf("%s %v", names(), err)
	}
}
