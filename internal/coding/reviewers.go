package coding

import (
	"slices"
	"strings"
)

// Reviewer says how a tool may check the work of others, see ADR 049.
type Reviewer struct {
	Tool string
	// Providers can be chosen where the tool works with models of anybody; empty: only its vendor gets the code and has the key.
	Providers []string
	// Models are suggestions with the default first; empty: there is none that would fit every provider.
	Models []string
	// Budget: it ends by itself at an amount of money.
	Budget bool
	// Tried is the newest version whose limits were tried with a hostile project and a steered model. Some are lists of what is forbidden,
	// so a later version could bring something new.
	Tried string
}

var anyProvider = []string{"anthropic", "openai", "google", "mistral", "deepseek", "openrouter", "opencode", "opencode-go"}

// keyVariables are where Pi and OpenCode look for the key of a company, if its name doesn't say it.
var keyVariables = map[string]string{
	"google": "GEMINI_API_KEY", "opencode-go": "OPENCODE_API_KEY", "moonshotai": "MOONSHOT_API_KEY", "moonshotai-cn": "MOONSHOT_API_KEY",
	"kimi-coding": "KIMI_API_KEY", "kimi-for-coding": "KIMI_API_KEY", "vercel": "AI_GATEWAY_API_KEY", "vercel-ai-gateway": "AI_GATEWAY_API_KEY",
	"huggingface": "HF_TOKEN", "togetherai": "TOGETHER_API_KEY", "fireworks-ai": "FIREWORKS_API_KEY",
}

// KeyVariable is the variable that Pi and OpenCode read the key of a company from.
func KeyVariable(provider string) string {
	if name, ok := keyVariables[provider]; ok {
		return name
	}
	return strings.ToUpper(strings.ReplaceAll(provider, "-", "_")) + "_API_KEY"
}

// Reviewers has the names of the models from the documentation of the vendors, December 2026.
var Reviewers = []Reviewer{
	{Tool: "claude-code", Models: []string{"sonnet", "haiku", "opus"}, Budget: true, Tried: "2.1.358"},
	{Tool: "codex", Models: []string{"gpt-6.2-sol", "gpt-6.3-astra", "gpt-6-luna"}, Tried: "0.180.0"},
	{Tool: "opencode", Providers: anyProvider, Tried: "2.7.0"},
	{Tool: "antigravity", Models: []string{"gemini-4-carbon-medium", "gemini-4-carbon-high", "gemini-3.8-flash-medium"}, Tried: "1.6.6"},
	{Tool: "mistral-vibe", Models: []string{"mistral-large-4-0", "mistral-5-flash"}, Budget: true, Tried: "3.2.10"},
	{Tool: "pi", Providers: anyProvider, Tried: "1.12.0"},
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
