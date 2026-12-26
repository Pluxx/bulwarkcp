package api

import (
	"strings"
	"testing"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/features"
)

func TestTimeZone(t *testing.T) {
	a, agent := newSystemAPI(t)
	agent.set("time.show", ops.TimeShowOut{Zone: "Europe/Berlin", Service: "chrony", Synced: true, Now: 5})
	admin := a.as(auth.RoleAdmin)
	if got := admin.want(200, "", "PUT", "/system/time", map[string]any{"zone": "Europe/Berlin", "sync": true}); got["service"] != "chrony" || got["zone"] != "Europe/Berlin" {
		t.Errorf("%v", got)
	}
	for _, zone := range []string{"localtime", "Europe/Atlantis", "../../etc/shadow", "UTC\n"} {
		if got := admin.want(422, "invalid", "PUT", "/system/time", map[string]any{"zone": zone, "sync": false}); got["field"] != "zone" {
			t.Errorf("%q: %v", zone, got)
		}
	}
	admin.want(200, "", "PUT", "/system/time", map[string]any{"zone": "", "sync": true})
	if n := agent.count("time.set"); n != 2 {
		t.Errorf("the agent was asked %d times", n)
	}
	developer := a.as(auth.RoleDeveloper)
	developer.want(200, "", "GET", "/system/time", nil)
	developer.want(403, "", "PUT", "/system/time", map[string]any{"zone": "UTC", "sync": false})
}

func TestSwap(t *testing.T) {
	a, agent := newSystemAPI(t)
	admin := a.as(auth.RoleAdmin)
	put := func(status int, code string, size int) {
		t.Helper()
		admin.want(status, code, "PUT", "/system/swap", map[string]any{"size_mb": size})
	}
	agent.set("swap.show", ops.SwapShowOut{FreeBytes: 3 << 30, FileBytes: 1 << 30})
	put(202, "", 3072)
	put(202, "", 0)
	put(422, "invalid", 3073)
	put(422, "invalid", -1)
	put(422, "invalid", 65537)
	agent.set("swap.show", ops.SwapShowOut{Problem: "filesystem", FreeBytes: 3 << 30})
	put(409, "no_swap", 512)
	if n := queued(t, a, "system.swap"); n != 2 {
		t.Errorf("%d jobs", n)
	}
	a.as(auth.RoleDeveloper).want(403, "", "PUT", "/system/swap", map[string]any{"size_mb": 0})
}

func TestSuggestedSwap(t *testing.T) {
	const gb = int64(1) << 30
	for name, c := range map[string]struct {
		swap   ops.SwapShowOut
		memory int
		want   int
	}{
		"small server":     {ops.SwapShowOut{FreeBytes: 20 * gb}, 960, 2048},
		"4 GB":             {ops.SwapShowOut{FreeBytes: 20 * gb}, 3900, 2048},
		"enough memory":    {ops.SwapShowOut{FreeBytes: 20 * gb}, 7900, 0},
		"has some already": {ops.SwapShowOut{FreeBytes: 20 * gb, OtherBytes: 1}, 960, 0},
		"little room":      {ops.SwapShowOut{FreeBytes: gb + gb/4}, 960, 1024},
		"no room":          {ops.SwapShowOut{FreeBytes: 100}, 960, 0},
		"not possible":     {ops.SwapShowOut{FreeBytes: 20 * gb, Problem: "container"}, 960, 0},
		"memory unknown":   {ops.SwapShowOut{FreeBytes: 20 * gb}, 0, 0},
	} {
		if got := suggestedSwap(c.swap, c.memory); got != c.want {
			t.Errorf("%s: %d", name, got)
		}
	}
}

func TestHoldPackage(t *testing.T) {
	a, agent := newSystemAPI(t)
	admin := a.as(auth.RoleAdmin)
	hold := func(status int, code, name string) {
		t.Helper()
		admin.want(status, code, "PUT", "/system/packages/held", map[string]any{"name": name, "held": true})
	}
	hold(204, "", "nginx")
	if queued(t, a, "system.updates") != 1 {
		t.Error("nobody counts the updates again")
	}
	for _, name := range []string{"", "-y", "nginx=1", "a b", "nginx\n"} {
		hold(422, "invalid", name)
	}
	if n := agent.count("package.hold"); n != 1 {
		t.Errorf("the agent was asked %d times", n)
	}
	agent.set("package.hold", proto.Errorf("denied", "no"))
	hold(409, "own_package", "bulwarkcp")
	agent.set("package.hold", proto.Errorf("not_found", "no"))
	hold(422, "invalid", "nothere")
	agent.set("package.list", ops.PackageListOut{Held: []string{"nginx"}, Packages: []ops.Package{{Name: "nginx", Security: true, Held: true}}})
	if got := admin.want(200, "", "GET", "/system/packages/held", nil)["names"].([]any); len(got) != 1 {
		t.Errorf("%v", got)
	}
	if got := admin.list("/system/packages"); len(got) != 1 || got[0]["held"] != true {
		t.Errorf("%v", got)
	}
}

