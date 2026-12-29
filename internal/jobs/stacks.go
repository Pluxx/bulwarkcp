package jobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/clock"
	"bulwarkcp/internal/events"
	"bulwarkcp/internal/metrics"
	"bulwarkcp/internal/secrets"
	"bulwarkcp/internal/store/db"
)

const (
	StackPending  = "pending"
	StackActive   = "active"
	StackStopped  = "stopped"
	StackFailed   = "failed"
	StackDeleting = "deleting"

	reapplyTimeout = 10 * time.Minute
)

// StackPort is one entry of stacks.ports.
type StackPort struct {
	Port          int      `json:"port"`
	ContainerPort int      `json:"container_port"`
	Protocol      string   `json:"protocol"`
	Open          bool     `json:"open"`
	HTTP          bool     `json:"http"`
	Sources       []string `json:"sources,omitempty"`
	// Releasing ports belong to the version that an update replaces. They stay reserved until it has succeeded.
	Releasing bool `json:"releasing,omitempty"`
}

type StackArgs struct {
	StackID int64 `json:"stack_id"`
	// Previous is the running version that an update goes back to when it fails.
	Previous *db.Stack `json:"previous,omitempty"`
}

type StackControlArgs struct {
	StackID int64  `json:"stack_id"`
	Action  string `json:"action"`
}

// StackLock is the Lock for anything that changes a stack.
func StackLock(id int64) string { return fmt.Sprintf("stack:%d", id) }

// StackEnvLabel and StackFieldsLabel seal stacks.env_enc ([]ops.Env) and stacks.fields_enc (map[string]string).
func StackEnvLabel(name string) string    { return "stacks:" + name + ":env" }
func StackFieldsLabel(name string) string { return "stacks:" + name + ":fields" }

// StackPorts returns the ports in use, without those an update is about to give up.
func StackPorts(stored string) []StackPort {
	var all []StackPort
	_ = json.Unmarshal([]byte(stored), &all)
	ports := []StackPort{}
	for _, p := range all {
		if !p.Releasing {
			ports = append(ports, p)
		}
	}
	return ports
}

func encodePorts(ports []StackPort) (string, error) {
	raw, err := json.Marshal(ports)
	if err != nil {
		return "", fmt.Errorf("store the ports: %w", err)
	}
	return string(raw), nil
}

// StackScrubber hides the stack's secret values in text that comes from its containers or from Docker.
func StackScrubber(box *secrets.Box, stack db.Stack) (func(string) string, error) {
	var env []ops.Env
	if err := box.OpenJSON(StackEnvLabel(stack.Name), stack.EnvEnc, &env); err != nil {
		return nil, err
	}
	values := make([]string, 0, len(env))
	for _, e := range env {
		values = append(values, e.Value)
	}
	return maskValues(values, longSecret), nil // recipes have many short ones that are no secret, such as the name of a game mode
}

// SetStackState stores the state and tells open pages.
func SetStackState(ctx context.Context, d *Deps, id int64, state, lastError string) error {
	if err := d.Store.SetStackState(ctx, db.SetStackStateParams{State: state, LastError: lastError, ID: id}); err != nil {
		return err
	}
	return publishStack(ctx, d, id, state)
}

func publishStack(ctx context.Context, d *Deps, id int64, state string) error {
	return events.Publish(ctx, d.Store, events.Event{Type: "stack", Data: map[string]any{"id": id, "state": state}})
}

// The firewall adds its reload here, from an init function; it runs after the rules of a stack changed.
var afterStackRules []func(ctx context.Context, r *Run) error

func stackRulesChanged(ctx context.Context, r *Run) {
	var failed error
	for _, fn := range afterStackRules {
		failed = errors.Join(failed, fn(ctx, r))
	}
	if err := reportStackRules(context.WithoutCancel(ctx), r, failed); err != nil {
		r.Printf("The alert about the firewall could not be stored: %v", err)
	}
}

// StackRulesAlert is open while the firewall lacks the last change of the stacks' ports.
const StackRulesAlert = "firewall:stacks"

