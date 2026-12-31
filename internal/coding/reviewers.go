package coding

import "slices"

// Reviewer says how a tool may check the work of others, see ADR 049.
type Reviewer struct {
	Tool string
	// Providers can be chosen where the tool works with models of anybody; empty: only its vendor gets the code and has the key.
	Providers []string
	// Models are suggestions with the default first; empty: there is none that would fit every provider.
	Models []string
	// Budget: it ends by itself at an amount of money.
	Budget bool
}

var anyProvider = []string{"anthropic", "openai", "google", "mistral", "deepseek", "openrouter", "opencode", "opencode-go"}

// Reviewers has the names of the models from the documentation of the vendors, December 2026.
var Reviewers = []Reviewer{
	{Tool: "claude-code", Models: []string{"sonnet", "haiku", "opus"}, Budget: true},
	{Tool: "codex", Models: []string{"gpt-6.2-sol", "gpt-6.3-astra", "gpt-6-luna"}},
	{Tool: "opencode", Providers: anyProvider},
	{Tool: "antigravity", Models: []string{"gemini-4-carbon-medium", "gemini-4-carbon-high", "gemini-3.8-flash-medium"}},
	{Tool: "mistral-vibe", Models: []string{"mistral-large-4-0", "mistral-5-flash"}, Budget: true},
	{Tool: "pi", Providers: anyProvider},
}

func FindReviewer(tool string) (Reviewer, bool) {
	i := slices.IndexFunc(Reviewers, func(r Reviewer) bool { return r.Tool == tool })
	if i < 0 {
		return Reviewer{}, false
	}
	return Reviewers[i], true
}

// Vendor gets the code and issues the key; empty: that is up to the provider.
func (r Reviewer) Vendor() string {
	if len(r.Providers) > 0 {
		return ""
	}
	tool, _ := Find(r.Tool)
	return tool.Vendor
}
