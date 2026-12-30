package jobs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"bulwarkcp/internal/metrics"
	"bulwarkcp/internal/netguard"
	"bulwarkcp/internal/notify"
	"bulwarkcp/internal/store/db"
	"bulwarkcp/internal/traffic"
)

func unresolved(t *testing.T, d *Deps) (out []db.Alert) {
	t.Helper()
	out, err := d.Store.ListAlerts(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func activeSite(t *testing.T, d *Deps, name string) db.Site {
	t.Helper()
	s, err := d.Store.CreateSite(t.Context(), db.CreateSiteParams{Name: name, Config: "{}", CreatedAt: 1})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Store.SetSiteState(t.Context(), db.SetSiteStateParams{State: "active", ID: s.ID}); err != nil {
		t.Fatal(err)
	}
	return s
}

// A value that swings around the level must open one alert, not one per minute.
func TestAlertHysteresis(t *testing.T) {
	m := metrics.Metric{ID: "space.root.used", Title: "/: space used", Unit: "percent", Warn: 85}
	rule := limitOf(m)
	if rule == nil {
		t.Fatal("no rule for disk space")
	}
	var l level
	var log []string
	for _, v := range []float64{90, 90, 80, 86, 86, 86, 84, 86, 84, 96, 90, 97, 79, 79, 82, 79, 79, 79, 79, 90, 90, 90} {
		raise, clear := l.watch(rule, m, v)
		switch {
		case raise != nil:
			log = append(log, raise.Severity)
		case clear:
			log = append(log, "clear")
		}
	}
	if got := strings.Join(log, " "); got != "warning critical clear warning" {
		t.Fatalf("got %q", got)
	}
	a := rule.alert(m, 96)
	if a.Title != "/ is almost full" || !strings.HasPrefix(a.Detail, "96 % of the space") || a.Severity != "critical" {
		t.Fatalf("%+v", a)
	}
}

func TestLimitTexts(t *testing.T) {
	for _, id := range []string{"space.root.used", "space.root.inodes", "space.root.errors", "raid.md0.degraded", "memory.used", "memory.mc0.corrected", "memory.mc0.uncorrected", "swap.used", "temp.cpu", "cpu.used", "conntrack.used", "pressure.memory.full", "pressure.io.full", "cpu.steal"} {
		m := metrics.Metric{ID: id, Title: "Name: x", Unit: "percent", Warn: 1}
		rule := limitOf(m)
		if rule == nil {
			t.Errorf("no rule for %s", id)
			continue
		}
		if a := rule.alert(m, 7); strings.Contains(a.Title+a.Detail, "%s") || strings.Contains(a.Title+a.Detail, "[") || !strings.Contains(a.Detail, "7 %") {
			t.Errorf("%s: %q %q", id, a.Title, a.Detail)
		}
	}
	for _, id := range []string{"memory.oom_kills", "shop.oom_kills", "net.eth0.errors_in", "net.eth0.errors_out"} {
		if limitOf(metrics.Metric{ID: id, Warn: 1}) == nil {
			t.Errorf("no rule for %s", id)
		}
	}
	for _, id := range []string{"cpu.used", "memory.used_bytes", "tcp.close_wait"} {
		if limitOf(metrics.Metric{ID: id}) != nil {
			t.Errorf("%s has no level but a rule", id)
		}
	}
}

func TestRecord(t *testing.T) {
	d := newDeps(t)
	root := t.TempDir()
	write := func(path, content string) {
		full := filepath.Join(root, path)
		if err := errors.Join(os.MkdirAll(filepath.Dir(full), 0o755), os.WriteFile(full, []byte(content), 0o644)); err != nil {
			t.Fatal(err)
		}
	}
	write("/proc/meminfo", "MemTotal: 100 kB\nMemAvailable: 1 kB\n")
	r := newRecorder(root)
	now := time.Unix(1_800_000_000, 0)
	minute := func() {
		t.Helper()
		if err := r.record(t.Context(), d, now); err != nil {
			t.Fatal(err)
		}
		now = now.Add(time.Minute)
	}
	for range 10 {
		minute()
	}
	if open := unresolved(t, d); len(open) != 1 || open[0].Key != "metric:memory.used" || open[0].Severity != "critical" {
		t.Fatalf("%+v", open)
	}
	rows, err := d.Store.SamplesBetween(t.Context(), db.SamplesBetweenParams{From: 0, Until: now.Unix()})
	if err != nil || len(rows) != 10 || rows[0].Sample != `{"memory.used":99}` {
		t.Fatalf("%v %v", rows, err)
	}
	if err := metrics.Select(t.Context(), d.Store, nil); err != nil {
		t.Fatal(err)
	}
	minute()
	if open := unresolved(t, d); len(open) != 0 {
		t.Fatalf("the metric is off but its alert stays: %+v", open)
	}
}

func TestAlertsAreSentOnce(t *testing.T) {
	d := newDeps(t)
	var sent []string
	fail := map[string]bool{}
	original := sendMessage
	t.Cleanup(func() { sendMessage = original })
	sendMessage = func(_ context.Context, _ string, c notify.Config, m notify.Message) error {
		if fail[c["url"]] {
			return errors.New("no answer")
		}
		sent = append(sent, fmt.Sprintf("%s:%s:%v", c["url"], m.Severity, m.Resolved))
		return nil
	}
	for _, c := range []struct{ name, severity string }{{"all", "info"}, {"critical", "critical"}} {
		id, err := d.Store.CreateChannel(t.Context(), db.CreateChannelParams{Name: c.name, Kind: "webhook", ConfigEnc: []byte{}, MinSeverity: c.severity, Enabled: 1})
		if err != nil {
			t.Fatal(err)
		}
		sealed, err := d.Box.SealJSON(ChannelLabel(id), notify.Config{"url": c.name})
		if err != nil {
			t.Fatal(err)
		}
		if err := d.Store.UpdateChannel(t.Context(), db.UpdateChannelParams{Name: c.name, Kind: "webhook", ConfigEnc: sealed, MinSeverity: c.severity, Enabled: 1, ID: id}); err != nil {
			t.Fatal(err)
		}
	}
	// run executes the waiting jobs, those with a later start, too.
	run := func() {
		t.Helper()
		for {
			job, err := d.Store.ClaimJob(t.Context(), time.Now().Add(time.Hour).Unix())
			if err != nil {
				return
			}
			(&Worker{Deps: d}).execute(t.Context(), job)
		}
	}
	expect := func(want ...string) {
		t.Helper()
		run()
		if strings.Join(sent, " ") != strings.Join(want, " ") {
			t.Fatalf("sent %v, want %v", sent, want)
		}
		sent = nil
	}
	raise := func(severity string) {
		t.Helper()
		if err := RaiseAlert(t.Context(), d, Alert{Key: "k", Severity: severity, Title: "Trouble"}); err != nil {
			t.Fatal(err)
		}
	}
	raise("warning")
	raise("warning")
	expect("all:warning:false")
	raise("critical")
	raise("warning") // doesn't lower it
	expect("all:critical:false", "critical:critical:false")
	for range 2 {
		if err := ClearAlert(t.Context(), d, "k"); err != nil {
			t.Fatal(err)
		}
	}
	expect("all:critical:true", "critical:critical:true")

	fail["critical"] = true
	raise("critical")
	job, err := d.Store.ClaimJob(t.Context(), time.Now().Unix())
	if err != nil {
		t.Fatal(err)
	}
	(&Worker{Deps: d}).execute(t.Context(), job)
	channels, err := d.Store.ListChannels(t.Context())
	if err != nil || channels[1].LastError != "no answer" {
		t.Fatalf("%+v %v", channels, err)
	}
	fail["critical"] = false
	expect("all:critical:false", "critical:critical:false") // only the failed channel gets it again
}

func TestUptimeStates(t *testing.T) {
	d := newDeps(t)
	site := activeSite(t, d, "shop")
	id, err := d.Store.CreateUptimeCheck(t.Context(), db.CreateUptimeCheckParams{SiteID: &site.ID, Kind: UptimeHTTP, Options: "{}", AlertAfter: DefaultAlertAfter, Url: "https://shop.test/x?token=secret", IntervalS: 300, Enabled: 1})
	if err != nil {
		t.Fatal(err)
	}
	var failure error
	original := probe
	t.Cleanup(func() { probe = original })
	probe = func(context.Context, *Deps, db.UptimeCheck) error { return failure }
	step := func(after time.Duration, wantState string, wantOpen int) {
		t.Helper()
		if err := checkUptime(t.Context(), d, time.Now().Add(after)); err != nil {
			t.Fatal(err)
		}
		c, err := d.Store.GetUptimeCheck(t.Context(), id)
		if err != nil || c.State != wantState || len(unresolved(t, d)) != wantOpen {
			t.Fatalf("%+v, %d alerts, want %s and %d", c, len(unresolved(t, d)), wantState, wantOpen)
		}
	}
	step(0, "up", 0)
	failure = errors.New("no answer")
	step(time.Minute, "up", 0) // not due yet
	step(time.Hour, "up", 0)
	step(time.Minute, "up", 0) // checked again soon after a failure
	step(time.Minute, "down", 1)
	step(time.Hour, "down", 1)
	if a := unresolved(t, d)[0]; strings.Contains(a.Detail, "secret") || a.SiteID == nil {
		t.Fatalf("%+v", a)
	}
	failure = nil
	step(time.Hour, "up", 0)
	if err := d.Store.SetSiteState(t.Context(), db.SetSiteStateParams{State: "suspended", ID: site.ID}); err != nil {
		t.Fatal(err)
	}
	failure = errors.New("suspended")
	for range 3 {
		step(time.Hour, "up", 0)
	}
	// Somebody pauses the check while a look is on its way: its answer is too late, and no alert may stay that nothing would close.
	back := func() {
		if err := d.Store.SetSiteState(t.Context(), db.SetSiteStateParams{State: "active", ID: site.ID}); err != nil {
			t.Fatal(err)
		}
	}
	back()
	execSQL(t, d, "UPDATE uptime_checks SET failures = 2")
	probe = func(context.Context, *Deps, db.UptimeCheck) error {
		execSQL(t, d, "UPDATE uptime_checks SET enabled = 0, failures = 0")
		return failure
	}
	step(time.Hour, "up", 0)
	// A site that goes offline on purpose takes its alert along.
	execSQL(t, d, "UPDATE uptime_checks SET enabled = 1, failures = 2")
	probe = func(context.Context, *Deps, db.UptimeCheck) error { return failure }
	step(time.Hour, "down", 1)
	if err := dropUnwatched(t.Context(), d); err != nil || len(unresolved(t, d)) != 1 {
		t.Fatal("the alert of a watched site is gone", err)
	}
	if err := d.Store.SetSiteState(t.Context(), db.SetSiteStateParams{State: "suspended", ID: site.ID}); err != nil {
		t.Fatal(err)
	}
	if err := dropUnwatched(t.Context(), d); err != nil || len(unresolved(t, d)) != 0 {
		t.Fatal("the alert stays", err)
	}
}

func TestUptimeRunIsBounded(t *testing.T) {
	d := newDeps(t)
	slow, quick := activeSite(t, d, "slow"), activeSite(t, d, "quick")
	add := func(site *int64) {
		if _, err := d.Store.CreateUptimeCheck(t.Context(), db.CreateUptimeCheckParams{SiteID: site, Kind: UptimeHTTP, Options: "{}", AlertAfter: DefaultAlertAfter, Url: "https://shop.test/", IntervalS: 300, Enabled: 1}); err != nil {
			t.Fatal(err)
		}
	}
	for range 80 {
		add(&slow.ID)
	}
	add(&quick.ID)
	add(nil)
	var mu sync.Mutex
	seen := map[int64]int{}
	original := probe
	t.Cleanup(func() { probe = original })
	probe = func(_ context.Context, _ *Deps, c db.UptimeCheck) error {
		mu.Lock()
		defer mu.Unlock()
		if c.SiteID == nil {
			seen[0]++
		} else {
			seen[*c.SiteID]++
		}
		return nil
	}
	if err := checkUptime(t.Context(), d, time.Now()); err != nil {
		t.Fatal(err)
	}
	if seen[slow.ID] != uptimePerSite || seen[quick.ID] != 1 || seen[0] != 1 {
		t.Errorf("checks per site: %v", seen)
	}
}

func TestUptimeAlertCantForgeLines(t *testing.T) {
	d := newDeps(t)
	c := db.UptimeCheck{Kind: UptimeHTTP, Options: "{}", AlertAfter: 3, Url: "https://shop.test/a%0AServer: other", State: "up", Failures: 2}
	id, err := d.Store.CreateUptimeCheck(t.Context(), db.CreateUptimeCheckParams{Kind: UptimeHTTP, Options: "{}", AlertAfter: DefaultAlertAfter, Url: c.Url, IntervalS: 300, Enabled: 1})
	if err != nil {
		t.Fatal(err)
	}
	c.ID = id
	original := probe
	t.Cleanup(func() { probe = original })
	probe = func(context.Context, *Deps, db.UptimeCheck) error { return errors.New("No answer.") }
	if err := checkOne(t.Context(), d, c); err != nil {
		t.Fatal(err)
	}
	if a := unresolved(t, d)[0]; strings.Contains(a.Detail, "\n") || !strings.Contains(a.Detail, "%0A") {
		t.Errorf("%q", a.Detail)
	}
}

func TestFetch(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/broken":
			w.WriteHeader(http.StatusInternalServerError)
		case "/inside":
			http.Redirect(w, r, "http://127.0.0.1/", http.StatusFound)
		default:
			_, _ = w.Write([]byte("welcome"))
		}
	}))
	defer s.Close()
	client := netguard.Client(netguard.Dialer{Timeout: time.Second}, 5)
	client.Transport = s.Client().Transport // reaches the test server, but the redirect is still checked
	base := "http://example.com"
	client.Transport.(*http.Transport).DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, s.Listener.Addr().String())
	}
	for _, c := range []struct{ path, keyword, want string }{{"/", "", ""}, {"/", "welcome", ""}, {"/", "goodbye", "expected text"}, {"/broken", "", "500"}, {"/inside", "", "private network"}} {
		err := fetch(t.Context(), client, base+c.path, c.keyword)
		if (err == nil) != (c.want == "") || (err != nil && !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s: %v", c.path, err)
		}
	}
	if err := probe(t.Context(), newDeps(t), db.UptimeCheck{Kind: UptimeHTTP, Options: "{}", Url: strings.Replace(s.URL, "127.0.0.1", "localhost", 1)}); err == nil || !strings.Contains(err.Error(), "private network") {
		t.Errorf("a name of the server itself: %v", err)
	}
}

