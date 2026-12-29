package jobs

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/clock"
	"bulwarkcp/internal/notify"
	"bulwarkcp/internal/store/db"
)

const (
	reportSentKey = "report_sent"
	reportHour    = 7
	// reportLines per section and reportLength in total keep the text below the shortest limit of a channel (Discord, 2000).
	reportLines  = 5
	reportLength = 1800
)

type reportArgs struct {
	Kind  string `json:"kind"` // daily or weekly
	Since int64  `json:"since"`
}

// reportDue is true once per day, or per week from Monday on, after the report hour. A missed one is made up for.
func reportDue(kind string, last int64, now time.Time) bool {
	window := time.Date(now.Year(), now.Month(), now.Day(), reportHour, 0, 0, 0, now.Location())
	if window.After(now) {
		window = window.AddDate(0, 0, -1)
	}
	if kind == "weekly" {
		window = window.AddDate(0, 0, -(int(window.Weekday())+6)%7)
	}
	return last < window.Unix()
}

func enqueueDueReport(ctx context.Context, d *Deps, now time.Time) error {
	kind, err := d.Store.Setting(ctx, SettingReport)
	if err != nil || (kind != "daily" && kind != "weekly") {
		return err
	}
	raw, err := d.Store.Setting(ctx, reportSentKey)
	if err != nil {
		return err
	}
	var last int64
	_, _ = fmt.Sscan(raw, &last)
	if !reportDue(kind, last, now) {
		return nil
	}
	channels, err := d.Store.ListChannels(ctx)
	if err != nil || !slices.ContainsFunc(channels, func(c db.Channel) bool { return c.Enabled != 0 }) {
		return err
	}
	since := max(last, now.AddDate(0, -1, 0).Unix())
	if last == 0 {
		since = now.AddDate(0, 0, -1).Unix()
	}
	err = d.Store.Tx(ctx, func(q *db.Queries) error {
		if err := q.SetSetting(ctx, db.SetSettingParams{Key: reportSentKey, Value: fmt.Sprint(now.Unix())}); err != nil {
			return err
		}
		_, err := Enqueue(ctx, q, d.Box, Spec{Kind: "report.send", Title: "Send the " + kind + " report", Lock: "alerts", Actor: "system", Args: reportArgs{Kind: kind, Since: since}})
		return err
	})
	if err == nil {
		Wake()
	}
	return err
}

// section lists up to reportLines entries below a heading that says how many there are.
func section(b *strings.Builder, heading string, lines []string) {
	fmt.Fprintf(b, "%s: %d\n", heading, len(lines))
	for _, line := range lines[:min(len(lines), reportLines)] {
		b.WriteString("- " + line + "\n")
	}
	if more := len(lines) - reportLines; more > 0 {
		fmt.Fprintf(b, "- and %d more\n", more)
	}
}

func reportAlerts(ctx context.Context, d *Deps, since int64) ([]string, error) {
	rows, err := d.Store.ListAlerts(ctx, 0)
	var lines []string
	for _, a := range rows {
		switch {
		case a.ResolvedAt == 0:
			lines = append(lines, a.Severity+": "+a.Title)
		case a.OpenedAt >= since:
			lines = append(lines, a.Severity+": "+a.Title+" (solved)")
		}
	}
	return lines, err
}

// reportFailingCommands names the scheduled commands whose last run failed.
func reportFailingCommands(ctx context.Context, d *Deps) ([]string, error) {
	rows, err := d.Store.ListAlerts(ctx, 1)
	var lines []string
	for _, a := range rows {
		if strings.HasPrefix(a.Key, cronAlertPrefix) && a.ResolvedAt == 0 {
			lines = append(lines, a.Title)
		}
	}
	return lines, err
}

// reportFailedJobs counts by kind: titles may hold what people typed.
func reportFailedJobs(ctx context.Context, d *Deps, since int64) ([]string, error) {
	rows, err := d.Store.ListJobs(ctx, db.ListJobsParams{State: new("failed")})
	counts := map[string]int{}
	for _, j := range rows {
		if j.FinishedAt >= since {
			counts[j.Kind]++
		}
	}
	var lines []string
	for kind, n := range counts {
		lines = append(lines, fmt.Sprintf("%s (%d)", kind, n))
	}
	slices.Sort(lines)
	return lines, err
}

func reportCertificates(ctx context.Context, d *Deps, now time.Time) ([]string, error) {
	rows, err := d.Store.ListCertificates(ctx)
	var lines []string
	for _, c := range rows {
		if RunsOutSoon(c, now, renewalAlertBefore) {
			lines = append(lines, certificateTitle(c)+", valid until "+clock.At(c.NotAfter).Format(time.DateOnly))
		}
	}
	return lines, err
}

// listLastBackups lists the sites whose last good backup is oldest first, so that the cut hides only the healthy ones.
func listLastBackups(ctx context.Context, d *Deps) ([]string, error) {
	sites, err := d.Store.MetricSites(ctx)
	if err != nil {
		return nil, err
	}
	plans, err := d.Store.ListActiveBackupPlans(ctx)
	if err != nil {
		return nil, err
	}
	last, second := map[int64]int64{}, map[int64]string{}
	for _, p := range plans {
		if p.BackupPlan.SecondTargetID != nil {
			second[p.BackupPlan.SiteID] = ", second backup: " + day(p.BackupPlan.SecondOkAt)
		}
		last[p.BackupPlan.SiteID] = p.BackupPlan.LastOkAt
	}
	slices.SortStableFunc(sites, func(a, b db.MetricSitesRow) int { return int(last[a.ID] - last[b.ID]) })
	var lines []string
	for _, s := range sites {
		at, planned := last[s.ID]
		if !planned {
			lines = append(lines, s.Name+": no backup plan")
			continue
		}
		lines = append(lines, s.Name+": "+day(at)+second[s.ID])
	}
	return lines, nil
}

