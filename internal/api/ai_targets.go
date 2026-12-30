package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/policy"
	"bulwarkcp/internal/store/db"
)

// milder lists the actions of a tool that stay in the tool's own tier. All its other actions stop, start or replace
// something and count as a change.
var milder = map[string][]string{"control_service": {"restart", "reload"}, "control_stack": {"restart"}}

// tiers lists what a call of the tool can count as.
func (t toolSpec) tiers() []policy.Tier {
	if _, ok := milder[t.Name]; ok {
		return []policy.Tier{t.tier(), policy.Change}
	}
	return []policy.Tier{t.tier()}
}

func (t toolSpec) tierFor(args map[string]any) policy.Tier {
	mild, ok := milder[t.Name]
	if !ok {
		return t.tier()
	}
	body, _ := args["body"].(map[string]any)
	if action, _ := body["action"].(string); slices.Contains(mild, action) {
		return t.tier()
	}
	return policy.Change
}

// as gives handlers' helpers the rights of the caller.
func (c toolCaller) as(ctx context.Context) context.Context {
	req := *c.base
	req.who, req.detail = c.who, map[string]any{}
	return context.WithValue(ctx, ctxKey{}, &req)
}

// target is what a change is about, looked up when it is proposed and again when it is approved.
type target struct {
	shown  map[string]any // the arguments with names in place of bare IDs
	before map[string]any // the settings that the change replaces
	state  any            // must still be the same at the approval; nil when nothing can change underneath
	opens  []string       // ports that the change opens in the firewall
	reads  []string       // stored variables that a new Compose file could print
	secret bool           // the change is a way to read stored values, see stackSpec.asksForPerson
	runs   bool           // the change decides what runs on the server, see ownProgram
}

// asksForPerson: whoever approves these needs a confirmed identity, too. No policy and no earlier approval lets them through.
func (t target) asksForPerson() bool { return len(t.opens) > 0 || t.secret || t.runs }

// ownProgram reports whether a change writes a program of the model's choice. It runs with the variables of the site and can print them
// in a form that no mask recognizes. Running what is there already, or code that is deployed, doesn't count.
func ownProgram(tool string, args, before map[string]any) bool {
	body, _ := args["body"].(map[string]any)
	switch tool {
	case "create_cron", "update_cron":
		return true
	case "create_site", "update_site":
		config, _ := body["config"].(map[string]any)
		if newWorker(config["workers"], before["workers"]) {
			return true
		}
		if before == nil {
			command, _ := config["command"].([]any)
			return config["kind"] == "app" || config["kind"] == "proxy" || len(command) > 0
		}
		return config["kind"] != before["kind"] || toJSON(config["command"]) != toJSON(before["command"])
	case "set_env":
		name, _ := body["name"].(string)
		return steersProgram(name)
	}
	return false
}

// newWorker: a worker has a command of its own and starts again after every reboot. Only its command decides, not its name or number.
func newWorker(workers, before any) bool {
	known := map[string]bool{}
	for _, command := range workerCommands(before) {
		known[command] = true
	}
	return slices.ContainsFunc(workerCommands(workers), func(command string) bool { return !known[command] })
}

func workerCommands(workers any) (commands []string) {
	list, _ := workers.([]any)
	for _, one := range list {
		worker, _ := one.(map[string]any)
		commands = append(commands, toJSON(worker["command"]))
	}
	return commands
}

// programVariable names variables that make a shell or an interpreter run or load something, such as NODE_OPTIONS=--import=data:….
var programVariable = regexp.MustCompile(`(?i)^(?:PATH|HOME|ENV|BASH_ENV|SHELLOPTS|BASHOPTS|PS4|PROMPT_COMMAND|IFS|XDG_[A-Z]+_(?:HOME|DIRS)|PHPRC|PHP_INI_SCAN_DIR|CLASSPATH|OPENSSL_CONF|GCONV_PATH|LOCPATH|(?:HTTPS?|ALL|FTP|NO)_PROXY|SSL_CERT_(?:FILE|DIR)|(?:CURL|REQUESTS)_CA_BUNDLE|GOFLAGS|GOENV|GOPROXY|RUSTC(?:_WRAPPER)?|RUSTFLAGS|CARGO_.*|MAKEFLAGS|CC|CXX|EDITOR|VISUAL|PAGER|(?:PYTHON|PERL5?|RUBY)[A-Z]+|(?:LD|DYLD|BASH_FUNC|PYTHON|RUBY|PERL5|GEM|BUNDLE|NODE|NPM_CONFIG|YARN|BUN|DENO|DOTNET|CORECLR|COMPOSER|GIT)_.*|.*_(?:OPTS|OPTIONS))$`)

func steersProgram(variable string) bool {
	return programVariable.MatchString(variable) && !strings.EqualFold(variable, "NODE_ENV")
}

type baseKey struct{}

// withBase makes the handler of a change check again, within its transaction, that nobody changed the settings meanwhile.
func withBase(ctx context.Context, base []byte) context.Context {
	return context.WithValue(ctx, baseKey{}, base)
}

// stillBase is for handlers that replace settings as a whole. Without a change of an AI it lets everything through.
func stillBase(ctx context.Context, state any) error {
	base, _ := ctx.Value(baseKey{}).([]byte)
	if len(base) == 0 || bytes.Equal(target{state: state}.base(), base) {
		return nil
	}
	return errChangedSince
}

var errChangedSince = &Problem{Status: http.StatusConflict, Code: "changed_since", Message: "This was changed since the proposal was made. Reject it and ask again."}

// base is a hash of the state.
func (t target) base() []byte {
	if t.state == nil {
		return []byte{}
	}
	sum := sha256.Sum256([]byte(toJSON(t.state)))
	return sum[:]
}

