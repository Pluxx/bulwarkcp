package jobs

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"bulwarkcp/internal/metrics"
)

func TestServerTraffic(t *testing.T) {
	d, root := newDeps(t), t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "sys/class/net/eth0"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "proc/net"), 0o755); err != nil {
		t.Fatal(err)
	}
	c := &trafficCounter{collector: metrics.New(root)}
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	total := 0
	minute := func(gb int) {
		t.Helper()
		total += gb
		line := "eth0: 5 0 0 0 0 0 0 0 " + strconv.Itoa(total) + "000000000 0 0 0 0 0 0 0\n"
		if err := os.WriteFile(filepath.Join(root, "proc/net/dev"), []byte(line), 0o600); err != nil {
			t.Fatal(err)
		}
		now = now.Add(time.Minute)
		if err := c.count(t.Context(), d, now); err != nil {
			t.Fatal(err)
		}
	}
	plan := func(p metrics.TrafficPlan) {
		t.Helper()
		if err := metrics.SaveTrafficPlan(t.Context(), d.Store, p); err != nil {
			t.Fatal(err)
		}
	}
	severity := func(want string) {
		t.Helper()
		got := ""
		for _, a := range unresolved(t, d) {
			got += a.Severity
		}
		if got != want {
			t.Fatalf("alert %q, want %q", got, want)
		}
	}
	sent := func(want int64) {
		t.Helper()
		m, err := metrics.LoadTrafficMonths(t.Context(), d.Store)
		if err != nil || m.Months[len(m.Months)-1].Sent != want*1e9 {
			t.Fatalf("%+v %v", m, err)
		}
	}

	minute(3)
	if m, err := metrics.LoadTrafficMonths(t.Context(), d.Store); err != nil || len(m.Months) != 0 {
		t.Fatalf("counts although it is off: %+v %v", m, err)
	}
	on := metrics.TrafficPlan{Enabled: true, LimitGB: 100, StartDay: 1}
	plan(on)
	minute(0)
	minute(79)
	severity("")
	minute(1)
	severity("warning")
	minute(20)
	severity("critical")
	c.severity = nil // a restart of the worker
	minute(0)
	severity("critical")
	plan(metrics.TrafficPlan{Enabled: true, LimitGB: 120, StartDay: 1})
	minute(0)
	severity("warning")

	plan(metrics.TrafficPlan{StartDay: 1})
	minute(50)
	severity("")
	plan(on)
	minute(50) // what passed while it was off doesn't count
	sent(100)
	minute(1)
	sent(101)
	severity("critical")
	now = now.AddDate(0, 1, 0)
	minute(1)
	sent(1)
	severity("")
}
