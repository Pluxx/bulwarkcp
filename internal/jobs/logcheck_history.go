package jobs

import (
	"context"
	"fmt"
	"math"
	"slices"
	"time"

	"bulwarkcp/internal/store/db"
)

const (
	logRetention = 30 // days
	leastDays    = 3  // before anything counts as usual
)

// logHistory holds the earlier days of the server or of one site, by word.
type logHistory struct {
	values map[string][]float64 // of a gauge, or per hour
	days   int
}

func readLogHistory(ctx context.Context, q *db.Queries, siteID int64, today string) (logHistory, error) {
	rows, err := q.LogDaysBefore(ctx, db.LogDaysBeforeParams{SiteID: siteID, Day: today})
	if err != nil {
		return logHistory{}, fmt.Errorf("read the numbers of earlier days: %w", err)
	}
	h := logHistory{values: map[string][]float64{}}
	days := map[string]bool{}
	for _, r := range rows {
		w, known := wordOf(r.What)
		if !known || r.Hours <= 0 {
			continue
		}
		days[r.Day] = true
		value := float64(r.Value)
		if !w.Gauge {
			value /= float64(r.Hours)
		}
		h.values[r.What] = append(h.values[r.What], value)
	}
	h.days = len(days)
	return h, nil
}

// usual is the median of earlier days: one attack doesn't change what is normal. Zeros of sites aren't stored, so days that are
// missing count as zero there.
func (h logHistory) usual(w logWord, hours int64, zeros bool) *int64 {
	values := slices.Clone(h.values[w.What])
	if zeros {
		values = append(values, make([]float64, max(0, h.days-len(values)))...)
	}
	if len(values) < leastDays {
		return nil
	}
	slices.Sort(values)
	middle := (values[(len(values)-1)/2] + values[len(values)/2]) / 2
	if !w.Gauge {
		middle *= float64(hours)
	}
	return new(int64(math.Round(middle)))
}

// compare fills in what is usual and returns the number of days of the server that are known.
func compare(ctx context.Context, q *db.Queries, rows []LogRow, today string, hours int64) (days int, err error) {
	known := map[int64]logHistory{}
	for i, r := range rows {
		h, ok := known[r.SiteID]
		if !ok {
			if h, err = readLogHistory(ctx, q, r.SiteID, today); err != nil {
				return 0, err
			}
			known[r.SiteID] = h
		}
		w, _ := wordOf(r.What)
		rows[i].Usual = h.usual(w, hours, r.SiteID != 0)
	}
	return known[0].days, nil
}

// remember adds a check to its day. Every site keeps its requests, which tell that the day is known, but no other zeros.
func remember(ctx context.Context, q *db.Queries, rows []LogRow, today string, hours int64) error {
	for _, r := range rows {
		if r.SiteID != 0 && r.Now == 0 && r.What != "requests" {
			continue
		}
		var err error
		if w, _ := wordOf(r.What); w.Gauge {
			err = q.AddLogDayPeak(ctx, db.AddLogDayPeakParams{Day: today, SiteID: r.SiteID, What: r.What, Value: r.Now, Hours: hours})
		} else {
			err = q.AddLogDaySum(ctx, db.AddLogDaySumParams{Day: today, SiteID: r.SiteID, What: r.What, Value: r.Now, Hours: hours})
		}
		if err != nil {
			return fmt.Errorf("store the numbers of the day: %w", err)
		}
	}
	return nil
}

func pruneLogChecks(ctx context.Context, d *Deps, now time.Time) error {
	oldest := now.AddDate(0, 0, -logRetention)
	if err := d.Store.DeleteOldLogChecks(ctx, oldest.Unix()); err != nil {
		return fmt.Errorf("delete old log checks: %w", err)
	}
	if err := d.Store.DeleteOldLogDays(ctx, oldest.Format(time.DateOnly)); err != nil {
		return fmt.Errorf("delete old numbers of the logs: %w", err)
	}
	return nil
}
