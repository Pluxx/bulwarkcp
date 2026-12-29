package jobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/modules"
	"bulwarkcp/internal/recipes"
	"bulwarkcp/internal/redact"
	"bulwarkcp/internal/secrets"
	"bulwarkcp/internal/store/db"
)

const (
	moduleRounds    = 2 // how often one call may ask the console
	commandLimit    = 15 * time.Second
	tickCommand     = 5 * time.Second // instead, in a tick
	maxConsoleError = 300             // characters, for the person whose job it is
	maxConsoleLines = 500
	maxConsoleBytes = 64 << 10 // of the answer to one command
)

// ModuleConsole is the console of an app, as far as its recipe opens it for modules. Whatever comes back was written by strangers.
type ModuleConsole struct {
	Agent  *ops.Client
	Stack  db.Stack
	Recipe recipes.Recipe

	scrub func(string) string
	tick  bool // nobody looks at it: a silent app is an error, and soon
}

var errSilent = errors.New("the console of the app does not answer")

func NewModuleConsole(agent *ops.Client, box *secrets.Box, stack db.Stack, recipe recipes.Recipe) (ModuleConsole, error) {
	scrub, err := StackScrubber(box, stack)
	return ModuleConsole{Agent: agent, Stack: stack, Recipe: recipe, scrub: scrub}, err
}

