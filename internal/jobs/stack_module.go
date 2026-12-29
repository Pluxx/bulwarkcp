package jobs

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/recipes"
	"bulwarkcp/internal/store/db"
	catalogfiles "bulwarkcp/recipes"
)

type StackModuleArgs struct {
	StackID int64    `json:"stack_id"`
	Module  string   `json:"module"`
	Sha256  string   `json:"sha256"` // of the script that proposed it
	Next    db.Stack `json:"next"`   // the version with the change
	Backup  bool     `json:"backup"`
	// Light changes only what the module has noted, so the containers stay as they are.
	Light    bool     `json:"light,omitempty"`
	Commands []string `json:"commands,omitempty"` // for the console, once the app is ready
}

func StackModuleSpec(title string, a StackModuleArgs) Spec {
	a.StackID = a.Next.ID
	return Spec{
		Kind: stackModule, Title: "Change stack " + a.Next.Name + " with " + title, Lock: StackLock(a.StackID), StackID: &a.StackID, Args: a,
	}
}

func applyModuleChange(ctx context.Context, r *Run, a StackModuleArgs) error {
	stack, err := r.Store.GetStack(ctx, a.StackID)
	if err != nil {
		return err
	}
	if stack.State != StackActive && stack.State != StackStopped {
		return fmt.Errorf("the stack %s is neither running nor stopped", stack.Name)
	}
	if len(a.Commands) > 0 && stack.State != StackActive {
		return fmt.Errorf("nothing was changed, because the stack %s is not running and its console can't be used", stack.Name)
	}
	if a.Light {
		return lightChange(ctx, r, stack, a)
	}
	ctx, c, err := newStackChange(ctx, r, stack, a.Next)
	if err != nil {
		return err
	}
	if a.Backup {
		if c.place, err = OpenStackPlace(ctx, r.Store.Queries, r.Box, stack.ID); errors.Is(err, sql.ErrNoRows) {
			err = errNoStackPlan
		}
		if err == nil {
			err = c.secure(ctx, beforeModule)
		}
		if err != nil {
			return c.untouched(ctx, "nothing was changed, because the backup failed: %v", why(ctx, err))
		}
	}
	return c.apply(ctx, a)
}

// lightChange stores the notes last: they describe what the commands have done.
func lightChange(ctx context.Context, r *Run, stack db.Stack, a StackModuleArgs) error {
	if err := r.sendCommands(ctx, stack, a.Commands); err != nil {
		return err
	}
	stack.Modules = a.Next.Modules
	clean := context.WithoutCancel(ctx)
	if err := allowTicks(clean, r, a); err != nil {
		return err
	}
	if err := storeStackAlone(clean, r.Deps, stack); err != nil {
		return err
	}
	return publishStack(clean, r.Deps, stack.ID, stack.State)
}

const maxShownAnswer = 500 // characters, with the finished job

// sendCommands checks the commands once more, against the recipe of this version of the panel.
func (r *Run) sendCommands(ctx context.Context, stack db.Stack, commands []string) error {
	if len(commands) == 0 {
		return nil
	}
	recipe, _, err := recipes.Find(catalogfiles.Files, stack.Recipe)
	if err != nil {
		return err
	}
	console, err := NewModuleConsole(r.Agent, r.Box, stack, recipe)
	if err != nil {
		return err
	}
	answers := []string{}
	err = console.Send(ctx, recipes.ConsoleChange, commands, func(command string, answer []string) {
		r.Printf("> %s", command)
		for _, line := range answer {
			if line = strings.TrimSpace(strings.TrimPrefix(line, ">")); line != "" { // the prompt of the console
				r.Printf("%s", line)
				answers = append(answers, line)
			}
		}
	})
	r.addResult(strings.Join(answers, " "))
	return err
}

func (r *Run) addResult(text string) {
	if letters := []rune(text); len(letters) > maxShownAnswer {
		text = string(letters[:maxShownAnswer]) + "…"
	}
	r.Result = strings.TrimSpace(r.Result + " " + text)
}

func (c *stackChange) apply(ctx context.Context, a StackModuleArgs) error {
	return c.replace(ctx, "The change failed", &a)
}

// replace starts the next version and goes back if it doesn't get ready. a is nil without a module.
func (c *stackChange) replace(ctx context.Context, failed string, a *StackModuleArgs) error {
	if err := c.begin(ctx); err != nil {
		return c.untouched(ctx, "nothing was changed: %v", err)
	}
	c.Printf("Applying the new version")
	if err := agentApply(ctx, c.Run, c.next, c.ran()); err != nil {
		return c.goBack(ctx, failed, err, c.safety != "")
	}
	if c.ran() {
		c.Printf("Waiting until the app is ready")
		if err := waitHealthy(ctx, c.Run, c.before.Name); err != nil {
			c.showLogs(ctx)
			return c.goBack(ctx, failed, err, c.safety != "")
		}
	}
	if a == nil {
		return c.finish(ctx)
	}
	failure := c.sendCommands(ctx, c.next, a.Commands)
	if err := errors.Join(allowTicks(context.WithoutCancel(ctx), c.Run, *a), c.finish(ctx)); err != nil || failure == nil {
		return errors.Join(err, failure)
	}
	return fmt.Errorf("the settings were changed and the app runs with them, but %w", failure)
}

