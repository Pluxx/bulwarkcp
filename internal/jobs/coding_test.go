package jobs

import (
	"encoding/json"
	"errors"
	"testing"

	"bulwarkcp/internal/coding"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/store/db"
)

func newWorkspace(t *testing.T, r *Run, name string) db.CodingWorkspace {
	t.Helper()
	w, err := r.Store.CreateWorkspace(t.Context(), db.CreateWorkspaceParams{Name: name, CreatedAt: 1})
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func TestWorkspaceJobs(t *testing.T) {
	r, agent := newRun(t)
	w := newWorkspace(t, r, "demo")
	state := func() string {
		row, err := r.Store.GetWorkspace(t.Context(), w.ID)
		if err != nil {
			return "gone"
		}
		return row.State + ":" + row.LastError
	}
	if err := changeWorkspace(t.Context(), r, WorkspaceArgs{ID: w.ID}); err != nil || state() != "ready:" {
		t.Fatalf("%v, %s", err, state())
	}
	agent.on("coding.workspace_delete", func(map[string]any) (any, error) { return nil, errors.New("processes stay") })
	if err := changeWorkspace(t.Context(), r, WorkspaceArgs{ID: w.ID, Delete: true}); err == nil || state() == "gone" {
		t.Fatalf("files stay behind that nobody sees any more: %v, %s", err, state())
	}
	agent.on("coding.workspace_delete", func(map[string]any) (any, error) { return struct{}{}, nil })
	if err := changeWorkspace(t.Context(), r, WorkspaceArgs{ID: w.ID, Delete: true}); err != nil || state() != "gone" {
		t.Fatalf("%v, %s", err, state())
	}
}

func TestToolRemovalEndsOnlyItsConsoles(t *testing.T) {
	r, agent := newRun(t)
	w := newWorkspace(t, r, "demo")
	for _, tool := range []string{"codex", coding.Shell} {
		if _, err := r.Store.CreateConsole(t.Context(), db.CreateConsoleParams{WorkspaceID: w.ID, Tool: tool, Folder: "."}); err != nil {
			t.Fatal(err)
		}
	}
	if err := changeCodingTool(t.Context(), r, CodingToolArgs{Tool: "codex", Remove: true}); err != nil {
		t.Fatal(err)
	}
	if ended := agent.inputs("coding.console_stop", "id"); len(ended) != 1 || ended[0] != float64(1) || agent.count("coding.tool_remove") != 1 {
		t.Errorf("ended %v", ended)
	}
}

func TestCodingOffEndsConsoles(t *testing.T) {
	r, agent := newRun(t)
	if err := features.Set(t.Context(), r.Store, codingFeature, true); err != nil {
		t.Fatal(err)
	}
	agent.on("coding.stop_all", func(map[string]any) (any, error) { return nil, errors.New("no") })
	off := FeatureArgs{Name: codingFeature}
	if err := switchFeature(t.Context(), r, off); err == nil || !features.Enabled(t.Context(), r.Store, codingFeature) {
		t.Error("consoles run on, but the feature counts as off")
	}
	agent.on("coding.stop_all", func(map[string]any) (any, error) { return struct{}{}, nil })
	if err := switchFeature(t.Context(), r, off); err != nil || features.Enabled(t.Context(), r.Store, codingFeature) {
		t.Error(err)
	}
}

func TestWorkspaceAfterACutOffJob(t *testing.T) {
	r, _ := newRun(t)
	w := newWorkspace(t, r, "demo")
	enqueued(t, r, WorkspaceSpec(w, true))
	execSQL(t, r.Deps, "UPDATE jobs SET state = 'running'")
	if err := pickUpInterrupted(t.Context(), r.Deps); err != nil {
		t.Fatal(err)
	}
	if row, err := r.Store.GetWorkspace(t.Context(), w.ID); err != nil || row.State != WorkspaceFailed || row.LastError != interruptedText {
		t.Errorf("%+v, %v", row, err)
	}
	for range 2 { // asked for twice
		if err := changeWorkspace(t.Context(), r, WorkspaceArgs{ID: w.ID, Delete: true}); err != nil {
			t.Error(err)
		}
	}
}

func TestCanceledWorkspaceJobLeavesNothingPending(t *testing.T) {
	r, agent := newRun(t)
	w := newWorkspace(t, r, "demo")
	raw, err := json.Marshal(WorkspaceArgs{ID: w.ID, Delete: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := wayBack[workspaceKind](t.Context(), r, raw); err != nil {
		t.Fatal(err)
	}
	if row, err := r.Store.GetWorkspace(t.Context(), w.ID); err != nil || row.State != WorkspaceFailed || agent.count("coding.workspace_delete") != 0 {
		t.Errorf("%+v, %v", row, err)
	}
}
