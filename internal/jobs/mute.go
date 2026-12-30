package jobs

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/store/db"
)

// securityKeys start the keys of alerts about security. The critical ones of these are never held back.
var securityKeys = []string{
	KnownHolesTopic + ":", wordPressHolesPrefix, strings.TrimSuffix(auth.GuessAlertKey(0), "0"), NewBrowserTopic + ":",
	strings.TrimSuffix(logCheckAlert, "server"), panelUpdateLate, panelUpdateBad, updatesFailed,
}

func isSecurityAlert(key string) bool {
	return slices.ContainsFunc(securityKeys, func(prefix string) bool { return strings.HasPrefix(key, prefix) })
}

// MutedUntil is when the messages about alerts of a site may go out again, 0 when they may now. Without a site only the mute
// of all alerts counts.
func MutedUntil(ctx context.Context, q *db.Queries, siteID *int64, now time.Time) (int64, error) {
	rows, err := q.ListMutes(ctx, now.Unix())
	until := int64(0)
	for _, m := range rows {
		if m.SiteID == nil || siteID != nil && *m.SiteID == *siteID {
			until = max(until, m.Until)
		}
	}
	return until, err
}

// SetMute holds the messages back for the given time, 0 ends a mute. site is nil for all alerts.
func SetMute(ctx context.Context, q *db.Queries, siteID *int64, hours int, now time.Time) error {
	site := int64(0)
	if siteID != nil {
		site = *siteID
	}
	if err := q.DeleteMute(ctx, site); err != nil || hours == 0 {
		return err
	}
	return q.AddMute(ctx, db.AddMuteParams{SiteID: siteID, Until: now.Add(time.Duration(hours) * time.Hour).Unix()})
}

func isMuted(ctx context.Context, q *db.Queries, alert db.Alert, now time.Time) (bool, error) {
	if alert.Severity == "critical" && isSecurityAlert(alert.Key) {
		return false, nil
	}
	until, err := MutedUntil(ctx, q, alert.SiteID, now)
	return until != 0, err
}

// holdIfMuted keeps a message back. What is open is sent when the mute ends; that something was solved is not.
func holdIfMuted(ctx context.Context, r *Run, alert db.Alert, resolved bool) (bool, error) {
	muted, err := isMuted(ctx, r.Store.Queries, alert, time.Now())
	if err != nil || !muted {
		return false, err
	}
	r.Result = "Alerts are muted, so no message was sent."
	if resolved {
		return true, nil
	}
	return true, r.Store.HoldAlert(ctx, alert.ID)
}

// releaseHeld sends the alerts that are still open once their mute is over.
func releaseHeld(ctx context.Context, d *Deps, now time.Time) error {
	if err := d.Store.DeleteOldMutes(ctx, now.Unix()); err != nil {
		return err
	}
	held, err := d.Store.HeldAlerts(ctx, now.Unix())
	if err != nil || len(held) == 0 {
		return err
	}
	var problems []error
	for _, a := range held {
		problems = append(problems, d.Store.Tx(ctx, func(q *db.Queries) error {
			until, err := MutedUntil(ctx, q, a.SiteID, now)
			if err != nil || until != 0 {
				return err
			}
			if err := q.ReleaseAlert(ctx, a.ID); err != nil {
				return err
			}
			return enqueueNotice(ctx, q, d.Box, a.Severity, a.Title, noticeArgs{AlertID: a.ID}, time.Time{})
		}))
	}
	Wake()
	return errors.Join(problems...)
}

func init() {
	Every("muted alerts", time.Minute, func(ctx context.Context, d *Deps) error { return releaseHeld(ctx, d, time.Now()) })
}
