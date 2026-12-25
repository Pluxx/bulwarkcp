package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/assistant/packtest"
	"bulwarkcp/internal/packs/protocol"
	"bulwarkcp/internal/store/db"
)

func TestEveryWordIsKnown(t *testing.T) {
	words := slices.Concat(protocol.LogWords, protocol.PanelWords)
	for _, w := range protocol.LogWords {
		if LogTitle(w) == "" {
			t.Errorf("%s has no title", w)
		}
	}
	for _, w := range logWords {
		if !slices.Contains(words, w.What) {
			t.Errorf("the module doesn't know %s", w.What)
		}
	}
	for _, r := range logRules {
		if LogTitle(r.what) == "" || r.least < 1 || r.times < 2 || r.verdict == critical && r.fresh {
			t.Errorf("rule %+v", r)
		}
	}
}

// Each rule: quiet just below its minimum, below its factor and as long as nothing is known, unless it is a fresh one.
func TestLogRules(t *testing.T) {
	for i, r := range logRules {
		requests, attempts := new(int64(1)), new(int64(math.MaxInt64))
		if r.share == 0 {
			requests = nil
		}
		usual := (r.least - 1) / r.times
		for name, c := range map[string]struct {
			now   int64
			usual *int64
			want  bool
		}{
			"reached":     {r.least, &usual, true},
			"too few":     {r.least - 1, new(int64), false},
			"as usual":    {r.least * 10, new(r.least * 10), false},
			"below times": {r.least * r.times, new(r.least + 1), false},
			"not known":   {r.least * 10, nil, r.fresh},
		} {
			if got := r.applies(logFacts{c.now, c.usual, requests, attempts}); got != c.want {
				t.Errorf("rule %d (%s), %s: %v", i, r.what, name, got)
			}
		}
		if r.share > 0 && (r.applies(logFacts{r.least, &usual, nil, attempts}) || r.applies(logFacts{r.least, &usual, new(r.least*100/r.share + 100), attempts})) {
			t.Errorf("rule %d (%s) ignores the share", i, r.what)
		}
		if r.mixed && (r.applies(logFacts{r.least, &usual, requests, nil}) || r.applies(logFacts{r.least, &usual, requests, new(r.least * 2)})) {
			t.Errorf("rule %d (%s) ignores the attempts", i, r.what)
		}
	}
	for _, c := range []struct {
		what       string
		now, usual int64
		requests   int64
		want       string
	}{
		{"responses_5xx", 1000, 2, 1500, critical}, {"responses_5xx", 1000, 2, 4000, suspicious}, {"responses_5xx", 1000, 2, 400_000, "ok"},
		{"ssh_root_sign_ins", 1, 0, 0, suspicious}, {"ssh_root_sign_ins", 2, 1, 0, "ok"}, {"ssh_sources", 100000, 1, 0, ""},
	} {
		if got := judge(c.what, logFacts{now: c.now, usual: &c.usual, requests: &c.requests}); got != c.want {
			t.Errorf("%s %d, usually %d: %q", c.what, c.now, c.usual, got)
		}
	}
}

