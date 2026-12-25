package metrics

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
)

const (
	// MaxPoints is the longest series the API returns.
	MaxPoints = 500
	keepDays  = 30
	keepFine  = 48 * time.Hour
	coarse    = 600 // seconds between rows older than keepFine
)

// average collects samples and gives the mean of each metric.
type average struct {
	sum  map[string]float64
	n    map[string]int
	last map[string]float64 // reused for decoding
}

func newAverage() *average {
	return &average{map[string]float64{}, map[string]int{}, map[string]float64{}}
}

func (a *average) add(sample string) error {
	clear(a.last)
	if err := json.Unmarshal([]byte(sample), &a.last); err != nil {
		return err
	}
	for id, v := range a.last {
		a.sum[id] += v
		a.n[id]++
	}
	return nil
}

// take returns the means and starts over.
func (a *average) take(fn func(id string, mean float64)) {
	for id, sum := range a.sum {
		fn(id, sum/float64(a.n[id]))
	}
	clear(a.sum)
	clear(a.n)
}

// Series is a table of columns. A value without a measurement is nil.
type Series struct {
	Step   int64
	At     []int64
	Values map[string][]*float32
}

// Step returns the distance between points that gives at most MaxPoints.
func Step(hours int) int64 {
	step := (int64(hours)*3600 + MaxPoints*60 - 1) / (MaxPoints * 60) * 60
	if time.Duration(hours)*time.Hour > keepFine {
		step = max(step, coarse)
	}
	return step
}

// History returns the means of the given metrics over the last hours. It reads the rows in pages.
func History(ctx context.Context, s *store.Store, now time.Time, hours int, ids []string) (Series, error) {
	step := Step(hours)
	end := now.Unix()/step + 1
	from := (end - int64(hours)*3600/step) * step
	out := Series{Step: step, At: []int64{}, Values: make(map[string][]*float32, len(ids))}
	for _, id := range ids {
		out.Values[id] = []*float32{}
	}
	mean := newAverage()
	bucket := int64(-1)
	flush := func() {
		if bucket < 0 {
			return
		}
		point := len(out.At)
		out.At = append(out.At, bucket*step)
		for _, id := range ids {
			out.Values[id] = append(out.Values[id], nil)
		}
		mean.take(func(id string, v float64) {
			if column, ok := out.Values[id]; ok {
				small := float32(v)
				column[point] = &small
			}
		})
	}
	for {
		rows, err := s.SamplesBetween(ctx, db.SamplesBetweenParams{From: from, Until: end * step})
		if err != nil {
			return out, err
		}
		if len(rows) == 0 {
			break
		}
		for _, row := range rows {
			if b := row.At / step; b != bucket {
				flush()
				bucket = b
			}
			if err := mean.add(row.Sample); err != nil {
				return out, err
			}
		}
		from = rows[len(rows)-1].At + 1
	}
	flush()
	return out, nil
}

// Compact deletes old rows and turns those older than two days into one row for ten minutes.
func Compact(ctx context.Context, s *store.Store, now time.Time) error {
	if err := s.DeleteSamples(ctx, db.DeleteSamplesParams{From: 0, Until: now.AddDate(0, 0, -keepDays).Unix()}); err != nil {
		return err
	}
	limit := now.Add(-keepFine).Unix() / coarse * coarse
	mean := newAverage()
	for ctx.Err() == nil {
		first, err := s.FirstFineSample(ctx, db.FirstFineSampleParams{Step: coarse, Before: limit})
		if err != nil || len(first) == 0 {
			return err
		}
		start := first[0] / coarse * coarse
		err = s.Tx(ctx, func(q *db.Queries) error {
			rows, err := q.SamplesBetween(ctx, db.SamplesBetweenParams{From: start, Until: start + coarse})
			if err != nil {
				return err
			}
			for _, row := range rows {
				if err := mean.add(row.Sample); err != nil {
					return err
				}
			}
			if err := q.DeleteSamples(ctx, db.DeleteSamplesParams{From: start, Until: start + coarse}); err != nil {
				return err
			}
			values := map[string]json.RawMessage{}
			mean.take(func(id string, v float64) { values[id] = strconv.AppendFloat(nil, v, 'g', 5, 64) })
			sample, err := json.Marshal(values)
			if err != nil {
				return err
			}
			return q.AddSample(ctx, db.AddSampleParams{At: start, Sample: string(sample)})
		})
		if err != nil {
			return err
		}
	}
	return ctx.Err()
}
