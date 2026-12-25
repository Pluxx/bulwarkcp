package api

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/events"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/packs/protocol"
	"bulwarkcp/internal/store/db"
)

const (
	maxBudget = 10_000_000 // cents
	maxKey    = 4096
	minKey    = 20 // of a provider; an own server takes what it is told

	assistantSends = "The assistant sends your questions and what it reads for them: names and settings of sites, lines of logs, results of jobs and, if you allow it, files. " +
		"Known passwords and keys, email and IP addresses are masked first."
	logCheckSends = "The AI of the log check gets only numbers, such as failed sign-ins and errors, with the number of hours and days. No line of a log, name, address or domain is sent; sites are called site 1, site 2."
)

func (s *Server) module() *jobs.Module { return cmp.Or(s.ai.module, jobs.SharedModule()) }

// moduleProblem tells what to do about a module that can't be used.
func moduleProblem(err error) error {
	state, ok := errors.AsType[jobs.ErrModule](err)
	if !ok {
		return err
	}
	switch string(state) {
	case jobs.PackMissing:
		return problem(http.StatusConflict, "module_missing", "This needs the LLM Module. An owner can install it under System, Components.")
	case jobs.PackUnfit:
		return problem(http.StatusConflict, "module_unfit", "The LLM Module doesn't fit this version of the panel. An owner can update it under System, Components.")
	}
	return problem(http.StatusConflict, "module_broken", "The LLM Module doesn't work at the moment. An owner can install it again under System, Components.")
}

// look never fails: pages have to open without the module, too.
func (s *Server) look(ctx context.Context) (apigen.PackState, protocol.Hello) {
	state, hello, err := s.module().Look(ctx, s.Store, s.Agent)
	if err != nil && ctx.Err() == nil {
		s.Log.Warn("look at the LLM Module", "error", err)
	}
	return apigen.PackState(state), hello
}

// catalogue is for changes that need the module.
func (s *Server) catalogue(ctx context.Context) (protocol.Hello, error) {
	state, hello, err := s.module().Look(ctx, s.Store, s.Agent)
	if err != nil {
		return hello, err
	}
	if state != jobs.PackReady {
		return hello, moduleProblem(jobs.ErrModule(state))
	}
	return hello, nil
}

func (s *Server) GetAiSettings(ctx context.Context, _ apigen.GetAiSettingsRequestObject) (apigen.GetAiSettingsResponseObject, error) {
	c, err := jobs.LoadAIConfig(ctx, s.Store)
	if err != nil {
		return nil, err
	}
	used, err := s.Store.AiUsed(ctx, jobs.AIMonth())
	if err != nil {
		return nil, err
	}
	state, hello := s.look(ctx)
	out := apigen.GetAiSettings200JSONResponse{
		Enabled: c.Enabled, Ready: c.Ready() && state == apigen.PackStateReady, Module: state, Provider: c.Provider, ProviderName: cmp.Or(c.Providers[c.Provider].Name, c.Provider),
		Model: c.Model, SmallModel: c.SmallModel, BudgetCents: c.Budget, UsedCents: ptr(float32(used.Cost) / 10_000), UsedTokens: ptr(used.Tokens),
		Files: c.Files, Summary: c.Summary, KeySet: c.Providers[c.Provider].HasKey(), Consent: c.Consent(jobs.ForAssistant, c.Provider),
		Sends: assistantSends, Notices: []apigen.AiChoice{}, Providers: []apigen.AiProvider{},
	}
	if p := hello.Provider(c.Provider); p != nil {
		out.ProviderName, out.Notice, out.Notices = p.Name, p.Notice, chosenNotices(c, *p)
	}
	if who(ctx).Role().Has(auth.RoleOwner) {
		out.Providers = listProviders(c, hello)
	}
	return out, nil
}

