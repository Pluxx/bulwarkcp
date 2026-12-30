package api

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/recipes"
	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
	catalogfiles "bulwarkcp/recipes"
)

const (
	minStackMemory   = 256 // the stack's Docker daemon runs inside the limit
	defaultLogLines  = 200
	maxLogLines      = 2000
	maxConsoleLength = 1000
	maxExecArgs      = 32
	maxEnv           = 200
	statusTimeout    = 15 * time.Second
)

// catalog is read once, on first use.
var catalog = sync.OnceValues(func() ([]recipes.Recipe, error) { return recipes.Load(catalogfiles.Files) })

var (
	errStackBusy       = &Problem{Status: http.StatusConflict, Code: "busy", Message: "A task is still running for this stack. Wait for it to finish."}
	errFeatureChanging = &Problem{Status: http.StatusConflict, Code: "busy", Message: "A feature is being switched on or off. Try again when that is done."}
	errStackNotStarted = &Problem{Status: http.StatusConflict, Code: "not_started", Message: "This stack was never set up. Start it first."}
)

func findRecipe(id string) (recipes.Recipe, bool, error) {
	list, err := catalog()
	if err != nil {
		return recipes.Recipe{}, false, err
	}
	i := slices.IndexFunc(list, func(r recipes.Recipe) bool { return r.ID == id })
	if i < 0 {
		return recipes.Recipe{}, false, nil
	}
	return list[i], true, nil
}

func (s *Server) CheckCompose(_ context.Context, in apigen.CheckComposeRequestObject) (apigen.CheckComposeResponseObject, error) {
	return apigen.CheckCompose200JSONResponse{Findings: mapAll(validate.LintCompose(in.Body.Compose), func(f validate.Finding) apigen.ComposeFinding {
		return apigen.ComposeFinding{Rule: f.Rule, Message: f.Message, Service: f.Service, Blocking: f.Blocking}
	})}, nil
}

func (s *Server) ListRecipes(context.Context, apigen.ListRecipesRequestObject) (apigen.ListRecipesResponseObject, error) {
	list, err := catalog()
	return apigen.ListRecipes200JSONResponse(mapAll(list, recipeOut)), err
}

func recipeOut(r recipes.Recipe) apigen.Recipe {
	fields := []apigen.RecipeField{}
	for _, f := range r.Fields {
		if f.Internal {
			continue
		}
		field := apigen.RecipeField{Name: f.Name, Label: f.Label, Type: apigen.RecipeFieldType(f.Type), Default: f.Default, Min: f.Min, Max: f.Max, Required: new(f.Required), Help: some(f.Help)}
		if len(f.Options) > 0 {
			field.Options = new(f.Options)
		}
		if len(f.OptionLabels) > 0 {
			field.OptionLabels = new(f.OptionLabels)
		}
		fields = append(fields, field)
	}
	var configs *[]apigen.RecipeConfig
	if len(r.Configs) > 0 {
		configs = new(mapAll(r.Configs, func(c recipes.Config) apigen.RecipeConfig {
			return apigen.RecipeConfig{Path: c.Path, Help: some(c.Help)}
		}))
	}
	var savegame *apigen.RecipeSavegame
	if r.Savegame != nil {
		savegame = &apigen.RecipeSavegame{Extensions: r.Savegame.Extensions, Help: r.Savegame.Help}
	}
	return apigen.Recipe{
		Savegame: savegame, Configs: configs, ID: r.ID, Name: r.Name, MinMemoryMb: r.Resources.MinMemoryMB, Category: apigen.RecipeCategory(r.Category), Description: r.Description, Docs: r.Docs, Fields: fields,
		Console: r.Console != nil, Notes: append([]string{}, r.Notes...), FirstLogin: apigen.RecipeFirstLogin(r.FirstLogin),
		Limits: apigen.Limits{MemoryMb: r.Resources.MemoryMB, CPUPercent: r.Resources.CPUPercent, Tasks: r.Resources.Tasks},
		Ports: mapAll(r.Ports, func(p recipes.Port) apigen.StackPort {
			return apigen.StackPort{Port: p.Host, ContainerPort: p.Container, Protocol: apigen.StackPortProtocol(p.Protocol), HTTP: p.HTTP, Open: !p.HTTP, Label: new(p.Label)}
		}),
	}
}

