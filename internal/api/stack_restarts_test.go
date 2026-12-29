package api

import (
	"encoding/json"
	"testing"

	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/auth"
)

func TestStackRestartPlan(t *testing.T) {
	a, _, p := factoryStack(t)
	plan := func(change map[string]any) map[string]any {
		body := map[string]any{"enabled": true, "days": []int{1, 5}, "hour": 4, "minute": 30, "warn": true, "message": "Restart in {minutes} min"}
		for k, v := range change {
			body[k] = v
		}
		return body
	}
	viewer := a.as(auth.RoleViewer)
	for _, path := range []string{"/stacks/1/disk", "/stacks/1/cleanup"} {
		viewer.want(403, "forbidden", "POST", path, nil)
	}
	viewer.want(403, "forbidden", "PUT", "/stacks/1/restart-plan", plan(nil))
	p.want(404, "not_found", "PUT", "/stacks/9/restart-plan", plan(nil))
	for _, wrong := range []map[string]any{
		{"days": []int{}}, {"days": []int{7}}, {"hour": 24}, {"minute": 60}, {"message": ""}, {"message": "/stop"}, {"message": "hi\nstop"},
	} {
		p.want(422, "invalid", "PUT", "/stacks/1/restart-plan", plan(wrong))
	}
	p.want(422, "invalid", "PUT", "/stacks/2/restart-plan", plan(nil)) // no console to warn with
	p.want(204, "", "PUT", "/stacks/2/restart-plan", plan(map[string]any{"warn": false, "message": ""}))
	p.want(204, "", "PUT", "/stacks/1/restart-plan", plan(nil))
	var one apigen.Stack
	if err := json.Unmarshal(p.do("GET", "/stacks/1", nil).Body.Bytes(), &one); err != nil {
		t.Fatal(err)
	}
	if got := deref(one.Restart); !got.Enabled || len(got.Days) != 2 || got.Hour != 4 || got.Minute != 30 || !deref(one.CanWarn) {
		t.Errorf("%+v %v", got, one.CanWarn)
	}
	p.want(202, "", "POST", "/stacks/1/disk", nil)
	p.want(202, "", "POST", "/stacks/1/cleanup", nil)
	p.want(409, "busy", "POST", "/stacks/1/cleanup", nil)
}
