package jobs

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/clock"
	"bulwarkcp/internal/events"
	"bulwarkcp/internal/panelupdate"
	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
)

const (
	settingPanelAuto    = "panel_auto_update"
	settingPanelHour    = "panel_update_hour"
	settingPanelRelease = "panel_release"
	settingPanelTried   = "panel_update_tried"
	settingRolloutID    = "rollout_id"

	defaultPanelHour = 4
	panelWindow      = 2 * time.Hour
	panelUpdateDone  = "panel-update:done"
	panelUpdateBad   = "panel-update:failed"
	panelUpdateLate  = "panel-update:waiting"
	panelIndexBad    = "panel-update:index"
	// securityPatience is how long a release that closes a hole may wait before people hear of it and no job holds it up any more.
	securityPatience = 24 * time.Hour
	// PingKind is a job without work. It proves that the worker takes jobs.
	PingKind = "system.ping"
)

// Jobs that leave something half done when the update restarts the panel. Those that a site can start and draw out at will, such as
// site.deploy, aren't here: they would keep updates away.
var worthWaiting = []string{
	"backup.run", "backup.restore", "database.import", "feature.set", "component.install", "system.upgrade", "php.rollback", "php.extension", "stack.apply", "stack.delete",
	stackBackup, stackRestore, stackModule, stackUpgrade, stackSave, stackSavePack, panelBackup, panelRebuild,
	"site.create", "site.clone", "site.push", "site.restore", "site.purge", "site.wordpress", wordPressUpdates, "nginx.protocols", "site.app", benchmarkKind, vpnApply,
	packInstall, packRemove, AppCreate, AppSetUp, AppSettings, AppSource, AppActivate, AppDelete, AppForget, appRecover,
}

// PanelPlan is when the panel updates itself.
type PanelPlan struct {
	Automatic bool
	Hour      int
}

func GetPanelPlan(ctx context.Context, s *store.Store) (PanelPlan, error) {
	auto, err1 := s.Setting(ctx, settingPanelAuto)
	hour, err2 := s.Setting(ctx, settingPanelHour)
	p := PanelPlan{Automatic: auto != "0", Hour: defaultPanelHour}
	if h, err := strconv.Atoi(hour); err == nil && h >= 0 && h < 24 {
		p.Hour = h
	}
	return p, errors.Join(err1, err2)
}

// PanelPlanSet says whether somebody has decided about it yet.
func PanelPlanSet(ctx context.Context, s *store.Store) (bool, error) {
	auto, err := s.Setting(ctx, settingPanelAuto)
	return auto != "", err
}

func SetPanelPlan(ctx context.Context, s *store.Store, p PanelPlan) error {
	auto := "0"
	if p.Automatic {
		auto = "1"
	}
	return s.Tx(ctx, func(q *db.Queries) error {
		return errors.Join(q.SetSetting(ctx, db.SetSettingParams{Key: settingPanelAuto, Value: auto}),
			q.SetSetting(ctx, db.SetSettingParams{Key: settingPanelHour, Value: strconv.Itoa(p.Hour)}))
	})
}

// PanelRelease is the answer of the last look into the repository.
type PanelRelease struct {
	ops.PanelReleaseOut
	CheckedAt int64  `json:"checked_at"` // the last look that found a usable index
	Since     int64  `json:"since"`      // when the version in Seen was first offered
	Seen      string `json:"seen"`
}

func GetPanelRelease(ctx context.Context, s *store.Store) (r PanelRelease, err error) {
	raw, err := s.Setting(ctx, settingPanelRelease)
	if err == nil && raw != "" {
		err = json.Unmarshal([]byte(raw), &r)
	}
	return r, err
}

// CheckPanelRelease asks what apt knows, or downloads the panel's index first.
func CheckPanelRelease(ctx context.Context, d *Deps, refresh bool) (r PanelRelease, err error) {
	out, err := d.Agent.PanelRelease(ctx, ops.PanelReleaseIn{Refresh: refresh})
	if err != nil {
		return r, err
	}
	before, err := GetPanelRelease(ctx, d.Store)
	if err != nil {
		return r, err
	}
	r = nextRelease(before, out, time.Now().Unix())
	raw, err := json.Marshal(r)
	if err != nil {
		return r, err
	}
	return r, d.Store.SetSetting(ctx, db.SetSettingParams{Key: settingPanelRelease, Value: string(raw)})
}

func nextRelease(before PanelRelease, found ops.PanelReleaseOut, now int64) PanelRelease {
	next := PanelRelease{PanelReleaseOut: found, CheckedAt: now, Since: now, Seen: found.Offered}
	if found.Problem != "" {
		next.CheckedAt = before.CheckedAt
	}
	// An unusable index offers nothing for a while. That must not restart the clock of a waiting security release.
	if before.Since != 0 && (found.Offered == before.Seen || found.Problem != "" && found.Offered == "") {
		next.Since, next.Seen = before.Since, before.Seen
	}
	return next
}

