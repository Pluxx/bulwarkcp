package jobs

import (
	"context"
	"fmt"
	"time"

	"bulwarkcp/internal/clock"
	"bulwarkcp/internal/metrics"
)

const (
	// ServerTrafficTopic is the first part of the key of its alert.
	ServerTrafficTopic = "server-traffic"
	serverTrafficKey   = ServerTrafficTopic + ":month"
	trafficWarn        = 80 // percent of the limit
)

// trafficCounter adds up the traffic of the server by month while that is switched on.
type trafficCounter struct {
	collector *metrics.Collector
	idle      bool    // switched off, and everything is tidied up
	severity  *string // of the open alert; nil: not known yet
}

func (c *trafficCounter) count(ctx context.Context, d *Deps, now time.Time) error {
	plan, err := metrics.LoadTrafficPlan(ctx, d.Store)
	if err != nil || (!plan.Enabled && c.idle) {
		return err
	}
	months, err := metrics.LoadTrafficMonths(ctx, d.Store)
	if err != nil {
		return err
	}
	if plan.Enabled {
		c.collector.CountTraffic(&months, plan.StartDay, now)
	} else {
		months.Cards = nil // what passes while it is off doesn't count later
	}
	if err := metrics.SaveTrafficMonths(ctx, d.Store, months); err != nil {
		return err
	}
	if err := c.warn(ctx, d, plan, months); err != nil {
		return err
	}
	c.idle = !plan.Enabled
	return nil
}

func (c *trafficCounter) warn(ctx context.Context, d *Deps, plan metrics.TrafficPlan, months metrics.TrafficMonths) error {
	const gb = 1e9
	severity, title := "", ""
	if plan.Enabled && plan.LimitGB > 0 {
		switch share := float64(plan.Used(months.Months[len(months.Months)-1])) / gb / float64(plan.LimitGB) * 100; {
		case share >= 100:
			severity, title = "critical", "The server has used up its traffic for this month"
		case share >= trafficWarn:
			severity, title = "warning", "The server has used more than 80 % of its traffic for this month"
		}
	}
	if c.severity != nil && *c.severity == severity {
		return nil
	}
	if severity != "critical" { // an open alert never becomes less severe by itself
		if severity == "" || c.severity != nil && *c.severity == "critical" {
			if err := ClearAlert(ctx, d, serverTrafficKey); err != nil {
				return err
			}
		}
	}
	if severity != "" {
		detail := fmt.Sprintf("Your limit is %d GB. More may cost extra or slow the server down, depending on your hoster. Look at the traffic of your sites, or change the limit under Monitoring.", plan.LimitGB)
		if err := RaiseAlert(ctx, d, Alert{Key: serverTrafficKey, Severity: severity, Title: title, Detail: detail}); err != nil {
			return err
		}
	}
	c.severity = &severity
	return nil
}

func init() {
	c := &trafficCounter{collector: metrics.New("")}
	Every("server traffic", time.Minute, func(ctx context.Context, d *Deps) error { return c.count(ctx, d, clock.Now()) })
}
