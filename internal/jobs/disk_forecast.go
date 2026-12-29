package jobs

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"bulwarkcp/internal/metrics"
)

const (
	diskForecastPrefix = "disk-forecast:"
	diskForecastAlert  = 7  // days
	diskForecastOver   = 10 // days, more than for the alert, so it doesn't come and go
)

// MountPath names the disk of a forecast. Other mounts than / are known by their name in the metrics only.
func MountPath(mount string) string {
	if mount == "root" {
		return "/"
	}
	return mount
}

func judgeForecasts(ctx context.Context, d *Deps, found []metrics.Forecast) error {
	keep := map[string]bool{}
	var problems []error
	for _, f := range found {
		if f.Days >= diskForecastOver {
			continue
		}
		keep[f.Mount] = true
		if f.Days >= diskForecastAlert {
			continue
		}
		problems = append(problems, RaiseAlert(ctx, d, Alert{
			Key: diskForecastPrefix + f.Mount, Severity: "warning", Title: "The disk " + MountPath(f.Mount) + " will be full soon",
			Detail: fmt.Sprintf("It is %.0f %% full. Going by the last two weeks, it is full in about %d days.", f.Used, int(math.Ceil(f.Days))),
		}))
	}
	problems = append(problems, clearStaleAlerts(ctx, d, diskForecastPrefix, func(name string) bool { return keep[name] }))
	return errors.Join(problems...)
}

func init() {
	Every("disk forecast", time.Hour, func(ctx context.Context, d *Deps) error {
		found, err := metrics.DiskForecasts(ctx, d.Store, time.Now())
		if err != nil {
			return err
		}
		return judgeForecasts(ctx, d, found)
	})
}
