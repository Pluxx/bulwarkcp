package llm

import (
	"regexp"
	"strings"

	"bulwarkcp/internal/packs/protocol"
)

// IDs of the providers.
const (
	Anthropic = "anthropic"
	Google    = "google"
	OpenAI    = "openai"
	Mistral   = "mistral"
	DeepSeek  = "deepseek"
	Own       = "own"
)

// Formats of an own server.
const (
	formatAnthropic = "anthropic"
	formatChat      = "chat"
)

const regionEU = "eu"

// host is an address of a provider, and by how much it is dearer than the usual one.
type host struct {
	url    string
	factor float64
}

var hosts = map[string]map[string]host{
	Anthropic: {"": {"https://api.anthropic.com", 1}},
	Google:    {"": {"https://generativelanguage.googleapis.com", 1}},
	OpenAI:    {"": {"https://api.openai.com", 1}, regionEU: {"https://eu.api.openai.com", 1.1}},
	Mistral:   {"": {"https://api.mistral.ai", 1}, regionEU: {"https://api.eu.mistral.ai", 1.1}},
	DeepSeek:  {"": {"https://api.deepseek.com", 1}},
}

// price in US dollars for a million tokens. Cached tokens cost a share of the input price.
type price struct {
	input, output         float64
	cacheRead, cacheWrite float64
	long                  int64 // tokens of a prompt, above which the whole request costs more; 0 for never
	longInput, longOutput float64
}

type model struct {
	id, name string
	price    price
	notice   string
}

const retention = "This model requires Anthropic to keep the data for 30 days."

// Prices as published on December 25, 2026.
var models = map[string][]model{
	Anthropic: {
		{"claude-opus-5-6", "Claude Opus 5.6", price{input: 4, output: 20, cacheRead: .05, cacheWrite: 1.25}, retention},
		{"claude-sonnet-5-6", "Claude Sonnet 5.6", price{input: 2, output: 10, cacheRead: .05, cacheWrite: 1.25}, ""},
		{"claude-haiku-5-5", "Claude Haiku 5.5", price{input: .1, output: .5, cacheRead: .1, cacheWrite: 1.25, long: 100_000, longInput: 5, longOutput: 5}, ""},
		{"claude-fable-5-2", "Claude Fable 5.2", price{input: 8, output: 40, cacheRead: .025, cacheWrite: 1.25}, retention},
	},
	Google: {
		{"gemini-helium", "Gemini Helium", price{input: 1.5, output: 7.5, cacheRead: .05}, ""},
		{"gemini-4-hydrogen", "Gemini 4 Hydrogen", price{input: 1.5, output: 7.5, cacheRead: .05}, ""},
		// Both cost half of this until December 31, 2026.
		{"gemini-3.8-flash", "Gemini 3.8 Flash", price{input: 1.5, output: 7.5, cacheRead: .1}, ""},
		{"gemini-3.6-flash", "Gemini 3.6 Flash", price{input: 1.5, output: 7.5, cacheRead: .1}, ""},
		{"gemini-3.5-flash-lite", "Gemini 3.5 Flash-Lite", price{input: .3, output: 2.5, cacheRead: .1}, ""},
	},
	OpenAI: {
		{"gpt-6.1-terra", "GPT-6.1 Terra", gpt(1, 5), ""},
		{"gpt-6-luna", "GPT-6 Luna", gpt(.1, .5), ""},
		{"gpt-6.3-astra", "GPT-6.3 Astra", gpt(8, 40), ""},
	},
	Mistral: {
		{"mistral-large-4-0", "Mistral Large 4", price{input: .7, output: 2.1, cacheRead: .1}, ""},
		// The price list has no price for its text from the cache, so that counts in full: rather too much than too little.
		{"mistral-small-2603", "Mistral Small 4", price{input: .15, output: .6, cacheRead: 1}, ""},
	},
	// The prices of peak hours. At other times it is half.
	DeepSeek: {
		{"deepseek-v4-pro", "DeepSeek V4 Pro", price{input: 1.32, output: 3.96, cacheRead: .0334}, ""},
		{"deepseek-flash", "DeepSeek Flash", price{input: .3, output: 1.2, cacheRead: .02}, ""},
	},
}

func gpt(input, output float64) price {
	cacheRead := .05
	if input < 1 {
		cacheRead = .1
	}
	return price{input: input, output: output, cacheRead: cacheRead, cacheWrite: 1.25, long: 272_000, longInput: 2, longOutput: 1.5}
}

