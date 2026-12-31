package api

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/coding"
	"bulwarkcp/internal/store/db"
)

func (s *Server) GetHelpers(ctx context.Context, in apigen.GetHelpersRequestObject) (apigen.GetHelpersResponseObject, error) {
	w, err := s.readyWorkspace(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	helpers, err := savedHelpers(w)
	if err != nil {
		return nil, err
	}
	installed, err := s.installedTools(ctx)
	if err != nil {
		return nil, err
	}
	out := apigen.GetHelpers200JSONResponse{Helpers: mapAll(helpers, func(h ops.CodingHelper) apigen.Helper {
		return apigen.Helper{Name: h.Name, Tool: apigen.ReviewTool(h.Tool), Model: h.Model, When: h.When}
	}), Tools: []string{}}
	for _, t := range coding.Tools {
		if t.Helper && installed[t.ID] != "" {
			out.Tools = append(out.Tools, t.ID)
		}
	}
	return out, nil
}

// SetHelpers saves the list after the agent took it: what the page shows is then never more than what agents can ask.
func (s *Server) SetHelpers(ctx context.Context, in apigen.SetHelpersRequestObject) (apigen.SetHelpersResponseObject, error) {
	helpers, err := checkHelpers(in.Body.Helpers)
	if err != nil {
		return nil, err
	}
	w, err := s.readyWorkspace(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	installed, err := s.installedTools(ctx)
	if err != nil {
		return nil, err
	}
	for i, h := range helpers {
		if installed[h.Tool] == "" {
			tool, _ := coding.Find(h.Tool)
			return nil, badInput(helperField(i, "tool"), "%s isn't installed. Install it on the page of the coding workspaces first, or remove this helper.", tool.Name)
		}
	}
	note(ctx, "helpers", strings.Join(mapAll(helpers, func(h ops.CodingHelper) string { return h.Name }), ", "))
	if _, err := s.Agent.CodingHelpersSet(agentCtx(ctx), ops.CodingHelpersSetIn{Workspace: w.Name, Helpers: helpers}); err != nil {
		return nil, err
	}
	saved := ""
	if len(helpers) > 0 {
		text, err := json.Marshal(helpers)
		if err != nil {
			return nil, err
		}
		saved = string(text)
	}
	if err := s.Store.SetHelpers(ctx, db.SetHelpersParams{Helpers: saved, ID: w.ID}); err != nil {
		return nil, fmt.Errorf("save the helpers: %w", err)
	}
	s.codingChanged(ctx)
	return apigen.SetHelpers204Response{}, nil
}

func savedHelpers(w db.CodingWorkspace) (helpers []ops.CodingHelper, err error) {
	if w.Helpers == "" {
		return nil, nil
	}
	if err := json.Unmarshal([]byte(w.Helpers), &helpers); err != nil {
		return nil, fmt.Errorf("read the helpers of %s: %w", w.Name, err)
	}
	return helpers, nil
}

// The agent has the same rules. Checked here, a mistake shows at its field.
func checkHelpers(in []apigen.Helper) ([]ops.CodingHelper, error) {
	if len(in) > 8 {
		return nil, badInput("helpers", "Up to 8 helpers are possible.")
	}
	helpers, seen := []ops.CodingHelper{}, map[string]bool{}
	for i, one := range in {
		h := ops.CodingHelper{Name: strings.TrimSpace(one.Name), Tool: string(one.Tool), Model: strings.TrimSpace(one.Model), When: strings.TrimSpace(one.When)}
		if validate.HelperName(h.Name) != nil {
			return nil, badInput(helperField(i, "name"), "Use up to 30 small letters, digits and dashes, and begin with a letter.")
		}
		if seen[h.Name] {
			return nil, badInput(helperField(i, "name"), "There is another helper with this name.")
		}
		seen[h.Name] = true
		if tool, ok := coding.Find(h.Tool); !ok || !tool.Helper {
			return nil, badInput(helperField(i, "tool"), "This agent can't be asked by others. Choose another one.")
		}
		if h.Model != "" && validate.ModelName(h.Model) != nil {
			return nil, badInput(helperField(i, "model"), "This is not the name of a model.")
		}
		if err := coding.HelperModel(h.Tool, h.Model); err != nil {
			return nil, badInput(helperField(i, "model"), "%s", sentence(err))
		}
		if validate.HelperNote(h.When) != nil {
			return nil, badInput(helperField(i, "when"), "Say in one line of up to 300 characters when this helper is asked.")
		}
		helpers = append(helpers, h)
	}
	return helpers, nil
}

func helperField(i int, name string) string { return fmt.Sprintf("helpers.%d.%s", i, name) }
