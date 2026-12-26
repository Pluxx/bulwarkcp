package jobs

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/clock"
	"bulwarkcp/internal/events"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/packs/protocol"
	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
)

const (
	logCheckFeature = "logcheck"
	logCheckAlert   = "logcheck:server"
	logAIAlert      = "logcheck:ai" // what only the AI sees; it answers later and may say something else each time
	logCheckJob     = "logs.check"

	LogCheckDaily    = "day"
	LogCheckSixHours = "six_hours"

	logCheckHour  = 5 // before the report
	keptLogCounts = 8 // checks that keep all their numbers
	sitesPerCall  = 500
	checkDelay    = 5 * time.Minute // a planned check may start this much late
	maxLogHours   = 168

	settingLogEvery    = "logcheck.every"
	settingLogLast     = "logcheck.last"    // when a check was planned
	settingLogCounted  = "logcheck.counted" // up to when the days have numbers
	settingLogAI       = "logcheck.ai"
	settingLogProvider = "logcheck.ai_provider"
	settingLogModel    = "logcheck.ai_model"
)

var ErrLogCheckRuns = errors.New("a log check is running already")

// LogCheckConfig is what an owner chose. Without AI, the fixed rules judge alone.
type LogCheckConfig struct {
	Every           string
	AI              bool
	Provider, Model string
}

func LoadLogCheckConfig(ctx context.Context, st *store.Store) (c LogCheckConfig, err error) {
	var ai string
	for key, to := range map[string]*string{settingLogEvery: &c.Every, settingLogAI: &ai, settingLogProvider: &c.Provider, settingLogModel: &c.Model} {
		if *to, err = st.Setting(ctx, key); err != nil {
			return c, fmt.Errorf("read the settings of the log check: %w", err)
		}
	}
	c.AI = ai == "1"
	if c.Every != LogCheckSixHours {
		c.Every = LogCheckDaily
	}
	return c, nil
}

func SaveLogCheckConfig(ctx context.Context, q *db.Queries, c LogCheckConfig) error {
	for key, value := range map[string]string{settingLogEvery: c.Every, settingLogAI: onOff(c.AI), settingLogProvider: c.Provider, settingLogModel: c.Model} {
		if err := q.SetSetting(ctx, db.SetSettingParams{Key: key, Value: value}); err != nil {
			return fmt.Errorf("save the settings of the log check: %w", err)
		}
	}
	return nil
}

func (c LogCheckConfig) hours() int64 {
	if c.Every == LogCheckSixHours {
		return 6
	}
	return 24
}

// Next is when the check after last starts. It is in the past when one was missed, and now when the clock was set back.
func (c LogCheckConfig) Next(last, now time.Time) time.Time {
	if last.Unix() <= 0 || last.After(now) {
		return now
	}
	last = last.In(now.Location())
	for hour := logCheckHour; ; hour += int(c.hours()) {
		if next := time.Date(last.Year(), last.Month(), last.Day(), hour, 0, 0, 0, now.Location()); next.After(last) {
			return next
		}
	}
}

func (c LogCheckConfig) NextFor(ctx context.Context, st *store.Store, now time.Time) (time.Time, error) {
	last, err := settingTime(ctx, st, settingLogLast)
	return c.Next(last, now), err
}

func settingTime(ctx context.Context, st *store.Store, key string) (time.Time, error) {
	raw, err := st.Setting(ctx, key)
	if err != nil || raw == "" {
		return time.Time{}, err
	}
	at, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return time.Time{}, fmt.Errorf("read %s: %w", key, err)
	}
	return time.Unix(at, 0), nil
}

// LogCheckRuns is also true while one waits for its turn.
func LogCheckRuns(ctx context.Context, st *store.Store) (bool, error) {
	open, err := st.CountOpenJobsOfKind(ctx, logCheckJob)
	if err != nil {
		return false, fmt.Errorf("look for a running log check: %w", err)
	}
	return open > 0, nil
}

type logCheckArgs struct {
	Planned bool `json:"planned"` // counts for the days, asks the AI and may close an alert
}

// StartLogCheck returns ErrLogCheckRuns when one waits or runs.
func StartLogCheck(ctx context.Context, d *Deps, s Spec) (id int64, err error) {
	return startLogCheck(ctx, d, s, logCheckArgs{})
}

