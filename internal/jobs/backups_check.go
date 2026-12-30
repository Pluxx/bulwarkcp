package jobs

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/clock"
	"bulwarkcp/internal/store/db"
)

const (
	backupCheck = "backup.check"
	// checkHour comes after most backups.
	checkHour = 4
)

// Backups wait for the check, so the repository and all sites together get this much time each. Variables for the tests.
var (
	repositoryTime = 3 * time.Hour
	checkTime      = 3 * time.Hour
)

type backupCheckArgs struct {
	TargetID int64 `json:"target_id"`
}

func BackupCheckSpec(target db.BackupTarget) Spec {
	return Spec{Kind: backupCheck, Title: "Check the backups at " + target.Name, Lock: fmt.Sprintf("backup-check:%d", target.ID), Args: backupCheckArgs{target.ID}}
}

func checkAlertKey(targetID int64) string { return fmt.Sprintf("backup-check:%d", targetID) }

// ForgetCheckAlert is for a target that passed, or is gone.
func ForgetCheckAlert(ctx context.Context, d *Deps, targetID int64) error {
	return ClearAlert(ctx, d, checkAlertKey(targetID))
}

// checkParts: with either schedule all data was read once after about a quarter of a year.
func checkParts(days int64) int64 {
	if days == 30 {
		return 3
	}
	return 12
}

// NextCheck with 1 day is the next night.
func NextCheck(now time.Time, days int64) time.Time {
	next := time.Date(now.Year(), now.Month(), now.Day(), checkHour, 0, 0, 0, now.Location())
	if !next.After(now) {
		next = next.AddDate(0, 0, 1)
	}
	return next.AddDate(0, 0, int(days)-1)
}

// enqueueDueChecks starts one at a time; the next comes when that one is done.
func enqueueDueChecks(ctx context.Context, d *Deps, now time.Time) error {
	targets, err := d.Store.ListBackupTargets(ctx)
	if err != nil {
		return err
	}
	next := slices.IndexFunc(targets, func(t db.BackupTarget) bool { return t.CheckDays > 0 && t.CheckNextAt <= now.Unix() })
	if next < 0 {
		return nil
	}
	if open, err := d.Store.CountOpenJobsOfKind(ctx, backupCheck); err != nil || open > 0 {
		return err
	}
	if soon, err := restartsSoon(ctx, d, now); err != nil || soon {
		return err
	}
	target := targets[next]
	spec := BackupCheckSpec(target)
	spec.Actor = "system"
	err = d.Store.Tx(ctx, func(q *db.Queries) error { // together, or one that a person cancels would come back at once
		if err := q.SetTargetCheckNext(ctx, db.SetTargetCheckNextParams{CheckNextAt: NextCheck(now, target.CheckDays).Unix(), ID: target.ID}); err != nil {
			return err
		}
		_, err := Enqueue(ctx, q, d.Box, spec)
		return err
	})
	if err != nil {
		return err
	}
	Wake()
	return nil
}

func checkBackups(ctx context.Context, r *Run, a backupCheckArgs) error {
	target, err := r.Store.GetBackupTarget(ctx, a.TargetID)
	if errors.Is(err, sql.ErrNoRows) {
		return errors.New("the target was removed meanwhile")
	}
	if err != nil {
		return err
	}
	started := max(time.Now().Unix(), target.CheckOkAt+1) // later than the last good end, or this check would look like a good one
	if err := r.Store.SetTargetCheckStarted(ctx, db.SetTargetCheckStartedParams{CheckRunAt: started, ID: target.ID}); err != nil {
		return err
	}
	whole, err := checkTarget(ctx, r, target)
	clean := context.WithoutCancel(ctx)
	if err != nil && ctx.Err() != nil {
		job, lookErr := r.Store.GetJob(clean, r.Job.ID)
		if lookErr == nil && job.Cancel != 0 {
			return err
		}
		// The panel restarts. That says nothing about the backups, so the check is due again.
		return errors.Join(err, checkTonight(clean, r.Deps, target.ID))
	}
	if err != nil {
		if _, gone := r.Store.GetBackupTarget(clean, target.ID); errors.Is(gone, sql.ErrNoRows) { // nothing would ever close the alert
			return err
		}
		// The reason stays in the job: it can name the repository, and alerts leave the server.
		return errors.Join(err, RaiseAlert(clean, r.Deps, Alert{
			Key: checkAlertKey(target.ID), Severity: "critical", Title: "The backups at " + target.Name + " did not pass their check",
			Detail: "Either some are damaged, or the target could not be read. Open the job list to see why.",
		}))
	}
	if !whole { // no fault, but an alert about an earlier one stays open
		return nil
	}
	return errors.Join(
		r.Store.SetTargetCheckOk(clean, db.SetTargetCheckOkParams{CheckOkAt: max(time.Now().Unix(), started), ID: target.ID}),
		ForgetCheckAlert(clean, r.Deps, target.ID))
}