func stackOut(row db.Stack) apigen.Stack {
	limits := fromJSON[ops.Limits](row.Limits)
	return apigen.Stack{
		ID: row.ID, Name: row.Name, Recipe: row.Recipe, State: row.State, LastError: row.LastError, CreatedAt: row.CreatedAt, NewerImages: newerImages(row),
		AutoUpdate: &apigen.StackAutoUpdate{Enabled: row.AutoUpdate == 1, Hour: int(row.AutoUpdateHour)},
		Limits:     apigen.Limits{MemoryMb: limits.MemoryMB, CPUPercent: limits.CPUPercent, Tasks: limits.Tasks},
		Ports: mapAll(jobs.StackPorts(row.Ports), func(p jobs.StackPort) apigen.StackPort {
			out := apigen.StackPort{Port: p.Port, ContainerPort: p.ContainerPort, Protocol: apigen.StackPortProtocol(p.Protocol), Open: p.Open, HTTP: p.HTTP}
			if len(p.Sources) > 0 {
				out.Sources = new(p.Sources)
			}
			return out
		}),
	}
}

// appUpdate is nil for a stack that has the newest version of its app, or none. A recipe that can't be read is no reason to hide the stack.
func (s *Server) appUpdate(row db.Stack) *apigen.StackAppUpdate {
	recipe, known, err := findRecipe(row.Recipe)
	if err != nil || !known {
		return nil
	}
	update, err := recipe.Update(row.Compose)
	if err != nil {
		s.Log.Warn("compare with the catalog", "stack", row.Name, "error", err)
	}
	if update == nil {
		return nil
	}
	return &apigen.StackAppUpdate{Image: update.Image, From: update.From, To: update.To, Small: update.Small, Failed: update.Images == row.FailedUpdate}
}

func (s *Server) stackWithUpdate(row db.Stack) apigen.Stack {
	out := stackOut(row)
	out.AppUpdate = s.appUpdate(row)
	return out
}

func (s *Server) ListStacks(ctx context.Context, _ apigen.ListStacksRequestObject) (apigen.ListStacksResponseObject, error) {
	rows, err := s.Store.ListStacks(ctx)
	if err != nil {
		return nil, err
	}
	out := mapAll(rows, s.stackWithUpdate)
	marked, err := s.stackMarks(ctx)
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Tags, out[i].Favourite = marked.of(out[i].ID)
	}
	return apigen.ListStacks200JSONResponse(out), s.addStored(ctx, out)
}

func (s *Server) stack(ctx context.Context, q *db.Queries, id int64) (db.Stack, error) {
	row, err := q.GetStack(ctx, id)
	return row, notFoundOr(err)
}

// stackEnv opens the stored variables of a stack.
func (s *Server) stackEnv(row db.Stack) (env []ops.Env, err error) {
	return env, s.Box.OpenJSON(jobs.StackEnvLabel(row.Name), row.EnvEnc, &env)
}

// userEnv drops the variables that the recipe itself fills in.
func userEnv(env []ops.Env, recipe recipes.Recipe) []ops.Env {
	return slices.DeleteFunc(env, func(e ops.Env) bool { _, own := recipe.Env[e.Name]; return own })
}