// chosenNotices is for people who only see what was chosen: what is special about the region and the models. Each stays a sentence
// of its own, because the UI translates whole ones.
func chosenNotices(c jobs.AIConfig, p protocol.Provider) []apigen.AiChoice {
	out := []apigen.AiChoice{}
	for _, r := range p.Regions {
		if r.ID == c.Providers[p.ID].Region && r.Notice != "" {
			out = append(out, apigen.AiChoice{ID: r.ID, Name: r.Name, Notice: r.Notice})
		}
	}
	for _, m := range p.Models {
		// Also names with a date at the end. One notice too many does no harm.
		if m.Notice != "" && (strings.HasPrefix(c.Model, m.ID) || strings.HasPrefix(c.SmallModel, m.ID)) {
			out = append(out, apigen.AiChoice{ID: m.ID, Name: m.Name, Notice: m.Notice})
		}
	}
	return out
}

// listProviders has what the module offers, and what is stored for others.
func listProviders(c jobs.AIConfig, hello protocol.Hello) []apigen.AiProvider {
	list := slices.Clone(hello.Providers)
	stored := []protocol.Provider{}
	for id, p := range c.Providers {
		if hello.Provider(id) == nil {
			stored = append(stored, protocol.Provider{ID: id, Name: cmp.Or(p.Name, id), Own: id == jobs.OwnProvider, NeedsKey: id != jobs.OwnProvider})
		}
	}
	slices.SortFunc(stored, func(a, b protocol.Provider) int { return strings.Compare(a.ID, b.ID) })
	return mapAll(append(list, stored...), func(p protocol.Provider) apigen.AiProvider { return showProvider(c, p) })
}

func showProvider(c jobs.AIConfig, p protocol.Provider) apigen.AiProvider {
	choice := func(c protocol.Choice) apigen.AiChoice {
		return apigen.AiChoice{ID: c.ID, Name: c.Name, Notice: c.Notice}
	}
	mine := c.Providers[p.ID]
	out := apigen.AiProvider{
		ID: p.ID, Name: p.Name, Company: p.Company, Country: p.Country, Notice: p.Notice, NeedsKey: p.NeedsKey, KeyURL: p.KeyURL, Own: p.Own,
		KeySet: mine.HasKey(), Region: mine.Region, Regions: mapAll(p.Regions, choice), Formats: mapAll(p.Formats, choice),
		DefaultModel: p.DefaultModel, SmallModel: p.SmallModel, Consents: []apigen.AiProviderConsents{},
		Models: mapAll(p.Models, func(m protocol.Model) apigen.AiModel {
			return apigen.AiModel{ID: m.ID, Name: m.Name, Input: float32(m.Input), Output: float32(m.Output), Notice: m.Notice}
		}),
	}
	if p.Own {
		out.BaseURL, out.Format = c.BaseURL, c.Format
	}
	for _, purpose := range []jobs.AIPurpose{jobs.ForAssistant, jobs.ForLogCheck} {
		if c.Consent(purpose, p.ID) {
			out.Consents = append(out.Consents, apigen.AiProviderConsents(purpose))
		}
	}
	return out
}

var modelName = regexp.MustCompile(`\A[A-Za-z0-9][A-Za-z0-9._:/@+-]{0,127}\z`)

// checkModel accepts models that the module doesn't list, because providers add some between its versions.
func checkModel(field, name string) error {
	if !modelName.MatchString(name) {
		return badInput(field, "Enter the ID of a model.")
	}
	return nil
}

// aiChanged tells open pages. Nothing in the event says what changed.
func (s *Server) aiChanged(ctx context.Context) error {
	return events.Publish(ctx, s.Store, events.Event{Type: "system", Data: map[string]any{}})
}