func (c ModuleConsole) send(ctx context.Context, command string) ([]string, error) {
	limit := commandLimit
	if c.tick {
		limit = tickCommand
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	out, err := c.Agent.StackExec(ctx, ops.StackExecIn{
		Name: c.Stack.Name, Service: c.Recipe.Console.Service, Command: c.Recipe.Console.Command, Input: command,
	})
	return c.clean(out.Lines), err
}

func (c ModuleConsole) clean(lines []string) []string {
	out, room := []string{}, maxConsoleBytes
	for _, line := range lines[:min(len(lines), maxConsoleLines)] {
		line = c.scrub(redact.Clean(line)) // in this order: something invisible inside a password would hide it from scrub
		if len(line) > room {
			return append(out, strings.ToValidUTF8(line[:room], ""))
		}
		room -= len(line) + 1
		out = append(out, line)
	}
	return out
}

// Read runs commands that change nothing. A command that failed is part of the answer, one that isn't allowed is a fault of the module.
func (c ModuleConsole) Read(ctx context.Context, commands []string) ([]modules.Console, error) {
	if err := c.Recipe.CheckCommands(recipes.ConsoleRead, commands); err != nil {
		return nil, notAllowed(err)
	}
	out := make([]modules.Console, 0, len(commands))
	for _, command := range commands {
		answer := modules.Console{Command: command, Lines: []string{}}
		if c.Stack.State == StackActive {
			lines, err := c.send(ctx, command)
			switch {
			case ctx.Err() != nil:
				return nil, ctx.Err()
			case err == nil:
				answer.Lines, answer.OK = lines, true
			case c.tick:
				return nil, fmt.Errorf("%w: %s", errSilent, c.short(err))
			}
		}
		out = append(out, answer)
	}
	return out, nil
}

// Send stops at the first command that the app doesn't take. say gets each command with its answer.
func (c ModuleConsole) Send(ctx context.Context, use recipes.ConsoleUse, commands []string, say func(command string, answer []string)) error {
	if err := c.Recipe.CheckCommands(use, commands); err != nil {
		return notAllowed(err)
	}
	for _, command := range commands {
		lines, err := c.send(ctx, command)
		if err != nil {
			return consoleError{command, c.short(err)}
		}
		if say != nil {
			say(command, lines)
		}
	}
	return nil
}

// consoleError has text that the app wrote, so it is for the log and for the person who sent the command.
type consoleError struct{ command, reason string }

func (e consoleError) Error() string {
	return fmt.Sprintf("the console did not take %q: %s", e.command, e.reason)
}
func (consoleError) Is(target error) bool { return target == errSilent }

// short puts an error into one line, without what is secret or invisible.
func (c ModuleConsole) short(err error) string {
	return clip(strings.Join(strings.Fields(c.scrub(redact.Clean(err.Error()))), " "), maxConsoleError)
}

func notAllowed(err error) error {
	return &modules.Failure{Code: "script", Message: "The module wants something that isn't allowed: " + err.Error() + "."}
}

// AskModule makes a call and answers what the module wants to know from the console. The request comes back with all the answers.
func AskModule(ctx context.Context, runner ScriptRunner, console ModuleConsole, req modules.Request) (modules.Answer, modules.Request, error) {
	first := req.Call
	for round := 0; ; round++ {
		answer, err := runner.Ask(ctx, req)
		if err != nil {
			return answer, req, err
		}
		if answer.Change != nil && first != modules.CallAction {
			return modules.Answer{}, req, &modules.Failure{Code: "script", Message: "Only an action can return a change."}
		}
		if answer.Ask == nil {
			return answer, req, nil
		}
		if round == moduleRounds {
			return modules.Answer{}, req, &modules.Failure{Code: "limit", Message: "The module asks the console too often."}
		}
		answers, err := console.Read(ctx, answer.Ask.Commands)
		if err != nil {
			return modules.Answer{}, req, err
		}
		req.Context.Console = append(slices.Clone(req.Context.Console), answers...)
		if answer.Ask.Action != "" {
			req.Call, req.Action, req.Args = modules.CallAction, answer.Ask.Action, answer.Ask.Args
		}
	}
}

// ModuleContext is all that a module learns about a stack. Passwords aren't part of it.
func ModuleContext(ctx context.Context, q *db.Queries, box *secrets.Box, stack db.Stack, recipe recipes.Recipe, module, language string) (modules.Context, error) {
	set, err := StackModules(stack.Modules)
	if err != nil {
		return modules.Context{}, err
	}
	out := modules.Context{
		Language: language, Stack: stack.Name, Recipe: stack.Recipe, Running: stack.State == StackActive, Fields: map[string]string{},
		Notes: set[module].Notes, Background: set[module].Background,
	}
	if out.Background {
		if out.Memo, err = memoOf(ctx, q, stack.ID, module); err != nil {
			return out, err
		}
	}
	values := map[string]string{}
	if err := box.OpenJSON(StackFieldsLabel(stack.Name), stack.FieldsEnc, &values); err != nil {
		return out, err
	}
	for _, f := range recipe.Fields {
		if f.Type == "password" || f.Internal {
			continue
		}
		value, stored := values[f.Name]
		if !stored {
			value = f.Default
		}
		out.Fields[f.Name] = value
	}
	return out, nil
}

// StackModule is what one module has set for a stack, an entry of stacks.modules.
type StackModule struct {
	Notes      string            `json:"notes"`
	Env        map[string]string `json:"env,omitempty"`
	Background bool              `json:"background,omitempty"` // the module is asked once a minute
}

func StackModules(stored string) (map[string]StackModule, error) {
	list := map[string]StackModule{}
	if stored == "" {
		return list, nil
	}
	if err := json.Unmarshal([]byte(stored), &list); err != nil {
		return nil, fmt.Errorf("read what modules have set for the stack: %w", err)
	}
	return list, nil
}

// StoredModuleEnv joins the variables that modules have set. What a newer recipe no longer allows is left out, or nobody could change
// the stack any more.
func StoredModuleEnv(recipe recipes.Recipe, stored string) (map[string]string, error) {
	set, err := StackModules(stored)
	if err != nil {
		return nil, err
	}
	env := map[string]string{}
	for _, module := range slices.Sorted(maps.Keys(set)) {
		for name, value := range set[module].Env {
			if recipe.CheckModuleEnv(map[string]string{name: value}) == nil {
				env[name] = value
			}
		}
	}
	return env, nil
}

func encodeModules(set map[string]StackModule) (string, error) {
	raw, err := json.Marshal(set)
	if err != nil {
		return "", fmt.Errorf("store what modules have set for the stack: %w", err)
	}
	return string(raw), nil
}

// backgroundOf is the column of the stack, so that the worker finds it without reading what modules have set.
func backgroundOf(stored string) int64 {
	set, err := StackModules(stored)
	if err == nil && slices.ContainsFunc(slices.Collect(maps.Values(set)), func(m StackModule) bool { return m.Background }) {
		return 1
	}
	return 0
}

// withoutNewTicks: only a change that somebody has confirmed switches the work of a module on, see allowTicks. Going back, a restore or a
// job that began before the module was removed can't.
func withoutNewTicks(before, after string) (string, error) {
	if backgroundOf(after) == 0 {
		return after, nil
	}
	old, err := StackModules(before)
	if err != nil {
		return "", err
	}
	set, err := StackModules(after)
	if err != nil {
		return "", err
	}
	changed := false
	for name, m := range set {
		if m.Background && !old[name].Background {
			m.Background, changed = false, true
			set[name] = m
		}
	}
	if !changed {
		return after, nil
	}
	return encodeModules(set)
}

// allowTicks is for a confirmed change, right before it is stored. The module must still be the one that proposed it.
func allowTicks(ctx context.Context, r *Run, a StackModuleArgs) error {
	next, err := StackModules(a.Next.Modules)
	if err != nil || !next[a.Module].Background {
		return err
	}
	return r.Store.Tx(ctx, func(q *db.Queries) error {
		row, err := q.GetModule(ctx, a.Module)
		if errors.Is(err, sql.ErrNoRows) || err == nil && row.Sha256 != a.Sha256 {
			r.Printf("The module was changed or removed meanwhile, so it does not work in the background")
			return nil
		}
		if err != nil {
			return err
		}
		stack, err := q.GetStack(ctx, a.StackID)
		if err != nil {
			return err
		}
		set, err := StackModules(stack.Modules)
		if err != nil || set[a.Module].Background {
			return err
		}
		mine := set[a.Module]
		mine.Background = true
		set[a.Module] = mine
		text, err := encodeModules(set)
		if err != nil {
			return err
		}
		return q.SetStackModules(ctx, db.SetStackModulesParams{Modules: text, Background: 1, ID: stack.ID})
	})
}

// A memo is what the tick of a module has noted, such as minutes played today. It isn't part of the stack's version: going back must
// not bring it back, and neither the stack's backups nor the history get a copy.
type memo struct {
	At   int64  `json:"at"` // when it was stored
	Text string `json:"text"`
}

const memoPrefix = "module.memo:"

func memoKey(stackID int64, module string) string {
	return memoPrefix + strconv.FormatInt(stackID, 10) + ":" + module
}

func memoOf(ctx context.Context, q *db.Queries, stackID int64, module string) (string, error) {
	stored, err := q.GetSetting(ctx, memoKey(stackID, module))
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var m memo
	if err := json.Unmarshal([]byte(stored), &m); err != nil {
		return "", fmt.Errorf("read what the module %s has noted: %w", module, err)
	}
	return m.Text, nil
}

func setMemo(ctx context.Context, q *db.Queries, key tickKey, text string, now time.Time) error {
	if text == "" {
		return q.DeleteSetting(ctx, memoKey(key.stack, key.module))
	}
	raw, err := json.Marshal(memo{now.Unix(), text})
	if err != nil {
		return err
	}
	return q.SetSetting(ctx, db.SetSettingParams{Key: memoKey(key.stack, key.module), Value: string(raw)})
}

// forgetMemos deletes what no tick of this stack needs any more.
func forgetMemos(ctx context.Context, q *db.Queries, stack db.Stack) error {
	set, err := StackModules(stack.Modules)
	if err != nil {
		return err
	}
	memos, err := q.ListMemos(ctx)
	if err != nil {
		return err
	}
	for _, m := range memos {
		module, mine := strings.CutPrefix(m.Key, memoKey(stack.ID, ""))
		if !mine || set[module].Background {
			continue
		}
		if err := q.DeleteSetting(ctx, m.Key); err != nil {
			return err
		}
	}
	return nil
}
