package api

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"slices"
	"sync"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/languages"
	"bulwarkcp/internal/modules"
	"bulwarkcp/internal/recipes"
	"bulwarkcp/internal/store/db"
)

const (
	maxScriptCalls = 3                // at once, each takes up to 64 MB
	scriptLimit    = 45 * time.Second // with what the console answers in between
)

var errStackNotRunning = &Problem{Status: http.StatusConflict, Code: "not_running", Message: "This needs the console of the app, which only answers while the app runs. Start it first."}

// scriptCalls limits the calls of modules: one for each person at a time, and a few for all.
type scriptCalls struct {
	mu     sync.Mutex
	people map[int64]bool
}

func (c *scriptCalls) enter(user int64) (leave func(), err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.people[user] || len(c.people) >= maxScriptCalls {
		return nil, problem(http.StatusTooManyRequests, "too_many", "A module is still working on another request. Try again in a moment.")
	}
	if c.people == nil {
		c.people = map[int64]bool{}
	}
	c.people[user] = true
	return func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		delete(c.people, user)
	}, nil
}

// modulesFor lists the modules that have a page for an app.
func (s *Server) modulesFor(ctx context.Context, recipe string) (*[]struct {
	Name  string `json:"name"`
	Title string `json:"title"`
}, error) {
	out := []struct {
		Name  string `json:"name"`
		Title string `json:"title"`
	}{}
	if recipe == "" {
		return &out, nil
	}
	rows, err := s.Store.ListModules(ctx)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if header := s.storedHeader(row); slices.Contains(header.Recipes, recipe) {
			out = append(out, struct {
				Name  string `json:"name"`
				Title string `json:"title"`
			}{row.Name, header.Title})
		}
	}
	return &out, nil
}