func reportStackRules(ctx context.Context, r *Run, failure error) error {
	if failure == nil { // each update takes over the ports of all stacks
		return ClearAlert(ctx, r.Deps, StackRulesAlert)
	}
	r.Printf("The firewall was not updated: %s", failure)
	return RaiseAlert(ctx, r.Deps, Alert{
		Key: StackRulesAlert, Severity: "warning", Title: "The firewall did not take over the ports of a Docker stack",
		Detail: "Ports may be open that should be closed, or closed that should be open. Look at the rules under Firewall and apply them. This message goes away when the next stack starts or stops without a problem. Reason: " + outsideReason(failure),
	})
}

// stackSession forwards the agent's progress without secrets and returns the matching scrubber.
func stackSession(ctx context.Context, r *Run, stack db.Stack) (context.Context, func(string) string, error) {
	scrub, err := StackScrubber(r.Box, stack)
	if err != nil {
		return ctx, nil, err
	}
	return ops.WithLog(ctx, func(line string) { r.Printf("%s", scrub(line)) }), scrub, nil
}

func applyInput(box *secrets.Box, stack db.Stack, start bool) (ops.StackApplyIn, error) {
	in := ops.StackApplyIn{Name: stack.Name, Compose: stack.Compose, Start: start}
	if err := box.OpenJSON(StackEnvLabel(stack.Name), stack.EnvEnc, &in.Env); err != nil {
		return in, err
	}
	if err := json.Unmarshal([]byte(stack.Limits), &in.Limits); err != nil {
		return in, fmt.Errorf("stored limits: %w", err)
	}
	if stack.Recipe != AppRecipe {
		return in, nil
	}
	var err error
	in.AppVolumes, err = appVolumesOf(stack.Compose)
	return in, err
}

func agentApply(ctx context.Context, r *Run, stack db.Stack, start bool) error {
	in, err := applyInput(r.Box, stack, start)
	if err != nil {
		return err
	}
	_, err = r.Agent.StackApply(ctx, in)
	return err
}

func applyStack(ctx context.Context, r *Run, a StackArgs) error {
	stack, err := r.Store.GetStack(ctx, a.StackID)
	if err != nil {
		return err
	}
	ctx, scrub, err := stackSession(ctx, r, stack)
	if err != nil {
		return err
	}
	state := StackActive
	if a.Previous != nil && a.Previous.State == StackStopped {
		state = StackStopped
	}
	if err := agentApply(ctx, r, stack, state == StackActive); err != nil {
		return stackApplyFailed(ctx, r, a, scrub(err.Error()))
	}
	ports := StackPorts(stack.Ports)
	if err := saveApplied(context.WithoutCancel(ctx), r, stack, ports, state); err != nil {
		return err
	}
	stackRulesChanged(ctx, r)
	return publishStack(ctx, r.Deps, stack.ID, state)
}

// saveApplied gives up the old ports and writes the firewall rules of the new ones.
func saveApplied(ctx context.Context, r *Run, stack db.Stack, ports []StackPort, state string) error {
	var err error
	if stack.Ports, err = encodePorts(ports); err != nil {
		return err
	}
	stack.State, stack.LastError = state, ""
	return r.Store.Tx(ctx, func(q *db.Queries) error {
		if err := StoreStack(ctx, q, r.Box, stack); err != nil {
			return err
		}
		if err := q.DeleteStackRules(ctx, &stack.ID); err != nil {
			return err
		}
		enabled := int64(0)
		if state == StackActive {
			enabled = 1
		}
		for _, p := range ports {
			if !p.Open {
				continue
			}
			sources, err := json.Marshal(append([]string{}, p.Sources...))
			if err != nil {
				return err
			}
			err = q.AddStackRule(ctx, db.AddStackRuleParams{
				StackID: &stack.ID, Port: int64(p.Port), Protocol: p.Protocol, Sources: string(sources), Comment: "Stack " + stack.Name, Enabled: enabled,
			})
			if err != nil {
				return err
			}
		}
		return nil
	})
}

