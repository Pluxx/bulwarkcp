package validate

import (
	"slices"
	"strings"

	"bulwarkcp/internal/coding"
)

// Reviewer checks that tool, provider and model belong together. A key must never reach a company that didn't issue it.
func Reviewer(tool, provider, model string) error {
	r, ok := coding.FindReviewer(tool)
	if !ok {
		return Errorf("tool", "this tool can't check changes")
	}
	if len(r.Providers) == 0 && provider != "" {
		return Errorf("provider", "this tool works with the models of its vendor only")
	}
	if len(r.Providers) > 0 && !slices.Contains(r.Providers, provider) {
		return Errorf("provider", "choose whose model the tool uses")
	}
	if err := ModelName(model); err != nil {
		return Wrap("model", err)
	}
	if tool == "claude-code" && !slices.Contains(r.Models, model) && !strings.HasPrefix(model, "claude-") {
		return Errorf("model", "Claude Code takes sonnet, haiku, opus or a full name that begins with claude-")
	}
	return nil
}