func (s *Server) GetStack(ctx context.Context, in apigen.GetStackRequestObject) (apigen.GetStackResponseObject, error) {
	row, err := s.stack(ctx, s.Store.Queries, in.ID)
	if err != nil {
		return nil, err
	}
	recipe, known, err := findRecipe(row.Recipe)
	if err != nil {
		return nil, err
	}
	out := s.stackWithUpdate(row)
	if err := s.addOwn(ctx, &out); err != nil {
		return nil, err
	}
	out.Console = new(row.Recipe == "" || known && recipe.Console != nil)
	out.CanWarn = new(known && recipe.Console.CanAnnounce())
	out.Volumes = new(composeVolumes(row.Compose))
	if out.Modules, err = s.modulesFor(ctx, row.Recipe); err != nil {
		return nil, err
	}
	// A hand-written Compose file may hold passwords, so only those who may change the stack see it. That of an app has its commands.
	if who(ctx).Role().Has(auth.RoleAdmin) && (row.Recipe != jobs.AppRecipe || unrestricted(ctx)) {
		env, err := s.stackEnv(row)
		if err != nil {
			return nil, err
		}
		out.Compose = new(row.Compose)
		out.Env = new(mapAll(userEnv(env, recipe), func(e ops.Env) apigen.EnvVar { return apigen.EnvVar{Name: e.Name} }))
		if known {
			fields, err := s.stackFields(row, recipe)
			if err != nil {
				return nil, err
			}
			out.Fields = &fields
		}
	}
	if row.State != jobs.StackPending && row.State != jobs.StackDeleting {
		limited, cancel := context.WithTimeout(ctx, statusTimeout)
		defer cancel()
		if info, err := s.Agent.SystemInfo(limited, ops.SystemInfoIn{}); err != nil {
			s.Log.Warn("system info", "error", err)
		} else {
			out.RestartNeeded = new(slices.Contains(info.StacksToRestart, row.Name))
		}
		if shown, err := s.Agent.FirewallShow(limited, ops.FirewallShowIn{}); err != nil {
			s.Log.Warn("firewall state", "error", err)
		} else {
			out.FirewallActive = new(shown.Ruleset != "")
		}
		// The stored facts are still worth showing when the server can't tell the state of the containers.
		if status, err := s.Agent.StackStatus(limited, ops.StackStatusIn{Name: row.Name}); err != nil {
			s.Log.Warn("stack status", "stack", row.Name, "error", err)
		} else {
			out.Memory = new(status.Memory)
			out.Containers = new(mapAll(status.Containers, func(c ops.Container) apigen.Container {
				return apigen.Container{ID: c.ID, Name: c.Name, Image: c.Image, State: c.State, Status: c.Status}
			}))
		}
	}
	return apigen.GetStack200JSONResponse(out), nil
}

// stackFields returns the stored answers of the recipe's form. A secret only says that it is set.
func (s *Server) stackFields(row db.Stack, recipe recipes.Recipe) ([]apigen.StackField, error) {
	values := map[string]string{}
	if err := s.Box.OpenJSON(jobs.StackFieldsLabel(row.Name), row.FieldsEnc, &values); err != nil {
		return nil, err
	}
	out := []apigen.StackField{}
	for _, f := range recipe.Fields {
		v, stored := values[f.Name]
		if f.Internal || !stored {
			continue
		}
		field := apigen.StackField{Name: f.Name, Set: v != ""}
		if f.Type != "password" {
			field.Value = new(v)
		}
		out = append(out, field)
	}
	return out, nil
}

// stackSpec is the version of a stack that a request asks for.
type stackSpec struct {
	recipe, compose string
	kept            []string          // stored variables that stay, although the request doesn't show that it knows their values
	steered         bool              // a variable changes that decides what the Compose file does
	values          map[string]string // the recipe's form, secrets included
	env             []ops.Env
	limits          ops.Limits
	ports           []jobs.StackPort
	modules         string // what modules have set, see jobs.StackModules
}

// stored is the row of the stack with this version. fields and env come from sealStack.
func (spec stackSpec) stored(row db.Stack, fields, env []byte) db.Stack {
	row.Recipe, row.Compose, row.FieldsEnc, row.EnvEnc = spec.recipe, spec.compose, fields, env
	row.Limits, row.Ports, row.Modules = toJSON(spec.limits), toJSON(spec.ports), spec.modules
	return row
}

// asksForPerson: a Compose file can print every variable it gets, so a new text of one's own is a way to read the stored
// values, just like asking for them. So is a variable that stands for a part of the text.
func (spec stackSpec) asksForPerson(old db.Stack) bool {
	return spec.recipe == "" && (old.Recipe != "" || len(spec.kept) > 0 && (spec.compose != old.Compose || spec.steered))
}

// runsOther reports whether another Compose file of one's own would run: with any image, and with the volumes of the stack.
func (spec stackSpec) runsOther(old db.Stack) bool {
	return spec.recipe == "" && (old.Recipe != "" || spec.compose != old.Compose || spec.steered)
}

