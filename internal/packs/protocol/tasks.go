package protocol

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	MaxLogRows  = 400
	MaxFindings = 8
	MaxNote     = 200 // characters
	MaxSummary  = 600 // characters the model is asked to stay below; the panel cuts off the rest
)

// Verdicts, from the lowest to the highest.
const (
	VerdictOK         = "ok"
	VerdictSuspicious = "suspicious"
	VerdictCritical   = "critical"
)

// LogTable is all that a provider learns about the logs. It can hold numbers and fixed words, but no text of others.
type LogTable struct {
	Hours int      `json:"hours"` // that Now covers
	Days  int      `json:"days"`  // before that, from which Usual comes
	Rows  []LogRow `json:"rows"`
}

type LogRow struct {
	ID    string `json:"id"`            // r1, r2, …
	Site  int    `json:"site,omitzero"` // 0 for the whole server
	What  string `json:"what"`          // one of LogWords or PanelWords
	Now   int64  `json:"now"`
	Usual *int64 `json:"usual,omitzero"` // in as many hours; nil when nothing is known yet
	Rule  string `json:"rule,omitzero"`  // verdict of the panel's own rules
}

type LogVerdict struct {
	Verdict  string       `json:"verdict"`
	Findings []LogFinding `json:"findings"`
}

type LogFinding struct {
	Rows []string `json:"rows"`
	Note string   `json:"note"`
}

type Summary struct {
	Summary string `json:"summary"`
}

// LogWords are the numbers of the agent (logs.summary in spec/agent/ops.yaml), PanelWords those the panel counts itself. A row
// can be about nothing else. The model reads them, so a word has to explain itself.
var (
	LogWords = []string{
		"ssh_failed_sign_ins", "ssh_accepted_sign_ins", "ssh_sources", "ssh_busiest_source_percent", "ssh_root_sign_ins",
		"sudo_uses", "sudo_refusals", "system_timer_changes", "unit_failures", "units_failing_again", "out_of_memory_kills",
		"requests", "responses_4xx", "responses_5xx", "busiest_source_percent",
		"attack_path_traversal", "attack_sql_injection", "attack_hidden_files", "attack_login_guessing", "attack_scanners",
		"attack_path_traversal_ok", "attack_sql_injection_ok", "attack_hidden_files_ok", "attack_login_guessing_ok", "attack_scanners_ok",
		"errors_php_fatal", "errors_upstream_timeout", "errors_permission", "errors_not_found",
	}
	PanelWords = []string{"ssh_new_networks", "panel_failed_sign_ins", "panel_failed_jobs", "blocked_addresses", "open_alerts"}
)

func (t *LogTable) check() error {
	if t.Hours < 1 || t.Hours > 24*31 || t.Days < 0 || t.Days > 366 || len(t.Rows) == 0 || len(t.Rows) > MaxLogRows {
		return errors.New("log: outside the limits")
	}
	seen := map[string]bool{}
	for i, r := range t.Rows {
		switch {
		case !rowID.MatchString(r.ID) || seen[r.ID]:
			return fmt.Errorf("log: row %d has a wrong id", i)
		case !slices.Contains(LogWords, r.What) && !slices.Contains(PanelWords, r.What):
			return fmt.Errorf("log: row %d is about an unknown word", i)
		case r.Site < 0 || r.Now < 0 || r.Usual != nil && *r.Usual < 0:
			return fmt.Errorf("log: row %d has a negative number", i)
		case r.Rule != "" && !isVerdict(r.Rule):
			return fmt.Errorf("log: row %d has an unknown verdict", i)
		}
		seen[r.ID] = true
	}
	return nil
}

func isVerdict(s string) bool {
	return s == VerdictOK || s == VerdictSuspicious || s == VerdictCritical
}

// ParseLogVerdict reads the Value of a log check and makes sure that it only speaks about rows of the table.
func ParseLogVerdict(value json.RawMessage, table *LogTable) (v LogVerdict, err error) {
	if table == nil {
		return LogVerdict{}, errors.New("read the verdict: without a table")
	}
	if err := decode(value, &v); err != nil {
		return LogVerdict{}, fmt.Errorf("read the verdict: %w", err)
	}
	if !isVerdict(v.Verdict) || len(v.Findings) > MaxFindings || (v.Verdict == VerdictOK) != (len(v.Findings) == 0) {
		return LogVerdict{}, errors.New("read the verdict: outside the limits")
	}
	for i, f := range v.Findings {
		if len(f.Rows) == 0 || len(f.Rows) > len(table.Rows) {
			return LogVerdict{}, fmt.Errorf("read the verdict: finding %d has no rows or too many", i)
		}
		for n, id := range f.Rows {
			if slices.Contains(f.Rows[:n], id) {
				return LogVerdict{}, fmt.Errorf("read the verdict: finding %d names a row twice", i)
			}
			if !slices.ContainsFunc(table.Rows, func(r LogRow) bool { return r.ID == id }) {
				return LogVerdict{}, fmt.Errorf("read the verdict: finding %d is about a row that doesn't exist", i)
			}
		}
		if !plainText(f.Note, MaxNote) {
			return LogVerdict{}, fmt.Errorf("read the verdict: finding %d has a wrong note", i)
		}
	}
	return v, nil
}

// ParseSummary reads the Value of a report summary.
func ParseSummary(value json.RawMessage) (string, error) {
	var s Summary
	if err := decode(value, &s); err != nil {
		return "", fmt.Errorf("read the summary: %w", err)
	}
	if s.Summary = strings.TrimSpace(s.Summary); !plainText(s.Summary, 4*MaxSummary) {
		return "", errors.New("read the summary: empty, too long or not plain text")
	}
	return s.Summary, nil
}

// plainText has something to read, at most limit characters and no control or invisible formatting characters.
func plainText(s string, limit int) bool {
	odd := func(r rune) bool { return r != '\n' && (unicode.IsControl(r) || unicode.Is(unicode.Cf, r)) }
	return strings.TrimSpace(s) != "" && utf8.RuneCountInString(s) <= limit && !strings.ContainsFunc(s, odd)
}