// PanelIndexProblem explains a problem that the agent found.
func PanelIndexProblem(problem string) string {
	if problem == panelupdate.WrongIndex {
		return "The repository of BulwarkCP serves the package index of another release channel. It offers no updates until it serves the right one. If this stays, the server in between may be tampering with it."
	}
	return "The package index of BulwarkCP is missing or past its end, so newer versions may exist that this server doesn't see. If this stays, the repository isn't maintained, can't be reached, or somebody holds back its updates. A wrong clock on this server also causes it."
}

type panelUpdateArgs struct {
	Version string `json:"version"`
}

func PanelUpdateSpec(version string) Spec {
	return Spec{Kind: "panel.update", Title: "Update BulwarkCP to " + version, Lock: SystemLock, Args: panelUpdateArgs{version}}
}

func startPanelUpdate(ctx context.Context, r *Run, a panelUpdateArgs) error {
	release, err := CheckPanelRelease(ctx, r.Deps, true)
	if err != nil {
		return err
	}
	if release.Offered != a.Version {
		return fmt.Errorf("the repository doesn't offer version %s any more", a.Version)
	}
	if _, err := r.Agent.PanelUpdate(ctx, ops.PanelUpdateIn{Version: a.Version}); err != nil {
		return err
	}
	r.Result = "The update has started. The panel restarts during it and reports the result."
	return nil
}

// autoPanelUpdate starts an update that the last look has found, once per night.
func autoPanelUpdate(ctx context.Context, d *Deps, now time.Time) error {
	plan, err := GetPanelPlan(ctx, d.Store)
	if err != nil || !plan.Automatic {
		return err
	}
	release, err := GetPanelRelease(ctx, d.Store)
	if err != nil || !release.Repository || release.Offered == "" {
		return err
	}
	id, err := rolloutID(ctx, d.Store)
	if err != nil || !inPanelWindow(now, plan.Hour, id) || !rolledOut(release.PanelReleaseOut, id) {
		return err
	}
	last, err := panelupdate.Last()
	if err != nil || (last != nil && last.To == release.Offered && last.Outcome != panelupdate.Unchanged) {
		return err // a version that failed here isn't tried again on its own
	}
	tried, err := d.Store.Setting(ctx, settingPanelTried)
	if err != nil {
		return err
	}
	if at, _ := strconv.ParseInt(tried, 10, 64); now.Sub(time.Unix(at, 0)) < 12*time.Hour {
		return nil
	}
	if !overdue(release, now) {
		if wait, err := worthWaitingFor(ctx, d); err != nil || wait {
			return err
		}
	}
	if err := d.Store.SetSetting(ctx, db.SetSettingParams{Key: settingPanelTried, Value: strconv.FormatInt(now.Unix(), 10)}); err != nil {
		return err
	}
	spec := PanelUpdateSpec(release.Offered)
	spec.Actor = "system"
	return enqueueAndWake(ctx, d, spec)
}

// overdue: a security release has waited too long.
func overdue(r PanelRelease, now time.Time) bool {
	return r.Offered != "" && r.Security && now.Sub(time.Unix(r.Since, 0)) >= securityPatience
}

func worthWaitingFor(ctx context.Context, d *Deps) (bool, error) {
	running, err := d.Store.ListJobs(ctx, db.ListJobsParams{State: new("running")})
	return slices.ContainsFunc(running, func(j db.Job) bool { return slices.Contains(worthWaiting, j.Kind) }), err
}

// warnOfWaitingRelease tells people that a security release isn't installed, whatever the reason is.
func warnOfWaitingRelease(ctx context.Context, d *Deps, now time.Time) error {
	release, err := GetPanelRelease(ctx, d.Store)
	if err != nil || !overdue(release, now) {
		return err
	}
	last, err := panelupdate.Last()
	if err != nil || (last != nil && last.To == release.Offered && last.Outcome == panelupdate.Updated) {
		return err // the last look is older than the update
	}
	return RaiseAlert(ctx, d, Alert{Key: panelUpdateLate, Severity: "critical", Title: "A security update of BulwarkCP is waiting",
		Detail: "Version " + release.Offered + " closes security holes and is available for more than a day. Install it under System, or run on the server: sudo bulwarkcp update"})
}

// rolloutID is random and never leaves the server. It only spreads servers over the stages of a release and over the hour.
func rolloutID(ctx context.Context, s *store.Store) (string, error) {
	id, err := s.Setting(ctx, settingRolloutID)
	if err != nil || id != "" {
		return id, err
	}
	id = rand.Text()
	return id, s.SetSetting(ctx, db.SetSettingParams{Key: settingRolloutID, Value: id})
}

// share spreads servers evenly below limit, differently for each topic.
func share(id, topic string, limit uint64) int {
	sum := sha256.Sum256([]byte(id + "\n" + topic))
	return int(binary.BigEndian.Uint64(sum[:]) % limit)
}