// steersCompose reports whether a variable differs that the text names, or that it hands on with all others.
func steersCompose(compose string, env, old []ops.Env) bool {
	passesAll := strings.Contains(compose, "env_file")
	changed := func(list, other []ops.Env) bool {
		return slices.ContainsFunc(list, func(e ops.Env) bool {
			return !slices.Contains(other, e) && (passesAll || e.Name == "COMPOSE_PROFILES" || strings.Contains(compose, e.Name))
		})
	}
	return changed(env, old) || changed(old, env)
}

func keptVariables(env, old []ops.Env, in *[]apigen.EnvInput) []string {
	kept := []string{}
	for _, e := range env {
		supplied := slices.ContainsFunc(deref(in), func(set apigen.EnvInput) bool { return set.Name == e.Name && set.Value != "" })
		if e.Value != "" && !supplied && slices.Contains(old, e) {
			kept = append(kept, e.Name)
		}
	}
	return kept
}

// buildStack turns the input into a checked version. old is nil for a new stack.
func (s *Server) buildStack(in apigen.StackInput, old *db.Stack) (spec stackSpec, err error) {
	spec.modules = "{}" // a hand-written Compose file is on its own
	spec.limits = ops.Limits{MemoryMB: in.Limits.MemoryMb, CPUPercent: in.Limits.CPUPercent, Tasks: in.Limits.Tasks}
	if spec.limits.MemoryMB < minStackMemory {
		return spec, badInput("limits", "A stack needs at least %d MB of memory.", minStackMemory)
	}
	spec.recipe = deref(in.Recipe)
	var oldEnv []ops.Env
	oldValues := map[string]string{}
	if old != nil {
		if oldEnv, err = s.stackEnv(*old); err != nil {
			return spec, err
		}
		if err := s.Box.OpenJSON(jobs.StackFieldsLabel(old.Name), old.FieldsEnc, &oldValues); err != nil {
			return spec, err
		}
		if spec.recipe != "" && spec.recipe != old.Recipe {
			return spec, badInput("recipe", "The app of a stack can't be changed. Create a new stack instead.")
		}
		// A Compose file without a recipe name turns the stack into a hand-written one.
		if spec.recipe == "" && deref(in.Compose) == "" {
			spec.recipe = old.Recipe
		}
	}
	if spec.recipe != "" {
		if old != nil {
			spec.modules = old.Modules
		}
		return spec, s.buildRecipe(&spec, in, oldEnv, oldValues)
	}

	spec.compose = deref(in.Compose)
	if spec.compose == "" && old != nil {
		spec.compose = old.Compose
	}
	if spec.compose == "" {
		return spec, badInput("compose", "Choose an app or enter a Compose file.")
	}
	if utf8.RuneCountInString(spec.compose) > 200000 {
		return spec, badInput("compose", "The Compose file is too large.")
	}
	if err := validate.ComposeFile(spec.compose); err != nil {
		return spec, badInput("compose", "%s", sentence(err))
	}
	if spec.env, err = mergeEnv(in.Env, oldEnv); err != nil {
		return spec, err
	}
	if old != nil && old.Recipe != "" {
		if err := keepRecipeEnv(&spec, old.Recipe, oldEnv); err != nil {
			return spec, err
		}
	}
	spec.kept, spec.steered = keptVariables(spec.env, oldEnv, in.Env), steersCompose(spec.compose, spec.env, oldEnv)
	spec.ports, err = composePorts(spec.compose, in.Ports)
	return spec, err
}

func (s *Server) buildRecipe(spec *stackSpec, in apigen.StackInput, oldEnv []ops.Env, oldValues map[string]string) error {
	recipe, known, err := findRecipe(spec.recipe)
	if err != nil {
		return err
	}
	if !known {
		return badInput("recipe", "This app is not in the catalog. Choose one from the list, or edit the Compose file.")
	}
	// Stored values and passwords stay unless the form brings new ones.
	values := map[string]string{}
	for _, f := range recipe.Fields {
		if v, ok := oldValues[f.Name]; ok {
			values[f.Name] = v
		}
	}
	for name, v := range deref(in.Fields) {
		i := slices.IndexFunc(recipe.Fields, func(f recipes.Field) bool { return f.Name == name })
		if i >= 0 && recipe.Fields[i].Type == "password" && v == "" {
			continue
		}
		values[name] = v
	}
	hostPorts, err := recipeHostPorts(recipe, in.Ports)
	if err != nil {
		return err
	}
	moduleEnv, err := jobs.StoredModuleEnv(recipe, spec.modules)
	if err != nil {
		return err
	}
	project, err := recipe.Render(recipes.Input{Values: values, Ports: hostPorts, MemoryMB: spec.limits.MemoryMB, ModuleEnv: moduleEnv})
	if err != nil {
		return badInput("fields", "%s", sentence(err))
	}
	spec.compose, spec.values = project.Compose, project.Values
	extra, err := mergeEnv(in.Env, userEnv(oldEnv, recipe))
	if err != nil {
		return err
	}
	for _, e := range extra {
		if _, own := recipe.Env[e.Name]; own {
			return badInput("env", "%s is set by the app's form.", e.Name)
		}
	}
	for _, e := range project.Env {
		spec.env = append(spec.env, ops.Env{Name: e.Name, Value: e.Value})
	}
	spec.env = append(spec.env, extra...)
	spec.ports, err = recipePorts(recipe, project.Ports, in.Ports)
	return err
}

