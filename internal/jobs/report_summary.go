package jobs

import (
	"context"
	"regexp"
	"strings"
	"time"

	"bulwarkcp/internal/packs/protocol"
	"bulwarkcp/internal/redact"
)

const (
	summaryLength = 600
	summaryLimit  = 2 * time.Minute
)

// reportSummary puts the report into a few plain sentences, when an owner switched that on. The report goes out without
// it, too: whatever fails here is only logged.
func reportSummary(ctx context.Context, d *Deps, text string) string {
	c, err := LoadAIConfig(ctx, d.Store)
	if err != nil || !c.Summary {
		return ""
	}
	payer := AISpender{Store: d.Store, Purpose: ForAssistant, Pin: c.Pin(c.Provider, c.ModelFor(true))}
	if payer.Check(ctx) != nil {
		return ""
	}
	summary, err := summarize(ctx, d, c, payer, text)
	if err != nil {
		d.Log.Warn("summary of the report", "error", err)
		return ""
	}
	return summary
}

func summarize(ctx context.Context, d *Deps, c AIConfig, payer AISpender, text string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, summaryLimit)
	defer cancel()
	client, err := d.module().Client(ctx, d.Store, d.Agent, d.Box, c, payer.Pin)
	if err != nil {
		return "", err
	}
	m := new(redact.Masker)
	value, err := client.Fill(ctx, protocol.Fill{Task: protocol.TaskReportSummary, Input: m.Text(text)}, payer.Spend)
	if err != nil {
		return "", err
	}
	summary, err := protocol.ParseSummary(value)
	if err != nil {
		return "", err
	}
	return clip(plainAnswer(m.Restore(redact.Clean(summary)), text), summaryLength), nil
}

// Channels turn addresses into links, so an answer can only name those that were in what the model read.
var address = regexp.MustCompile(`(?i)(?:[a-z][a-z0-9+.-]*:/*)?(?:[\p{L}\p{N}_@-]+[.。．｡])+\p{L}{2,}(?::\d+)?(?:/[^\s)\]]*)?|(?:\d{1,3}\.){3}\d{1,3}(?::\d+)?/[^\s)\]]*|\b(?:tel|sms|mailto|data|javascript):[^\s)\]]+|[a-z][a-z0-9+.-]*://[^\s)\]]*`)

func plainAnswer(answer, read string) string {
	whole := func(found string) string { return strings.TrimRight(found, ".,;:!?'\"") } // without the end of a sentence
	known := map[string]bool{}
	for _, found := range address.FindAllString(read, -1) {
		known[whole(found)] = true
	}
	return strings.TrimSpace(address.ReplaceAllStringFunc(answer, func(found string) string {
		if known[whole(found)] {
			return found
		}
		return "[address removed]"
	}))
}