func rolledOut(r ops.PanelReleaseOut, id string) bool {
	return r.Security || share(id, r.Offered, 100) < r.Rollout
}

func inPanelWindow(now time.Time, hour int, id string) bool {
	start := time.Date(now.Year(), now.Month(), now.Day(), hour, share(id, "minute", 60), 0, 0, now.Location())
	since := now.Sub(start)
	if since < 0 {
		since += 24 * time.Hour
	}
	return since < panelWindow
}

// ReportPanelUpdate tells people how an update ended.
func ReportPanelUpdate(ctx context.Context, d *Deps, r panelupdate.Result) error {
	ok := int64(0)
	if r.Outcome == panelupdate.Updated {
		ok = 1
	}
	detail, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if err := d.Store.AddAudit(ctx, db.AddAuditParams{At: r.FinishedAt, ActorType: "system", Actor: "system", Action: "panel-update", Target: r.To, Detail: string(detail), Ok: ok}); err != nil {
		return err
	}
	if ok == 1 {
		err = errors.Join(ClearAlert(ctx, d, panelUpdateBad), ClearAlert(ctx, d, panelUpdateLate))
	}
	return errors.Join(err, RaiseAlert(ctx, d, panelUpdateAlert(r)), events.Publish(ctx, d.Store, events.Event{Type: "system", Data: map[string]any{}}))
}

func panelUpdateAlert(r panelupdate.Result) Alert {
	if r.Outcome == panelupdate.RolledBack && r.Blocked {
		return Alert{Key: panelUpdateBad, Severity: "critical", Title: "A security update of BulwarkCP to " + r.To + " was undone",
			Detail: "Version " + r.From + " runs again with its security holes. The new root agent worked, but the web interface or the worker failed twice, which a site that overloads the server can cause. " +
				"Look at the load, then run on the server: sudo bulwarkcp update. Reason: " + r.Reason}
	}
	switch r.Outcome {
	case panelupdate.Updated:
		return Alert{Key: panelUpdateDone, Severity: "info", Title: "BulwarkCP was updated to " + r.To, Detail: "It replaces version " + r.From + "."}
	case panelupdate.RolledBack:
		return Alert{Key: panelUpdateBad, Severity: "warning", Title: "The update of BulwarkCP to " + r.To + " was undone",
			Detail: "Version " + r.From + " runs again. The sites were not affected. Reason: " + r.Reason}
	case panelupdate.Unchanged:
		return Alert{Key: panelUpdateBad, Severity: "warning", Title: "The update of BulwarkCP to " + r.To + " did not start",
			Detail: "Version " + r.From + " still runs. Reason: " + r.Reason}
	}
	return Alert{Key: panelUpdateBad, Severity: "critical", Title: "The update of BulwarkCP to " + r.To + " failed and could not be undone",
		Detail: "Read the log on the server: journalctl -u bulwarkcp-update. Reason: " + r.Reason}
}

// checkPanel is part of the look for updates. The good news stays for a day.
func checkPanel(ctx context.Context, r *Run) error {
	release, err := CheckPanelRelease(ctx, r.Deps, false)
	if err != nil {
		return err
	}
	if release.Problem != "" { // a new look solves it when the repository is in order again
		if again, err := CheckPanelRelease(ctx, r.Deps, true); err == nil {
			release = again
		}
	}
	if err := reportIndex(ctx, r.Deps, release); err != nil {
		return err
	}
	open, err := r.Store.OpenAlert(ctx, panelUpdateDone)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil || time.Since(time.Unix(open.OpenedAt, 0)) < 24*time.Hour {
		return err
	}
	// Nobody needs a message that good news is over.
	_, err = r.Store.ResolveAlert(ctx, db.ResolveAlertParams{ResolvedAt: time.Now().Unix(), Key: panelUpdateDone})
	return err
}

func reportIndex(ctx context.Context, d *Deps, r PanelRelease) error {
	if r.Problem != "" {
		return RaiseAlert(ctx, d, Alert{Key: panelIndexBad, Severity: "warning", Title: "BulwarkCP can't see its updates", Detail: PanelIndexProblem(r.Problem)})
	}
	err := ClearAlert(ctx, d, panelIndexBad)
	if !overdue(r, time.Now()) { // withdrawn, or a newer one took its place
		err = errors.Join(err, ClearAlert(ctx, d, panelUpdateLate))
	}
	return err
}

func init() {
	Handle("panel.update", startPanelUpdate)
	Handle(PingKind, func(context.Context, *Run, struct{}) error { return nil })
	Every("panel update", 30*time.Minute, func(ctx context.Context, d *Deps) error {
		return errors.Join(warnOfWaitingRelease(ctx, d, time.Now()), autoPanelUpdate(ctx, d, clock.Now()))
	})
}