// keepRecipeEnv carries the recipe's variables into the hand-written Compose file that replaces it: the form never
// listed them, so leaving them out of its list doesn't mean they should go.
func keepRecipeEnv(spec *stackSpec, id string, old []ops.Env) error {
	recipe, _, err := findRecipe(id)
	if err != nil {
		return err
	}
	for _, e := range old {
		_, own := recipe.Env[e.Name]
		if own && !slices.ContainsFunc(spec.env, func(set ops.Env) bool { return set.Name == e.Name }) {
			spec.env = append(spec.env, e)
		}
	}
	return nil
}

// mergeEnv returns the stored variables when the form sends none. Otherwise the form's list replaces them, and an empty
// value keeps the stored one, because the form never gets values.
func mergeEnv(in *[]apigen.EnvInput, old []ops.Env) ([]ops.Env, error) {
	if in == nil {
		return old, nil
	}
	if len(*in) > maxEnv {
		return nil, badInput("env", "Use at most %d variables.", maxEnv)
	}
	stored := map[string]string{}
	for _, e := range old {
		stored[e.Name] = e.Value
	}
	seen := map[string]bool{}
	out := []ops.Env{}
	for _, e := range *in {
		if seen[e.Name] {
			return nil, badInput("env", "%s is listed twice.", e.Name)
		}
		seen[e.Name] = true
		if strings.HasPrefix(e.Name, "DOCKER_") || strings.HasPrefix(e.Name, "COMPOSE_") && e.Name != "COMPOSE_PROFILES" {
			return nil, badInput("env", "The name %s is reserved for Docker.", e.Name)
		}
		if e.Value == "" {
			e.Value = stored[e.Name]
		}
		if validate.EnvName(e.Name) != nil {
			return nil, badInput("env", "%q is not a variable name.", e.Name)
		}
		if validate.EnvValue(e.Value) != nil {
			return nil, badInput("env", "The value of %s is too long or contains control characters.", e.Name)
		}
		out = append(out, ops.Env{Name: e.Name, Value: e.Value})
	}
	return out, nil
}

// check runs the agent's own input rules, so that mistakes show in the form instead of in a failed job.
func (spec stackSpec) check(name string) error {
	err := ops.StackApplyIn{Name: name, Compose: spec.compose, Env: spec.env, Limits: spec.limits}.Validate()
	if err != nil {
		return badInput("limits", "%s", sentence(err))
	}
	return nil
}

func (s *Server) sealStack(name string, spec stackSpec) (fields, env []byte, err error) {
	if spec.values != nil {
		if fields, err = s.Box.SealJSON(jobs.StackFieldsLabel(name), spec.values); err != nil {
			return nil, nil, err
		}
	}
	env, err = s.Box.SealJSON(jobs.StackEnvLabel(name), spec.env)
	return fields, env, err
}

