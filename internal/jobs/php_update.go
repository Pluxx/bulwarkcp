package jobs

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/store/db"
)

const (
	// SettingPHPWayBack is "0" when PHP must keep an update that causes errors.
	SettingPHPWayBack = "php_way_back" //nolint:gosec // no secret
	phpUpdateKey      = "php-update:"
	phpCheckKind      = "php.check"
)

// phpChecks are the moments after an update of PHP at which the logs of its sites are compared with those from before.
var phpChecks = []time.Duration{2 * time.Minute, 10 * time.Minute, 30 * time.Minute, time.Hour}

type phpCheckArgs struct {
	Update ops.PHPUpdate `json:"update"`
	Since  int64         `json:"since"`
	Step   int           `json:"step"`
	Tries  int           `json:"tries,omitempty"` // of this step, that failed
}

const (
	phpTries = 3
	phpPause = 2 * time.Minute // before a check that failed is repeated
)

type phpRollbackArgs struct {
	Update ops.PHPUpdate `json:"update"`
	Sites  []string      `json:"sites"`
}

// watchPHP plans the first check. At once, if a site did not even start.
func watchPHP(ctx context.Context, d *Deps, u ops.PHPUpdate, since time.Time, now bool) error {
	after := since.Add(phpChecks[0])
	if now {
		after = time.Time{}
	}
	return planPHPCheck(ctx, d, phpCheckArgs{Update: u, Since: since.Unix()}, after)
}

// Without a lock: a planned job would hold up all later ones of the system.
func planPHPCheck(ctx context.Context, d *Deps, a phpCheckArgs, after time.Time) error {
	return enqueueAndWake(ctx, d, Spec{Kind: phpCheckKind, Title: "Look for new errors since the update of PHP " + a.Update.PHP, Actor: "system", Args: a, After: after})
}

func enqueueAndWake(ctx context.Context, d *Deps, s Spec) error {
	_, err := Enqueue(ctx, d.Store.Queries, d.Box, s)
	if err == nil {
		Wake()
	}
	return err
}

func checkPHP(ctx context.Context, r *Run, a phpCheckArgs) error {
	err := lookForPHPErrors(ctx, r, a)
	if err == nil || ctx.Err() != nil && !stopping(ctx) {
		return err
	}
	return errors.Join(err, repeatPHPCheck(context.WithoutCancel(ctx), r.Deps, a, err.Error()))
}

// repeatPHPCheck keeps the chain of checks going. People hear of it when that doesn't help.
func repeatPHPCheck(ctx context.Context, d *Deps, a phpCheckArgs, reason string) error {
	if a.Tries++; a.Tries < phpTries {
		return planPHPCheck(ctx, d, a, time.Now().Add(phpPause))
	}
	return replacePHPAlert(ctx, d, a.Update.PHP, Alert{Severity: "warning", Title: phpTitle(a.Update, "could not be checked for errors since its update"),
		Detail: "Nobody knows whether the update to " + shortVersion(a.Update, a.Update.To) + " causes errors, and it is not set back on its own. Look at the logs of the sites that use it. Reason: " + reason})
}

func lookForPHPErrors(ctx context.Context, r *Run, a phpCheckArgs) error {
	u, since := a.Update, time.Unix(a.Since, 0)
	res, err := r.Agent.PHPCheck(ctx, ops.PHPCheckIn{PHP: u.PHP, Since: a.Since})
	if err != nil {
		return err
	}
	if res.Version != u.To {
		r.Result = "PHP " + u.PHP + " has changed again since then"
		return nil
	}
	problems, err := causedByPHP(ctx, r, res.Problems, since)
	if err != nil {
		return err
	}
	if len(problems) == 0 {
		a.Tries = 0
		if a.Step++; a.Step < len(phpChecks) {
			return planPHPCheck(ctx, r.Deps, a, since.Add(phpChecks[a.Step]))
		}
		r.Result = "No new errors"
		return replacePHPAlert(ctx, r.Deps, u.PHP, Alert{Severity: "info", Title: phpTitle(u, "was updated to "+shortVersion(u, u.To)),
			Detail: "It replaces " + shortVersion(u, u.From) + ". Its sites reported no new errors in the first hour."})
	}
	sites := []string{}
	for _, p := range problems {
		r.Printf("%s: %s", p.Site, phpProblemText[p.Problem])
		sites = append(sites, p.Site)
	}
	r.Result = "New errors: " + strings.Join(sites, ", ")
	wayBack, err := r.Store.Setting(ctx, SettingPHPWayBack)
	if err != nil {
		return err
	}
	if wayBack == "0" || !u.WayBack {
		reason := "Going back on its own is switched off under Settings."
		if !u.WayBack {
			reason = "The packages of the old version are not available, so there is no way back."
		}
		return replacePHPAlert(ctx, r.Deps, u.PHP, Alert{Severity: "critical", Title: phpTitle(u, "causes errors since its update"),
			Detail: "New errors since " + shortVersion(u, u.To) + " at: " + strings.Join(sites, ", ") + ". " + reason + " The logs of the sites say more."})
	}
	return enqueueAndWake(ctx, r.Deps, Spec{Kind: "php.rollback", Title: "Go back to PHP " + shortVersion(u, u.From), Lock: SystemLock, Actor: "system",
		Args: phpRollbackArgs{Update: u, Sites: sites}})
}

