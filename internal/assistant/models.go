package assistant

import "strings"

// Model is one that the settings offer. Prices are US dollars for a million tokens, as published in December 2026.
type Model struct {
	ID, Name      string
	Input, Output float64
	CacheRead     float64 // share of the input price
}

var Models = []Model{
	{DefaultModel, "Claude Opus 5.6", 4, 20, .05},
	{"claude-sonnet-5-6", "Claude Sonnet 5.6", 2, 10, .05},
	{"claude-haiku-5-5", "Claude Haiku 5.5", .1, .5, .1},
	{"claude-fable-5-2", "Claude Fable 5.2", 8, 40, .025},
}

const (
	cacheWrite  = 1.25    // of the input price, for the five minutes used here
	haikuCheap  = 100_000 // tokens of a prompt, above which Haiku 5.5 costs five times as much
	haikuFactor = 5
)

// price of a model. An unknown one counts as the dearest, so that the budget is never passed unnoticed.
func price(model string) Model {
	for _, m := range Models {
		if m.ID == model || strings.HasPrefix(model, m.ID+"-") {
			return m
		}
	}
	return Model{Input: 10, Output: 50, CacheRead: .1}
}

// cost in millionths of a dollar.
func cost(model string, input, written, read, output int64) int64 {
	p := price(model)
	total := p.Input*(float64(input)+cacheWrite*float64(written)+p.CacheRead*float64(read)) + p.Output*float64(output)
	if strings.HasPrefix(model, "claude-haiku-5-5") && input+written+read > haikuCheap {
		total *= haikuFactor
	}
	return int64(total + .5)
}