const failureLines = 30

// showLogs keeps the last lines of the containers, which going back replaces.
func (c *stackChange) showLogs(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	out, err := c.Agent.StackLogs(ctx, ops.StackLogsIn{Name: c.before.Name, Lines: failureLines})
	if err != nil {
		c.Printf("The log of the containers can't be read: %v", c.scrub(err.Error()))
		return
	}
	for _, line := range out.Lines {
		c.Printf("%s", c.scrub(line))
	}
}

// Variables for the tests.
var (
	healthPause = 5 * time.Second
	healthLimit = 10 * time.Minute
)

const (
	healthyLooks = 3 // in a row, because a container without a health check also looks fine shortly before it ends
	maxRestarts  = 3
	maxBlind     = 5 // looks in a row that fail
)

// waitHealthy asks for the state of the containers until all of them are ready, or one of them clearly won't be.
func waitHealthy(ctx context.Context, r *Run, name string) error {
	health := stackHealth{restarts: map[string]int{}, since: map[string]time.Time{}}
	deadline := time.Now().Add(healthLimit)
	good, blind, waiting := 0, 0, ""
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(healthPause):
		}
		out, err := r.Agent.StackStatus(ctx, ops.StackStatusIn{Name: name})
		if err != nil {
			if blind++; blind == maxBlind {
				return fmt.Errorf("the state of the containers can't be read: %w", err)
			}
			good = 0
			continue
		}
		blind = 0
		if waiting, err = health.look(out.Containers, time.Now()); err != nil {
			return err
		}
		if good++; waiting != "" {
			good = 0
		}
		if good == healthyLooks {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the app was not ready after %d minutes: %s", int(healthLimit/time.Minute), waiting)
		}
	}
}

type stackHealth struct {
	restarts map[string]int
	since    map[string]time.Time // when a container was first seen running
}

// look returns what is still missing, or an error if the wait is pointless.
func (h *stackHealth) look(list []ops.Container, now time.Time) (waiting string, err error) {
	running := 0
	for _, c := range list {
		switch {
		case strings.Contains(c.Status, "(unhealthy)"):
			return "", fmt.Errorf("the container %s is unhealthy", c.Name)
		case c.State == "dead":
			return "", fmt.Errorf("the container %s is dead", c.Name)
		case c.State == "running":
			running++
			if h.restarted(c, now) {
				waiting = c.Name + " has restarted"
			} else if strings.Contains(c.Status, "(health: starting)") {
				waiting = c.Name + " is starting"
			}
		case c.State == "exited" && strings.HasPrefix(c.Status, "Exited (0)"): // a step of the setup that is done
		case c.State == "restarting" || c.State == "exited":
			h.restarts[c.Name]++
			delete(h.since, c.Name)
			waiting = c.Name + " has stopped"
		default:
			waiting = c.Name + " is " + c.State
		}
		if h.restarts[c.Name] >= maxRestarts {
			return "", fmt.Errorf("the container %s stops again and again", c.Name)
		}
	}
	if running == 0 && waiting == "" {
		waiting = "no container is running"
	}
	return waiting, nil
}

// restarted notices a restart between two looks: the container runs for a shorter time than it is known.
func (h *stackHealth) restarted(c ops.Container, now time.Time) bool {
	since, known := h.since[c.Name]
	up, exact := upTime(c.Status)
	if !known {
		h.since[c.Name] = now
		return false
	}
	if !exact || now.Sub(since) <= up+healthPause {
		return false
	}
	h.since[c.Name] = now.Add(-up)
	h.restarts[c.Name]++
	return true
}

// upTime reads "Up 4 seconds". After a minute Docker no longer says it exactly.
func upTime(status string) (time.Duration, bool) {
	words := strings.Fields(status)
	if len(words) < 3 || words[0] != "Up" {
		return 0, false
	}
	if slices.Equal(words[1:min(4, len(words))], []string{"Less", "than", "a"}) {
		return 0, true
	}
	n, err := strconv.Atoi(words[1])
	if err != nil || !strings.HasPrefix(words[2], "second") {
		return 0, false
	}
	return time.Duration(n) * time.Second, true
}

func init() { Handle(stackModule, applyModuleChange) }