func (s *Server) CreateStack(ctx context.Context, in apigen.CreateStackRequestObject) (apigen.CreateStackResponseObject, error) {
	name := in.Body.Name
	if err := validate.StackName(name); err != nil {
		return nil, badInput("name", "%s", sentence(err))
	}
	spec, err := s.buildStack(*in.Body, nil)
	if err != nil {
		return nil, err
	}
	if err := spec.check(name); err != nil {
		return nil, err
	}
	fields, env, err := s.sealStack(name, spec)
	if err != nil {
		return nil, err
	}
	note(ctx, "name", name)
	note(ctx, "recipe", spec.recipe)
	var stackID int64
	ref, err := s.enqueueTx(ctx, func(q *db.Queries) (int64, error) {
		if err := dockerSteady(ctx, q); err != nil {
			return 0, err
		}
		if err := reservePorts(ctx, q, 0, spec.ports); err != nil {
			return 0, err
		}
		row, err := jobs.AddStack(ctx, q, s.Box, db.CreateStackParams{
			Name: name, Recipe: spec.recipe, Compose: spec.compose, FieldsEnc: fields, EnvEnc: env, Limits: toJSON(spec.limits),
			Ports: toJSON(spec.ports), CreatedAt: time.Now().Unix(),
		})
		if store.IsUnique(err) {
			return 0, badInput("name", "A stack with this name exists already.")
		}
		if err != nil {
			return 0, err
		}
		stackID = row.ID
		return s.enqueueIn(ctx, q, jobs.Spec{Kind: "stack.apply", Title: "Create stack " + name, Lock: jobs.StackLock(row.ID), StackID: &row.ID, Args: jobs.StackArgs{StackID: row.ID}})
	})
	return apigen.CreateStack202JSONResponse{JobID: ref.JobID, StackID: &stackID}, err
}

// dockerSteady keeps a stack from starting while or after Docker is switched off. Run it in the transaction that adds the job.
func dockerSteady(ctx context.Context, q *db.Queries) error {
	n, err := q.CountFeatureJobs(ctx)
	switch {
	case err != nil:
		return err
	case n > 0:
		return errFeatureChanging
	case !features.EnabledIn(ctx, q, "docker"):
		return problem(http.StatusConflict, "feature_off", "Docker is switched off.")
	}
	return nil
}

// idleStack loads a stack that no job is waiting for or working on.
func (s *Server) idleStack(ctx context.Context, q *db.Queries, id int64) (db.Stack, error) {
	if err := dockerSteady(ctx, q); err != nil {
		return db.Stack{}, err
	}
	row, err := s.stack(ctx, q, id)
	if err != nil {
		return row, err
	}
	n, err := q.CountStackJobs(ctx, &row.ID)
	if err == nil && n > 0 {
		err = errStackBusy
	}
	return row, err
}

func (s *Server) UpdateStack(ctx context.Context, in apigen.UpdateStackRequestObject) (apigen.UpdateStackResponseObject, error) {
	unconfirmed := s.recentlyConfirmed(ctx, who(ctx)) // reads the database, so not within the transaction
	ref, err := s.enqueueTx(ctx, func(q *db.Queries) (int64, error) {
		row, err := s.ownStack(ctx, q, in.ID)
		if err != nil {
			return 0, err
		}
		if err := stillBase(ctx, stackState(row)); err != nil {
			return 0, err
		}
		if in.Body.Name != row.Name {
			return 0, badInput("name", "The name of a stack can't be changed.")
		}
		note(ctx, "name", row.Name)
		spec, err := s.buildStack(*in.Body, &row)
		if err != nil {
			return 0, err
		}
		if unconfirmed != nil && spec.asksForPerson(row) && !approverConfirmed(ctx) {
			return 0, unconfirmed
		}
		if err := spec.check(row.Name); err != nil {
			return 0, err
		}
		fields, env, err := s.sealStack(row.Name, spec)
		if err != nil {
			return 0, err
		}
		if err := reservePorts(ctx, q, row.ID, spec.ports); err != nil {
			return 0, err
		}
		args := jobs.StackArgs{StackID: row.ID}
		next := spec.stored(row, fields, env)
		next.State, next.LastError = jobs.StackPending, ""
		// Only a version that was set up is worth going back to.
		if row.State == jobs.StackActive || row.State == jobs.StackStopped {
			previous := row
			previous.Ports = toJSON(jobs.StackPorts(row.Ports))
			args.Previous = &previous
			next.Ports = toJSON(jobs.WithReleasing(spec.ports, jobs.StackPorts(row.Ports)))
		}
		if err := jobs.StoreStack(ctx, q, s.Box, next); err != nil {
			return 0, err
		}
		return s.enqueueIn(ctx, q, jobs.Spec{Kind: "stack.apply", Title: "Update stack " + row.Name, Lock: jobs.StackLock(row.ID), StackID: &row.ID, Args: args})
	})
	return apigen.UpdateStack202JSONResponse(ref), err
}