func (s *Server) findTarget(ctx context.Context, c toolCaller, t toolSpec, args map[string]any) (out target, err error) {
	ctx = c.as(ctx)
	out.shown = maps.Clone(args)
	defer func() { out.runs = out.runs || ownProgram(t.Name, args, out.before) }()
	if err := s.nameIDs(ctx, out.shown); err != nil {
		return out, err
	}
	if body, ok := args["body"].(map[string]any); ok {
		body = maps.Clone(body)
		out.shown["body"] = body
		if err := s.nameIDs(ctx, body); err != nil {
			return out, err
		}
	}
	id, err := argID(args["id"])
	if err != nil {
		return out, err
	}
	name := func(kind, name string, more ...string) {
		out.shown["id"] = strings.TrimSpace(fmt.Sprintf("%d (%s %q) %s", id, kind, name, strings.Join(more, " ")))
	}
	switch resource, _, _ := strings.Cut(t.Path, "/{id}"); {
	case t.Name == "update_site":
		siteID, _ := argID(args["site_id"])
		row, rowErr := s.site(ctx, siteID, true) // before the config is read, so that a change in between shows as one
		if rowErr != nil {
			return out, rowErr
		}
		out.state = row.Config
		out.before, err = s.siteConfig(ctx, c, args)
	case t.Name == "create_stack":
		var spec stackSpec
		spec, err = s.proposedStack(args, nil)
		out.opens, out.runs = openPorts(spec), spec.recipe == ""
	case id == 0:
	case resource == "/sites/{site_id}/cron":
		siteID, _ := argID(args["site_id"])
		row, rowErr := s.Store.GetCronJob(ctx, db.GetCronJobParams{ID: id, SiteID: siteID})
		if rowErr != nil {
			return out, notFoundOr(rowErr)
		}
		name("scheduled command", row.Name, row.Command)
		out.state = row
		if t.Name == "update_cron" {
			out.before = cronBody(row)
		}
	case resource == "/stacks":
		row, rowErr := s.stack(ctx, s.Store.Queries, id)
		if rowErr != nil {
			return out, rowErr
		}
		name("stack", row.Name)
		out.state = []any{row.ID, row.Name, row.CreatedAt}
		if t.Name == "update_stack" {
			out.state = stackState(row)
			var spec stackSpec
			spec, err = s.proposedStack(args, &row)
			out.opens, out.runs = openPorts(spec), spec.runsOther(row)
			if out.secret = spec.asksForPerson(row); out.secret {
				out.reads = spec.kept
			}
		}
	case resource == "/databases":
		row, rowErr := s.database(ctx, id)
		if rowErr != nil {
			return out, rowErr
		}
		name(row.Engine+" database", row.Name)
		out.state = []any{row.ID, row.Name, row.CreatedAt}
	case resource == "/certificates":
		row, _, rowErr := s.certificate(ctx, id)
		if rowErr != nil {
			return out, rowErr
		}
		name("certificate", row.Name)
		out.state = []any{row.ID, row.Name, row.CreatedAt}
	}
	return out, err
}

// stackState is what an update replaces.
func stackState(row db.Stack) any {
	return []any{row.ID, row.Recipe, row.Compose, row.FieldsEnc, row.EnvEnc, row.Limits, row.Ports}
}

func argID(v any) (int64, error) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, nil
	}
	id, err := n.Int64()
	if err != nil {
		return 0, badInput("id", "This is not an ID.")
	}
	return id, nil
}

// nameIDs puts names next to the IDs of sites and DNS accounts.
func (s *Server) nameIDs(ctx context.Context, args map[string]any) error {
	if id, err := argID(args["dns_account_id"]); err != nil {
		return err
	} else if id != 0 && who(ctx).AllSites() { // nobody else may see the accounts, not even whether one exists
		account, err := s.Store.GetDNSAccount(ctx, id)
		if err != nil {
			return notFoundOr(err)
		}
		args["dns_account_id"] = fmt.Sprintf("%d (%s)", id, account.Name)
	}
	id, err := argID(args["site_id"])
	if err != nil || id == 0 {
		return err
	}
	if !who(ctx).CanSite(id) {
		return errNotFound
	}
	site, err := s.site(ctx, id, true)
	if err != nil {
		return err
	}
	args["site_id"] = fmt.Sprintf("%d (%s)", id, site.Name)
	return nil
}

// proposedStack builds the stack, because an app from the catalog opens its ports when the input leaves them out.
func (s *Server) proposedStack(args map[string]any, old *db.Stack) (stackSpec, error) {
	raw, err := json.Marshal(args["body"])
	if err != nil {
		return stackSpec{}, err
	}
	var in apigen.StackInput
	if err := json.Unmarshal(raw, &in); err != nil {
		return stackSpec{}, badInput("body", "The input could not be read.")
	}
	return s.buildStack(in, old)
}

// openPorts lists the ports of a stack that anyone could reach after the change.
func openPorts(spec stackSpec) []string {
	out := []string{}
	for _, p := range spec.ports {
		if !p.Open {
			continue
		}
		from := "everyone"
		if len(p.Sources) > 0 {
			from = strings.Join(p.Sources, ", ")
		}
		out = append(out, fmt.Sprintf("%d/%s for %s", p.Port, p.Protocol, from))
	}
	return out
}

// unchanged refuses a change that was made for an older state: it would silently undo what people did since.
func (s *Server) unchanged(ctx context.Context, c toolCaller, t toolSpec, args map[string]any, base []byte) (target, error) {
	now, err := s.findTarget(ctx, c, t, args)
	if errors.Is(err, errNotFound) {
		return now, errChangedSince
	}
	if err != nil {
		return now, err
	}
	if !bytes.Equal(now.base(), base) {
		return now, errChangedSince
	}
	return now, nil
}