func TestOwnHost(t *testing.T) {
	d := newDeps(t)
	mine, other := activeSite(t, d, "mine"), activeSite(t, d, "other")
	for name, id := range map[string]int64{"mine.test": mine.ID, "*.wild.test": mine.ID, "other.test": other.ID} {
		if err := d.Store.AddSiteDomain(t.Context(), db.AddSiteDomainParams{Domain: name, SiteID: id}); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.Store.SetSetting(t.Context(), db.SetSettingParams{Key: SettingHostname, Value: "Panel.wild.test"}); err != nil {
		t.Fatal(err)
	}
	own := ownHost(t.Context(), d, &mine.ID)
	for host, want := range map[string]bool{"mine.test": true, "MINE.test.": true, "a.wild.test": true, "panel.wild.test": false, "a.b.wild.test": false, "wild.test": false, "other.test": false, "localhost": false} {
		if own(host) != want {
			t.Errorf("%s: %v", host, !want)
		}
	}
	if !ownHost(t.Context(), d, nil)("other.test") {
		t.Error("a check of an admin may reach every site")
	}
}

func TestTrafficReader(t *testing.T) {
	d := newDeps(t)
	site := activeSite(t, d, "shop")
	now := time.Now()
	var log []byte
	add := func(path string, status int) {
		log = fmt.Appendf(log, "203.0.113.9 - - [%s] \"GET %s HTTP/1.1\" %d 10 \"-\" \"B\" shop.test 0.1\n", now.Format(time.RFC3339), path, status)
	}
	read := func(r *trafficReader) {
		t.Helper()
		if err := r.read(t.Context(), d, now); err != nil {
			t.Fatal(err)
		}
	}
	parts := 0
	follow := func(_ context.Context, _ *Deps, _ string, from traffic.Cursor) ([]byte, traffic.Cursor, error) {
		parts++
		data := log[from.Offset:]
		if end := bytes.LastIndexByte(data[:min(len(data), 300<<10)], '\n'); end >= 0 {
			data = data[:end+1]
		}
		return data, traffic.Cursor{Inode: 1, Offset: from.Offset + int64(len(data))}, nil
	}
	config := `{"kind":"static","domains":["shop.test"],"redirect_domains":["*.old.test"]}`
	if err := d.Store.SetSiteConfig(t.Context(), db.SetSiteConfigParams{Config: config, ID: site.ID}); err != nil {
		t.Fatal(err)
	}
	add("/", 200)
	add("/x?q=1", 500)
	r := &trafficReader{log: follow}
	read(r)
	read(r)
	add("/x", 200)
	r = &trafficReader{log: follow} // the worker restarted
	read(r)
	rows, err := d.Store.SiteTraffic(t.Context(), db.SiteTrafficParams{SiteID: site.ID})
	if err != nil || len(rows) != 1 || rows[0].Requests != 3 || rows[0].S5xx != 1 || rows[0].Visitors != 1 || rows[0].Bytes != 30 {
		t.Fatalf("%+v %v", rows, err)
	}
	paths, err := d.Store.SiteTopPaths(t.Context(), db.SiteTopPathsParams{SiteID: site.ID})
	if err != nil || len(paths) != 2 || paths[0].Path != "/x" || paths[0].Requests != 2 || paths[0].Errors != 1 {
		t.Fatalf("%+v %v", paths, err)
	}
	for _, step := range []int64{traffic.Fine, traffic.Coarse} {
		domains, err := d.Store.RequestsByDomain(t.Context(), db.RequestsByDomainParams{SiteID: site.ID, Step: step})
		if err != nil || len(domains) != 1 || domains[0].Domain != "shop.test" || domains[0].Requests != 3 || domains[0].S5xx != 1 {
			t.Fatalf("step %d: %+v %v", step, domains, err)
		}
	}
	parts = 0
	for range 10000 { // several parts in one run
		add("/y", 200)
	}
	read(r)
	if rows, err = d.Store.SiteTraffic(t.Context(), db.SiteTrafficParams{SiteID: site.ID}); err != nil || rows[0].Requests != 10003 || rows[0].Visitors != 1 || parts < 3 {
		t.Fatalf("%+v in %d parts, %v", rows, parts, err)
	}
	var stored int
	if err := d.Store.DB.QueryRowContext(t.Context(), "SELECT (SELECT count(*) FROM settings WHERE value LIKE '%203.0.113%') + (SELECT count(*) FROM site_top_paths WHERE path LIKE '%203.0.113%')").Scan(&stored); err != nil || stored != 0 {
		t.Fatalf("an address was stored: %d %v", stored, err)
	}
}

// One kill is over within a minute: the alert must not close and reopen for each of them.
func TestEventAlertStaysOpen(t *testing.T) {
	m := metrics.Metric{ID: "memory.oom_kills", Title: "Programs killed", Warn: 0.001}
	rule := limitOf(m)
	var l level
	var raised, cleared int
	values := append(append([]float64{0.02, 0, 0, 0.02}, make([]float64, 60)...), 0.02)
	for _, v := range values {
		raise, clear := l.watch(rule, m, v)
		if raise != nil {
			raised++
		}
		if clear {
			cleared++
		}
	}
	if raised != 2 || cleared != 1 {
		t.Fatalf("raised %d, cleared %d", raised, cleared)
	}
}
