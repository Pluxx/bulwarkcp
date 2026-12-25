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
}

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
		out.before, err = s.siteConfig(ctx, c, args)
		out.state = out.before
	case t.Name == "create_stack":
		out.opens, err = s.openPorts(args, nil)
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
			out.state = []any{row.ID, row.Recipe, row.Compose, row.FieldsEnc, row.EnvEnc, row.Limits, row.Ports}
			out.opens, err = s.openPorts(args, &row)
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

// openPorts lists the ports of a stack that anyone could reach after the change. It builds the stack, because an app
// from the catalog opens its ports when the input leaves them out.
func (s *Server) openPorts(args map[string]any, old *db.Stack) ([]string, error) {
	raw, err := json.Marshal(args["body"])
	if err != nil {
		return nil, err
	}
	var in apigen.StackInput
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, badInput("body", "The input could not be read.")
	}
	spec, err := s.buildStack(in, old)
	if err != nil {
		return nil, err
	}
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
	return out, nil
}

// unchanged refuses a change that was made for an older state: it would silently undo what people did since.
func (s *Server) unchanged(ctx context.Context, c toolCaller, t toolSpec, args map[string]any, base []byte) (target, error) {
	since := problem(http.StatusConflict, "changed_since", "This was changed since the proposal was made. Reject it and ask again.")
	now, err := s.findTarget(ctx, c, t, args)
	if errors.Is(err, errNotFound) {
		return now, since
	}
	if err != nil {
		return now, err
	}
	if !bytes.Equal(now.base(), base) {
		return now, since
	}
	return now, nil
}
