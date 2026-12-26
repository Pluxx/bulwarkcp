package api

import (
	"slices"
	"testing"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/store/db"
)

func sshState(port int, pending int64) map[string]any {
	return map[string]any{
		"installed": true, "port": port, "root_login": "keys", "password_login": true, "pending_until": pending, "foreign": false,
		"admins": []map[string]any{{"user": "root", "keys": 2}},
	}
}

func TestSSHSettings(t *testing.T) {
	a, agent := newSystemAPI(t)
	agent.set("ssh.show", sshState(22, 0))
	agent.set("ssh.apply", map[string]any{"until": 99})
	owner, admin := a.as(auth.RoleOwner), a.as(auth.RoleAdmin)
	if got := admin.want(200, "", "GET", "/system/ssh", nil); got["port"] != float64(22) || got["admins"].([]any)[0].(map[string]any)["keys"] != float64(2) {
		t.Errorf("%v", got)
	}
	a.as(auth.RoleDeveloper).want(403, "", "GET", "/system/ssh", nil)
	body := func(port int, root string) map[string]any {
		return map[string]any{"port": port, "root_login": root, "password_login": false}
	}
	admin.want(403, "", "PUT", "/system/ssh", body(22, "keys"))
	owner.want(422, "invalid", "PUT", "/system/ssh", body(0, "keys"))
	owner.want(422, "invalid", "PUT", "/system/ssh", body(65536, "keys"))
	owner.want(422, "invalid", "PUT", "/system/ssh", body(22, "yes\nPermitEmptyPasswords yes"))
	if n := agent.count("ssh.apply"); n != 0 {
		t.Fatalf("the agent was asked %d times", n)
	}
	agent.set("ssh.apply", proto.Errorf("no_admin_key", "Nobody has a key."))
	owner.want(409, "no_admin_key", "PUT", "/system/ssh", body(22, "keys"))
	agent.set("ssh.apply", map[string]any{"until": 99})
	got := owner.want(200, "", "PUT", "/system/ssh", body(22, "keys"))
	if got["until"] != float64(99) || len(got["confirm_token"].(string)) < 16 {
		t.Errorf("%v", got)
	}
	admin.want(403, "", "POST", "/system/ssh/confirm", map[string]any{"confirm_token": got["confirm_token"]})
	owner.want(422, "invalid", "POST", "/system/ssh/confirm", map[string]any{"confirm_token": "x y"})
	owner.want(204, "", "POST", "/system/ssh/confirm", map[string]any{"confirm_token": got["confirm_token"]})
	agent.set("ssh.confirm", proto.Errorf("not_found", "nothing waits"))
	owner.want(409, "reverted", "POST", "/system/ssh/confirm", map[string]any{"confirm_token": got["confirm_token"]})
	agent.set("ssh.confirm", proto.Errorf("not_restored", "not yet"))
	owner.want(409, "not_restored", "POST", "/system/ssh/confirm", map[string]any{"confirm_token": got["confirm_token"]})
	agent.set("ssh.apply", proto.Errorf("port_high", "too high"))
	owner.want(409, "port_high", "PUT", "/system/ssh", body(2222, "keys"))
	agent.set("ssh.confirm", proto.Errorf("denied", "another token"))
	owner.want(409, "replaced", "POST", "/system/ssh/confirm", map[string]any{"confirm_token": got["confirm_token"]})
}

