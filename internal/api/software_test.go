package api

import (
	"testing"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/jobs"
)

func TestProgram(t *testing.T) {
	updates := jobs.Updates{
		Programs: []ops.Package{
			{Name: "nginx", Current: "1.24.0-2ubuntu7.22", Candidate: "1.24.0-2ubuntu7.23", Security: true}, {Name: "docker-ce", Current: "5:29.1.0-1~u", Candidate: "5:29.2.0-1~u"},
			{Name: "mariadb-server", Current: "1:10.11.13-0", Candidate: "1:10.11.14-0"},
		},
		Newest: map[string]string{"node22": "22.21.1", "node24": "24.9.0"},
	}
	now := time.Date(2026, time.December, 24, 0, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		in   ops.Program
		want apigen.Program
	}{
		{ops.Program{ID: "nginx", Package: "nginx", Version: "1.24.0-2ubuntu7.22"}, apigen.Program{ID: "nginx", Name: "nginx", Installed: "1.24.0-2ubuntu7.22", Offered: "1.24.0-2ubuntu7.23", Security: true}},
		{ops.Program{ID: "docker", Package: "docker-ce", Version: "5:29.1.0-1~u"}, apigen.Program{ID: "docker", Name: "Docker", Installed: "29.1.0", Offered: "29.2.0"}},
		// Installed since the last look.
		{ops.Program{ID: "mariadb", Package: "mariadb-server", Version: "1:10.11.14-0"}, apigen.Program{ID: "mariadb", Name: "MariaDB", Installed: "10.11.14"}},
		{ops.Program{ID: "php8.1", Package: "php8.1-fpm", Version: "8.1.34-1"}, apigen.Program{ID: "php8.1", Name: "PHP 8.1", Installed: "8.1.34", EndOfLife: true}},
		{ops.Program{ID: "node22", Version: "22.9.0"}, apigen.Program{ID: "node22", Name: "Node.js 22", Installed: "22.9.0", Offered: "22.21.1"}},
		{ops.Program{ID: "node24", Version: "24.11.0"}, apigen.Program{ID: "node24", Name: "Node.js 24", Installed: "24.11.0"}},
	} {
		if got := program(c.in, updates, now); got != c.want {
			t.Errorf("got %+v, want %+v", got, c.want)
		}
	}
}

func TestSoftwareAndHardware(t *testing.T) {
	a, agent := newSystemAPI(t)
	agent.set("software.versions", ops.SoftwareVersionsOut{Programs: []ops.Program{{ID: "nginx", Package: "nginx", Version: "1.24.0-2"}}})
	agent.set("system.memory", ops.SystemMemoryOut{Slots: 2, Modules: []ops.MemoryModule{{Bytes: 1 << 34, Type: "DDR5", Speed: 4800}}})
	admin, viewer := a.as(auth.RoleAdmin), a.as(auth.RoleViewer)
	if programs := admin.want(200, "", "GET", "/system/software", nil)["programs"].([]any); len(programs) != 2 || programs[1].(map[string]any)["installed"] != "1.24.0" {
		t.Errorf("programs %v", programs)
	}
	viewer.want(403, "forbidden", "GET", "/system/software", nil)
	hardware := viewer.want(200, "", "GET", "/system/hardware", nil)
	if len(hardware["disks"].([]any))+len(hardware["spaces"].([]any)) != 0 {
		t.Errorf("a viewer sees the disks: %v", hardware)
	}
	if networks, _ := hardware["networks"].([]any); len(networks) != 0 {
		t.Errorf("a viewer sees the network: %v", networks)
	}
	if modules := hardware["memory"].(map[string]any)["modules"].([]any); len(modules) != 0 {
		t.Errorf("a viewer sees the memory modules: %v", modules)
	}
	memory := admin.want(200, "", "GET", "/system/hardware", nil)["memory"].(map[string]any)
	if memory["slots"] != 2.0 || memory["modules"].([]any)[0].(map[string]any)["type"] != "DDR5" || memory["total"] == 0.0 {
		t.Errorf("memory %v", memory)
	}
	agent.set("system.memory", ops.SystemMemoryOut{})
	if modules := viewer.want(200, "", "GET", "/system/hardware", nil)["memory"].(map[string]any)["modules"]; modules == nil {
		t.Error("the list of modules must not be null")
	}
}