func TestHeldUpdatesStayVisible(t *testing.T) {
	security, held := ops.Package{Name: "curl", Security: true}, ops.Package{Name: "nginx", Security: true, Held: true}
	for name, c := range map[string]struct {
		packages []ops.Package
		state    string
		names    bool
		fix      bool
	}{
		"nothing": {nil, "ok", false, false}, "waiting": {[]ops.Package{security}, "critical", false, true},
		"held": {[]ops.Package{held}, "warning", true, false}, "both": {[]ops.Package{security, held}, "critical", true, true},
		"held without a hole": {[]ops.Package{{Name: "nginx", Held: true}}, "ok", false, false},
	} {
		got := updatesCheck(&ops.PackageListOut{Packages: c.packages})
		if string(got.State) != c.state || strings.Contains(got.Detail, "nginx") != c.names || (got.repair != nil) != c.fix {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

func TestClockCheck(t *testing.T) {
	for name, c := range map[string]struct {
		clock *ops.TimeShowOut
		state string
		fix   bool
	}{
		"no answer": {nil, "unknown", false}, "nothing": {&ops.TimeShowOut{}, "warning", true}, "a program we don't know": {&ops.TimeShowOut{Synced: true}, "ok", false}, "container": {&ops.TimeShowOut{Service: "host"}, "ok", false},
		"not yet": {&ops.TimeShowOut{Service: "chrony"}, "warning", false}, "fine": {&ops.TimeShowOut{Service: "chrony", Synced: true}, "ok", false},
	} {
		if got := clockCheck(c.clock); string(got.State) != c.state || (got.repair != nil) != c.fix {
			t.Errorf("%s: %+v", name, got)
		}
	}
	a, _ := newSystemAPI(t) // whose agent knows of nothing that sets the clock
	a.as(auth.RoleAdmin).want(202, "", "POST", "/security/clock/fix", nil)
	if queued(t, a, "system.clock") != 1 {
		t.Error("nothing repairs the clock")
	}
}

func TestDiskHealth(t *testing.T) {
	a, agent := newSystemAPI(t)
	admin := a.as(auth.RoleAdmin)
	admin.want(403, "feature_off", "GET", "/system/disk-health", nil)
	admin.want(409, "feature_off", "POST", "/system/components", map[string]any{"component": "smartmontools"})
	if err := features.Set(t.Context(), a.Store, "diskhealth", true); err != nil {
		t.Fatal(err)
	}
	a.exec(`INSERT INTO disk_health VALUES ('sda', '{"name":"sda","model":"X","state":"warning","reasons":["pending"],"hours":7,"wear_percent":-1,"bad_sectors":2}', 9), ('sdb', '{"name":"sdb","state":"unknown","reasons":["unsupported"],"wear_percent":-1}', 9)`)
	got := admin.list("/system/disk-health")
	if len(got) != 2 || got[0]["bad_sectors"] != 2.0 || got[0]["hours"] != 7.0 || got[0]["wear_percent"] != nil || got[0]["temperature"] != nil || got[1]["bad_sectors"] != nil {
		t.Errorf("%v", got)
	}

	test := func(status int, code, name string) {
		t.Helper()
		admin.want(status, code, "POST", "/system/disk-health", map[string]any{"name": name})
	}
	test(204, "", "sda")
	if got := admin.list("/system/disk-health"); got[0]["test"] != "running" || queued(t, a, "disk.check") != 1 {
		t.Errorf("nobody looks for the end of the test: %v", got)
	}
	test(404, "not_found", "sdc")
	test(422, "invalid", "../sda")
	agent.set("disk.test", proto.Errorf("conflict", "the disk sdb can't test itself"))
	test(409, "conflict", "sdb")

	dev := a.as(auth.RoleDeveloper)
	dev.want(403, "", "GET", "/system/disk-health", nil)
	if body := dev.do("GET", "/features", nil).Body.String(); strings.Contains(body, "diskhealth") {
		t.Error("a developer hears of the disks")
	}
	a.as(auth.RoleOwner).want(202, "", "PUT", "/features/diskhealth", map[string]any{"enabled": false})
	if n := a.countRows("SELECT count(*) FROM disk_health"); n != 0 {
		t.Errorf("%d reports stay", n)
	}
}
