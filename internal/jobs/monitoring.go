package jobs

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/kernel"
	"bulwarkcp/internal/metrics"
	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
	"bulwarkcp/internal/traffic"
)

// limit watches recorded metrics that have a warning level. The alert opens after some minutes above it and closes after
// the same time well below it, so a value close to the level doesn't cause a flood of messages.
type limit struct {
	prefix, suffix string
	minutes        int
	critical       float64 // 0: every alert is a warning
	title, detail  string  // %s is the device or path, and the value
	calm           int     // minutes below the level until it closes; 0: as long as minutes
}

const clearBelow = 0.95

var limits = []limit{
	{"space.", ".used", 3, 95, "%s is almost full", "%s of the space is used. Delete old files, logs or backups, or enlarge the disk. Sites and databases stop working when it is full.", 0},
	{"space.", ".inodes", 3, 95, "%s is running out of file entries", "%s of the possible files exist. Look for folders with a huge number of small files, such as caches and sessions.", 0},
	{"space.", ".errors", 1, 1, "%s has file system errors", "The file system reported %s errors. Make a backup now, then check the disk.", 0},
	{"raid.", ".degraded", 1, 1, "%s: a disk is missing", "%s of its disks failed or were removed. Replace them soon, the RAID may not survive another failure.", 0},
	{"memory.used", "", 10, 97, "The server is short of memory", "%[2]s of the memory is in use. Look at the largest programs under System, or lower the limits of sites.", 0},
	{"memory.mc", ".uncorrected", 1, 1, "%s reports defective memory", "%s errors could not be repaired. Replace the memory module.", 0},
	{"memory.mc", ".corrected", 1, 0, "%s reports memory errors", "%s errors were repaired since the start. A growing number announces a failing module.", 0},
	{"swap.used", "", 30, 0, "The server swaps a lot", "%[2]s of the swap space is in use. The server probably needs more memory.", 0},
	{"temp.", "", 5, 0, "%s is too high", "It is at %s. Check fans, dust and air flow.", 0},
	{"cpu.used", "", 30, 0, "The processor is constantly busy", "It has been at %[2]s for half an hour. Look at the busiest programs under System.", 0},
	{"conntrack.used", "", 3, 95, "The firewall runs out of room for connections", "%[2]s of its table is in use. When it is full, visitors can't connect. This can be an attack.", 0},
	{"pressure.memory.full", "", 10, 0, "Programs stall for lack of memory", "For %[2]s of the time nothing got done because all programs waited for memory. Add memory, or lower the limits of sites.", 0},
	{"pressure.io.full", "", 15, 0, "The disks slow everything down", "For %[2]s of the time all programs waited for the disks. Look at the busiest programs under System, and at backups or imports that are running.", 0},
	{"cpu.steal", "", 30, 0, "The host of this virtual server is overbooked", "%[2]s of the processor time was taken by the host. If this goes on, ask your provider.", 0},
	// Events are over at once, so these stay open for a while instead of being sent again for each one.
	{"memory.oom_kills", "", 1, 0, "Programs were ended for lack of memory", "The server ran out of memory and ended programs. Look at the largest programs under System, or lower the limits of sites.", 60},
	{"", ".oom_kills", 1, 0, "%s: programs were ended for lack of memory", "The memory limit was reached. Raise the limit, or look for what needs so much.", 60},
	{"net.", ".errors_in", 10, 0, "%s receives damaged packets", "Check the cable and the port, or ask your provider.", 0},
	{"net.", ".errors_out", 10, 0, "%s cannot send packets", "Check the cable and the port, or ask your provider.", 0},
}

func limitOf(m metrics.Metric) *limit {
	if m.Warn == 0 {
		return nil
	}
	for i := range limits {
		l := &limits[i]
		if strings.HasPrefix(m.ID, l.prefix) && strings.HasSuffix(m.ID, l.suffix) && (l.suffix != "" || strings.HasSuffix(l.prefix, ".") || m.ID == l.prefix) {
			return l
		}
	}
	return nil
}

func (l *limit) alert(m metrics.Metric, v float64) Alert {
	severity := "warning"
	if l.critical > 0 && v >= l.critical {
		severity = "critical"
	}
	name, _, _ := strings.Cut(m.Title, ": ")
	value := fmt.Sprintf("%.0f", v)
	switch m.Unit {
	case "percent":
		value += " %"
	case "celsius":
		value += " °C"
	}
	return Alert{Key: metricKey + m.ID, Severity: severity, Title: fill(l.title, name, ""), Detail: fill(l.detail, value, value)}
}