func startLogCheck(ctx context.Context, d *Deps, s Spec, a logCheckArgs) (id int64, err error) {
	s.Kind, s.Title, s.Lock, s.Args = logCheckJob, "Check the logs", logCheckFeature, a
	err = d.Store.Tx(ctx, func(q *db.Queries) error {
		open, err := q.CountOpenJobsOfKind(ctx, logCheckJob)
		if err != nil {
			return err
		}
		if open > 0 {
			return ErrLogCheckRuns
		}
		if a.Planned {
			if err := q.SetSetting(ctx, db.SetSettingParams{Key: settingLogLast, Value: strconv.FormatInt(time.Now().Unix(), 10)}); err != nil {
				return err
			}
		}
		id, err = Enqueue(ctx, q, d.Box, s)
		return err
	})
	if err == nil {
		Wake()
	}
	return id, err
}

func planLogCheck(ctx context.Context, d *Deps, now time.Time) error {
	if err := pruneLogChecks(ctx, d, now); err != nil {
		return err
	}
	if !features.Enabled(ctx, d.Store, logCheckFeature) {
		return errors.Join(ClearAlert(ctx, d, logCheckAlert), ClearAlert(ctx, d, logAIAlert))
	}
	if err := giveUpLostAI(ctx, d, now); err != nil {
		return err
	}
	c, err := LoadLogCheckConfig(ctx, d.Store)
	if err != nil {
		return err
	}
	next, err := c.NextFor(ctx, d.Store, now)
	if err != nil || next.After(now) {
		return err
	}
	if _, err := startLogCheck(ctx, d, Spec{Actor: "system"}, logCheckArgs{Planned: true}); !errors.Is(err, ErrLogCheckRuns) {
		return err
	}
	return nil
}

func checkLogs(ctx context.Context, r *Run, a logCheckArgs) error {
	if !features.Enabled(ctx, r.Store, logCheckFeature) {
		r.Result = "Not run: the log check is switched off."
		return nil
	}
	c, err := LoadLogCheckConfig(ctx, r.Store)
	if err != nil {
		return err
	}
	now := clock.Now()
	hours, err := hoursToCheck(ctx, r.Store, c, a, now)
	if err != nil {
		return err
	}
	rows, truncated, err := countLogs(ctx, r, hours, now)
	if err != nil {
		return err
	}
	check, err := storeLogCheck(ctx, r, c, a, rows, db.CreateLogCheckParams{At: now.Unix(), Planned: planned(a), Hours: hours, Truncated: truncated})
	if err != nil {
		return err
	}
	r.Result = "Verdict: " + check.Rules
	return finishLogCheck(context.WithoutCancel(ctx), r.Deps, check)
}

func planned(a logCheckArgs) int64 {
	if a.Planned {
		return 1
	}
	return 0
}

// hoursToCheck goes back to the last planned check. Rather than leaving out more than a few minutes, it counts a part twice: numbers are
// compared by the hour.
func hoursToCheck(ctx context.Context, st *store.Store, c LogCheckConfig, a logCheckArgs, now time.Time) (int64, error) {
	counted, err := settingTime(ctx, st, settingLogCounted)
	if err != nil || !a.Planned || counted.IsZero() || counted.After(now) {
		return c.hours(), err
	}
	return min(maxLogHours, max(1, int64(math.Ceil((now.Sub(counted)-checkDelay).Hours())))), nil
}

// countLogs asks the agent for numbers. Whatever isn't one that the panel knows is dropped.
func countLogs(ctx context.Context, r *Run, hours int64, now time.Time) (rows []LogRow, truncated int64, err error) {
	sites, err := r.Store.MetricSites(ctx)
	if err != nil {
		return nil, 0, fmt.Errorf("list the sites: %w", err)
	}
	for first := true; first || len(sites) > 0; first = false {
		part := sites[:min(len(sites), sitesPerCall)]
		sites = sites[len(part):]
		in := ops.LogsSummaryIn{Hours: int(hours), Sites: make([]ops.LogSite, len(part))}
		for i, s := range part {
			in.Sites[i] = ops.LogSite{ID: s.ID, Name: s.Name}
		}
		out, err := r.Agent.LogsSummary(ctx, in)
		if err != nil {
			return nil, 0, fmt.Errorf("count in the logs: %w", err)
		}
		if out.Truncated {
			truncated = 1
		}
		rows = append(rows, knownCounts(out.Counts, in.Sites, first)...)
	}
	mine, err := countPanel(ctx, r, now.Add(-time.Duration(hours)*time.Hour).Unix())
	return append(rows, mine...), truncated, err
}