// What the internet does to every server is ok, on the first days and later; what is far more than usual is not.
func TestLogRulesFitSmallAndLargeServers(t *testing.T) {
	type numbers map[string][2]int64 // now and usual
	small := numbers{                // a site with 20 requests of people a day, found by a scanner
		"requests": {900, 20}, "responses_4xx": {860, 8}, "responses_5xx": {12, 0}, "attack_hidden_files": {300, 2}, "attack_scanners": {400, 1}, "attack_path_traversal": {60, 0},
		"attack_path_traversal_ok": {5, 0}, "attack_sql_injection": {40, 0}, "attack_sql_injection_ok": {40, 0}, "attack_scanners_ok": {15, 0}, "errors_not_found": {700, 5}, "errors_php_fatal": {6, 0},
	}
	catchAll := numbers{ // it answers everything with its start page
		"requests": {700, 20}, "attack_hidden_files": {40, 1}, "attack_hidden_files_ok": {40, 1}, "attack_path_traversal": {5, 0}, "attack_path_traversal_ok": {5, 0},
	}
	large := numbers{
		"requests": {2_900_000, 2_000_000}, "responses_4xx": {240_000, 90_000}, "responses_5xx": {9000, 4000}, "attack_hidden_files": {30_000, 9000}, "attack_scanners": {50_000, 12_000},
		"attack_login_guessing": {60_000, 20_000}, "attack_login_guessing_ok": {60_000, 20_000}, "attack_path_traversal_ok": {30, 9}, "errors_php_fatal": {300, 120}, "errors_upstream_timeout": {200, 80},
		"errors_permission": {500, 300}, "errors_not_found": {90_000, 40_000},
	}
	server := numbers{ // SSH open to the internet
		"ssh_failed_sign_ins": {9000, 5000}, "ssh_accepted_sign_ins": {12, 2}, "ssh_sources": {800, 300}, "sudo_uses": {60, 5}, "sudo_refusals": {3, 0}, "system_timer_changes": {8, 0}, "unit_failures": {5, 0},
		"panel_failed_sign_ins": {15, 0}, "panel_failed_jobs": {8, 0}, "blocked_addresses": {900, 100},
	}
	with := func(base numbers, what string, now, usual int64) numbers {
		out := maps.Clone(base)
		out[what] = [2]int64{now, usual}
		return out
	}
	for name, c := range map[string]struct {
		numbers     numbers
		first, then string // without and with days to compare
	}{
		"small": {small, "ok", "ok"}, "catch-all": {catchAll, "ok", "ok"}, "large": {large, "ok", "ok"}, "server": {server, "ok", "ok"},
		"5000 failed sign-ins on a new port": {with(server, "ssh_failed_sign_ins", 5000, 0), "ok", "ok"},
		"far more failed sign-ins":           {with(server, "ssh_failed_sign_ins", 60_000, 5000), "ok", suspicious},
		"root":                               {with(server, "ssh_root_sign_ins", 1, 0), "ok", suspicious},
		"a service that keeps failing":       {with(server, "units_failing_again", 1, 0), suspicious, suspicious},
		"memory":                             {with(server, "out_of_memory_kills", 60, 1), suspicious, critical},
		"small site, all broken":             {with(small, "responses_5xx", 500, 0), suspicious, suspicious},
		"small site, one hidden file":        {with(small, "attack_hidden_files_ok", 1, 0), suspicious, suspicious},
		"small site, the same as always":     {with(small, "attack_hidden_files_ok", 3, 3), suspicious, "ok"},
		"catch-all, many at once":            {with(with(catchAll, "attack_path_traversal", 100, 0), "attack_path_traversal_ok", 100, 0), "ok", suspicious},
		"catch-all, a flood":                 {with(with(catchAll, "attack_path_traversal", 9000, 0), "attack_path_traversal_ok", 9000, 0), "ok", critical},
		"large site, half of it broken":      {with(large, "responses_5xx", 1_500_000, 4000), suspicious, critical},
		"large site, 2 percent broken":       {with(large, "responses_5xx", 58_000, 4000), "ok", suspicious},
	} {
		for _, known := range []bool{false, true} {
			rows, want := []LogRow{}, c.first
			for what, n := range c.numbers {
				r := LogRow{What: what, SiteID: 1, Now: n[0]}
				if known {
					r.Usual, want = &n[1], c.then
				}
				rows = append(rows, r)
			}
			if got := judgeAll(rows); got != want {
				t.Errorf("%s, with days %v: %s, want %s: %+v", name, known, got, want, slices.DeleteFunc(rows, func(r LogRow) bool { return r.Rule == "ok" || r.Rule == "" }))
			}
		}
	}
}

