package jobs

import (
	"context"
	"fmt"
	"strings"

	"bulwarkcp/internal/clock"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/packs/protocol"
	"bulwarkcp/internal/store/db"
)

// reportLogCheck describes the worst check since the last report, the newest of several. It is empty without any.
func reportLogCheck(ctx context.Context, d *Deps, since int64) (string, error) {
	if !features.Enabled(ctx, d.Store, logCheckFeature) {
		return "", nil
	}
	checks, err := d.Store.CountLogChecks(ctx, since)
	if err != nil {
		return "", fmt.Errorf("count the log checks: %w", err)
	}
	if checks == 0 {
		return "Log check: none since then\n", nil
	}
	worst, err := d.Store.WorstLogCheck(ctx, since)
	if err != nil {
		return "", fmt.Errorf("read the worst log check: %w", err)
	}
	return describeLogCheck(ctx, d, worst, checks)
}

func describeLogCheck(ctx context.Context, d *Deps, check db.LogCheck, checks int64) (string, error) {
	names, err := siteNames(ctx, d.Store)
	if err != nil {
		return "", err
	}
	rows, err := LogRowsOf(check)
	if err != nil {
		return "", err
	}
	answer, err := LogAIOf(check)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Log check: %s", check.Verdict)
	if checks > 1 {
		fmt.Fprintf(&b, " at %s, the worst of %d", clock.At(check.At).Format("2006-01-02 15:04"), checks)
	}
	b.WriteString("\n")
	left := reportLines
	for _, verdict := range []string{critical, suspicious} {
		for _, r := range rows {
			if r.Rule == verdict && left > 0 {
				b.WriteString("- " + r.line(names) + "\n")
				left--
			}
		}
	}
	switch check.AiState {
	case logAIFailed:
		b.WriteString("- The AI didn't answer: " + answer.Message + "\n")
	case logAIDone:
		if answer.Verdict != protocol.VerdictOK {
			for _, f := range answer.Findings[:min(len(answer.Findings), 2)] {
				b.WriteString("- The AI wrote: " + f.Note + "\n")
			}
		}
	}
	return b.String(), nil
}
