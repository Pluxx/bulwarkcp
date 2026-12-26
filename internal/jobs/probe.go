package jobs

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"slices"
	"time"

	"bulwarkcp/internal/hostprobe"
	"bulwarkcp/internal/store/db"
)

const (
	settingProbePlan    = "probe.plan"
	settingProbeResults = "probe.results"
	// ProbeDays is the most that a series lasts, so that its results stay small.
	ProbeDays = 30
)

// ProbeHours are the pauses between two measurements.
var ProbeHours = []int{1, 3, 6, 24}

// ProbePlan is a series of small measurements. NextAt is 0 once it is over.
type ProbePlan struct {
	EveryHours int   `json:"every_hours"`
	Days       int   `json:"days"`
	Disk       bool  `json:"disk"`
	Network    bool  `json:"network"`
	StartedAt  int64 `json:"started_at"`
	EndsAt     int64 `json:"ends_at"`
	NextAt     int64 `json:"next_at"`
}

// ProbeResult is one measurement with the load of the server meanwhile, which tells whether the server itself was the reason.
type ProbeResult struct {
	At          int64              `json:"at"`
	Disk        *hostprobe.Disk    `json:"disk,omitempty"`
	DiskProblem string             `json:"disk_problem,omitempty"` // space or failed
	Network     *hostprobe.Network `json:"network,omitempty"`
	Busy        float64            `json:"busy"`
	Steal       float64            `json:"steal"`
}

func LoadProbe(ctx context.Context, q *db.Queries) (plan *ProbePlan, results []ProbeResult, err error) {
	read := func(key string, out any) error {
		raw, err := q.GetSetting(ctx, key)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		return json.Unmarshal([]byte(raw), out)
	}
	return plan, results, cmp.Or(read(settingProbePlan, &plan), read(settingProbeResults, &results))
}

func saveProbe(ctx context.Context, q *db.Queries, plan *ProbePlan, results []ProbeResult) error {
	for key, v := range map[string]any{settingProbePlan: plan, settingProbeResults: results} {
		raw, err := json.Marshal(v)
		if err != nil {
			return err
		}
		if err := q.SetSetting(ctx, db.SetSettingParams{Key: key, Value: string(raw)}); err != nil {
			return err
		}
	}
	return nil
}

// StartProbe begins a new series; the results of the last one go.
func StartProbe(ctx context.Context, q *db.Queries, plan ProbePlan, now time.Time) error {
	plan.StartedAt, plan.NextAt = now.Unix(), now.Unix()
	plan.EndsAt = now.Add(time.Duration(plan.Days) * 24 * time.Hour).Unix()
	return saveProbe(ctx, q, &plan, nil)
}

// StopProbe ends the series and keeps its results.
func StopProbe(ctx context.Context, q *db.Queries, now time.Time) error {
	plan, results, err := LoadProbe(ctx, q)
	if err != nil || plan == nil || plan.NextAt == 0 {
		return err
	}
	plan.NextAt, plan.EndsAt = 0, now.Unix()
	return saveProbe(ctx, q, plan, results)
}

// after is the next time in the rhythm of the plan, or 0 at its end. What was missed while the server was off stays missed.
func (p ProbePlan) after(now int64) int64 {
	step := int64(p.EveryHours) * 3600
	next := p.StartedAt + ((now-p.StartedAt)/step+1)*step
	if next >= p.EndsAt {
		return 0
	}
	return next
}

type prober struct {
	dir     string
	disk    func(context.Context, string) (hostprobe.Disk, error)
	network func(context.Context) (hostprobe.Network, error)
}

func (p prober) due(ctx context.Context, d *Deps, now time.Time) (bool, error) {
	raw, err := d.Store.Setting(ctx, settingProbePlan)
	if err != nil || raw == "" {
		return false, err
	}
	var plan ProbePlan
	if err := json.Unmarshal([]byte(raw), &plan); err != nil || plan.NextAt == 0 || now.Unix() < plan.NextAt {
		return false, err
	}
	busy, err := worthWaitingFor(ctx, d) // a backup or a benchmark would be measured instead of the host
	return !busy, err
}

func (p prober) run(ctx context.Context, d *Deps, now time.Time) error {
	plan, _, err := LoadProbe(ctx, d.Store.Queries)
	if err != nil || plan == nil {
		return err
	}
	result := ProbeResult{At: now.Unix()}
	late := now.Unix() >= plan.EndsAt // the server was off until after the end
	if !late {
		p.measure(ctx, *plan, &result)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return d.Store.Tx(ctx, func(q *db.Queries) error {
		current, results, err := LoadProbe(ctx, q)
		if err != nil || current == nil || current.StartedAt != plan.StartedAt || current.NextAt == 0 { // stopped or started anew meanwhile
			return err
		}
		current.NextAt = current.after(now.Unix())
		if !late {
			results = append(results, result)
		}
		return saveProbe(ctx, q, current, results)
	})
}

func (p prober) measure(ctx context.Context, plan ProbePlan, out *ProbeResult) {
	before := hostprobe.ReadLoad()
	if plan.Disk {
		switch disk, err := p.disk(ctx, p.dir); {
		case err == nil:
			out.Disk = &disk
		case errors.Is(err, hostprobe.ErrSpace):
			out.DiskProblem = "space"
		default:
			slog.Warn("probe of the disk", "error", err)
			out.DiskProblem = "failed"
		}
	}
	if plan.Network {
		if network, err := p.network(ctx); err == nil {
			out.Network = &network
		}
	}
	out.Busy, out.Steal = hostprobe.ReadLoad().Since(before)
}

// ValidProbeHours says whether a series may have this pause.
func ValidProbeHours(hours int) bool { return slices.Contains(ProbeHours, hours) }

func init() {
	p := prober{dir: cmp.Or(os.Getenv("STATE_DIRECTORY"), "/var/lib/bulwarkcp"), disk: hostprobe.MeasureDisk, network: hostprobe.MeasureNetwork}
	EveryApart("probe", time.Minute,
		func(ctx context.Context, d *Deps) (bool, error) { return p.due(ctx, d, time.Now()) },
		func(ctx context.Context, d *Deps) error { return p.run(ctx, d, time.Now()) })
}