func knownCounts(counts []ops.LogCount, sites []ops.LogSite, server bool) []LogRow {
	asked := map[int64]bool{0: server}
	for _, s := range sites {
		asked[s.ID] = true
	}
	type key struct {
		what string
		site int64
	}
	seen := map[key]bool{}
	var rows []LogRow
	for _, c := range counts {
		k := key{c.ID, c.Site}
		if !slices.Contains(protocol.LogWords, c.ID) || LogTitle(c.ID) == "" || !asked[c.Site] || c.Value < 0 || seen[k] {
			continue
		}
		seen[k] = true
		rows = append(rows, LogRow{What: c.ID, SiteID: c.Site, Now: c.Value})
	}
	return rows
}

func countPanel(ctx context.Context, r *Run, since int64) ([]LogRow, error) {
	signIns, err1 := r.Store.CountFailedSignIns(ctx, since)
	failed, err2 := r.Store.CountFailedJobs(ctx, since)
	alerts, err3 := r.Store.CountOpenAlerts(ctx)
	if err := errors.Join(err1, err2, err3); err != nil {
		return nil, fmt.Errorf("count in the panel: %w", err)
	}
	rows := []LogRow{{What: "panel_failed_sign_ins", Now: signIns}, {What: "panel_failed_jobs", Now: failed}, {What: "open_alerts", Now: alerts}}
	bans, err := r.Agent.BanList(ctx, ops.BanListIn{Since: since})
	if err != nil {
		r.Printf("The number of blocked addresses is unknown: %v", err)
	} else if len(bans.Tools) > 0 {
		rows = append(rows, LogRow{What: "blocked_addresses", Now: int64(bans.Recent)})
	}
	return rows, nil
}

// storeLogCheck judges the numbers and stores them together with their day and the job for the AI.
func storeLogCheck(ctx context.Context, r *Run, c LogCheckConfig, a logCheckArgs, rows []LogRow, p db.CreateLogCheckParams) (check db.LogCheck, err error) {
	today, asks := clock.At(p.At).Format(time.DateOnly), false
	err = r.Store.Tx(ctx, func(q *db.Queries) error {
		days, err := compare(ctx, q, rows, today, p.Hours)
		if err != nil {
			return err
		}
		p.Rules, p.Days, p.AiState, p.Ai = judgeAll(rows), int64(days), "", "{}"
		p.Verdict = p.Rules
		if a.Planned {
			if err := remember(ctx, q, rows, today, p.Hours); err != nil {
				return err
			}
			if err := q.SetSetting(ctx, db.SetSettingParams{Key: settingLogCounted, Value: strconv.FormatInt(p.At, 10)}); err != nil {
				return err
			}
			if asks, err = mayAskAI(ctx, q, c, clock.At(p.At)); err != nil {
				return err
			}
		}
		raw, err := json.Marshal(worthKeeping(rows))
		if err != nil {
			return fmt.Errorf("encode the numbers: %w", err)
		}
		p.Counts = string(raw)
		if asks {
			p.AiState = logAIWaiting
			if p.Ai, err = encodeLogAI(LogAI{Provider: c.Provider, Model: c.Model}); err != nil {
				return err
			}
		}
		id, err := q.CreateLogCheck(ctx, p)
		if err != nil {
			return fmt.Errorf("store the log check: %w", err)
		}
		if asks {
			if err := enqueueLogAI(ctx, q, r.Box, logAIArgs{CheckID: id}, time.Time{}); err != nil {
				return err
			}
		}
		if err := q.DropOldLogCounts(ctx, db.DropOldLogCountsParams{Planned: p.Planned, Keep: keptLogCounts, ReportedAfter: p.At - 8*24*3600}); err != nil {
			return fmt.Errorf("drop old numbers: %w", err)
		}
		check, err = q.GetLogCheck(ctx, id)
		return err
	})
	if err == nil && asks {
		Wake()
	}
	return check, err
}

// worthKeeping leaves out the zeros of sites that are nothing new.
func worthKeeping(rows []LogRow) []LogRow {
	return slices.DeleteFunc(rows, func(r LogRow) bool { return r.SiteID != 0 && r.Now == 0 && (r.Usual == nil || *r.Usual == 0) })
}

// finishLogCheck tells people. The AI may still be thinking, but the fixed rules have judged.
func finishLogCheck(ctx context.Context, d *Deps, check db.LogCheck) error {
	return errors.Join(publishLogCheck(ctx, d, check), alertOfRules(ctx, d, check), alertOfAI(ctx, d, check))
}