// stackApplyFailed leaves a failed new stack to retry or delete, and brings an updated one back to its previous version.
func stackApplyFailed(ctx context.Context, r *Run, a StackArgs, reason string) error {
	clean := context.WithoutCancel(ctx)
	p := a.Previous
	if p == nil {
		if err := SetStackState(clean, r.Deps, a.StackID, StackFailed, reason); err != nil {
			return err
		}
		return errors.New(reason)
	}
	kept := "The update failed, the previous version is kept: " + reason
	back := *p
	back.LastError = kept
	if err := storeStackAlone(clean, r.Deps, back); err != nil {
		return err
	}
	limited, cancel := context.WithTimeout(clean, reapplyTimeout)
	defer cancel()
	limited, scrub, err := stackSession(limited, r, *p)
	if err != nil {
		return err
	}
	if err := agentApply(limited, r, *p, p.State == StackActive); err != nil {
		kept = "The update failed and the previous version did not start again: " + scrub(err.Error())
		if err := SetStackState(clean, r.Deps, p.ID, StackFailed, kept); err != nil {
			return err
		}
		return errors.New(kept)
	}
	if err := publishStack(clean, r.Deps, p.ID, p.State); err != nil {
		return err
	}
	return errors.New(kept)
}

func controlStack(ctx context.Context, r *Run, a StackControlArgs) error {
	stack, err := r.Store.GetStack(ctx, a.StackID)
	if err != nil {
		return err
	}
	if app, err := r.Store.AppOfStack(ctx, stack.ID); err == nil {
		return controlApp(ctx, r, AppControlArgs{SiteID: app.SiteID, Action: a.Action})
	} else if !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("look for the app of the stack: %w", err)
	}
	ctx, scrub, err := stackSession(ctx, r, stack)
	if err != nil {
		return err
	}
	actions, state := []string{a.Action}, stack.State
	switch a.Action {
	case "start", "restart":
		state = StackActive
	case "stop":
		state = StackStopped
	case "update":
		actions = []string{"pull"}
		if stack.State == StackActive {
			actions = append(actions, "start") // recreates the containers with the new images
		}
	}
	for _, action := range actions {
		if _, err := r.Agent.StackControl(ctx, ops.StackControlIn{Name: stack.Name, Action: action}); err != nil {
			reason := scrub(err.Error())
			if saveErr := SetStackState(context.WithoutCancel(ctx), r.Deps, stack.ID, stack.State, reason); saveErr != nil {
				return saveErr
			}
			return errors.New(reason)
		}
	}
	clean := context.WithoutCancel(ctx)
	if state != stack.State {
		enabled := int64(0)
		if state == StackActive {
			enabled = 1
		}
		if err := r.Store.EnableStackRules(clean, db.EnableStackRulesParams{Enabled: enabled, StackID: &stack.ID}); err != nil {
			return err
		}
		stackRulesChanged(ctx, r)
		if err := forgetResume(clean, r.Store, stack.ID); err != nil {
			return err
		}
	}
	if state == StackActive && a.Action != "update" { // a planned restart from a moment ago is not made up for
		if err := r.Store.SetStackRestartDone(clean, db.SetStackRestartDoneParams{DoneAt: clock.Now().Unix(), StackID: stack.ID}); err != nil {
			return err
		}
	}
	return SetStackState(clean, r.Deps, stack.ID, state, "")
}

func deleteStack(ctx context.Context, r *Run, a StackArgs) error {
	stack, err := r.Store.GetStack(ctx, a.StackID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	ctx, scrub, err := stackSession(ctx, r, stack)
	if err != nil {
		return err
	}
	if _, err := r.Agent.StackDelete(ctx, ops.StackDeleteIn{Name: stack.Name}); err != nil {
		reason := scrub(err.Error())
		if saveErr := SetStackState(context.WithoutCancel(ctx), r.Deps, stack.ID, StackFailed, "Deleting did not finish, delete again: "+reason); saveErr != nil {
			return saveErr
		}
		return errors.New(reason)
	}
	clean := context.WithoutCancel(ctx)
	if err := r.Store.Tx(clean, func(q *db.Queries) error { return removeStack(clean, q, r.Box, stack) }); err != nil { // its firewall rules go with it
		return err
	}
	stackRulesChanged(ctx, r)
	return errors.Join(metrics.Forget(clean, r.Store, "stack."+stack.Name), ForgetStackBackupAlert(clean, r.Deps, stack.ID), publishStack(clean, r.Deps, stack.ID, "deleted"))
}

func init() {
	Handle("stack.apply", applyStack)
	Handle("stack.control", controlStack)
	Handle("stack.delete", deleteStack)
}
