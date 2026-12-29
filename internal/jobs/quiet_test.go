package jobs

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/metrics"
	"bulwarkcp/internal/notify"
	"bulwarkcp/internal/store/db"
)

func TestFailingCommandAlertsOncePerSeries(t *testing.T) {
	r, agent := newRun(t)
	site := newSite(t, r, "shop")
	c := newCron(t, r, db.CreateCronJobParams{SiteID: site.ID, Name: "queue", Schedule: "daily", Alert: 1})
	silent := newCron(t, r, db.CreateCronJobParams{SiteID: site.ID, Name: "quiet", Schedule: "daily"})
	result := "exit-code"
	agent.on("cron.states", func(in map[string]any) (any, error) {
		if list := in["commands"].([]any); len(list) != 1 {
			t.Errorf("only commands with an alert are asked for: %v", list)
		}
		return ops.CronStatesOut{States: []ops.CronState{{ID: c.ID, Result: result, ExitCode: 2}, {ID: silent.ID, Result: "exit-code"}}}, nil
	})
	now := time.Now()
	look := func() []string {
		t.Helper()
		if err := watchCron(t.Context(), r.Deps, now); err != nil {
			t.Fatal(err)
		}
		return alertKeys(t, r)
	}
	if keys := look(); !slices.Equal(keys, []string{CronKey(c.ID)}) {
		t.Fatalf("after a failure: %v", keys)
	}
	if keys := look(); len(keys) != 1 {
		t.Errorf("a second failure: %v", keys)
	}
	if lines, err := reportFailingCommands(t.Context(), r.Deps); err != nil || len(lines) != 1 || !strings.Contains(lines[0], "queue") {
		t.Errorf("report: %v %v", lines, err)
	}
	result = "" // running: nothing is known
	if keys := look(); len(keys) != 1 {
		t.Errorf("while it runs: %v", keys)
	}
	result = "success"
	if keys := look(); len(keys) != 1 {
		t.Errorf("closed at once, so a command that fails now and then sends message after message: %v", keys)
	}
	now = now.Add(cronCalm)
	if keys := look(); len(keys) != 0 {
		t.Errorf("after good runs: %v", keys)
	}
	result = "timeout"
	look()
	if _, err := r.Store.UpdateCronJob(t.Context(), db.UpdateCronJobParams{Name: c.Name, Schedule: c.Schedule, Command: c.Command, TimeoutS: 60, ID: c.ID, SiteID: site.ID, Alert: 1}); err != nil {
		t.Fatal(err)
	}
	agent.on("cron.states", func(map[string]any) (any, error) { return ops.CronStatesOut{}, nil })
	if keys := look(); len(keys) != 0 {
		t.Errorf("a command that is switched off: %v", keys)
	}
}