// fill puts the values into a text that may use the first, only the second or none.
func fill(text, first, second string) string {
	return strings.NewReplacer("%[2]s", second, "%s", first).Replace(text)
}

const metricKey = "metric:"

// level is the state of one watched metric.
type level struct {
	above, below int // minutes in a row
	severity     string
	settled      bool // the alert is known to be closed
}

// watch returns the alert to raise, or clear when the alert can be closed.
func (l *level) watch(rule *limit, m metrics.Metric, v float64) (raise *Alert, clear bool) {
	switch {
	case v >= m.Warn:
		l.above, l.below = l.above+1, 0
		if a := rule.alert(m, v); l.above >= rule.minutes && severityRank[a.Severity] > severityRank[l.severity] {
			l.severity, l.settled = a.Severity, false
			return &a, false
		}
	case v < m.Warn*clearBelow:
		l.above, l.below = 0, l.below+1
		if l.below >= max(rule.calm, rule.minutes) && !l.settled {
			l.severity, l.settled = "", true
			return nil, true
		}
	default:
		l.above, l.below = 0, 0
	}
	return nil, false
}

const rediscover = 10 * time.Minute

// recorder writes one row of metrics a minute.
type recorder struct {
	collector  *metrics.Collector
	options    metrics.Options
	discovered time.Time
	levels     map[string]*level
	buf        []byte
}

func newRecorder(root string) *recorder {
	return &recorder{collector: metrics.New(root), levels: map[string]*level{}}
}

func (r *recorder) record(ctx context.Context, d *Deps, now time.Time) error {
	o, err := metrics.Load(ctx, d.Store)
	if err != nil {
		return err
	}
	if !o.Equal(&r.options) || now.Sub(r.discovered) >= rediscover {
		r.collector.Discover(o)
		r.options, r.discovered = o, now
		if err := r.forget(ctx, d); err != nil {
			return err
		}
	}
	r.collector.Sample(now)
	r.buf = r.collector.AppendJSON(r.buf[:0], 0, true)
	if len(r.buf) > len("{}") {
		if err := d.Store.AddSample(ctx, db.AddSampleParams{At: now.Unix(), Sample: string(r.buf)}); err != nil {
			return err
		}
	}
	var problems []error
	r.collector.Values(func(m metrics.Metric, v float64) {
		rule := limitOf(m)
		if rule == nil {
			return
		}
		l := r.levels[m.ID]
		if l == nil {
			l = &level{}
			r.levels[m.ID] = l
		}
		if raise, clear := l.watch(rule, m, v); raise != nil {
			problems = append(problems, RaiseAlert(ctx, d, *raise))
		} else if clear {
			problems = append(problems, ClearAlert(ctx, d, metricKey+m.ID))
		}
	})
	return errors.Join(problems...)
}

// forget drops the state and the alerts of metrics that are gone or switched off.
func (r *recorder) forget(ctx context.Context, d *Deps) error {
	enabled := map[string]bool{}
	for _, m := range r.collector.Catalog() {
		if m.Enabled {
			enabled[m.ID] = true
		}
	}
	for id := range r.levels {
		if !enabled[id] {
			delete(r.levels, id)
		}
	}
	return clearStaleAlerts(ctx, d, metricKey, func(id string) bool { return enabled[id] })
}

// checkServices opens an alert for each service that crashed.
func checkServices(ctx context.Context, d *Deps) error {
	res, err := d.Agent.ServiceList(ctx, ops.ServiceListIn{})
	if err != nil {
		return err
	}
	failed := map[string]bool{}
	for _, s := range res.Services {
		if !s.Installed || s.Active != "failed" {
			continue
		}
		failed[s.Name] = true
		if err := RaiseAlert(ctx, d, Alert{Key: "service:" + s.Name, Severity: "critical", Title: s.Name + " has stopped working", Detail: "The service crashed or could not start. Try to restart it under System. If it stops again, its log says why."}); err != nil {
			return err
		}
	}
	return clearStaleAlerts(ctx, d, "service:", func(name string) bool { return failed[name] })
}

const (
	keepTraffic = 90
	keepAlerts  = 180
)