// storedModuleEnv joins the variables that modules have set. What a newer recipe no longer allows is left out, or nobody could change
// the stack any more.
func storedModuleEnv(recipe recipes.Recipe, stored string) (map[string]string, error) {
	set, err := jobs.StackModules(stored)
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

// moduleCall is one question to a module, with what the answer is about.
type moduleCall struct {
	stack  db.Stack
	recipe recipes.Recipe
	set    map[string]jobs.StackModule // by all modules
	module string
	sha256 string
	header modules.Header
	answer modules.Answer
}

func (s *Server) askModule(ctx context.Context, stackID int64, name string, in apigen.ModuleCall) (c moduleCall, err error) {
	leave, err := s.scripts.enter(who(ctx).User.ID)
	if err != nil {
		return c, err
	}
	defer leave()
	if c.stack, err = s.stack(ctx, s.Store.Queries, stackID); err != nil {
		return c, err
	}
	row, header, err := s.installedModule(ctx, name)
	if err != nil {
		return c, err
	}
	c.module, c.sha256, c.header = row.Name, row.Sha256, header
	known := false
	if c.recipe, known, err = findRecipe(c.stack.Recipe); err != nil {
		return c, err
	}
	if !known || !slices.Contains(header.Recipes, c.stack.Recipe) {
		return c, problem(http.StatusConflict, "module_unfit", "This module isn't made for the app of this stack.")
	}
	if c.set, err = jobs.StackModules(c.stack.Modules); err != nil {
		return c, err
	}
	req := modules.Request{Protocol: modules.Version, Call: modules.CallPage, Script: row.Script, Hosts: header.Hosts, Args: deref(in.Args)}
	if in.Action != nil {
		req.Call, req.Action = modules.CallAction, *in.Action
	}
	if req.Context, err = s.moduleContext(ctx, c, in.Language); err != nil {
		return c, err
	}
	if err := req.Check(); err != nil {
		return c, badInput("args", "%s", sentence(err))
	}
	console, err := jobs.NewModuleConsole(s.Agent, s.Box, c.stack, c.recipe)
	if err != nil {
		return c, err
	}
	limited, cancel := context.WithTimeout(ops.WithActor(ctx, who(ctx).Name()), scriptLimit)
	defer cancel()
	c.answer, _, err = jobs.AskModule(limited, jobs.Scripts(s.Scripts), console, req)
	if err != nil {
		return c, s.moduleProblem(ctx, limited, name, err)
	}
	return c, c.check(ctx, s)
}

func (s *Server) moduleContext(ctx context.Context, c moduleCall, language string) (modules.Context, error) {
	if !languages.Known(language) {
		language = "en"
	}
	return jobs.ModuleContext(ctx, s.Store.Queries, s.Box, c.stack, c.recipe, c.module, language)
}

// moduleProblem: a sentence that the module wrote for people is an answer to what they entered, everything else a fault.
func (s *Server) moduleProblem(ctx, limited context.Context, name string, err error) error {
	var failure *modules.Failure
	switch {
	case errors.As(err, &failure) && failure.Code == "refused":
		return problem(http.StatusUnprocessableEntity, "module_refused", "%s", failure.Message)
	case errors.As(err, &failure) && slices.Contains([]string{"network", "limit"}, failure.Code):
		return problem(http.StatusBadGateway, "module_"+failure.Code, "%s", failure.Message)
	case failure != nil:
		return problem(http.StatusBadGateway, "module_script", "%s", failure.Message)
	case ctx.Err() != nil: // the browser is gone
		return ctx.Err()
	case limited.Err() != nil:
		return problem(http.StatusBadGateway, "module_limit", "The module took too long.")
	}
	s.Log.Warn("ask a module", "module", name, "error", err)
	return problem(http.StatusBadGateway, "module_unavailable", "The program that runs modules doesn't answer. Try again in a moment. If it stays that way, add the module again.")
}

// check refuses a change that sets what the recipe keeps for people, or what belongs to another module.
func (c moduleCall) check(ctx context.Context, s *Server) error {
	change := c.answer.Change
	if change == nil {
		return nil
	}
	err := c.recipe.CheckChange(change.Fields, change.Env)
	if err == nil {
		err = c.recipe.CheckCommands(recipes.ConsoleChange, change.Commands)
	}
	if err != nil {
		return problem(http.StatusBadGateway, "module_script", "The module proposes something that isn't allowed: %s", sentence(err))
	}
	if deref(change.Background) && !c.header.Background {
		return problem(http.StatusBadGateway, "module_script", "The module wants to work in the background, but its header doesn't say so.")
	}
	if len(change.Commands) > 0 && c.stack.State != jobs.StackActive {
		return errStackNotRunning
	}
	for _, other := range slices.Sorted(maps.Keys(c.set)) {
		if other == c.module {
			continue
		}
		for _, name := range slices.Sorted(maps.Keys(change.Env)) {
			if _, taken := c.set[other].Env[name]; !taken {
				continue
			}
			if _, err := s.Store.GetModule(ctx, other); err == nil {
				return problem(http.StatusConflict, "module_conflict", "The module %s has set %s for this stack already. Only one of them can.", other, name)
			} else if !errors.Is(notFoundOr(err), errNotFound) {
				return err
			}
		}
	}
	return nil
}

// changeID covers everything that a change sets, so that nobody confirms one and gets another.
func (c moduleCall) changeID() string {
	return sha256Hex(toJSON(struct {
		Module string            `json:"module"`
		Fields map[string]string `json:"fields,omitempty"`
		Env    map[string]string `json:"env,omitempty"`
		Notes  string            `json:"notes"`

		Commands   []string `json:"commands,omitempty"`
		Background *bool    `json:"background,omitempty"`
	}{c.module, c.answer.Change.Fields, c.answer.Change.Env, c.answer.Change.Notes, c.answer.Change.Commands, c.answer.Change.Background}))
}

func (s *Server) ShowStackModule(ctx context.Context, in apigen.ShowStackModuleRequestObject) (apigen.ShowStackModuleResponseObject, error) {
	c, err := s.askModule(ctx, in.ID, in.Module, *in.Body)
	if err != nil {
		return nil, err
	}
	change := c.answer.Change
	if change == nil {
		return apigen.ShowStackModule200JSONResponse{Blocks: ptr(mapAll(c.answer.Blocks, blockOut))}, nil
	}
	sets, err := s.settingsOf(ctx, c)
	if err != nil {
		return nil, err
	}
	works, err := jobs.StackBackupWorks(ctx, s.Store.Queries, c.stack.ID)
	return apigen.ShowStackModule200JSONResponse{Change: &apigen.ModuleChange{
		ID: c.changeID(), Title: change.Title, Lines: append([]string{}, change.Lines...), Warnings: append([]string{}, change.Warnings...),
		Sets: sets, HasPlan: works, Commands: append([]string{}, change.Commands...), Background: c.switches(), Restarts: change.Sets(),
	}}, err
}

// switches is nil if a change leaves the work of every minute as it is.
func (c moduleCall) switches() *bool {
	on := c.answer.Change.Background
	if on == nil || *on == c.set[c.module].Background {
		return nil
	}
	return on
}

// settingsOf is what a change really sets, whatever the module says about it.
func (s *Server) settingsOf(ctx context.Context, c moduleCall) ([]apigen.ModuleSetting, error) {
	list := []apigen.ModuleSetting{}
	add := func(name, before, after string) {
		if before != after {
			list = append(list, apigen.ModuleSetting{Name: name, Old: before, New: after})
		}
	}
	known, err := s.moduleContext(ctx, c, "en")
	if err != nil {
		return nil, err
	}
	for _, f := range c.recipe.Fields {
		if value, set := c.answer.Change.Fields[f.Name]; set {
			add(f.Label, known.Fields[f.Name], value)
		}
	}
	before := map[string]string{}
	for _, module := range c.set {
		maps.Copy(before, module.Env)
	}
	for _, name := range slices.Sorted(maps.Keys(c.answer.Change.Env)) {
		add(name, before[name], c.answer.Change.Env[name])
	}
	return list, nil
}

// nextOf is the version of the stack with the change. One that sets nothing keeps the rest of the stack as it is, even if a newer recipe
// would write another Compose file by now.
func (s *Server) nextOf(c moduleCall) (db.Stack, []jobs.StackPort, error) {
	change, mine := c.answer.Change, c.set[c.module]
	mine.Notes, mine.Env = change.Notes, maps.Clone(mine.Env)
	if mine.Env == nil {
		mine.Env = map[string]string{}
	}
	if change.Background != nil {
		mine.Background = *change.Background
	}
	set := maps.Clone(c.set)
	for other, theirs := range set { // of modules that are gone, see check
		theirs.Env = maps.Clone(theirs.Env)
		maps.DeleteFunc(theirs.Env, func(name, _ string) bool { _, taken := change.Env[name]; return taken })
		set[other] = theirs
	}
	maps.Copy(mine.Env, change.Env)
	set[c.module] = mine

	base, shown := c.stack, stackOut(c.stack)
	base.Modules = toJSON(set)
	if !change.Sets() {
		return base, jobs.StackPorts(base.Ports), nil
	}
	spec, err := s.buildStack(apigen.StackInput{Name: base.Name, Limits: shown.Limits, Ports: shown.Ports, Fields: &change.Fields}, &base)
	if err != nil {
		return base, nil, err
	}
	if err := spec.check(base.Name); err != nil {
		return base, nil, err
	}
	fields, env, err := s.sealStack(base.Name, spec)
	return spec.stored(base, fields, env), spec.ports, err
}

var errModuleChanged = &Problem{Status: http.StatusConflict, Code: "changed", Message: "The module proposes something else by now, or the stack was changed. Look at the change again."}

func (s *Server) ApplyStackModule(ctx context.Context, in apigen.ApplyStackModuleRequestObject) (apigen.ApplyStackModuleResponseObject, error) {
	note(ctx, "module", in.Module)
	if in.Body.Call.Action == nil {
		return nil, badInput("call", "Only an action of the module can change the stack.")
	}
	c, err := s.askModule(ctx, in.ID, in.Module, in.Body.Call)
	if err != nil {
		return nil, err
	}
	note(ctx, "name", c.stack.Name)
	note(ctx, "version", c.header.Version)
	if c.answer.Change == nil || !equal(c.changeID(), in.Body.Change) {
		return nil, errModuleChanged
	}
	if c.stack.State != jobs.StackActive && c.stack.State != jobs.StackStopped {
		return nil, errStackNotStarted
	}
	sets, err := s.settingsOf(ctx, c)
	if err != nil {
		return nil, err
	}
	for _, set := range sets {
		note(ctx, set.Name, clipText(set.New, 500))
	}
	if change := c.answer.Change; len(change.Commands) > 0 {
		note(ctx, "commands", change.Commands)
	}
	if on := c.switches(); on != nil {
		note(ctx, "background", *on)
	}
	next, ports, err := s.nextOf(c)
	if err != nil {
		return nil, err
	}
	var jobID int64
	err = s.Store.Tx(ctx, func(q *db.Queries) error {
		row, err := s.idleStack(ctx, q, c.stack.ID)
		if err != nil {
			return err
		}
		if toJSON(row) != toJSON(c.stack) {
			return errModuleChanged
		}
		args := jobs.StackModuleArgs{Module: c.module, Sha256: c.sha256, Next: next, Light: true, Commands: c.answer.Change.Commands}
		if c.answer.Change.Sets() {
			args.Light = false
			if args.Backup, err = wantsBackup(ctx, q, c, in.Body.WithoutBackup); err != nil {
				return err
			}
			if err := reservePorts(ctx, q, row.ID, ports); err != nil {
				return err
			}
			note(ctx, "backup", args.Backup)
		}
		jobID, err = s.enqueueIn(ctx, q, jobs.StackModuleSpec(c.header.Title, args))
		return err
	})
	if err != nil {
		return nil, err
	}
	s.announce(ctx, jobID)
	return apigen.ApplyStackModule202JSONResponse{JobID: jobID}, nil
}

// wantsBackup: a plan that works is used even if the person would do without.
func wantsBackup(ctx context.Context, q *db.Queries, c moduleCall, without bool) (bool, error) {
	works, err := jobs.StackBackupWorks(ctx, q, c.stack.ID)
	if err == nil && !works && !without {
		err = errNoStackPlan
	}
	return works, err
}
