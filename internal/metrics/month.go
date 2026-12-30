package metrics

import (
	"bytes"
	"context"
	"encoding/json"
	"path"
	"time"

	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
)

// The settings with what this server counts.
const (
	TrafficPlanKey   = "server_traffic.plan"
	TrafficMonthsKey = "server_traffic.months"
	keepMonths       = 13
)

// TrafficPlan says whether and how the traffic of the server is added up. Hosters count in steps of 1000, so a GB is 10^9 bytes.
type TrafficPlan struct {
	Enabled  bool  `json:"enabled"`
	LimitGB  int64 `json:"limit_gb"`  // 0: none
	Received bool  `json:"received"`  // received data counts towards the limit, too
	StartDay int   `json:"start_day"` // of the month, 1 to 28
}

// TrafficMonth is one month of the plan. Since is later than Start when counting began in between.
type TrafficMonth struct {
	Start    int64 `json:"start"`
	Since    int64 `json:"since"`
	Received int64 `json:"received"`
	Sent     int64 `json:"sent"`
}

// Used is what counts towards the limit.
func (p TrafficPlan) Used(m TrafficMonth) int64 {
	if p.Received {
		return m.Received + m.Sent
	}
	return m.Sent
}

// TrafficMonths holds the months, oldest first, and the counters of the network cards at the last look.
type TrafficMonths struct {
	Boot   string              `json:"boot"`
	Cards  map[string][2]int64 `json:"cards"` // nil: counting starts anew
	Months []TrafficMonth      `json:"months"`
	At     int64               `json:"at"` // of the last look
}

func LoadTrafficPlan(ctx context.Context, s *store.Store) (TrafficPlan, error) {
	p := TrafficPlan{StartDay: 1}
	return p, loadJSON(ctx, s, TrafficPlanKey, &p)
}

func LoadTrafficMonths(ctx context.Context, s *store.Store) (m TrafficMonths, err error) {
	return m, loadJSON(ctx, s, TrafficMonthsKey, &m)
}

func loadJSON(ctx context.Context, s *store.Store, key string, out any) error {
	raw, err := s.Setting(ctx, key)
	if err != nil || raw == "" {
		return err
	}
	return json.Unmarshal([]byte(raw), out)
}

func saveJSON(ctx context.Context, s *store.Store, key string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return s.SetSetting(ctx, db.SetSettingParams{Key: key, Value: string(raw)})
}

func SaveTrafficPlan(ctx context.Context, s *store.Store, p TrafficPlan) error {
	return saveJSON(ctx, s, TrafficPlanKey, p)
}

func SaveTrafficMonths(ctx context.Context, s *store.Store, m TrafficMonths) error {
	return saveJSON(ctx, s, TrafficMonthsKey, m)
}

// monthStart is the last time that the day began, in the time zone of the server.
func monthStart(now time.Time, day int) time.Time {
	start := time.Date(now.Year(), now.Month(), day, 0, 0, 0, 0, now.Location())
	if start.After(now) {
		start = start.AddDate(0, -1, 0)
	}
	return start
}

// CountTraffic adds what the network cards moved since the last look.
func (c *Collector) CountTraffic(m *TrafficMonths, startDay int, now time.Time) {
	boot, cards := c.reader.text("/proc/sys/kernel/random/boot_id"), c.reader.cardTotals()
	var received, sent int64
	for name, total := range cards {
		before, known := m.Cards[name]
		if m.Cards == nil {
			before = total
		} else if !known || boot != m.Boot || total[0] < before[0] || total[1] < before[1] {
			before = [2]int64{} // the counters began at 0 meanwhile
		}
		received += total[0] - before[0]
		sent += total[1] - before[1]
	}
	const change = 48 * 60 * 60 // a new time zone moves the start by hours, which is no new month
	start := monthStart(now, startDay).Unix()
	if n := len(m.Months); n == 0 || start > m.Months[n-1].Start+change {
		since := start
		if m.Cards == nil || m.At > start { // or somebody chose another first day: the bytes since then are in the month before
			since = now.Unix()
		}
		m.Months = append(m.Months, TrafficMonth{Start: start, Since: since})
		m.Months = m.Months[max(0, len(m.Months)-keepMonths):]
	}
	last := &m.Months[len(m.Months)-1]
	last.Received += received
	last.Sent += sent
	m.Boot, m.Cards, m.At = boot, cards, now.Unix()
}

// cardTotals leaves out loopback, containers and links built on a card, whose traffic passes the card anyway.
func (r *reader) cardTotals() map[string][2]int64 {
	out := map[string][2]int64{}
	cards := map[string]bool{}
	for _, dir := range r.glob("/sys/class/net/*") {
		cards[path.Base(dir)] = linkKind(r, dir) == 2
	}
	r.lines("/proc/net/dev", func(line []byte) {
		name, rest, _ := bytes.Cut(line, []byte(":"))
		if card := string(bytes.TrimSpace(name)); cards[card] {
			var values [netSlots]float64
			numbers(rest, values[:])
			out[card] = [2]int64{whole(values[netInBytes]), whole(values[netOutBytes])}
		}
	})
	return out
}
