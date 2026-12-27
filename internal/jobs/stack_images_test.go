package jobs

import (
	"slices"
	"strings"
	"testing"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/store/db"
)

func TestStackImages(t *testing.T) {
	r, agent := newRun(t)
	stack := plainStack(t, r, "web")
	agent.on("stack.images", func(map[string]any) (any, error) {
		return ops.StackImagesOut{Images: []ops.ImageState{{Image: "a:1", State: "newer"}, {Image: "b:1", State: "current"}}}, nil
	})
	if err := checkStackImages(t.Context(), r, StackArgs{StackID: stack.ID}); err != nil {
		t.Fatal(err)
	}
	if got := stackOf(t, r, stack.ID); got.ImagesAt == 0 || !strings.Contains(got.Images, `"newer"`) || r.Result != "Newer: a:1" {
		t.Errorf("%s %q", got.Images, r.Result)
	}
	if err := SetStackState(t.Context(), r.Deps, stack.ID, StackStopped, ""); err != nil {
		t.Fatal(err)
	}
	agent.forget()
	for _, work := range []func() error{
		func() error { return checkStackImages(t.Context(), r, StackArgs{StackID: stack.ID}) },
		func() error { return updateStackImages(t.Context(), r, StackArgs{StackID: stack.ID}) },
	} {
		if err := work(); err == nil || !strings.Contains(err.Error(), "start it first") {
			t.Errorf("a stopped stack: %v", err)
		}
	}
	if len(agent.calls) > 0 {
		t.Error("touched a stopped stack")
	}
}

// updated runs the update of a stack and returns the order of what happened to it.
func updated(t *testing.T, r *Run, agent *opsAgent, stack db.Stack) (order []string, err error) {
	t.Helper()
	agent.forget()
	err = updateStackImages(t.Context(), r, StackArgs{StackID: stack.ID})
	for _, c := range agent.calls {
		if slices.Contains([]string{"stack.backup", "stack.update", "stack.images"}, c.Op) {
			order = append(order, c.Op)
		}
	}
	return order, err
}

func TestStackUpdateBacksUpFirst(t *testing.T) {
	r, agent := newRun(t)
	stack := plainStack(t, r, "web")
	agent.on("stack.update", func(map[string]any) (any, error) { return ops.StackUpdateOut{Changed: []string{"a:1"}}, nil })
	agent.on("stack.backup", func(map[string]any) (any, error) { return ops.StackBackupOut{Snapshot: "abcdef01"}, nil })
	agent.on("stack.backup_list", snapshotsAt("abcdef01"))

	if order, err := updated(t, r, agent, stack); err != nil || !slices.Equal(order, []string{"stack.update", "stack.images"}) {
		t.Errorf("without a plan: %q %v", order, err)
	}
	planStack(t, r, stack)
	execSQL(t, r.Deps, "UPDATE stack_backup_plans SET enabled = 0") // paused
	if order, err := updated(t, r, agent, stack); err != nil || !slices.Equal(order, []string{"stack.backup", "stack.update", "stack.images"}) {
		t.Errorf("with a paused plan: %q %v", order, err)
	}
	if r.Result != "Updated a:1" {
		t.Errorf("result %q", r.Result)
	}
	agent.on("stack.backup", fails("disk full "+stackEnv))
	order, err := updated(t, r, agent, stack)
	if err == nil || strings.Contains(err.Error(), stackEnv) || !slices.Equal(order, []string{"stack.backup"}) {
		t.Errorf("updated without the backup: %q %v", order, err)
	}
	if got := stackOf(t, r, stack.ID); got.State != StackActive || got.LastError != "" {
		t.Errorf("%s %q", got.State, got.LastError)
	}
}

func TestStackUpdateThatWentBack(t *testing.T) {
	r, agent := newRun(t)
	stack := plainStack(t, r, "web")
	agent.on("stack.update", func(map[string]any) (any, error) {
		return ops.StackUpdateOut{Changed: []string{"a:1"}, WentBack: true}, nil
	})
	if _, err := updated(t, r, agent, stack); err == nil {
		t.Error("the job says that the update worked")
	}
	if got := stackOf(t, r, stack.ID); got.State != StackActive || !strings.Contains(got.LastError, "previous ones run again") {
		t.Errorf("%s %q", got.State, got.LastError)
	}
	agent.on("stack.update", fails("pull "+stackEnv))
	if _, err := updated(t, r, agent, stack); err == nil || strings.Contains(err.Error(), stackEnv) || strings.Contains(stackOf(t, r, stack.ID).LastError, stackEnv) {
		t.Errorf("shows a secret: %v", err)
	}
	agent.on("stack.update", nil)
	agent.on("stack.images", fails("registry"))
	if _, err := updated(t, r, agent, stack); err != nil || stackOf(t, r, stack.ID).LastError != "" || r.Result != "The newest images run already" {
		t.Errorf("nothing new: %v %q", err, r.Result)
	}
}