// Rules for the port of SSH limit who reaches it. They must not stay behind when it moves.
func TestFirewallFollowsSSH(t *testing.T) {
	a, agent := newSystemAPI(t)
	agent.set("ssh.show", sshState(22, 0))
	agent.set("ssh.apply", map[string]any{"until": 99})
	owner := a.as(auth.RoleOwner)
	rule := func(port, end int, sources ...string) int64 {
		return int64(owner.want(200, "", "POST", "/firewall/rules", map[string]any{
			"port": port, "port_end": end, "protocol": "tcp", "sources": append([]string{}, sources...), "rate_per_minute": 0, "comment": "", "enabled": true,
		})["id"].(float64))
	}
	limit, other := rule(22, 0, "198.51.100.0/24"), rule(9000, 0)
	body := func(port int) map[string]any {
		return map[string]any{"port": port, "root_login": "keys", "password_login": false}
	}
	token := owner.want(200, "", "PUT", "/system/ssh", body(2222))["confirm_token"]
	agent.set("ssh.show", sshState(2222, time.Now().Unix()+60))
	token2 := owner.want(200, "", "PUT", "/system/ssh", body(2223))["confirm_token"] // replaces the first, which nobody confirmed
	if token == token2 {
		t.Fatal("the token was used twice")
	}
	agent.set("ssh.apply", proto.Errorf("port_taken", "taken"))
	owner.want(409, "port_taken", "PUT", "/system/ssh", body(2224)) // and leaves the waiting one alone
	owner.want(409, "conflict", "POST", "/firewall/apply", nil)
	agent.set("ssh.show", sshState(2223, 0))
	owner.want(204, "", "POST", "/system/ssh/confirm", map[string]any{"confirm_token": token2})
	rows, err := a.Store.ListFirewallRules(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for id, port := range map[int64]int64{limit: 2223, other: 9000} {
		i := slices.IndexFunc(rows, func(r db.ListFirewallRulesRow) bool { return r.FirewallRule.ID == id })
		if i < 0 || rows[i].FirewallRule.Port != port {
			t.Errorf("rule %d: %+v", id, rows)
		}
	}
	if got := jobs.SSHSources(jobs.EnabledRules(rows), []int{2223}); len(got) != 1 {
		t.Errorf("SSH is open to everyone: %v", got)
	}

	// The rules didn't follow, for example because the panel stopped. Confirming again repeats that.
	agent.set("ssh.show", sshState(2223, 0))
	agent.set("ssh.apply", map[string]any{"until": 99})
	owner.want(200, "", "PUT", "/system/ssh", body(2226))
	agent.set("ssh.show", sshState(2226, 0))
	owner.want(204, "", "POST", "/system/ssh/confirm", map[string]any{"confirm_token": token2})
	if rows, err = a.Store.ListFirewallRules(t.Context()); err != nil || len(jobs.SSHSources(jobs.EnabledRules(rows), []int{2226})) != 1 {
		t.Errorf("SSH is open to everyone: %+v %v", rows, err)
	}

	// A range can't move.
	agent.set("ssh.show", sshState(2223, 0))
	owner.want(204, "", "DELETE", "/firewall/rules/"+itoa(int(limit)), nil)
	rule(2200, 2300, "198.51.100.0/24")
	owner.want(200, "", "PUT", "/system/ssh", body(2250))
	owner.want(409, "firewall_rule", "PUT", "/system/ssh", body(3000))
}

func TestSSHCheck(t *testing.T) {
	for name, c := range map[string]struct {
		in   *ops.SSHShowOut
		want apigen.SecurityCheckState
	}{
		"no answer":          {nil, stateUnknown},
		"no server":          {&ops.SSHShowOut{}, stateOK},
		"root by password":   {&ops.SSHShowOut{Installed: true, RootLogin: "yes", PasswordLogin: true}, stateCritical},
		"others by password": {&ops.SSHShowOut{Installed: true, RootLogin: "keys", PasswordLogin: true}, stateWarning},
		"root by key":        {&ops.SSHShowOut{Installed: true, RootLogin: "yes"}, stateOK},
		"unconfirmed":        {&ops.SSHShowOut{Installed: true, RootLogin: "no", PendingUntil: time.Now().Unix() + 60}, stateWarning},
		"not back yet":       {&ops.SSHShowOut{Installed: true, RootLogin: "no", PendingUntil: 5}, stateCritical},
	} {
		if got := sshCheck(c.in); got.State != c.want || got.repair != nil {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

func TestSystemLog(t *testing.T) {
	a, agent := newSystemAPI(t)
	agent.set("journal.read", map[string]any{"lines": []string{"one"}, "truncated": true})
	admin := a.as(auth.RoleAdmin)
	if got := admin.want(200, "", "GET", "/system/logs?source=signin&priority=err&q=.*&lines=5", nil); got["truncated"] != true || len(got["lines"].([]any)) != 1 {
		t.Errorf("%v", got)
	}
	for _, bad := range []string{"source=../x", "source=bulwarkcp-site-shop", "lines=1001", "priority=debug", "since=-1", "q=%00", "lines=x"} {
		if w := admin.do("GET", "/system/logs?"+bad, nil); w.Code != 422 && w.Code != 400 {
			t.Errorf("%s: %d", bad, w.Code)
		}
	}
	a.as(auth.RoleDeveloper).want(403, "", "GET", "/system/logs", nil)
	if n := agent.count("journal.read"); n != 1 {
		t.Errorf("the agent was asked %d times", n)
	}
}

func TestEndProcess(t *testing.T) {
	a, agent := newSystemAPI(t)
	admin := a.as(auth.RoleAdmin)
	body := map[string]any{"pid": 4000000, "started": 5, "force": false}
	admin.want(204, "", "POST", "/system/processes/end", body)
	for agentSays, want := range map[string]string{"not_found": "ended", "denied": "not_endable", "conflict": "not_endable"} {
		agent.set("process.end", proto.Errorf(agentSays, "x"))
		if w := admin.do("POST", "/system/processes/end", body); w.Code != 409 && w.Code != 404 {
			t.Errorf("%s: %d %s, want %s", agentSays, w.Code, w.Body, want)
		}
	}
	for _, bad := range []map[string]any{{"pid": 1, "started": 5, "force": true}, {"pid": 5, "started": 0, "force": true}, {"pid": 4194305, "started": 1, "force": true}} {
		admin.want(422, "invalid", "POST", "/system/processes/end", bad)
	}
	a.as(auth.RoleDeveloper).want(403, "", "POST", "/system/processes/end", body)
}

func TestIsTenant(t *testing.T) {
	const subuid = "c_game:100000000:65536\nann:200000:65536\nc_bad:5:9\n"
	for uid, want := range map[int]bool{0: false, 100_000_000: true, 100_065_535: true, 100_065_536: false, 200_001: false, 999_999_999: false} {
		if isTenant(uid, subuid) != want {
			t.Errorf("%d", uid)
		}
	}
	for _, c := range []struct {
		name, home string
		want       bool
	}{{"s_shop", "/srv/sites/shop", true}, {"c_game", "/srv/stacks/game", true}, {"s_miller", "/home/s_miller", false}, {"root", "/root", false}} {
		if isTenantAccount(c.name, c.home) != c.want {
			t.Errorf("%+v", c)
		}
	}
}