func init() {
	r := newRecorder("")
	Every("metrics", time.Minute, func(ctx context.Context, d *Deps) error { return r.record(ctx, d, time.Now()) })
	Every("services", 5*time.Minute, checkServices)
	Every("monitoring.cleanup", time.Hour, func(ctx context.Context, d *Deps) error {
		now := time.Now()
		old := now.AddDate(0, 0, -keepTraffic).Unix()
		return errors.Join(
			metrics.Compact(ctx, d.Store, now), d.Store.DeleteOldTraffic(ctx, old), d.Store.DeleteOldTopPaths(ctx, old),
			d.Store.DeleteOldRequests(ctx, db.DeleteOldRequestsParams{Fine: now.Add(-traffic.FineFor).Unix(), Coarse: old}),
			d.Store.DeleteOldAlerts(ctx, now.AddDate(0, 0, -keepAlerts).Unix()),
		)
	})
}

const (
	updatesKey      = "updates.pending"
	updatesHeld     = "updates:held" // an alert, like the next two
	updatesSecurity = "updates:security"
	updatesWaiting  = "updates:waiting"
)

// Updates is what the dashboard says about pending updates.
type Updates struct {
	All      int `json:"all"`
	Security int `json:"security"`
	// Held names packages whose security updates wait because somebody keeps a package at its version. All doesn't count them.
	Held []string `json:"held,omitempty"`
	// Of services and languages, so that the overview can compare them with what is installed.
	Programs []ops.Package     `json:"programs,omitempty"`
	Newest   map[string]string `json:"newest,omitempty"` // what comes from no package, by its id: Node.js, Composer, WP-CLI
	At       int64             `json:"at,omitempty"`     // last look at the package servers
	Seen     string            `json:"seen,omitempty"`   // fingerprint of the waiting packages
}

// PendingUpdates returns the result of the last look.
func PendingUpdates(ctx context.Context, s *store.Store) (u Updates, err error) {
	raw, err := s.Setting(ctx, updatesKey)
	if err == nil && raw != "" {
		err = json.Unmarshal([]byte(raw), &u)
	}
	return u, err
}

type lookArgs struct {
	Known bool `json:"known"` // only count what the server knows already
}

// CountUpdatesSpec is for a change that needs no new look at the package servers.
func CountUpdatesSpec() Spec {
	return Spec{Kind: "system.updates", Title: "Count the waiting updates", Lock: SystemLock, Args: lookArgs{Known: true}}
}

func lookForUpdates(ctx context.Context, r *Run, a lookArgs) error {
	if a.Known {
		_, err := countUpdates(ctx, r, false)
		return err
	}
	u, err := countUpdates(ctx, r, true)
	if err != nil {
		return errors.Join(err, checkPanel(ctx, r)) // trouble with a repository may be that with the panel's own
	}
	r.Result = fmt.Sprintf("%d updates, %d of them for security", u.All, u.Security)
	return errors.Join(remindOfRestart(ctx, r.Deps, kernel.RestartNeeded()), autoUpdate(ctx, r.Deps, u), closeOldNews(ctx, r.Deps), checkPanel(ctx, r))
}

// countUpdates stores the numbers for the dashboard. With refresh it asks the package servers first.
func countUpdates(ctx context.Context, r *Run, refresh bool) (u Updates, err error) {
	res, err := r.Agent.PackageList(ctx, ops.PackageListIn{Refresh: refresh})
	if err != nil {
		return u, err
	}
	u.Seen = fingerprint(res.Packages)
	var security []string
	for _, p := range res.Packages {
		if p.Held { // nothing that the panel would install
			if p.Security {
				u.Held = append(u.Held, p.Name)
			}
			continue
		}
		u.All++
		if p.Security && p.Current != "" { // a package that others now need comes along with them
			u.Security++
			security = append(security, p.Name)
		}
	}
	if err := u.addPrograms(ctx, r, res.Packages, refresh); err != nil {
		return u, err
	}
	raw, err := json.Marshal(u)
	if err != nil {
		return u, err
	}
	return u, errors.Join(r.Store.SetSetting(ctx, db.SetSettingParams{Key: updatesKey, Value: string(raw)}), alertHeld(ctx, r.Deps, u.Held), alertWaiting(ctx, r.Deps, u, security))
}

// alertWaiting is news again only for other security updates: there are normal ones every few days.
func alertWaiting(ctx context.Context, d *Deps, u Updates, security []string) error {
	automatic, err := d.Store.Setting(ctx, SettingAutoUpdates)
	if err != nil {
		return err
	}
	if len(security) > 0 && automatic != "1" {
		list := strings.Join(security, ", ")
		err = RaiseAlert(ctx, d, Alert{Key: updatesSecurity, Severity: "warning", Title: "Security updates are waiting", Cause: list,
			Detail: "Install them under System, Updates: " + list + "."})
	} else {
		err = ClearAlert(ctx, d, updatesSecurity)
	}
	if u.All > u.Security {
		return errors.Join(err, RaiseAlert(ctx, d, Alert{Key: updatesWaiting, Severity: "info", Title: "Updates of the system are waiting",
			Detail: "Install them under System, Updates, when it suits you."}))
	}
	return errors.Join(err, ClearAlert(ctx, d, updatesWaiting))
}

