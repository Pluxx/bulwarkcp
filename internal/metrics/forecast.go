package metrics

import (
	"context"
	"math"
	"slices"
	"strings"
	"time"

	"bulwarkcp/internal/store"
)

const (
	forecastDays    = 14
	forecastHorizon = 90 // days, later is not worth a word
	forecastSpan    = 3 * 24 * 3600
	jumpSpan        = 6 * 3600
	dayPairs        = 24   // at least, of measurements a day apart
	minGrowth       = 0.05 // percent a day; below it is noise
)

// Forecast is a disk that will be full within three months. Mount is the name in the ids of its metrics, "root" for /.
type Forecast struct {
	Mount      string
	Used, Days float64 // used is in percent
}

// DiskForecasts looks at the recorded space of each disk of the last two weeks.
func DiskForecasts(ctx context.Context, s *store.Store, now time.Time) ([]Forecast, error) {
	rows, err := s.LatestSample(ctx, now.Add(-2*time.Hour).Unix())
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	latest := newAverage()
	if err := latest.add(rows[0].Sample); err != nil {
		return nil, err
	}
	var ids []string
	for id := range latest.sum {
		if strings.HasPrefix(id, "space.") && strings.HasSuffix(id, ".used") {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	slices.Sort(ids)
	series, err := History(ctx, s, now, forecastDays*24, ids)
	if err != nil {
		return nil, err
	}
	var out []Forecast
	for _, id := range ids {
		times, used := hourly(series.At, series.Values[id])
		if days, ok := DaysUntilFull(times, used); ok {
			mount := strings.TrimSuffix(strings.TrimPrefix(id, "space."), ".used")
			out = append(out, Forecast{Mount: mount, Used: used[len(used)-1], Days: days})
		}
	}
	return out, nil
}

// hourly gives the mean of each hour that has values.
func hourly(at []int64, values []*float32) (times []int64, means []float64) {
	var sum float64
	n := 0
	for i, v := range values {
		if v != nil {
			sum, n = sum+float64(*v), n+1
		}
		if n > 0 && (i == len(at)-1 || at[i+1]/3600 != at[i]/3600) {
			times, means = append(times, at[i]/3600*3600), append(means, sum/float64(n))
			sum, n = 0, 0
		}
	}
	return times, means
}

// DaysUntilFull estimates from values in percent, in the order of their times. It takes the median growth over a day and
// leaves out the largest jump within six hours, so one large copy doesn't look like a trend. ok is false with less than three
// days of data, without growth, and when it takes three months or more.
func DaysUntilFull(times []int64, used []float64) (days float64, ok bool) {
	if len(times) < 2 || times[len(times)-1]-times[0] < forecastSpan {
		return 0, false
	}
	last := used[len(used)-1]
	smooth := withoutJump(times, used)
	var rates []float64
	j := 0
	for k := range times {
		for times[k]-times[j] > 25*3600 {
			j++
		}
		if span := times[k] - times[j]; span >= 23*3600 {
			rates = append(rates, (smooth[k]-smooth[j])/(float64(span)/86400))
		}
	}
	if len(rates) < dayPairs {
		return 0, false
	}
	slices.Sort(rates)
	growth := (rates[(len(rates)-1)/2] + rates[len(rates)/2]) / 2
	if growth < minGrowth {
		return 0, false
	}
	days = math.Max(0, 100-last) / growth
	return days, days < forecastHorizon
}

func withoutJump(times []int64, used []float64) []float64 {
	from, to, jump := 0, 0, 0.0
	for i := range times {
		for k := i + 1; k < len(times) && times[k]-times[i] <= jumpSpan; k++ {
			if d := used[k] - used[i]; d > jump {
				from, to, jump = i, k, d
			}
		}
	}
	out := slices.Clone(used)
	for k := from + 1; k < len(out); k++ {
		if k < to {
			out[k] = out[from]
		} else {
			out[k] -= jump
		}
	}
	return out
}
