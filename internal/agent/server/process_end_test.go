package server

import (
	"os"
	"testing"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/procs"
	"bulwarkcp/internal/render"
)

func TestMayEnd(t *testing.T) {
	all := []tenant{{name: "s_shop", uid: 20000}, {name: "c_game", stack: true, uid: 70000, extra: []render.UIDRange{{First: 100_000_000, Last: 100_065_535}}}}
	for name, c := range map[string]struct {
		uids   []int
		cgroup string
		want   string // code
	}{
		"site":                  {[]int{20000, 20000, 20000, 20000}, "", ""},
		"stack":                 {[]int{70000, 70000, 70000, 70000}, "", ""},
		"container user":        {[]int{100_000_999, 100_000_999, 100_000_999, 100_000_999}, "", ""},
		"last of the range":     {[]int{100_065_535, 100_065_535, 100_065_535, 100_065_535}, "", ""},
		"behind the range":      {[]int{100_065_536, 100_065_536, 100_065_536, 100_065_536}, "", "denied"},
		"root":                  {[]int{0, 0, 0, 0}, "", "denied"},
		"root started by stack": {[]int{70000, 0, 0, 0}, "", "denied"},
		"root as a stack":       {[]int{0, 70000, 0, 70000}, "", "denied"},
		"two tenants":           {[]int{20000, 70000, 70000, 70000}, "", "denied"},
		"a person":              {[]int{1000, 1000, 1000, 1000}, "", "denied"},
		"unknown":               {nil, "", "denied"},
		"work of the agent":     {[]int{20000, 20000, 20000, 20000}, "/system.slice/bulwarkcp-agent.service", "conflict"},
	} {
		if err := mayEnd(procs.Process{UIDs: c.uids, Cgroup: c.cgroup}, false, all); ops.ErrorCode(err) != c.want {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestProcessEndSparesOthers(t *testing.T) {
	self, err := procs.Read("/", os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	a := &Agent{}
	for name, c := range map[string]struct {
		in   ops.ProcessEndIn
		want string
	}{
		"a number given away again": {ops.ProcessEndIn{Pid: os.Getpid(), Started: self.Started + 1}, "not_found"},
		"nobody":                    {ops.ProcessEndIn{Pid: 4194304, Started: 1}, "not_found"},
		"itself":                    {ops.ProcessEndIn{Pid: os.Getpid(), Started: self.Started, Force: true}, "denied"},
	} {
		if _, err := a.ProcessEnd(t.Context(), c.in); ops.ErrorCode(err) != c.want {
			t.Errorf("%s: %v", name, err)
		}
	}
}
