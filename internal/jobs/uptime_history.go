package jobs

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"bulwarkcp/internal/store/db"
)

const (
	// AvailabilityWindow is what the availability of a check is counted over.
	AvailabilityWindow = 30 * 24 * time.Hour
	outagesKept        = 90 * 24 * time.Hour
	// uptimeGap is how much later than its interval a look may come before the time between counts as not watched.
	uptimeGap = 90
	maxReason = 500
)

// recordUptime notes that a check was watched and keeps its outages, not every look.
func recordUptime(ctx context.Context, d *Deps, c db.UptimeCheck, state, reason string, at time.Time) error {
	return d.Store.Tx(ctx, func(q *db.Queries) error {
		if err := extendPeriod(ctx, q, c, at.Unix()); err != nil {
			return err
		}
		return recordOutage(ctx, q, c.ID, state, reason, at.Unix())
	})
}

func extendPeriod(ctx context.Context, q *db.Queries, c db.UptimeCheck, at int64) error {
	last, err := q.LastPeriod(ctx, c.ID)
	switch {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return err
	case last.Closed == 0 && at >= last.EndedAt && at-last.EndedAt <= c.IntervalS+uptimeGap:
		return q.ExtendPeriod(ctx, db.ExtendPeriodParams{EndedAt: at, ID: last.ID})
	}
	return q.AddPeriod(ctx, db.AddPeriodParams{CheckID: c.ID, StartedAt: at, EndedAt: at})
}

// recordOutage starts an outage with the first failure. It counts only once the check is down, so a single hiccup is dropped.
func recordOutage(ctx context.Context, q *db.Queries, check int64, state, reason string, at int64) error {
	open, err := q.OpenOutage(ctx, check)
	found := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	reason = clip(reason, maxReason)
	down := int64(0)
	if state == "down" {
		down = 1
	}
	switch {
	case reason != "" && !found:
		return q.AddOutage(ctx, db.AddOutageParams{CheckID: check, StartedAt: at, Confirmed: down, Reason: reason})
	case reason != "" && open.Confirmed == 0 && down == 1:
		return q.ConfirmOutage(ctx, db.ConfirmOutageParams{Reason: reason, ID: open.ID})
	case reason == "" && found && open.Confirmed != 0:
		return q.EndOutage(ctx, db.EndOutageParams{EndedAt: at, ID: open.ID})
	case reason == "" && found:
		return q.DeleteOutage(ctx, open.ID)
	}
	return nil
}

// StopWatching ends the history of a check that is changed or paused: what follows is something new.
func StopWatching(ctx context.Context, q *db.Queries, check, lastLook int64) error {
	open, err := q.OpenOutage(ctx, check)
	switch {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return err
	case open.Confirmed != 0:
		err = q.EndOutage(ctx, db.EndOutageParams{EndedAt: max(lastLook, open.StartedAt), ID: open.ID})
	default:
		err = q.DeleteOutage(ctx, open.ID)
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	return q.ClosePeriods(ctx, check)
}

// Availability is the percentage of the watched time since a moment in which the check was not down. watched is the start of
// the history, 0 without any time watched.
func Availability(periods []db.UptimePeriod, outages []db.UptimeOutage, since, now int64) (percent float64, watched int64) {
	var total, down int64
	for _, p := range periods {
		from, to := max(p.StartedAt, since), min(p.EndedAt, now)
		if to <= from {
			continue
		}
		if watched == 0 || from < watched {
			watched = from
		}
		total += to - from
		for _, o := range outages {
			end := o.EndedAt
			if end == 0 {
				end = now
			}
			down += max(0, min(end, to)-max(o.StartedAt, from))
		}
	}
	if total == 0 {
		return 0, 0
	}
	return 100 * float64(total-min(down, total)) / float64(total), watched
}