func publishLogCheck(ctx context.Context, d *Deps, check db.LogCheck) error {
	return events.Publish(ctx, d.Store, events.Event{Type: logCheckFeature, AdminOnly: true, Data: map[string]any{"id": check.ID}})
}

func alertOfRules(ctx context.Context, d *Deps, check db.LogCheck) error {
	if check.Rules != critical {
		if check.Planned == 0 { // it saw other hours, so what a planned one found may still be there
			return nil
		}
		return ClearAlert(ctx, d, logCheckAlert)
	}
	rows, err := LogRowsOf(check)
	if err != nil {
		return err
	}
	rows = slices.DeleteFunc(rows, func(r LogRow) bool { return r.Rule != critical })
	return raiseLogAlert(ctx, d, Alert{Key: logCheckAlert, Title: "The log check found something critical"}, rows)
}

// alertOfAI leaves the alert open while nobody knows better: without an answer, nothing is solved.
func alertOfAI(ctx context.Context, d *Deps, check db.LogCheck) error {
	switch {
	case check.Planned == 0 || check.AiState == logAIWaiting || check.AiState == logAIFailed:
		return nil
	case check.AiState == "":
		c, err := LoadLogCheckConfig(ctx, d.Store)
		if err != nil {
			return err
		}
		if ready, err := logAIReady(ctx, d.Store.Queries, c); err != nil || ready { // only too many for one day
			return err
		}
		return ClearAlert(ctx, d, logAIAlert)
	}
	answer, err := LogAIOf(check)
	switch {
	case err != nil:
		return err
	case answer.Verdict != critical:
		return ClearAlert(ctx, d, logAIAlert)
	case check.Rules == critical: // the other alert is open already
		return nil
	}
	rows := []LogRow{}
	for _, f := range answer.Findings {
		rows = append(rows, f.Rows...)
	}
	return raiseLogAlert(ctx, d, Alert{Key: logAIAlert, Title: "The AI of the log check found something critical", Detail: "The fixed rules didn't see it. The AI pointed to:\n"}, rows)
}

// raiseLogAlert lists the rows. Others than before are sent again, but not other numbers in the same ones.
func raiseLogAlert(ctx context.Context, d *Deps, a Alert, rows []LogRow) error {
	names, err := siteNames(ctx, d.Store)
	lines, causes := []string{}, []string{}
	for _, r := range rows {
		cause := fmt.Sprintf("%s/%d", r.What, r.SiteID)
		if slices.Contains(causes, cause) {
			continue
		}
		causes = append(causes, cause)
		if len(lines) < reportLines {
			lines = append(lines, r.line(names))
		}
	}
	slices.Sort(causes)
	a.Severity, a.Detail, a.Cause = "critical", a.Detail+strings.Join(lines, "\n"), strings.Join(causes, " ")
	return errors.Join(err, RaiseAlert(ctx, d, a))
}

// LogRowsOf reads the numbers of a check. Older ones have none left.
func LogRowsOf(check db.LogCheck) (rows []LogRow, err error) {
	if err := json.Unmarshal([]byte(check.Counts), &rows); err != nil {
		return nil, fmt.Errorf("read the numbers of the log check: %w", err)
	}
	return rows, nil
}

func siteNames(ctx context.Context, st *store.Store) (map[int64]string, error) {
	sites, err := st.MetricSites(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the sites: %w", err)
	}
	names := map[int64]string{}
	for _, s := range sites {
		names[s.ID] = s.Name
	}
	return names, nil
}

// LogPercent says whether a number is a percentage.
func LogPercent(what string) bool { return strings.HasSuffix(what, "_percent") }

func (r LogRow) line(names map[int64]string) string {
	unit := ""
	if LogPercent(r.What) {
		unit = " %"
	}
	text := LogTitle(r.What)
	if r.SiteID != 0 {
		text += " (" + cmp.Or(names[r.SiteID], "a deleted site") + ")"
	}
	text += fmt.Sprintf(": %d%s", r.Now, unit)
	if r.Usual != nil {
		text += fmt.Sprintf(", usually %d%s", *r.Usual, unit)
	}
	return text
}

func init() {
	Handle(logCheckJob, checkLogs)
	Every("log check", time.Hour, func(ctx context.Context, d *Deps) error { return planLogCheck(ctx, d, clock.Now()) })
}
