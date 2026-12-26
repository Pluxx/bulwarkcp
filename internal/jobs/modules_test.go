package jobs

import (
	"context"
	"errors"
	"slices"
	"testing"

	"bulwarkcp/internal/modules"
)

type fakeScripts struct {
	fail  error
	asked []modules.Request
}

func (f *fakeScripts) Ask(_ context.Context, req modules.Request) (modules.Answer, error) {
	f.asked = append(f.asked, req)
	return modules.Answer{Protocol: modules.Version}, f.fail
}

func scriptOf(version string) string {
	return "# bulwarkcp-module: 1\n# name: mods\n# title: Mods\n# summary: Adds mods\n# version: " + version +
		"\n# author: Somebody\n# recipes: minecraft-java\n# hosts: api.example.com\n"
}

func TestAddAndRemoveModule(t *testing.T) {
	r, agent := newRun(t)
	scripts := &fakeScripts{fail: &modules.Failure{Code: "script", Message: "Line 9: no page."}}
	r.Scripts = scripts
	add := func(version string) error {
		return addModule(t.Context(), r, ModuleAddArgs{Script: scriptOf(version), Sha256: version})
	}
	units := func(want ...any) {
		t.Helper()
		if got := agent.inputs("pack.script_runner", "enabled"); !slices.Equal(got, want) {
			t.Errorf("units: %v, want %v", got, want)
		}
	}
	if err := add("1.0"); err == nil {
		t.Fatal("a broken script was added")
	}
	units(true, false)
	if n, err := r.Store.CountModules(t.Context()); err != nil || n != 0 {
		t.Fatalf("%d modules, %v", n, err)
	}

	scripts.fail = nil
	if err := errors.Join(add("1.0"), add("2.0")); err != nil {
		t.Fatal(err)
	}
	if last := scripts.asked[len(scripts.asked)-1]; last.Call != modules.CallCheck || !slices.Equal(last.Hosts, []string{"api.example.com"}) {
		t.Errorf("asked: %+v", last)
	}
	row, err := r.Store.GetModule(t.Context(), "mods")
	if err != nil || row.Script != scriptOf("2.0") || row.Previous != scriptOf("1.0") {
		t.Fatalf("%+v, %v", row, err)
	}
	scripts.fail = errors.New("no answer")
	if err := add("3.0"); err == nil {
		t.Error("added without a check")
	}
	units(true, false, true, true, true) // the module that is there still needs them

	agent.on("pack.script_runner", fails("busy"))
	if err := removeModule(t.Context(), r, ModuleRemoveArgs{Name: "mods"}); err == nil {
		t.Error("no error")
	}
	if n, _ := r.Store.CountModules(t.Context()); n != 1 {
		t.Error("a removal that failed can't be repeated")
	}
	agent.on("pack.script_runner", func(map[string]any) (any, error) { return struct{}{}, nil })
	if err := removeModule(t.Context(), r, ModuleRemoveArgs{Name: "mods"}); err != nil {
		t.Error(err)
	}
	units(true, false, true, true, true, false, false)
}