func alertHeld(ctx context.Context, d *Deps, names []string) error {
	if len(names) == 0 {
		return ClearAlert(ctx, d, updatesHeld)
	}
	list := strings.Join(names, ", ")
	return RaiseAlert(ctx, d, Alert{Key: updatesHeld, Severity: "warning", Title: "Security updates are held back", Cause: list,
		Detail: "Nothing installs them while you keep packages at their version: " + list + ". Let the packages go on under System, Updates."})
}

func (u *Updates) addPrograms(ctx context.Context, r *Run, pending []ops.Package, refresh bool) error {
	before, err := PendingUpdates(ctx, r.Store)
	if err != nil {
		return err
	}
	u.At, u.Newest = before.At, map[string]string{}
	if refresh {
		u.At = time.Now().Unix()
	}
	software, err := r.Agent.SoftwareVersions(ctx, ops.SoftwareVersionsIn{Refresh: refresh})
	if err != nil {
		return err
	}
	for _, p := range software.Programs {
		if newest := cmp.Or(p.Newest, before.Newest[p.ID]); newest != "" {
			u.Newest[p.ID] = newest
		}
		if i := slices.IndexFunc(pending, func(o ops.Package) bool { return p.Package != "" && o.Name == p.Package }); i >= 0 {
			u.Programs = append(u.Programs, pending[i])
		}
	}
	return nil
}

const quietLookEvery = 30 * time.Minute

// quietLook asks only the package servers, between the jobs that look at everything. It starts such a job when something is new, so that
// the list of jobs stays short.
type quietLook struct {
	tried   time.Time
	started string // what the last job was started for: one that fails isn't started again and again
}

func (l *quietLook) due(ctx context.Context, d *Deps) (bool, error) {
	u, err := PendingUpdates(ctx, d.Store)
	return err == nil && u.At != 0 && time.Since(time.Unix(u.At, 0)) >= quietLookEvery && time.Since(l.tried) >= quietLookEvery, err
}

func (l *quietLook) run(ctx context.Context, d *Deps) error {
	l.tried = time.Now()
	res, err := d.Agent.PackageList(ops.WithActor(ctx, "system"), ops.PackageListIn{Refresh: true})
	if err != nil {
		d.Log.Info("no answer about updates; the next job tells the reason if it lasts", "error", err)
		return nil
	}
	before, err := PendingUpdates(ctx, d.Store)
	if err != nil {
		return err
	}
	// The list never has the panel itself, which is pinned to its version.
	panel, err := d.Agent.PanelRelease(ops.WithActor(ctx, "system"), ops.PanelReleaseIn{})
	if err != nil {
		return err
	}
	known, err := GetPanelRelease(ctx, d.Store)
	if err != nil {
		return err
	}
	now := fingerprint(res.Packages)
	if before.Seen == now && panelNews(panel) == panelNews(known.PanelReleaseOut) {
		return d.Store.TouchUpdates(ctx, l.tried.Unix())
	}
	now += panelNews(panel)
	open, err := d.Store.CountOpenJobsOfKind(ctx, "system.updates")
	if err != nil || open > 0 || l.started == now {
		return err
	}
	l.started = now
	return enqueueAndWake(ctx, d, lookSpec())
}

func panelNews(r ops.PanelReleaseOut) string { return fmt.Sprint(r.Offered, r.Rollout, r.Security) }

func fingerprint(packages []ops.Package) string {
	sum := sha256.New()
	for _, p := range packages {
		_, _ = fmt.Fprintln(sum, p.Name, p.Current, p.Candidate, p.Security, p.Held)
	}
	return hex.EncodeToString(sum.Sum(nil)[:12])
}

func lookSpec() Spec {
	return Spec{Kind: "system.updates", Title: "Look for updates", Lock: SystemLock, Actor: "system", Args: struct{}{}}
}

func init() {
	Handle("system.updates", lookForUpdates)
	// A job, because it waits while packages are being installed.
	Every("updates", 6*time.Hour, func(ctx context.Context, d *Deps) error { return enqueueAndWake(ctx, d, lookSpec()) })
	quiet := &quietLook{}
	EveryApart("new packages", 5*time.Minute, quiet.due, quiet.run)
}