func listLastStackBackups(ctx context.Context, d *Deps) ([]string, error) {
	plans, err := d.Store.ListActiveStackBackupPlans(ctx)
	slices.SortStableFunc(plans, func(a, b db.ListActiveStackBackupPlansRow) int {
		return cmp.Compare(a.StackBackupPlan.LastOkAt, b.StackBackupPlan.LastOkAt)
	})
	var lines []string
	for _, p := range plans {
		lines = append(lines, p.Name+": "+day(p.StackBackupPlan.LastOkAt))
	}
	return lines, err
}

func day(at int64) string {
	if at == 0 {
		return "never"
	}
	return clock.At(at).Format(time.DateOnly)
}

// diskSpace names the system disk, and the one of the sites when it is another.
func diskSpace() []string {
	var lines []string
	var seen []unix.Fsid
	for _, path := range []string{"/", "/srv"} {
		var st unix.Statfs_t
		if unix.Statfs(path, &st) != nil || st.Blocks == 0 || slices.Contains(seen, st.Fsid) {
			continue
		}
		seen = append(seen, st.Fsid)
		used := 100 - 100*float64(st.Bavail)/float64(st.Blocks)
		lines = append(lines, fmt.Sprintf("%s: %.0f %% used, %.1f GB free", path, used, float64(st.Bavail)*float64(st.Bsize)/1e9))
	}
	return lines
}

// reportBans is empty when nothing blocks attackers. The report goes out without it, too.
func reportBans(ctx context.Context, d *Deps, since int64) string {
	res, err := d.Agent.BanList(ops.WithActor(ctx, "system"), ops.BanListIn{Since: since})
	if err != nil {
		d.Log.Warn("blocked addresses for the report", "error", err)
		return ""
	}
	if len(res.Tools) == 0 {
		return ""
	}
	return fmt.Sprintf("Blocked addresses: %d since then, %d now\n", res.Recent, res.Total)
}

func reportText(ctx context.Context, d *Deps, since int64, now time.Time) (string, error) {
	alerts, errAlerts := reportAlerts(ctx, d, since)
	failed, errJobs := reportFailedJobs(ctx, d, since)
	certificates, errCertificates := reportCertificates(ctx, d, now)
	backups, errBackups := listLastBackups(ctx, d)
	stacks, errStacks := listLastStackBackups(ctx, d)
	updates, errUpdates := PendingUpdates(ctx, d.Store)
	logs, errLogs := reportLogCheck(ctx, d, since)
	commands, errCommands := reportFailingCommands(ctx, d)
	if err := errors.Join(errCommands, errAlerts, errJobs, errCertificates, errBackups, errStacks, errUpdates, errLogs); err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Since %s\n", clock.At(since).Format("2006-01-02 15:04"))
	fmt.Fprintf(&b, "Pending updates: %d, for security: %d\n", updates.All, updates.Security)
	if len(updates.Held) > 0 {
		fmt.Fprintf(&b, "Security updates held back, because you keep packages at their version: %s\n", strings.Join(updates.Held, ", "))
	}
	b.WriteString(reportBans(ctx, d, since))
	b.WriteString(logs)
	b.WriteString("Disk space: " + strings.Join(diskSpace(), "; ") + "\n")
	section(&b, "Alerts", alerts)
	if len(commands) > 0 {
		section(&b, "Scheduled commands that fail", commands)
	}
	section(&b, "Kinds of jobs that failed", failed)
	section(&b, "Certificates that expire soon", certificates)
	section(&b, "Last backup of each site", backups)
	if len(stacks) > 0 {
		section(&b, "Last backup of each Docker stack", stacks)
	}
	text := []rune(strings.TrimSpace(b.String()))
	if len(text) > reportLength {
		text = append(text[:reportLength], '…')
	}
	return string(text), nil
}

func sendReport(ctx context.Context, r *Run, a reportArgs) error {
	text, err := reportText(ctx, r.Deps, a.Since, time.Now())
	if err != nil {
		return err
	}
	if summary := reportSummary(ctx, r.Deps, text); summary != "" {
		if full := []rune("Summary by AI: " + summary + "\n\n" + text); len(full) > reportLength {
			text = string(full[:reportLength]) + "…"
		} else {
			text = string(full)
		}
	}
	channels, err := r.Store.ListChannels(ctx)
	if err != nil {
		return err
	}
	title := "Daily report"
	if a.Kind == "weekly" {
		title = "Weekly report"
	}
	m := notify.Message{Title: title, Text: text, Severity: "info", Server: ServerName(ctx, r.Store), At: time.Now()}
	failed := false
	// A report goes to every channel: whoever switched it on wants it, whatever the channel's lowest severity is.
	for _, c := range channels {
		if c.Enabled == 0 {
			continue
		}
		if err := sendTo(ctx, r, c, m); err != nil {
			r.Printf("%s: %s", c.Name, err)
			failed = true
			continue
		}
		r.Printf("%s: sent", c.Name)
	}
	if failed {
		return errors.New("some channels could not be reached; check their settings")
	}
	return nil
}

func init() {
	Handle("report.send", sendReport)
	Every("report", time.Hour, func(ctx context.Context, d *Deps) error { return enqueueDueReport(ctx, d, clock.Now()) })
}