func TestFailingCommandsOfOneSiteCannotFloodTheAlerts(t *testing.T) {
	r, agent := newRun(t)
	site := newSite(t, r, "shop")
	var states []ops.CronState
	for range maxCronAlerts + 3 {
		c := newCron(t, r, db.CreateCronJobParams{SiteID: site.ID, Name: "queue", Schedule: "daily", Alert: 1})
		states = append(states, ops.CronState{ID: c.ID, Result: "exit-code"})
	}
	agent.on("cron.states", func(map[string]any) (any, error) { return ops.CronStatesOut{States: states}, nil })
	for range 2 {
		if err := watchCron(t.Context(), r.Deps, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if keys := alertKeys(t, r); len(keys) != maxCronAlerts {
		t.Errorf("%d alerts", len(keys))
	}
}

func TestStackTroubleNeedsTime(t *testing.T) {
	w, start := newStackWatch(), time.Unix(1_800_000_000, 0)
	broken := []ops.Container{{Name: "web", State: "restarting"}}
	fine := []ops.Container{{Name: "web", State: "running", Status: "Up 2 hours"}, {Name: "setup", State: "exited", Status: "Exited (0) 2 hours ago"}}
	for _, step := range []struct {
		after  time.Duration
		list   []ops.Container
		raised bool
		over   bool
	}{
		{0, broken, false, false},
		{2 * time.Minute, broken, false, false},
		{6 * time.Minute, broken, true, false},
		{8 * time.Minute, fine, false, false}, // one good look is not enough
		{10 * time.Minute, broken, true, false},
		{12 * time.Minute, fine, false, false},
		{14 * time.Minute, fine, false, true},
		{16 * time.Minute, []ops.Container{{Name: "web", State: "exited", Status: "Exited (1) 1 second ago"}}, false, false},
		{40 * time.Minute, fine, false, false},
		{42 * time.Minute, fine, false, true},
		{44 * time.Minute, []ops.Container{{Name: "web", State: "exited", Status: "Exited (0) 1 second ago"}}, false, false},
		{50 * time.Minute, []ops.Container{{Name: "web", State: "exited", Status: "Exited (0) 6 minutes ago"}}, true, false},
	} {
		reason, over := w.look(1, step.list, start.Add(step.after))
		if (reason != "") != step.raised || over != step.over {
			t.Errorf("after %v: %q, over %v", step.after, reason, over)
		}
	}
}

func TestStackWatchLeavesAloneWhatIsStoppedOrBusy(t *testing.T) {
	r, agent := newRun(t)
	if err := r.Store.SetSetting(t.Context(), db.SetSettingParams{Key: "feature.docker", Value: "1"}); err != nil {
		t.Fatal(err)
	}
	if !features.Enabled(t.Context(), r.Store, "docker") {
		t.Fatal("Docker is not on")
	}
	stack := newStack(t, r, "game", StackActive)
	agent.on("stack.status", func(map[string]any) (any, error) {
		return ops.StackStatusOut{Containers: []ops.Container{{Name: "game", State: "restarting"}}}, nil
	})
	w, start := newStackWatch(), time.Now()
	look := func(after time.Duration) []string {
		t.Helper()
		if err := w.run(t.Context(), r.Deps, start.Add(after)); err != nil {
			t.Fatal(err)
		}
		return alertKeys(t, r)
	}
	look(0)
	if keys := look(6 * time.Minute); !slices.Equal(keys, []string{StackHealthKey(stack.ID)}) {
		t.Fatalf("after trouble that lasts: %v", keys)
	}
	if err := r.Store.SetStackState(t.Context(), db.SetStackStateParams{State: StackStopped, ID: stack.ID}); err != nil {
		t.Fatal(err)
	}
	if keys := look(8 * time.Minute); len(keys) != 0 || agent.count("stack.status") != 2 {
		t.Errorf("a stopped stack: %v, %d questions", keys, agent.count("stack.status"))
	}
}

func TestOutagesAndAvailability(t *testing.T) {
	d := newDeps(t)
	id, err := d.Store.CreateUptimeCheck(t.Context(), db.CreateUptimeCheckParams{Kind: UptimeTCP, Url: "example.com:25", Options: "{}", AlertAfter: 3, IntervalS: 60, Enabled: 1})
	if err != nil {
		t.Fatal(err)
	}
	c, err := d.Store.GetUptimeCheck(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Unix(1_800_000_000, 0)
	note := func(minute int, state, reason string) {
		t.Helper()
		if err := recordUptime(t.Context(), d, c, state, reason, start.Add(time.Duration(minute)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	note(0, "up", "")
	note(1, "up", "refused") // a single hiccup counts for nothing
	note(2, "up", "")
	note(3, "up", "refused")
	note(4, "down", "refused")
	note(5, "up", "")
	note(100, "up", "") // the panel didn't run in between
	note(101, "up", "")
	outages, err := d.Store.CheckOutages(t.Context(), id)
	if err != nil || len(outages) != 1 || outages[0].EndedAt-outages[0].StartedAt != 120 {
		t.Fatalf("outages: %+v %v", outages, err)
	}
	periods, err := d.Store.CheckPeriods(t.Context(), db.CheckPeriodsParams{CheckID: id})
	if err != nil || len(periods) != 2 {
		t.Fatalf("periods: %+v %v", periods, err)
	}
	// Watched 6 minutes, down 2 of them.
	percent, watched := Availability(periods, outages, 0, start.Add(2*time.Hour).Unix())
	if watched != start.Unix() || percent < 66.6 || percent > 66.7 {
		t.Errorf("availability %v since %d", percent, watched)
	}
	if err := d.Store.DeleteUptimeCheck(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	if outages, _ = d.Store.CheckOutages(t.Context(), id); len(outages) != 0 {
		t.Errorf("outages of a deleted check: %+v", outages)
	}
}

func TestMutedAlertsAreSentAfterwards(t *testing.T) {
	r, _ := newRun(t)
	site := newSite(t, r, "shop")
	newChannel(t, r.Deps)
	var sent []string
	original := sendMessage
	t.Cleanup(func() { sendMessage = original })
	sendMessage = func(_ context.Context, _ string, _ notify.Config, m notify.Message) error {
		sent = append(sent, m.Title)
		return nil
	}
	if err := SetMute(t.Context(), r.Store.Queries, &site.ID, 1, time.Now()); err != nil {
		t.Fatal(err)
	}
	notices := func() {
		t.Helper()
		for _, key := range []string{"held", "solved", "disk", KnownHolesTopic + ":1"} {
			a, err := r.Store.OpenAlert(t.Context(), key)
			if err != nil {
				continue
			}
			if err := sendNotice(t.Context(), r, noticeArgs{AlertID: a.ID}); err != nil {
				t.Fatal(err)
			}
		}
	}
	raise := func(key, severity string, siteID *int64) {
		t.Helper()
		if err := RaiseAlert(t.Context(), r.Deps, Alert{Key: key, Severity: severity, Title: key, SiteID: siteID}); err != nil {
			t.Fatal(err)
		}
	}
	raise("held", "warning", &site.ID)
	raise("solved", "warning", &site.ID)
	raise("disk", "critical", nil) // not of this site
	raise(KnownHolesTopic+":1", "critical", &site.ID)
	notices()
	if want := []string{"disk", KnownHolesTopic + ":1"}; !slices.Equal(sent, want) {
		t.Fatalf("sent while muted: %v", sent)
	}
	if err := ClearAlert(t.Context(), r.Deps, "solved"); err != nil {
		t.Fatal(err)
	}
	if err := releaseHeld(t.Context(), r.Deps, time.Now()); err != nil {
		t.Fatal(err)
	}
	if held, _ := r.Store.HeldAlerts(t.Context(), time.Now().Unix()); len(held) != 0 {
		t.Fatalf("to be sent although the mute goes on: %+v", held)
	}
	if held, _ := r.Store.HeldAlerts(t.Context(), time.Now().Add(2*time.Hour).Unix()); len(held) != 1 || held[0].Key != "held" {
		t.Fatalf("held during the mute: %+v", held)
	}
	if err := releaseHeld(t.Context(), r.Deps, time.Now().Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if held, _ := r.Store.HeldAlerts(t.Context(), time.Now().Unix()); len(held) != 0 {
		t.Errorf("still held: %+v", held)
	}
	if queued, _ := r.Store.ListJobs(t.Context(), db.ListJobsParams{}); !slices.ContainsFunc(queued, func(j db.Job) bool { return j.Title == "Send alert: held" }) {
		t.Error("the held alert gets no message")
	}
}

func TestForecastIgnoresOneLargeCopy(t *testing.T) {
	series := func(days int, value func(hour int) float64) (times []int64, used []float64) {
		for h := range days*24 + 1 {
			times, used = append(times, int64(h)*3600), append(used, value(h))
		}
		return times, used
	}
	steady := func(h int) float64 { return 50 + float64(h)/24 } // one percent a day
	if days, ok := metrics.DaysUntilFull(series(10, steady)); !ok || days < 39 || days > 41 {
		t.Errorf("steady growth: %v %v", days, ok)
	}
	copied := func(h int) float64 {
		if h > 60 {
			return 80
		}
		return 40
	}
	if days, ok := metrics.DaysUntilFull(series(4, copied)); ok {
		t.Errorf("one copy: %v days", days)
	}
	if _, ok := metrics.DaysUntilFull(series(2, steady)); ok {
		t.Error("two days are too little")
	}
	if _, ok := metrics.DaysUntilFull(series(10, func(h int) float64 { return 10 + float64(h)/240 })); ok {
		t.Error("growth that takes years")
	}
}

func TestRegistrableDomain(t *testing.T) {
	for host, want := range map[string]string{
		"www.example.com": "example.com", "*.shop.example.co.uk": "example.co.uk", "example.de": "example.de",
		"me.github.io": "github.io", "server.internal-net.localdomain": "", "com": "", "192.0.2.1": "",
	} {
		if got, ok := RegistrableDomain(host); got != want || ok != (want != "") {
			t.Errorf("%s: %q %v, want %q", host, got, ok, want)
		}
	}
}

func TestDomainExpiry(t *testing.T) {
	d := newDeps(t)
	r := &Run{Deps: d}
	newSite(t, r, "shop")
	if err := d.Store.SetSetting(t.Context(), db.SetSettingParams{Key: SettingHostname, Value: "panel.example.com"}); err != nil {
		t.Fatal(err)
	}
	original := lookupExpiry
	t.Cleanup(func() { lookupExpiry = original })
	now := time.Now()
	asked, end, failure := 0, now.Add(20*24*time.Hour).Unix(), error(nil)
	lookupExpiry = func(context.Context, string) (int64, error) { asked++; return end, failure }
	look := func(at time.Time) []db.Alert {
		t.Helper()
		if err := watchDomains(t.Context(), d, at); err != nil {
			t.Fatal(err)
		}
		open, err := d.Store.ListAlerts(t.Context(), 1)
		if err != nil {
			t.Fatal(err)
		}
		return slices.DeleteFunc(open, func(a db.Alert) bool { return a.ResolvedAt != 0 })
	}
	if look(now); asked != 0 {
		t.Fatal("off, and yet a registry was asked")
	}
	if err := d.Store.SetSetting(t.Context(), db.SetSettingParams{Key: SettingDomainExpiry, Value: "1"}); err != nil {
		t.Fatal(err)
	}
	if alerts := look(now); asked != 1 || len(alerts) != 1 || alerts[0].Severity != "warning" || !strings.Contains(alerts[0].Title, "example.com") {
		t.Fatalf("%d asked, %+v", asked, alerts)
	}
	if look(now.Add(time.Hour)); asked != 1 {
		t.Error("asked twice within a day")
	}
	if alerts := look(now.Add(14 * 24 * time.Hour)); len(alerts) != 1 || alerts[0].Severity != "critical" {
		t.Errorf("close to the end: %+v", alerts)
	}
	end = now.Add(400 * 24 * time.Hour).Unix()
	if alerts := look(now.Add(16 * 24 * time.Hour)); len(alerts) != 0 {
		t.Errorf("renewed: %+v", alerts)
	}
}

func TestRDAPBootstrapKeepsOnlyHTTPS(t *testing.T) {
	list := readBootstrap([][][]string{
		{{"com", "net"}, {"http://rdap.example/", "https://rdap.example/v1"}},
		{{"org"}, {"http://plain.example/"}},
		{{"bad"}},
	})
	if len(list) != 2 || list["com"] != "https://rdap.example/v1/" {
		t.Errorf("%v", list)
	}
}
