package jobs

import (
	"slices"
	"strings"

	"bulwarkcp/internal/packs/protocol"
)

// LogRow is one number of a log check with what is known about it.
type LogRow struct {
	What   string `json:"what"`
	SiteID int64  `json:"site_id,omitempty"` // 0: the whole server
	Now    int64  `json:"now"`
	Usual  *int64 `json:"usual,omitempty"` // in as many hours; nil when too few days are known
	Rule   string `json:"rule,omitempty"`  // verdict; empty when no rule is about it
}

// logWord explains a number to people. A gauge is the highest value of a day, all others are added up.
type logWord struct {
	What, Title string
	Gauge       bool
}

var logWords = []logWord{
	{What: "ssh_failed_sign_ins", Title: "Failed sign-ins over SSH"},
	{What: "ssh_accepted_sign_ins", Title: "Sign-ins over SSH"},
	{What: "ssh_sources", Title: "Addresses that tried SSH", Gauge: true},
	{What: "ssh_busiest_source_percent", Title: "Share of the busiest address on SSH", Gauge: true},
	{What: "ssh_root_sign_ins", Title: "Sign-ins as root over SSH"},
	{What: "sudo_uses", Title: "Uses of sudo"},
	{What: "sudo_refusals", Title: "Refused uses of sudo"},
	{What: "system_timer_changes", Title: "Changes of system timers"},
	{What: "unit_failures", Title: "Failures of system services"},
	{What: "units_failing_again", Title: "System services that keep failing", Gauge: true},
	{What: "out_of_memory_kills", Title: "Programs ended because memory ran out"},
	{What: "requests", Title: "Requests"},
	{What: "responses_4xx", Title: "Requests refused or not found (4xx)"},
	{What: "responses_5xx", Title: "Server errors (5xx)"},
	{What: "busiest_source_percent", Title: "Share of the busiest address", Gauge: true},
	{What: "attack_path_traversal", Title: "Attempts to read files outside the site"},
	{What: "attack_sql_injection", Title: "Attempts at SQL injection"},
	{What: "attack_hidden_files", Title: "Attempts to read hidden files"},
	{What: "attack_login_guessing", Title: "Attempts to guess a login"},
	{What: "attack_scanners", Title: "Requests of attack tools"},
	{What: "attack_path_traversal_ok", Title: "Attempts to read files outside the site, answered with success"},
	{What: "attack_sql_injection_ok", Title: "Attempts at SQL injection, answered with success"},
	{What: "attack_hidden_files_ok", Title: "Attempts to read hidden files, answered with success"},
	{What: "attack_login_guessing_ok", Title: "Attempts to guess a login, answered with success"},
	{What: "attack_scanners_ok", Title: "Requests of attack tools, answered with success"},
	{What: "errors_php_fatal", Title: "Fatal PHP errors"},
	{What: "errors_upstream_timeout", Title: "Requests that took too long"},
	{What: "errors_permission", Title: "Files the web server may not read"},
	{What: "errors_not_found", Title: "Missing files in the error log"},
	{What: "panel_failed_sign_ins", Title: "Failed sign-ins to the panel"},
	{What: "panel_failed_jobs", Title: "Failed jobs"},
	{What: "blocked_addresses", Title: "Newly blocked addresses"},
	{What: "open_alerts", Title: "Open alerts", Gauge: true},
}

func wordOf(what string) (logWord, bool) {
	i := slices.IndexFunc(logWords, func(w logWord) bool { return w.What == what })
	if i < 0 {
		return logWord{}, false
	}
	return logWords[i], true
}

// LogTitle names a number for people.
func LogTitle(what string) string {
	w, _ := wordOf(what)
	return w.Title
}

// logRule applies when a number reaches least and is times as high as usual. Least is above what the internet does to every server
// in a day, so that small ones stay quiet; times does the same for large ones.
type logRule struct {
	what         string
	least, times int64
	share        int64 // at least this percentage of the site's requests
	verdict      string
	fresh        bool // also while nobody knows what is usual
	mixed        bool // only when most attempts of the kind were refused: a site that answers everything with success gave away nothing
}

// logFacts is what the rules look at. Requests and attempts are those of the same site; nil when unknown.
type logFacts struct {
	now                       int64
	usual, requests, attempts *int64
}

const (
	suspicious = protocol.VerdictSuspicious
	critical   = protocol.VerdictCritical
)