// checkTonight is for a check that ended with the worker. Not at once: the check itself may be what the server can't bear.
func checkTonight(ctx context.Context, d *Deps, id int64) error {
	return d.Store.SetTargetCheckNext(ctx, db.SetTargetCheckNextParams{CheckNextAt: NextCheck(clock.Now(), 1).Unix(), ID: id})
}

// storedThere: before the first backup there is no repository, and that is no fault. Sites that have another target by now count too.
func storedThere(ctx context.Context, d *Deps, target db.BackupTarget) (bool, error) {
	if n, err := d.Store.CountStackBackupsAt(ctx, target.ID); err != nil || n > 0 || target.CheckOkAt > 0 {
		return err == nil, err
	}
	all, err := d.Store.ListBackupNotes(ctx)
	for _, raw := range all {
		var notes backupNotes
		if err := json.Unmarshal([]byte(raw), &notes); err != nil || notes.at(target.ID) {
			return err == nil, err
		}
	}
	return false, err
}

// at says whether the panel stored a snapshot at the target.
func (n backupNotes) at(target int64) bool {
	for _, place := range n.Places {
		if place == target {
			return true
		}
	}
	return false
}

// checkTarget goes on after a fault, so that the job names all of them. whole is false if a site could not be read to its end.
func checkTarget(ctx context.Context, r *Run, target db.BackupTarget) (whole bool, err error) {
	p, err := OpenTarget(r.Box, target)
	if err != nil {
		return false, err
	}
	if err := p.ready(ctx, r.Deps, FormatSnapshots); err != nil {
		return false, err
	}
	rows, err := r.Store.ListSitesOfTarget(ctx, target.ID)
	if err != nil {
		return false, err
	}
	longestWaitFirst(rows, target.ID)
	if err := installRestic(ctx, r); err != nil {
		return false, err
	}
	if stored, err := storedThere(ctx, r.Deps, target); err != nil || !stored {
		r.Result = "Nothing is stored there yet"
		return false, err
	}
	parts := checkParts(target.CheckDays)
	part := target.CheckPart%parts + 1
	r.Printf("Checking the repository and reading part %d of %d of its data", part, parts)
	inTime, cancel := context.WithTimeout(ctx, repositoryTime)
	defer cancel()
	out, err := r.Agent.BackupCheck(inTime, ops.BackupCheckIn{
		Repository: target.Repository, Password: p.Password, Env: p.Env, Cloud: p.Cloud, Part: int(part), Parts: int(parts),
	})
	if err = p.settle(ctx, r.Deps, out.Token, err); err == nil {
		err = r.Store.SetTargetPartRead(context.WithoutCancel(ctx), db.SetTargetPartReadParams{CheckPart: part, ID: target.ID})
	}
	whole = true
	var faults []error
	if err != nil && inTime.Err() != nil && ctx.Err() == nil {
		r.Printf("The time was up before the repository was checked to its end")
		whole = false
	} else if err != nil {
		faults = append(faults, fmt.Errorf("the repository: %w", err))
	}
	tried, open, bytes := 0, 0, int64(0)
	inTime, cancelSites := context.WithTimeout(ctx, checkTime)
	defer cancelSites()
	for i, row := range rows {
		if ctx.Err() != nil {
			return false, errors.Join(append(faults, ctx.Err())...)
		}
		if inTime.Err() != nil {
			r.Printf("The time is up. Sites that the next check begins with: %d", len(rows)-i)
			open += len(rows) - i
			break
		}
		read, there, err := trySite(inTime, r, p, row.Site)
		if err != nil && ctx.Err() == nil {
			if listed, lookErr := stillBackedUp(ctx, r, target.ID, row.Site.ID); lookErr == nil && !listed {
				continue // moved to the trash meanwhile, for example
			}
		}
		if err != nil && ctx.Err() == nil && (inTime.Err() != nil || unsure(err)) {
			r.Printf("Site %s could not be checked: %v", row.Site.Name, err)
			open++
			continue
		}
		if err != nil {
			faults = append(faults, fmt.Errorf("site %s: %w", row.Site.Name, err))
			continue
		}
		if there {
			tried, bytes = tried+1, bytes+read
		}
	}
	r.Result = fmt.Sprintf("Part %d of %d of the data read. Sites whose newest snapshot was read in full: %d, %.1f MB", part, parts, tried, float64(bytes)/(1<<20))
	if !whole {
		r.Result = fmt.Sprintf("The repository was not checked to its end. Sites whose newest snapshot was read in full: %d, %.1f MB. Sites that could not be checked: %d", tried, float64(bytes)/(1<<20), open)
	} else if open > 0 {
		r.Result = fmt.Sprintf("Part %d of %d of the data read. Sites whose newest snapshot was read in full: %d, %.1f MB. Sites that could not be checked: %d", part, parts, tried, float64(bytes)/(1<<20), open)
	}
	return whole && open == 0, errors.Join(faults...)
}