func (s *Server) ControlStack(ctx context.Context, in apigen.ControlStackRequestObject) (apigen.ControlStackResponseObject, error) {
	action := string(in.Body.Action)
	title := map[string]string{"start": "Start stack ", "stop": "Stop stack ", "restart": "Restart stack ", "update": "Update images of stack "}[action]
	if title == "" {
		return nil, badInput("action", "Choose start, stop, restart or update.")
	}
	note(ctx, "action", action)
	ref, err := s.enqueueTx(ctx, func(q *db.Queries) (int64, error) {
		row, err := s.ownStack(ctx, q, in.ID)
		if err != nil {
			return 0, err
		}
		note(ctx, "name", row.Name)
		spec := jobs.Spec{
			Kind: "stack.control", Title: title + row.Name, Lock: jobs.StackLock(row.ID), StackID: &row.ID,
			Args: jobs.StackControlArgs{StackID: row.ID, Action: action},
		}
		// A stack that was never set up has nothing to control; starting it tries the setup again.
		if (row.State == jobs.StackPending || row.State == jobs.StackFailed) && action != "stop" {
			if action == "update" {
				return 0, errStackNotStarted
			}
			spec.Kind, spec.Args = "stack.apply", jobs.StackArgs{StackID: row.ID}
		}
		return s.enqueueIn(ctx, q, spec)
	})
	return apigen.ControlStack202JSONResponse(ref), err
}

// DeleteStack is allowed while other jobs wait, so that a stack can never get stuck.
func (s *Server) DeleteStack(ctx context.Context, in apigen.DeleteStackRequestObject) (apigen.DeleteStackResponseObject, error) {
	ref, err := s.enqueueTx(ctx, func(q *db.Queries) (int64, error) {
		row, err := s.stack(ctx, q, in.ID)
		if err != nil {
			return 0, err
		}
		note(ctx, "name", row.Name)
		if err := refuseAppStack(row); err != nil {
			return 0, err
		}
		if err := q.SetStackState(ctx, db.SetStackStateParams{State: jobs.StackDeleting, ID: row.ID}); err != nil {
			return 0, err
		}
		return s.enqueueIn(ctx, q, jobs.Spec{
			Kind: "stack.delete", Title: "Delete stack " + row.Name + " and its volumes", Lock: jobs.StackLock(row.ID), StackID: &row.ID,
			Args: jobs.StackArgs{StackID: row.ID},
		})
	})
	return apigen.DeleteStack202JSONResponse(ref), err
}

// logScrubber also knows the secrets of the releases of an app from before: their lines are still in the log.
func (s *Server) logScrubber(ctx context.Context, row db.Stack) (func(string) string, error) {
	app, err := s.Store.AppOfStack(ctx, row.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return jobs.StackScrubber(s.Box, row)
	}
	if err != nil {
		return nil, err
	}
	return jobs.AppScrubber(ctx, s.Store.Queries, s.Box, app)
}

func (s *Server) GetStackLogs(ctx context.Context, in apigen.GetStackLogsRequestObject) (apigen.GetStackLogsResponseObject, error) {
	row, err := s.stack(ctx, s.Store.Queries, in.ID)
	if err != nil {
		return nil, err
	}
	lines := deref(in.Params.Lines)
	if lines == 0 {
		lines = defaultLogLines
	}
	if lines < 1 || lines > maxLogLines {
		return nil, badInput("lines", "Ask for 1 to %d lines.", maxLogLines)
	}
	scrub, err := s.logScrubber(ctx, row)
	if err != nil {
		return nil, err
	}
	search := deref(in.Params.Q)
	if search != "" && validate.SearchText(search) != nil {
		return nil, badInput("q", "Search for 1 to 200 characters in one line.")
	}
	asked := ops.StackLogsIn{Name: row.Name, Lines: lines, Search: search}
	if search != "" { // see below: what is left out there must not be missing in the answer
		asked.Lines = maxLogLines
	}
	if row.Recipe == jobs.AppRecipe { // like GetAppLogs
		asked.Search = ""
	}
	out, err := s.Agent.StackLogs(ctx, asked)
	if err != nil {
		return nil, err
	}
	shown := mapAll(out.Lines, scrub)
	if search != "" { // or the search would tell, letter by letter, what the log has in place of a password
		shown = slices.DeleteFunc(shown, func(line string) bool {
			_, text, named := strings.Cut(line, "| ")
			if !named {
				text = line
			}
			return !strings.Contains(strings.ToLower(text), strings.ToLower(search))
		})
	}
	return apigen.GetStackLogs200JSONResponse{Lines: shown[max(0, len(shown)-lines):]}, nil
}