var phpProblemText = map[string]string{
	"start": "its PHP does not start any more", "crash": "PHP crashes again and again", "error": "a fatal error that did not exist before comes up again and again",
}

// causedByPHP leaves out the sites that people worked on since the update: a deploy explains new errors better.
func causedByPHP(ctx context.Context, r *Run, problems []ops.PHPProblem, since time.Time) (left []ops.PHPProblem, err error) {
	if len(problems) == 0 {
		return nil, nil
	}
	sites, err := r.Store.ListSites(ctx)
	if err != nil {
		return nil, err
	}
	for _, p := range problems {
		i := slices.IndexFunc(sites, func(s db.Site) bool { return s.Name == p.Site })
		if i < 0 {
			continue
		}
		recent, err := r.Store.ListJobs(ctx, db.ListJobsParams{SiteID: &sites[i].ID})
		if err != nil {
			return nil, err
		}
		if slices.ContainsFunc(recent, func(j db.Job) bool { return j.CreatedAt >= since.Unix() && explainsErrors(j) }) {
			r.Printf("%s has new errors, but was changed after the update, so they don't count", p.Site)
			continue
		}
		left = append(left, p)
	}
	return left, nil
}

// explainsErrors: of what the panel does on its own, such as applying a renewed certificate, only updates of WordPress change a site's code.
func explainsErrors(j db.Job) bool {
	return j.Kind != "backup.run" && (j.Actor != "system" || j.Kind == wordPressUpdates)
}

func rollBackPHP(ctx context.Context, r *Run, a phpRollbackArgs) error {
	u, sites := a.Update, strings.Join(a.Sites, ", ")
	res, err := r.Agent.PHPRollback(ctx, ops.PHPRollbackIn{PHP: u.PHP})
	if err != nil {
		return errors.Join(err, alertPHPStays(context.WithoutCancel(ctx), r.Deps, a, err.Error()))
	}
	detail := "New errors came up after the update to " + shortVersion(u, u.To) + " at: " + sites + ". Security holes that it closed are open again. " +
		"The next version is installed on its own; " + shortVersion(u, u.To) + " is skipped. The logs of the sites say more."
	if len(res.SitesFailed) > 0 {
		detail += " PHP still does not start for: " + strings.Join(res.SitesFailed, ", ") + "."
	} else if err := ClearAlert(ctx, r.Deps, updatesFailed); err != nil {
		return err
	}
	if _, err := countUpdates(ctx, r, false); err != nil {
		return err
	}
	return errors.Join(systemChanged(ctx, r), replacePHPAlert(ctx, r.Deps, u.PHP, Alert{Severity: "critical",
		Title: phpTitle(u, "was set back to "+shortVersion(u, cmp.Or(res.Version, u.From))), Detail: detail}))
}

func alertPHPStays(ctx context.Context, d *Deps, a phpRollbackArgs, reason string) error {
	return replacePHPAlert(ctx, d, a.Update.PHP, Alert{Severity: "critical", Title: phpTitle(a.Update, "causes errors and could not be set back"),
		Detail: "New errors since " + shortVersion(a.Update, a.Update.To) + " at: " + strings.Join(a.Sites, ", ") + ". Reason: " + reason})
}

func phpTitle(u ops.PHPUpdate, text string) string { return "PHP " + u.PHP + " " + text }

// shortVersion turns "8.4.12-1+debsuryorg13" into "8.4.12", unless only the part after it changed.
func shortVersion(u ops.PHPUpdate, version string) string {
	if upstream(u.From) == upstream(u.To) {
		return version
	}
	return upstream(version)
}

// ShortVersions leaves out what a distribution adds to a version, unless that is all that changed.
func ShortVersions(from, to string) (shortFrom, shortTo string) {
	if from != to && upstream(from) == upstream(to) {
		return from, to
	}
	return upstream(from), upstream(to)
}

func upstream(version string) string {
	if _, after, ok := strings.Cut(version, ":"); ok {
		version = after
	}
	version, _, _ = strings.Cut(version, "-")
	return version
}

// replacePHPAlert drops the message about the update before. Nobody needs to hear that it is over.
func replacePHPAlert(ctx context.Context, d *Deps, php string, a Alert) error {
	a.Key = phpUpdateKey + php
	if _, err := d.Store.ResolveAlert(ctx, db.ResolveAlertParams{ResolvedAt: time.Now().Unix(), Key: a.Key}); err != nil {
		return err
	}
	return RaiseAlert(ctx, d, a)
}

// closeOldNews ends the good news about PHP after a day.
func closeOldNews(ctx context.Context, d *Deps) error {
	open, err := d.Store.ListAlerts(ctx, 1)
	if err != nil {
		return err
	}
	for _, a := range open {
		if strings.HasPrefix(a.Key, phpUpdateKey) && a.Severity == "info" && time.Since(time.Unix(a.OpenedAt, 0)) >= 24*time.Hour {
			if _, err := d.Store.ResolveAlert(ctx, db.ResolveAlertParams{ResolvedAt: time.Now().Unix(), Key: a.Key}); err != nil {
				return err
			}
		}
	}
	return nil
}

func init() {
	Handle(phpCheckKind, checkPHP)
	Handle("php.rollback", rollBackPHP)
}