// longestWaitFirst, because a check can run out of time.
func longestWaitFirst(rows []db.ListSitesOfTargetRow, target int64) {
	tried := func(row db.ListSitesOfTargetRow) int64 {
		if row.BackupPlan.TargetID == target {
			return row.BackupPlan.TriedAt
		}
		return row.BackupPlan.SecondTriedAt
	}
	slices.SortStableFunc(rows, func(a, b db.ListSitesOfTargetRow) int { return cmp.Compare(tried(a), tried(b)) })
}

func stillBackedUp(ctx context.Context, r *Run, target, site int64) (bool, error) {
	rows, err := r.Store.ListSitesOfTarget(ctx, target)
	return slices.ContainsFunc(rows, func(row db.ListSitesOfTargetRow) bool { return row.Site.ID == site }), err
}

var errNoNotes = errors.New("the panel doesn't know which database dumps belong to its newest snapshot")

var errNotLoaded = errors.New("not every database dump could be loaded")

// unsure errors say nothing about the backup: another server was removing old snapshots, or the panel lacks its own notes.
func unsure(err error) bool {
	return errors.Is(err, errNoNotes) || errors.Is(err, errNotLoaded) || strings.Contains(err.Error(), "repository is already locked")
}

// trySite: there is false for a site that was never backed up at the target.
func trySite(ctx context.Context, r *Run, p *BackupPlace, site db.Site) (read int64, there bool, err error) {
	// Before the attempt: a site that uses up the time must not be the first again.
	if err := r.Store.SetBackupTried(ctx, db.SetBackupTriedParams{TargetID: p.Target.ID, At: time.Now().Unix(), SiteID: site.ID}); err != nil {
		return 0, false, err
	}
	notes, err := readNotes(ctx, r.Store, site.ID)
	if err != nil {
		return 0, false, err
	}
	list, err := p.snapshots(ctx, r.Deps, site)
	if err != nil {
		return 0, false, err
	}
	if len(list) == 0 {
		if !notes.at(p.Target.ID) {
			return 0, false, nil
		}
		return 0, false, errors.New("the target has no snapshot of it, although the panel stored some there")
	}
	newest := slices.MaxFunc(list, func(a, b ops.Snapshot) int {
		return SavedBackup{Time: a.Time}.at().Compare(SavedBackup{Time: b.Time}.at())
	})
	if _, noted := notes.Dumps[newest.ID]; !noted {
		databases, err := r.Store.DatabasesOfSite(ctx, &site.ID)
		if err != nil {
			return 0, false, err
		}
		if len(databases) > 0 {
			return 0, false, errNoNotes
		}
	}
	dumps := []string{}
	for _, file := range notes.Dumps[newest.ID] {
		dumps = append(dumps, file)
	}
	r.Printf("Reading snapshot %.8s of %s, database dumps: %d", newest.ID, site.Name, len(dumps))
	out, err := r.Agent.BackupTrial(ctx, ops.BackupTrialIn{
		Site: site.Name, Repository: p.Target.Repository, Password: p.Password, Env: p.Env, Cloud: p.Cloud, Snapshot: newest.ID, Dumps: dumps,
	})
	if err = p.settle(ctx, r.Deps, out.Token, err); err != nil {
		return 0, false, fmt.Errorf("snapshot %.8s: %w", newest.ID, err)
	}
	if p.Target.CheckLoad != 0 {
		if err := loadDumps(ctx, r, p, site, newest.ID, notes.Dumps[newest.ID]); err != nil {
			return 0, false, fmt.Errorf("snapshot %.8s: %w", newest.ID, err)
		}
	}
	return out.Bytes, true, nil
}

// loadDumps goes on after a fault, so that the job names all of them.
func loadDumps(ctx context.Context, r *Run, p *BackupPlace, site db.Site, snapshot string, dumps map[string]string) error {
	var faults []error
	skipped := false
	for _, key := range slices.Sorted(maps.Keys(dumps)) {
		engine, name, _ := strings.Cut(key, "/")
		r.Printf("Loading the dump of %s into a temporary database", name)
		out, err := r.Agent.BackupLoad(ctx, ops.BackupLoadIn{
			Site: site.Name, Repository: p.Target.Repository, Password: p.Password, Env: p.Env, Cloud: p.Cloud, Snapshot: snapshot, File: dumps[key],
			Engine: engine, Name: name,
		})
		if ctx.Err() != nil {
			return errors.Join(err, ctx.Err())
		}
		if err = p.settle(ctx, r.Deps, "", err); err != nil {
			faults = append(faults, fmt.Errorf("load the dump of %s: %w", name, err))
		} else if out.Skipped != "" {
			r.Printf("The dump of %s was not loaded: %s", name, out.Skipped)
			skipped = true
		}
	}
	if len(faults) == 0 && skipped {
		return errNotLoaded
	}
	return errors.Join(faults...)
}

func init() {
	Handle(backupCheck, checkBackups)
	Every("backup checks", 10*time.Minute, func(ctx context.Context, d *Deps) error { return enqueueDueChecks(ctx, d, clock.Now()) })
}