// consoleCommand turns what the user typed into a command. Recipes fix both the service and the program, and the program
// gets the line through stdin where it can; hand-written stacks name a service.
func consoleCommand(row db.Stack, in apigen.ConsoleInput) (cmd ops.StackExecIn, err error) {
	cmd.Name = row.Name
	words := strings.Fields(in.Command)
	if len(words) == 0 || len(in.Command) > maxConsoleLength || strings.ContainsFunc(in.Command, func(r rune) bool { return r < ' ' || r == 0x7f }) {
		return cmd, badInput("command", "Enter one line of at most %d characters.", maxConsoleLength)
	}
	service := deref(in.Service)
	var argv []string
	if row.Recipe != "" {
		recipe, known, err := findRecipe(row.Recipe)
		if err != nil {
			return cmd, err
		}
		if !known || recipe.Console == nil {
			return cmd, badInput("command", "This app has no console.")
		}
		if service != "" && service != recipe.Console.Service {
			return cmd, badInput("service", "The console of this app runs in %s.", recipe.Console.Service)
		}
		if strings.HasPrefix(words[0], "-") {
			return cmd, badInput("command", "A command can't start with a dash.")
		}
		if recipe.Console.Stdin {
			cmd.Service, cmd.Command, cmd.Input = recipe.Console.Service, recipe.Console.Command, strings.Join(words, " ")
			return cmd, nil
		}
		service, argv = recipe.Console.Service, slices.Clone(recipe.Console.Command)
	}
	if validate.ServiceName(service) != nil {
		return cmd, badInput("service", "Choose the service to run the command in.")
	}
	// The agent takes a limited number of arguments; console tools join them with spaces again.
	if free := maxExecArgs - len(argv); len(words) > free {
		words = append(words[:free-1], strings.Join(words[free-1:], " "))
	}
	cmd.Service, cmd.Command = service, append(argv, words...)
	return cmd, nil
}

func (s *Server) StackConsole(ctx context.Context, in apigen.StackConsoleRequestObject) (apigen.StackConsoleResponseObject, error) {
	row, err := s.stack(ctx, s.Store.Queries, in.ID)
	if err != nil {
		return nil, err
	}
	if err := refuseAppStack(row); err != nil {
		return nil, err
	}
	note(ctx, "name", row.Name)
	cmd, err := consoleCommand(row, *in.Body)
	if err != nil {
		return nil, err
	}
	note(ctx, "service", cmd.Service) // never the command: it may hold a password
	scrub, err := jobs.StackScrubber(s.Box, row)
	if err != nil {
		return nil, err
	}
	out, err := s.Agent.StackExec(agentCtx(ctx), cmd)
	if code := ops.ErrorCode(err); code != "" {
		return nil, proto.Errorf(code, "%s", scrub(err.Error()))
	}
	if err != nil {
		return nil, err
	}
	return apigen.StackConsole200JSONResponse{Lines: mapAll(out.Lines, scrub)}, nil
}

// ShowStackSecrets is the only way to read a generated password. The caller has just confirmed their identity.
func (s *Server) ShowStackSecrets(ctx context.Context, in apigen.ShowStackSecretsRequestObject) (apigen.ShowStackSecretsResponseObject, error) {
	row, err := s.stack(ctx, s.Store.Queries, in.ID)
	if err != nil {
		return nil, err
	}
	if err := refuseAppStack(row); err != nil {
		return nil, err
	}
	env, err := s.stackEnv(row)
	return apigen.ShowStackSecrets200JSONResponse(mapAll(env, func(e ops.Env) apigen.EnvInput { return apigen.EnvInput{Name: e.Name, Value: e.Value} })), err
}