var logRules = []logRule{
	{what: "ssh_failed_sign_ins", least: 10_000, times: 10, verdict: suspicious},
	{what: "ssh_accepted_sign_ins", least: 50, times: 10, verdict: suspicious},
	{what: "ssh_root_sign_ins", least: 1, times: 5, verdict: suspicious},
	{what: "sudo_refusals", least: 10, times: 3, verdict: suspicious, fresh: true},
	{what: "sudo_uses", least: 100, times: 10, verdict: suspicious},
	{what: "system_timer_changes", least: 20, times: 5, verdict: suspicious}, // an update of the system changes some
	{what: "unit_failures", least: 10, times: 3, verdict: suspicious, fresh: true},
	{what: "units_failing_again", least: 1, times: 2, verdict: suspicious, fresh: true},
	{what: "out_of_memory_kills", least: 1, times: 2, verdict: suspicious, fresh: true},
	{what: "out_of_memory_kills", least: 50, times: 10, verdict: critical},
	{what: "requests", least: 100_000, times: 10, verdict: suspicious},
	{what: "responses_4xx", least: 5000, times: 5, share: 50, verdict: suspicious},
	{what: "responses_5xx", least: 100, times: 3, share: 5, verdict: suspicious, fresh: true},
	{what: "responses_5xx", least: 1000, times: 10, share: 1, verdict: suspicious}, // for large sites
	{what: "responses_5xx", least: 1000, times: 10, share: 50, verdict: critical},
	{what: "attack_path_traversal", least: 5000, times: 10, verdict: suspicious},
	{what: "attack_sql_injection", least: 5000, times: 10, verdict: suspicious},
	{what: "attack_hidden_files", least: 5000, times: 10, verdict: suspicious},
	{what: "attack_login_guessing", least: 5000, times: 10, verdict: suspicious},
	{what: "attack_scanners", least: 5000, times: 10, verdict: suspicious},
	// Success proves little: start pages, searches and WordPress's login answer like that whatever they get, and anybody can ask them.
	{what: "attack_hidden_files_ok", least: 1, times: 2, verdict: suspicious, fresh: true, mixed: true},
	{what: "attack_hidden_files_ok", least: 50, times: 10, verdict: suspicious},
	{what: "attack_hidden_files_ok", least: 2000, times: 50, verdict: critical},
	{what: "attack_path_traversal_ok", least: 50, times: 10, verdict: suspicious},
	{what: "attack_path_traversal_ok", least: 2000, times: 50, verdict: critical},
	{what: "attack_sql_injection_ok", least: 200, times: 10, verdict: suspicious},
	{what: "attack_login_guessing_ok", least: 5000, times: 10, verdict: suspicious},
	{what: "attack_scanners_ok", least: 500, times: 10, verdict: suspicious},
	{what: "errors_php_fatal", least: 50, times: 5, verdict: suspicious},
	{what: "errors_upstream_timeout", least: 50, times: 5, verdict: suspicious},
	{what: "errors_permission", least: 200, times: 5, verdict: suspicious},
	{what: "errors_not_found", least: 5000, times: 10, verdict: suspicious},
	{what: "panel_failed_sign_ins", least: 50, times: 5, verdict: suspicious, fresh: true},
	{what: "panel_failed_jobs", least: 10, times: 3, verdict: suspicious}, // the first days have many, such as certificates before the DNS is right
}

func (r logRule) applies(f logFacts) bool {
	switch {
	case f.now < r.least, f.usual == nil && !r.fresh, f.usual != nil && f.now < r.times**f.usual:
		return false
	case r.share > 0 && (f.requests == nil || f.now*100 < r.share**f.requests):
		return false
	case r.mixed && (f.attempts == nil || f.now*2 >= *f.attempts):
		return false
	}
	return true
}

// judge returns "" for a number that no rule is about.
func judge(what string, f logFacts) string {
	verdict := ""
	for _, r := range logRules {
		if r.what != what {
			continue
		}
		verdict = higher(verdict, protocol.VerdictOK)
		if r.applies(f) {
			verdict = higher(verdict, r.verdict)
		}
	}
	return verdict
}

var verdictRank = map[string]int{protocol.VerdictOK: 1, suspicious: 2, critical: 3}

func higher(a, b string) string {
	if verdictRank[b] > verdictRank[a] {
		return b
	}
	return a
}

// judgeAll fills in the verdict of each row and returns the highest one.
func judgeAll(rows []LogRow) string {
	type key struct {
		site int64
		what string
	}
	values := map[key]*int64{}
	for i, r := range rows {
		values[key{r.SiteID, r.What}] = &rows[i].Now
	}
	verdict := protocol.VerdictOK
	for i, r := range rows {
		rows[i].Rule = judge(r.What, logFacts{
			now: r.Now, usual: r.Usual, requests: values[key{r.SiteID, "requests"}], attempts: values[key{r.SiteID, strings.TrimSuffix(r.What, "_ok")}],
		})
		verdict = higher(verdict, rows[i].Rule)
	}
	return verdict
}