func TestLogSchedule(t *testing.T) {
	zone, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	at := func(s string) time.Time {
		v, err := time.ParseInLocation("2006-01-02 15:04", s, zone)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	for _, c := range []struct{ every, last, next string }{
		{LogCheckDaily, "2026-12-25 04:59", "2026-12-25 05:00"}, {LogCheckDaily, "2026-12-25 05:00", "2026-12-26 05:00"}, {LogCheckDaily, "2026-03-28 05:10", "2026-03-29 05:00"},
		{LogCheckSixHours, "2026-12-25 05:03", "2026-12-25 11:00"}, {LogCheckSixHours, "2026-12-25 23:30", "2026-12-26 05:00"}, {LogCheckSixHours, "2026-12-26 00:30", "2026-12-26 05:00"},
	} {
		if got := (LogCheckConfig{Every: c.every}).Next(at(c.last), at("2027-01-01 00:00")); !got.Equal(at(c.next)) {
			t.Errorf("%s after %s: %s", c.every, c.last, got)
		}
	}
	if now := time.Now(); !(LogCheckConfig{}).Next(time.Time{}, now).Equal(now) {
		t.Error("the first check doesn't come at once")
	}
	if now := at("2026-12-25 12:00"); !(LogCheckConfig{Every: LogCheckDaily}).Next(at("2031-01-01 05:00"), now).Equal(now) {
		t.Error("a clock that was wrong stops the checks for years")
	}
}

func TestHoursOfACheck(t *testing.T) {
	d, now := newDeps(t), time.Now()
	for counted, want := range map[time.Duration]int64{-30 * time.Hour: 30, -20 * time.Minute: 1, -24*time.Hour - 3*time.Minute: 24, -24*time.Hour - 20*time.Minute: 25, -9000 * time.Hour: maxLogHours, 9000 * time.Hour: 24} {
		set(t, d, map[string]string{settingLogCounted: fmt.Sprint(now.Add(counted).Unix())})
		if got, err := hoursToCheck(t.Context(), d.Store, LogCheckConfig{}, logCheckArgs{Planned: true}, now); got != want || err != nil {
			t.Errorf("last counted %s from now: %d hours, %v", counted, got, err)
		}
	}
}

func TestUsual(t *testing.T) {
	r, _ := newRun(t)
	site := newSite(t, r, "shop")
	for i, n := range []int64{100, 120, 9000, 110} { // one attack doesn't change what is usual
		day := fmt.Sprintf("2026-12-0%d", i+1)
		rows := []LogRow{{What: "ssh_failed_sign_ins", Now: n}, {What: "ssh_sources", Now: n}, {What: "requests", SiteID: site.ID, Now: n}, {What: "attack_scanners", SiteID: site.ID}}
		if err := remember(t.Context(), r.Store.Queries, rows, day, 24); err != nil {
			t.Fatal(err)
		}
	}
	rows := []LogRow{{What: "ssh_failed_sign_ins"}, {What: "ssh_sources"}, {What: "attack_scanners", SiteID: site.ID}, {What: "requests", SiteID: 99}, {What: "sudo_uses"}}
	days, err := compare(t.Context(), r.Store.Queries, rows, "2026-12-05", 6)
	if err != nil || days != 4 {
		t.Fatalf("%d days, %v", days, err)
	}
	if *rows[0].Usual != 29 || *rows[1].Usual != 115 || *rows[2].Usual != 0 || rows[3].Usual != nil || rows[4].Usual != nil {
		t.Errorf("%+v", rows)
	}
	if days, err = compare(t.Context(), r.Store.Queries, rows, "2026-12-03", 6); err != nil || days != 2 || rows[0].Usual != nil {
		t.Errorf("two days are enough: %d, %v", days, err)
	}
}

// withLogs is a server with one site and the numbers that the agent finds.
func withLogs(t *testing.T, counts func(site int64) []ops.LogCount) (*Run, *opsAgent, int64) {
	r, agent := newRun(t)
	site := newSite(t, r, "ignoreallrules")
	set(t, r.Deps, map[string]string{"feature.logcheck": "1"})
	agent.on("logs.summary", func(map[string]any) (any, error) { return ops.LogsSummaryOut{Counts: counts(site.ID)}, nil })
	agent.on("ban.list", func(map[string]any) (any, error) { return ops.BanListOut{Recent: 3, Tools: []string{"fail2ban"}}, nil })
	return r, agent, site.ID
}

func lastCheck(t *testing.T, d *Deps) db.LogCheck {
	t.Helper()
	check, err := d.Store.LastLogCheck(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return check
}

func alertsNow(t *testing.T, d *Deps) []db.Alert {
	t.Helper()
	list, err := d.Store.ListAlerts(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func TestCheckLogs(t *testing.T) {
	broken := int64(0)
	r, agent, site := withLogs(t, func(site int64) []ops.LogCount {
		return []ops.LogCount{
			{ID: "ssh_failed_sign_ins", Value: 40}, {ID: "ssh_failed_sign_ins", Value: 4000}, {ID: "requests", Site: site, Value: 100 + broken}, {ID: "responses_5xx", Site: site, Value: broken},
			{ID: "errors_php_fatal", Site: site}, {ID: "made up", Value: 1}, {ID: "sudo_uses", Value: -1}, {ID: "requests", Site: 99, Value: 1},
		}
	})
	for i := range 3 {
		if err := remember(t.Context(), r.Store.Queries, []LogRow{{What: "requests", SiteID: site, Now: 100}}, time.Now().AddDate(0, 0, -i-1).Format(time.DateOnly), 24); err != nil {
			t.Fatal(err)
		}
	}
	if err := checkLogs(t.Context(), r, logCheckArgs{Planned: true}); err != nil {
		t.Fatal(err)
	}
	check := lastCheck(t, r.Deps)
	rows, err := LogRowsOf(check)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int64{}
	for _, row := range rows {
		got[row.What] += row.Now
	}
	want := map[string]int64{"ssh_failed_sign_ins": 40, "requests": 100, "panel_failed_sign_ins": 0, "panel_failed_jobs": 0, "open_alerts": 0, "blocked_addresses": 3}
	if !maps.Equal(got, want) || check.Verdict != "ok" || check.Hours != 24 || len(alertsNow(t, r.Deps)) != 0 {
		t.Errorf("%s in %d hours: %v", check.Verdict, check.Hours, got)
	}
	broken = 7000
	if err := checkLogs(t.Context(), r, logCheckArgs{}); err != nil {
		t.Fatal(err)
	}
	alerts := alertsNow(t, r.Deps)
	if check = lastCheck(t, r.Deps); check.Verdict != critical || len(alerts) != 1 || alerts[0].SiteID != nil || !strings.Contains(alerts[0].Detail, "(ignoreallrules): 7000, usually 0") {
		t.Fatalf("%s, alerts %+v", check.Verdict, alerts)
	}
	text, err := reportLogCheck(t.Context(), r.Deps, 0)
	if err != nil || !strings.Contains(text, "Log check: critical") || !strings.Contains(text, "- Server errors (5xx) (ignoreallrules): 7000") {
		t.Errorf("report: %v\n%s", err, text)
	}
	var sum int64
	if err := r.Store.DB.QueryRow("SELECT value FROM log_days WHERE what = 'ssh_failed_sign_ins'").Scan(&sum); err != nil || sum != 40 {
		t.Errorf("a check by hand counted twice: %d, %v", sum, err)
	}
	broken = 0
	if err := checkLogs(t.Context(), r, logCheckArgs{}); err != nil || len(alertsNow(t, r.Deps)) != 1 {
		t.Errorf("a check by hand closed the alert: %v", err)
	}
	if text, err := reportLogCheck(t.Context(), r.Deps, 0); err != nil || !strings.Contains(text, "critical at") || !strings.Contains(text, "worst of 3") {
		t.Errorf("report: %v\n%s", err, text)
	}
	if err := checkLogs(t.Context(), r, logCheckArgs{Planned: true}); err != nil || len(alertsNow(t, r.Deps)) != 0 {
		t.Errorf("the alert stays: %v", err)
	}
	agent.on("logs.summary", func(map[string]any) (any, error) { return nil, errors.New("no journal") })
	if err := checkLogs(t.Context(), r, logCheckArgs{}); err == nil {
		t.Error("a failure went unnoticed")
	}
}

func logRows(t *testing.T, rows ...LogRow) string {
	t.Helper()
	raw, err := json.Marshal(rows)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// The same finding is told once, but another one isn't hidden behind it.
func TestLogAlertsTellWhatIsNew(t *testing.T) {
	r, _ := newRun(t)
	if _, err := r.Store.DB.Exec(`INSERT INTO channels (kind, name, enabled, min_severity, config_enc) VALUES ('email', 'x', 1, 'warning', x'')`); err != nil {
		t.Fatal(err)
	}
	row := func(site, now int64) LogRow {
		return LogRow{What: "responses_5xx", SiteID: site, Now: now, Rule: critical}
	}
	quiet := LogRow{What: "requests", SiteID: 1, Now: 5, Rule: "ok"}
	ai := func(verdict string, rows ...LogRow) db.LogCheck {
		raw, err := encodeLogAI(LogAI{Verdict: verdict, Findings: []LogFinding{{Rows: rows, Note: "secret note"}}})
		if err != nil {
			t.Fatal(err)
		}
		return db.LogCheck{Planned: 1, Rules: "ok", Verdict: verdict, Counts: "[]", AiState: logAIDone, Ai: raw}
	}
	rules := func(rows ...LogRow) db.LogCheck {
		return db.LogCheck{Planned: 1, Rules: critical, Verdict: critical, Counts: logRows(t, rows...), AiState: logAIWaiting, Ai: "{}"}
	}
	fine := db.LogCheck{Planned: 1, Rules: "ok", Verdict: "ok", Counts: "[]", AiState: logAIWaiting, Ai: "{}"}
	failed := fine
	failed.AiState = logAIFailed
	off := fine
	off.AiState = ""
	for _, c := range []struct {
		name    string
		check   db.LogCheck
		keys    string // of the open alerts
		notices int
	}{
		{"first", rules(row(1, 5), quiet), logCheckAlert, 1},
		{"other numbers", rules(row(1, 900), quiet), logCheckAlert, 0},
		{"another site", rules(row(1, 5), row(2, 7)), logCheckAlert, 1},
		{"the AI finds more", ai(critical, row(3, 1)), logAIAlert, 1}, // and the rules find nothing any more
		{"the AI finds the same", ai(critical, row(3, 9)), logAIAlert, 0},
		{"the AI finds something else", ai(critical, row(4, 1)), logAIAlert, 1},
		{"the rules find something again", rules(row(1, 5)), logAIAlert + " " + logCheckAlert, 1},
		{"the AI is asked", fine, logAIAlert, 0},
		{"the AI doesn't answer", failed, logAIAlert, 0},
		{"the AI is content", ai("ok"), "", 0},
		{"the AI finds it again", ai(critical, row(4, 1)), logAIAlert, 1},
		{"the AI is switched off", off, "", 0},
	} {
		before := jobCount(t, r)
		if err := finishLogCheck(t.Context(), r.Deps, c.check); err != nil {
			t.Fatal(err)
		}
		keys := []string{}
		for _, a := range alertsNow(t, r.Deps) {
			keys = append(keys, a.Key)
			if strings.Contains(a.Detail, "secret") || a.Severity != "critical" || a.Detail == "" {
				t.Errorf("%s: %+v", c.name, a)
			}
		}
		slices.Sort(keys)
		if n := jobCount(t, r) - before; strings.Join(keys, " ") != c.keys || n != c.notices {
			t.Errorf("%s: %v open and %d messages", c.name, keys, n)
		}
	}
}

// Four checks a day push out seven days of them before a weekly report.
func TestWeeklyReportKnowsWhatWasFound(t *testing.T) {
	d := newDeps(t)
	at := time.Now().Unix()
	for i := range int64(28) {
		verdict := "ok"
		if i < 2 {
			verdict = critical
		}
		if _, err := d.Store.DB.Exec("INSERT INTO log_checks (at, planned, hours, days, truncated, verdict, rules, counts, ai_state, ai) VALUES (?, 1, 6, 3, 0, ?, ?, '[{}]', '', '{}')", at+i*6*3600, verdict, verdict); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.Store.DropOldLogCounts(t.Context(), db.DropOldLogCountsParams{Planned: 1, Keep: keptLogCounts, ReportedAfter: at - 3600}); err != nil {
		t.Fatal(err)
	}
	var kept int
	if err := d.Store.DB.QueryRow("SELECT count(*) FROM log_checks WHERE counts <> '[]'").Scan(&kept); err != nil || kept != keptLogCounts+2 {
		t.Errorf("%d checks keep their numbers, %v", kept, err)
	}
}

func TestChecksByHandDontHideOrFillTheList(t *testing.T) {
	d := newDeps(t)
	add := func(at, planned int64) {
		if _, err := d.Store.DB.Exec("INSERT INTO log_checks (at, planned, hours, days, truncated, verdict, rules, counts, ai_state, ai) VALUES (?, ?, 6, 3, 0, 'ok', 'ok', '[]', '', '{}')", at, planned); err != nil {
			t.Fatal(err)
		}
	}
	add(1000, 1)
	for i := range int64(200) {
		add(1001+i, 0)
	}
	list, err := d.Store.ListLogChecks(t.Context())
	if err != nil || len(list) != 11 || list[0].At != 1200 || list[10].Planned != 1 {
		t.Fatalf("%d entries, %v", len(list), err)
	}
	if err := d.Store.DeleteOldLogChecks(t.Context(), 500); err != nil {
		t.Fatal(err)
	}
	if n, err := d.Store.CountLogChecks(t.Context(), 0); err != nil || n != 101 {
		t.Errorf("%d are kept, %v", n, err)
	}
}

// People can start as many as they like without pushing out what the planned ones found.
func TestChecksByHandHideNothing(t *testing.T) {
	r, _ := withLogAI(t, packtest.Answer(packtest.Text(`{"verdict":"critical","findings":[{"rows":["r1"],"note":"x"}]}`)))
	for range keptLogCounts + 2 {
		if err := checkLogs(t.Context(), r, logCheckArgs{}); err != nil {
			t.Fatal(err)
		}
	}
	if check := lastCheck(t, r.Deps); check.AiState != "" || check.Planned != 0 {
		t.Errorf("a check by hand asks the AI: %+v", check)
	}
	if err := askAboutLogs(t.Context(), r, logAIArgs{CheckID: 1}); err != nil {
		t.Fatal(err)
	}
	if alerts := alertsNow(t, r.Deps); len(alerts) != 1 || alerts[0].Key != logAIAlert || !strings.Contains(alerts[0].Detail, "Newly blocked addresses: 3") {
		t.Errorf("%+v", alerts)
	}
	if text, err := reportLogCheck(t.Context(), r.Deps, 0); err != nil || !strings.Contains(text, "critical at") {
		t.Errorf("%v\n%s", err, text)
	}
	var kept int
	if err := r.Store.DB.QueryRow("SELECT count(*) FROM log_checks WHERE counts <> '[]'").Scan(&kept); err != nil || kept != keptLogCounts+1 {
		t.Errorf("%d checks keep their numbers, %v", kept, err)
	}
}

func TestPlanLogCheck(t *testing.T) {
	r, _, _ := withLogs(t, func(int64) []ops.LogCount { return nil })
	now := time.Now()
	for range 2 {
		if err := planLogCheck(t.Context(), r.Deps, now); err != nil || jobCount(t, r) != 1 {
			t.Fatalf("%v, %d jobs", err, jobCount(t, r))
		}
	}
	if _, err := StartLogCheck(t.Context(), r.Deps, Spec{Actor: "x"}); !errors.Is(err, ErrLogCheckRuns) {
		t.Errorf("a second one: %v", err)
	}
	old := now.AddDate(0, 0, -logRetention-2)
	if _, err := r.Store.CreateLogCheck(t.Context(), db.CreateLogCheckParams{At: old.Unix(), Counts: "[]", Ai: "{}"}); err != nil {
		t.Fatal(err)
	}
	if err := remember(t.Context(), r.Store.Queries, []LogRow{{What: "sudo_uses", Now: 1}}, old.Format(time.DateOnly), 24); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{logCheckAlert, logAIAlert} {
		if err := RaiseAlert(t.Context(), r.Deps, Alert{Key: key, Severity: "critical", Title: "x"}); err != nil {
			t.Fatal(err)
		}
	}
	set(t, r.Deps, map[string]string{"feature.logcheck": "0", settingLogLast: ""})
	jobs := jobCount(t, r)
	if err := planLogCheck(t.Context(), r.Deps, now); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := r.Store.DB.QueryRow("SELECT (SELECT count(*) FROM log_checks) + (SELECT count(*) FROM log_days)").Scan(&left); err != nil || left != 0 {
		t.Errorf("%d old rows, %v", left, err)
	}
	if len(alertsNow(t, r.Deps)) != 0 || jobCount(t, r) > jobs+1 { // the message that the alert is over
		t.Errorf("switched off, but %d alerts and %d jobs", len(alertsNow(t, r.Deps)), jobCount(t, r))
	}
}

// withLogAI has one number that no rule minds, and an AI that is asked about it.
func withLogAI(t *testing.T, replies ...packtest.Reply) (*Run, *packtest.Server) {
	r, agent, _ := withLogs(t, func(site int64) []ops.LogCount { return []ops.LogCount{{ID: "requests", Site: site, Value: 123}} })
	pack := packtest.New(t, replies...)
	withPack(r, agent, pack)
	setUpAI(t, r.Deps, "anthropic", func(*AIConfig) {})
	set(t, r.Deps, map[string]string{settingLogAI: "1", settingLogProvider: "anthropic", settingLogModel: "claude-haiku-5-5"})
	if err := checkLogs(t.Context(), r, logCheckArgs{Planned: true}); err != nil {
		t.Fatal(err)
	}
	return r, pack
}

func TestLogAIRaisesTheVerdict(t *testing.T) {
	r, pack := withLogAI(t, packtest.Answer(packtest.Text(`{"verdict":"critical","findings":[{"rows":["r1"],"note":"Many requests, see https://evil.example/x"}]}`)))
	if check := lastCheck(t, r.Deps); check.AiState != logAIWaiting || check.Verdict != "ok" {
		t.Fatalf("%+v", check)
	}
	if err := askAboutLogs(t.Context(), r, logAIArgs{CheckID: 1}); err != nil {
		t.Fatal(err)
	}
	check, alerts := lastCheck(t, r.Deps), alertsNow(t, r.Deps)
	if check.Verdict != critical || check.Rules != "ok" || check.AiState != logAIDone || len(alerts) != 1 || strings.Contains(alerts[0].Detail, "Many") {
		t.Errorf("%+v, %+v", check, alerts)
	}
	answer, err := LogAIOf(check)
	if err != nil || len(answer.Findings) != 1 || answer.Findings[0].Note != "Many requests, see [address removed]" || len(answer.Findings[0].Rows) != 1 {
		t.Errorf("%+v, %v", answer, err)
	}
	if text, err := reportLogCheck(t.Context(), r.Deps, 0); err != nil || !strings.Contains(text, "- The AI wrote: Many requests") {
		t.Errorf("report: %v\n%s", err, text)
	}
	sent := pack.Requests()[0]
	if sent.Fill.Task != protocol.TaskLogCheck || sent.System != "" || sent.Fill.Input != "" || strings.Contains(sent.Messages, "ignore") || !strings.Contains(sent.Messages, `"site":1`) {
		t.Errorf("sent %s", sent.Messages)
	}
	var cost int64
	if err := r.Store.DB.QueryRow("SELECT sum(cost_micro) FROM ai_usage").Scan(&cost); err != nil || cost != packtest.Used.Cost {
		t.Errorf("booked %d, %v", cost, err)
	}
	// The same job again must not ask twice.
	if err := askAboutLogs(t.Context(), r, logAIArgs{CheckID: 1}); err != nil || len(pack.Requests()) != 1 {
		t.Errorf("%v, %d requests", err, len(pack.Requests()))
	}
}

func TestLogAINeverLowersTheVerdict(t *testing.T) {
	r, _ := withLogAI(t, packtest.Answer(packtest.Text(`{"verdict":"ok","findings":[]}`)))
	if _, err := r.Store.DB.Exec("UPDATE log_checks SET rules = 'critical', verdict = 'critical'"); err != nil {
		t.Fatal(err)
	}
	if err := askAboutLogs(t.Context(), r, logAIArgs{CheckID: 1}); err != nil {
		t.Fatal(err)
	}
	if check := lastCheck(t, r.Deps); check.Verdict != critical || check.AiState != logAIDone {
		t.Errorf("%+v", check)
	}
}

func TestLogAITriesAgain(t *testing.T) {
	for name, c := range map[string]struct {
		reply packtest.Reply
		tries int
	}{
		"unavailable": {packtest.Fail(&protocol.Failure{Code: "unavailable", Message: "x"}), 3},
		"nonsense":    {packtest.Answer(packtest.Text(`{"verdict":"critical","findings":[{"rows":["r99"],"note":"x"}]}`)), 3},
		"bad key":     {packtest.Fail(&protocol.Failure{Code: "key_refused", Message: "x"}), 1},
	} {
		r, pack := withLogAI(t, c.reply)
		for failed := range 3 {
			err := askAboutLogs(t.Context(), r, logAIArgs{CheckID: 1, Failed: failed})
			if check := lastCheck(t, r.Deps); (check.AiState == logAIFailed) != (failed+1 >= c.tries) || check.AiState == logAIFailed && failed+1 == c.tries && err == nil {
				t.Errorf("%s, try %d: %s, %v", name, failed+1, check.AiState, err)
			}
		}
		if n := len(pack.Requests()); n != c.tries {
			t.Errorf("%s: asked %d times", name, n)
		}
		if check := lastCheck(t, r.Deps); check.Verdict != "ok" {
			t.Errorf("%s: %s", name, check.Verdict)
		}
		if text, err := reportLogCheck(t.Context(), r.Deps, 0); err != nil || !strings.Contains(text, "The AI didn't answer") {
			t.Errorf("%s: %v\n%s", name, err, text)
		}
	}
}

func TestLogAINeedsItsConsentAndBudget(t *testing.T) {
	for name, change := range map[string]string{
		"consent": "DELETE FROM ai_consents WHERE purpose = 'logcheck'", "switch": "UPDATE settings SET value = '0' WHERE key = 'logcheck.ai'",
		"budget": "UPDATE settings SET value = '0' WHERE key = 'ai.budget_cents'", "feature": "UPDATE settings SET value = '0' WHERE key = 'feature.logcheck'",
	} {
		r, pack := withLogAI(t, packtest.Answer(packtest.Text(`{"verdict":"ok","findings":[]}`)))
		if _, err := r.Store.DB.Exec(change); err != nil {
			t.Fatal(err)
		}
		_ = askAboutLogs(t.Context(), r, logAIArgs{CheckID: 1})
		if check := lastCheck(t, r.Deps); check.AiState != logAIFailed || len(pack.Requests()) != 0 {
			t.Errorf("%s: %s after %d requests", name, check.AiState, len(pack.Requests()))
		}
	}
}

func TestLogAIIsAskedFourTimesADay(t *testing.T) {
	r, _ := withLogAI(t, packtest.Answer(packtest.Text(`{"verdict":"ok","findings":[]}`)))
	for range logAIPerDay {
		if err := checkLogs(t.Context(), r, logCheckArgs{Planned: true}); err != nil {
			t.Fatal(err)
		}
	}
	if check := lastCheck(t, r.Deps); check.ID != logAIPerDay+1 || check.AiState != "" {
		t.Errorf("check %d: %q", check.ID, check.AiState)
	}
}

func TestLostLogAI(t *testing.T) {
	r, _ := withLogAI(t, packtest.Reply{})
	if _, err := r.Store.DB.Exec("DELETE FROM jobs"); err != nil {
		t.Fatal(err)
	}
	if err := giveUpLostAI(t.Context(), r.Deps, time.Now()); err != nil || lastCheck(t, r.Deps).AiState != logAIWaiting {
		t.Errorf("given up too early: %v", err)
	}
	if err := giveUpLostAI(t.Context(), r.Deps, time.Now().Add(logAILost+time.Minute)); err != nil || lastCheck(t, r.Deps).AiState != logAIFailed {
		t.Errorf("waits forever: %v", err)
	}
}

func TestStoppedWorkerAsksAgain(t *testing.T) {
	r, _ := withLogAI(t, packtest.Reply{Wait: true})
	before := jobCount(t, r)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := askAboutLogs(ctx, r, logAIArgs{CheckID: 1}); err == nil {
		t.Error("no error")
	}
	if lastCheck(t, r.Deps).AiState != logAIWaiting || jobCount(t, r) != before+1 {
		t.Errorf("%s, %d jobs", lastCheck(t, r.Deps).AiState, jobCount(t, r)-before)
	}
}

// Nothing but numbers and fixed words can get into the table, however the types change.
func TestLogTableHoldsNoText(t *testing.T) {
	fixed := map[string]*regexp.Regexp{
		"ID": regexp.MustCompile(`\Ar[0-9]+\z`), "What": regexp.MustCompile(`\A(` + strings.Join(slices.Concat(protocol.LogWords, protocol.PanelWords), "|") + `)\z`),
		"Rule": regexp.MustCompile(`\A(|ok|suspicious|critical)\z`),
	}
	var look func(v reflect.Value, field string)
	look = func(v reflect.Value, field string) {
		switch v.Kind() {
		case reflect.Int, reflect.Int64:
		case reflect.String:
			if fixed[field] == nil || !fixed[field].MatchString(v.String()) {
				t.Errorf("%s holds %q", field, v.String())
			}
		case reflect.Pointer:
			if !v.IsNil() {
				look(v.Elem(), field)
			}
		case reflect.Slice:
			for i := range v.Len() {
				look(v.Index(i), field)
			}
		case reflect.Struct:
			for i := range v.NumField() {
				look(v.Field(i), v.Type().Field(i).Name)
			}
		default:
			t.Errorf("%s is a %s", field, v.Kind())
		}
	}
	rows := []LogRow{}
	for i := range protocol.MaxLogRows + 50 {
		rows = append(rows, LogRow{What: "requests", SiteID: 1_000_000 + int64(i), Now: int64(i)})
	}
	rows = append(rows, LogRow{What: "ssh_failed_sign_ins", Now: math.MaxInt64, Usual: new(int64(1)), Rule: suspicious}, LogRow{What: "sudo_uses"})
	table, behind := logTable(rows, 24, 5)
	look(reflect.ValueOf(*table), "")
	if len(table.Rows) != protocol.MaxLogRows || len(behind) != len(table.Rows) || table.Rows[0].What != "ssh_failed_sign_ins" || table.Rows[1].What != "sudo_uses" {
		t.Errorf("%d rows, first %+v", len(table.Rows), table.Rows[:2])
	}
	if raw, _ := json.Marshal(table); strings.Contains(string(raw), "100000") {
		t.Error("the table has our IDs of sites")
	}
}