func (s *Server) UpdateAiSettings(ctx context.Context, in apigen.UpdateAiSettingsRequestObject) (apigen.UpdateAiSettingsResponseObject, error) {
	old, err := jobs.LoadAIConfig(ctx, s.Store)
	if err != nil {
		return nil, err
	}
	b := in.Body
	if err := checkAiSettings(b); err != nil {
		return nil, err
	}
	if b.Provider != "" && b.Provider != old.Provider || b.Enabled && !old.Enabled {
		hello, err := s.catalogue(ctx)
		if err != nil {
			return nil, err
		}
		if hello.Provider(b.Provider) == nil {
			return nil, badInput("provider", "Choose one of the listed providers.")
		}
	}
	note(ctx, "enabled", b.Enabled)
	note(ctx, "consent", b.Consent)
	note(ctx, "provider", b.Provider)
	note(ctx, "model", b.Model)
	note(ctx, "files", b.Files)
	err = jobs.ChangeAI(ctx, s.Store, s.Box, func(q *db.Queries, c jobs.AIConfig) error {
		c.Enabled, c.Provider, c.Model, c.SmallModel, c.Budget, c.Files, c.Summary = b.Enabled, b.Provider, b.Model, b.SmallModel, b.BudgetCents, b.Files, b.Summary
		if b.Enabled || b.Consent {
			if err := hasAccess(c, b.Provider); err != nil {
				return err
			}
		}
		if b.Provider != "" {
			if err := jobs.SetAIConsent(ctx, q, c, b.Provider, jobs.ForAssistant, b.Consent); err != nil {
				return err
			}
		}
		return jobs.SaveAIConfig(ctx, q, c)
	})
	if err != nil {
		return nil, err
	}
	return apigen.UpdateAiSettings204Response{}, s.aiChanged(ctx)
}

func checkAiSettings(b *apigen.AiSettingsInput) error {
	switch {
	case b.BudgetCents < 0 || b.BudgetCents > maxBudget:
		return badInput("budget_cents", "Enter an amount from 0 to %d dollars.", maxBudget/100)
	case b.Enabled && b.Provider == "":
		return badInput("provider", "Choose a provider first.")
	case b.Enabled && !b.Consent:
		return badInput("consent", "Confirm first that data is sent to this provider.")
	}
	if b.Enabled || b.Model != "" {
		if err := checkModel("model", b.Model); err != nil {
			return err
		}
	}
	if b.SmallModel != "" {
		return checkModel("small_model", b.SmallModel)
	}
	return nil
}

// hasAccess says what is missing before a provider can be used.
func hasAccess(c jobs.AIConfig, provider string) error {
	p, stored := c.Providers[provider]
	switch {
	case provider == jobs.OwnProvider && (!stored || c.BaseURL == ""):
		return badInput("base_url", "Enter the address of your server first.")
	case provider != jobs.OwnProvider && !p.HasKey():
		return badInput("api_key", "Enter an API key first.")
	}
	return nil
}

func cleanKey(own bool, key string) (string, error) {
	key = strings.TrimSpace(key)
	odd := strings.ContainsFunc(key, func(r rune) bool { return r <= ' ' || r > '~' })
	if key != "" && (len(key) < minKey && !own || len(key) > maxKey || odd) {
		return "", badInput("api_key", "This is not an API key.")
	}
	return key, nil
}

func (s *Server) UpdateAiProvider(ctx context.Context, in apigen.UpdateAiProviderRequestObject) (apigen.UpdateAiProviderResponseObject, error) {
	hello, err := s.catalogue(ctx)
	if err != nil {
		return nil, err
	}
	p, b := hello.Provider(in.Provider), in.Body
	if p == nil {
		return nil, errNotFound
	}
	var key *string
	if b.APIKey != nil {
		plain, err := cleanKey(p.Own, *b.APIKey)
		if err != nil {
			return nil, err
		}
		key = &plain
	}
	note(ctx, "provider", p.ID)
	note(ctx, "key_changed", key != nil)
	if p.Own {
		err = s.updateOwnServer(ctx, p, b, key)
	} else {
		err = s.updateProvider(ctx, p, b, key)
	}
	if err != nil {
		return nil, err
	}
	return apigen.UpdateAiProvider204Response{}, s.aiChanged(ctx)
}

func (s *Server) updateProvider(ctx context.Context, p *protocol.Provider, b *apigen.AiProviderInput, key *string) error {
	if deref(b.BaseURL) != "" || deref(b.Format) != "" {
		return badInput("base_url", "Only a server of your own has an address.")
	}
	if region := deref(b.Region); region != "" && !hasChoice(p.Regions, region) {
		return badInput("region", "Choose one of the listed regions.")
	}
	if b.Region != nil {
		note(ctx, "region", *b.Region)
	}
	return jobs.ChangeAI(ctx, s.Store, s.Box, func(q *db.Queries, c jobs.AIConfig) error {
		stored := c.Providers[p.ID]
		region := stored.Region
		if b.Region != nil {
			region = *b.Region
		}
		return s.saveProvider(ctx, q, p, stored, key, region)
	})
}