// unknown is the price of a model that isn't listed: more than any other, so that the budget is never passed unnoticed.
var unknown = price{input: 10, output: 50, cacheRead: .1, cacheWrite: 1.25, long: 200_000, longInput: 2, longOutput: 1.5}

// dated is the end of a name that stands for the same model on a certain day. Any other end may be another, dearer model.
var dated = regexp.MustCompile(`^-20[0-9]{2}(-?)[01][0-9](-?)[0-3][0-9]$`)

func priceOf(provider, id string) price {
	if m := find(provider, id); m != nil {
		return m.price
	}
	return unknown
}

func find(provider, id string) *model {
	for i, m := range models[provider] {
		if rest, ok := strings.CutPrefix(id, m.id); ok && (rest == "" || dated.MatchString(rest)) {
			return &models[provider][i]
		}
	}
	return nil
}

var providers = []protocol.Provider{
	{
		ID: Anthropic, Name: "Anthropic (Claude)", Company: "Anthropic PBC", Country: "USA", NeedsKey: true, KeyURL: "https://platform.claude.com/settings/keys",
		DefaultModel: "claude-opus-5-6", SmallModel: "claude-haiku-5-5",
		Notice: "The data goes to Anthropic, a company in the USA. Its terms for the API decide how long it is kept there; some models require 30 days. " +
			"When a model declines a question for safety reasons, another Claude model may answer it.",
	},
	{
		ID: Google, Name: "Google (Gemini)", Company: "Google LLC", Country: "USA", NeedsKey: true, KeyURL: "https://aistudio.google.com/api-keys",
		DefaultModel: "gemini-helium", SmallModel: "gemini-3.5-flash-lite",
		Notice: "The data goes to Google, a company in the USA. Use the key of a project with billing: Google may use what is sent to a free project to " +
			"improve its products, and people may read it. In the European Economic Area, Switzerland and the United Kingdom a project with billing is " +
			"required by Google's terms. With billing, Google says that it doesn't use the data for improvement and logs it for a limited time to find abuse.",
	},
	{
		ID: OpenAI, Name: "OpenAI (GPT)", Company: "OpenAI", Country: "USA", NeedsKey: true, KeyURL: "https://platform.openai.com/api-keys",
		DefaultModel: "gpt-6.1-terra", SmallModel: "gpt-6-luna",
		Regions: []protocol.Choice{{ID: regionEU, Name: "In Europe", Notice: "Works only with the key of a project that was created in OpenAI's European region. Costs 10 % more."}},
		Notice: "The data goes to OpenAI, a company in the USA. OpenAI says that it doesn't train on data from the API unless you allow it, and that it keeps " +
			"logs to find abuse for up to 30 days.",
	},
	{
		ID: Mistral, Name: "Mistral", Company: "Mistral AI", Country: "France", NeedsKey: true, KeyURL: "https://console.mistral.ai/api-keys",
		DefaultModel: "mistral-large-4-0", SmallModel: "mistral-small-2603",
		Regions: []protocol.Choice{{ID: regionEU, Name: "Europe only", Notice: "The models run in the EU or EFTA. Costs 10 % more."}},
		Notice: "The data goes to Mistral AI, a company in France. We couldn't confirm whether Mistral trains models on data from the API by default, or how " +
			"long it is kept. Check the privacy settings of your Mistral account.",
	},
	{
		ID: DeepSeek, Name: "DeepSeek", Company: "Hangzhou DeepSeek", Country: "China", NeedsKey: true, KeyURL: "https://platform.deepseek.com/api_keys",
		DefaultModel: "deepseek-v4-pro", SmallModel: "deepseek-flash",
		Notice: "The data goes to DeepSeek, a company in Hangzhou, China. We couldn't confirm where it is stored, how long it is kept, or whether it is used to " +
			"train models.",
	},
	{
		ID: Own, Name: "Your own server", Company: "You", Country: "Where your server is", Own: true,
		Formats: []protocol.Choice{
			{ID: formatAnthropic, Name: "Anthropic Messages"},
			{ID: formatChat, Name: "OpenAI chat completions"},
		},
		Notice: "The data goes to the server whose address you enter. Whoever runs it decides what happens there.",
	},
}

func describe() []protocol.Provider {
	out := make([]protocol.Provider, len(providers))
	for i, p := range providers {
		for _, m := range models[p.ID] {
			p.Models = append(p.Models, protocol.Model{ID: m.id, Name: m.name, Input: m.price.input, Output: m.price.output, Notice: m.notice})
		}
		out[i] = p
	}
	return out
}