func (s *Server) saveProvider(ctx context.Context, q *db.Queries, p *protocol.Provider, stored jobs.AIProvider, key *string, region string) error {
	if key == nil {
		kept, err := stored.OpenKey(s.Box)
		if err != nil {
			return err
		}
		key = &kept
	}
	return jobs.SaveAIProvider(ctx, q, s.Box, p.ID, p.Name, *key, region)
}

func hasChoice(list []protocol.Choice, id string) bool {
	return slices.ContainsFunc(list, func(c protocol.Choice) bool { return c.ID == id })
}

func (s *Server) updateOwnServer(ctx context.Context, p *protocol.Provider, b *apigen.AiProviderInput, key *string) error {
	old, err := jobs.LoadAIConfig(ctx, s.Store)
	if err != nil {
		return err
	}
	if deref(b.Region) != "" {
		return badInput("region", "A server of your own has no region.")
	}
	format := cmp.Or(deref(b.Format), old.Format)
	if format == "" && len(p.Formats) > 0 {
		format = p.Formats[0].ID
	}
	if !hasChoice(p.Formats, format) {
		return badInput("format", "Choose one of the listed formats.")
	}
	address := old.BaseURL
	if b.BaseURL != nil {
		address = *b.BaseURL
	}
	u, err := jobs.CheckAIServer(address)
	if err != nil {
		return badInput("base_url", "%s", sentence(err))
	}
	server, err := jobs.ResolveAIServer(ctx, u)
	if err != nil {
		return badInput("base_url", "%s", sentence(err))
	}
	address = u.String()
	note(ctx, "address_changed", address != old.BaseURL)
	if _, err := s.Agent.PackConfigure(ctx, ops.PackConfigureIn{Name: jobs.LLMPack, OwnServer: server}); err != nil {
		return err
	}
	err = jobs.ChangeAI(ctx, s.Store, s.Box, func(q *db.Queries, c jobs.AIConfig) error {
		if address != c.BaseURL && key == nil {
			key = ptr("") // a key never goes to another place than the one it was entered for
		}
		if err := s.saveProvider(ctx, q, p, c.Providers[p.ID], key, ""); err != nil {
			return err
		}
		c.BaseURL, c.Format = address, format
		return jobs.SaveAIConfig(ctx, q, c)
	})
	if err != nil {
		return errors.Join(err, jobs.AllowAIServer(context.WithoutCancel(ctx), s.Agent, old.BaseURL))
	}
	return nil
}

func (s *Server) DeleteAiProvider(ctx context.Context, in apigen.DeleteAiProviderRequestObject) (apigen.DeleteAiProviderResponseObject, error) {
	note(ctx, "provider", in.Provider)
	err := jobs.ChangeAI(ctx, s.Store, s.Box, func(q *db.Queries, c jobs.AIConfig) error {
		if _, stored := c.Providers[in.Provider]; !stored {
			if in.Provider == jobs.OwnProvider {
				return nil // the way to it may still be open, see below
			}
			return errNotFound
		}
		if c.Provider == in.Provider {
			c.Enabled = false
		}
		if in.Provider == jobs.OwnProvider {
			c.BaseURL, c.Format = "", ""
		}
		return errors.Join(q.DeleteAiProvider(ctx, in.Provider), q.WithdrawAiConsents(ctx, &in.Provider), jobs.SaveAIConfig(ctx, q, c))
	})
	if err != nil {
		return nil, err
	}
	if state, _ := s.look(ctx); in.Provider == jobs.OwnProvider && state != apigen.PackStateMissing { // close the way to it, too
		if err := jobs.AllowAIServer(context.WithoutCancel(ctx), s.Agent, ""); err != nil {
			return nil, err
		}
	}
	return apigen.DeleteAiProvider204Response{}, s.aiChanged(ctx)
}
