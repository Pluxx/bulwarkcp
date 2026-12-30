package jobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"iter"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/clock"
	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
)

type BackupArgs struct {
	SiteID int64 `json:"site_id"`
}

// RestoreArgs: without InPlace the snapshot is only unpacked into a folder next to the site's files.
type RestoreArgs struct {
	SiteID    int64  `json:"site_id"`
	Place     string `json:"place,omitempty"` // FirstPlace if empty
	Snapshot  string `json:"snapshot"`
	InPlace   bool   `json:"in_place"`
	Files     bool   `json:"files"`
	Databases bool   `json:"databases"`
	Path      string `json:"path,omitempty"` // only this file or folder, into the copy folder
}

// backupNotes is what the panel remembers about the snapshots of a site.
type backupNotes struct {
	Dumps  map[string]map[string]string `json:"dumps"`              // snapshot or ZIP -> database -> file below the site's folder
	Copies map[string]int64             `json:"unpacked,omitempty"` // snapshots somebody unpacked to look at, and when
	Places map[string]int64             `json:"places,omitempty"`   // snapshot -> ID of its target; older notes lack it
}

// keeps says whether somebody unpacked the snapshot and the copy isn't due for removal yet. An hour less, because days differ in length.
func (n backupNotes) keeps(snapshot string) bool {
	return time.Since(time.Unix(n.Copies[snapshot], 0)) < copyLife-time.Hour
}

func notesKey(siteID int64) string { return fmt.Sprintf("backup.notes.%d", siteID) }

func dumpKey(d db.Database) string { return d.Engine + "/" + d.Name }

func readNotes(ctx context.Context, st *store.Store, siteID int64) (n backupNotes, err error) {
	raw, err := st.Setting(ctx, notesKey(siteID))
	if err == nil && raw != "" {
		err = json.Unmarshal([]byte(raw), &n)
	}
	if n.Dumps == nil {
		n.Dumps = map[string]map[string]string{}
	}
	if n.Copies == nil {
		n.Copies = map[string]int64{}
	}
	if n.Places == nil {
		n.Places = map[string]int64{}
	}
	return n, err
}

func writeNotes(ctx context.Context, r *Run, siteID int64, n backupNotes) error {
	raw, err := json.Marshal(n)
	if err != nil {
		return err
	}
	return r.Store.SetSetting(ctx, db.SetSettingParams{Key: notesKey(siteID), Value: string(raw)})
}

// cleanBackups deletes one file or folder this run created in the backups folder.
func cleanBackups(ctx context.Context, r *Run, site, path string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Minute)
	defer cancel()
	if _, err := r.Agent.BackupClean(ctx, ops.BackupCleanIn{Site: site, Path: strings.TrimPrefix(path, "backups/")}); err != nil {
		r.Printf("%s could not be deleted: %v", path, err)
	}
}

// backupSource is one state of a site: the same database dumps, and the same ZIP, go to both places.
type backupSource struct {
	run      *Run
	site     db.Site
	plan     db.BackupPlan
	dumps    map[string]string
	zip      *ops.BackupZipOut // nil for snapshots
	password string            // of the ZIP
	packed   time.Time
	removed  []string // IDs of old ZIP files
}

func (s *backupSource) clean(ctx context.Context) {
	for _, file := range s.dumps {
		cleanBackups(ctx, s.run, s.site.Name, file)
	}
	if s.plan.Format == FormatZip {
		dropZips(ctx, s.run, s.site.Name)
	}
}

// prepareBackup makes a fresh dump of each database and packs the ZIP. Call clean also after an error.
func prepareBackup(ctx context.Context, r *Run, site db.Site, plan db.BackupPlan) (*backupSource, error) {
	s := &backupSource{run: r, site: site, plan: plan, dumps: map[string]string{}}
	databases, err := r.Store.DatabasesOfSite(ctx, &site.ID)
	if err != nil {
		return s, err
	}
	for _, d := range databases {
		if d.State != DatabaseActive {
			continue
		}
		file, err := dumpDatabase(ctx, r, d, site.Name)
		if err != nil {
			return s, err
		}
		s.dumps[dumpKey(d)] = file
	}
	if plan.Format != FormatZip {
		return s, nil
	}
	if s.password, err = ZipPassword(r.Box, plan); err != nil {
		return s, err
	}
	s.packed = time.Now()
	out, err := r.Agent.BackupZip(ctx, ops.BackupZipIn{Site: site.Name, Password: s.password})
	s.zip = &out
	return s, err
}

// saveTo returns the ID of the new snapshot or ZIP.
func (s *backupSource) saveTo(ctx context.Context, p *BackupPlace, second, keepAll bool) (id string, err error) {
	if err := p.ready(ctx, s.run.Deps, s.plan.Format); err != nil {
		return "", err
	}
	if s.zip != nil {
		id, err = s.zip.Sha256, s.storeZip(ctx, p)
	} else {
		id, err = s.takeSnapshot(ctx, p, second, keepAll)
	}
	if err != nil {
		return "", err
	}
	if err := s.noteDumps(context.WithoutCancel(ctx), id, p.Target.ID); err != nil {
		return "", err
	}
	if s.zip == nil || keepAll { // the safety copy before a restore must not push out the one to restore
		return id, nil
	}
	if err := s.removeOld(ctx, p); err != nil {
		return "", fmt.Errorf("the ZIP is stored, but removing old ones failed: %w", err)
	}
	return id, nil
}

func (s *backupSource) noteDumps(ctx context.Context, id string, target int64) error {
	notes, err := readNotes(ctx, s.run.Store, s.site.ID)
	if err != nil {
		return err
	}
	notes.Dumps[id] = s.dumps
	if s.zip == nil {
		notes.Places[id] = target
	}
	return writeNotes(ctx, s.run, s.site.ID, notes)
}

func (s *backupSource) takeSnapshot(ctx context.Context, p *BackupPlace, second, keepAll bool) (string, error) {
	r := s.run
	host, err := r.Store.Setting(ctx, settingBackupHost)
	if err != nil {
		return "", err
	}
	out, err := r.Agent.BackupRun(ctx, ops.BackupRunIn{
		Site: s.site.Name, Repository: p.Target.Repository, Password: p.Password, Env: p.Env, Cloud: p.Cloud, KeepAll: keepAll, Host: host,
		KeepDaily: int(s.plan.KeepDaily), KeepWeekly: int(s.plan.KeepWeekly), KeepMonthly: int(s.plan.KeepMonthly),
	})
	if err = p.settle(ctx, r.Deps, out.Token, err); err != nil || out.Stored < 0 {
		return out.Snapshot, err
	}
	ctx = context.WithoutCancel(ctx)
	if second {
		return out.Snapshot, r.Store.SetSecondBackupStored(ctx, db.SetSecondBackupStoredParams{SecondStoredBytes: out.Stored, SiteID: s.site.ID})
	}
	return out.Snapshot, r.Store.SetBackupStored(ctx, db.SetBackupStoredParams{StoredBytes: out.Stored, SiteID: s.site.ID})
}

// forgetNotes drops notes about backups that no longer exist.
func forgetNotes(ctx context.Context, r *Run, siteID int64, there map[string]bool) error {
	notes, err := readNotes(ctx, r.Store, siteID)
	if err != nil {
		return err
	}
	for id := range notes.Dumps {
		if !there[id] {
			delete(notes.Dumps, id)
			delete(notes.Places, id)
		}
	}
	for id := range notes.Copies {
		if !notes.keeps(id) { // also when the snapshot has a new ID or is gone: the folder of the copy is still there
			delete(notes.Copies, id)
		}
	}
	return writeNotes(ctx, r, siteID, notes)
}

// A variable for the tests.
var resticProgram = "/usr/bin/restic"

// installRestic is for the case that the job that installs it has not run yet, or has failed.
func installRestic(ctx context.Context, r *Run) error {
	if _, err := os.Stat(resticProgram); !errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if _, err := r.Agent.ComponentInstall(ctx, ops.ComponentInstallIn{Component: "restic"}); err != nil {
		return fmt.Errorf("install the backup program: %w", err)
	}
	return nil
}

// backupOutcome keeps the two backups apart, because each has an alert of its own.
type backupOutcome struct {
	common error // before anything was saved
	first  error
	second error
	places int // how many were tried
}

func (o backupOutcome) err() error {
	if o.common != nil || o.second == nil {
		return errors.Join(o.common, o.first)
	}
	return errors.Join(o.first, fmt.Errorf("second backup: %w", o.second))
}

// saved is true if at least one place has the site.
func (o backupOutcome) saved() bool {
	return o.common == nil && (o.first == nil || o.places > 1 && o.second == nil)
}

func runBackup(ctx context.Context, r *Run, site db.Site) (out backupOutcome) {
	if out.common = r.Store.SetBackupStarted(ctx, db.SetBackupStartedParams{LastRunAt: time.Now().Unix(), SiteID: site.ID}); out.common != nil {
		return out
	}
	plan, err := r.Store.GetBackupPlan(ctx, site.ID)
	if errors.Is(err, sql.ErrNoRows) {
		err = errors.New("this site has no backup target; choose one first")
	}
	if err == nil && plan.Format != FormatZip {
		err = installRestic(ctx, r)
	}
	if err != nil {
		out.common = err
		return out
	}
	source, err := prepareBackup(ctx, r, site, plan)
	defer source.clean(ctx)
	if err != nil {
		out.common = err
		return out
	}
	there, complete := map[string]bool{}, true
	save := func(place string) error {
		start := time.Now()
		p, id, err := source.save(ctx, place)
		if err != nil {
			complete = false
			return err
		}
		size, err := source.sizeOf(ctx, p, id, there)
		if err != nil {
			complete = false
			r.Printf("The list of backups could not be read: %v", err)
		}
		r.Result += source.describe(place, id, size, time.Since(start))
		return nil
	}
	out.first, out.places = save(FirstPlace), 1
	if plan.SecondTargetID != nil && ctx.Err() != nil {
		out.second = ctx.Err()
	} else if plan.SecondTargetID != nil {
		r.Printf("Second backup")
		out.places = 2
		out.second = r.Store.SetSecondBackupRun(ctx, db.SetSecondBackupRunParams{SecondRunAt: time.Now().Unix(), SiteID: site.ID})
		if out.second == nil {
			out.second = save(SecondPlace)
		}
	}
	if complete && ctx.Err() == nil {
		if err := source.tidyNotes(ctx, there); err != nil {
			r.Printf("Notes about old backups could not be removed: %v", err)
		}
	}
	return out
}

func (s *backupSource) save(ctx context.Context, place string) (*BackupPlace, string, error) {
	_, p, err := OpenBackup(ctx, s.run.Store.Queries, s.run.Box, s.site.ID, place)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", errors.New("the target was removed meanwhile")
	}
	if err != nil {
		return nil, "", err
	}
	id, err := s.saveTo(ctx, p, place == SecondPlace, false)
	if err != nil {
		return nil, "", err
	}
	ctx, now := context.WithoutCancel(ctx), time.Now().Unix()
	if place == SecondPlace {
		return p, id, s.run.Store.SetSecondBackupOk(ctx, db.SetSecondBackupOkParams{SecondOkAt: now, SiteID: s.site.ID})
	}
	return p, id, s.run.Store.SetBackupOk(ctx, db.SetBackupOkParams{LastOkAt: now, SiteID: s.site.ID})
}

// sizeOf also collects which snapshots are left at the place.
func (s *backupSource) sizeOf(ctx context.Context, p *BackupPlace, id string, there map[string]bool) (size int64, err error) {
	if s.zip != nil {
		return s.zip.Size, nil
	}
	list, err := p.snapshots(ctx, s.run.Deps, s.site)
	for _, x := range list {
		there[x.ID] = true
		if x.ID == id {
			size = x.Size
		}
	}
	return size, err
}

func (s *backupSource) describe(place, id string, size int64, took time.Duration) string {
	kind, state := "Snapshot", "not verified"
	if s.zip != nil {
		kind = "ZIP"
		if state = "without a password"; s.password != "" {
			state = "encrypted"
		}
	}
	known := "size unknown"
	if size > 0 {
		known = fmt.Sprintf("%.1f MB", float64(size)/(1<<20))
	}
	text := fmt.Sprintf("%s %.8s, %s, %s, %s", kind, id, known, took.Round(time.Second), state)
	if place == SecondPlace {
		return ". Second backup: " + text
	}
	return text
}

// tidyNotes keeps the notes about snapshots while the plan makes ZIP files, because nobody listed the snapshots then.
func (s *backupSource) tidyNotes(ctx context.Context, there map[string]bool) error {
	zips, err := zipIDs(ctx, s.run.Deps, s.site.ID)
	if err != nil {
		return err
	}
	maps.Copy(there, zips)
	notes, err := readNotes(ctx, s.run.Store, s.site.ID)
	if err != nil {
		return err
	}
	if err := s.addElsewhere(ctx, notes, there); err != nil {
		return err
	}
	if s.zip != nil {
		for _, ids := range []iter.Seq[string]{maps.Keys(notes.Dumps), maps.Keys(notes.Copies)} {
			for id := range ids {
				there[id] = there[id] || !slices.Contains(s.removed, id)
			}
		}
	}
	return errors.Join(forgetNotes(ctx, s.run, s.site.ID, there), s.forgetMarks(ctx, there), s.run.Store.DropEmptyBackupMarks(ctx, s.site.ID))
}

// forgetMarks deletes what people wrote on backups that are gone, at the targets that were listed just now.
func (s *backupSource) forgetMarks(ctx context.Context, there map[string]bool) error {
	if s.zip != nil { // nobody listed the snapshots
		return nil
	}
	targets := []int64{s.plan.TargetID}
	if s.plan.SecondTargetID != nil {
		targets = append(targets, *s.plan.SecondTargetID)
	}
	for _, target := range targets {
		marks, err := backupMarks(ctx, s.run.Store.Queries, s.site.ID, target)
		if err != nil {
			return err
		}
		for id := range marks {
			if there[id] {
				continue
			}
			if err := s.run.Store.DeleteBackupMark(ctx, db.DeleteBackupMarkParams{SiteID: s.site.ID, TargetID: target, BackupID: id}); err != nil {
				return err
			}
		}
	}
	return nil
}

// addElsewhere adds the snapshots at targets that the plan has left, which nobody listed. They don't become more there, and their notes
// go when the target is deleted or used again.
func (s *backupSource) addElsewhere(ctx context.Context, notes backupNotes, there map[string]bool) error {
	targets, err := s.run.Store.ListBackupTargets(ctx)
	if err != nil {
		return err
	}
	left := map[int64]bool{}
	for _, t := range targets {
		left[t.ID] = t.ID != s.plan.TargetID && (s.plan.SecondTargetID == nil || t.ID != *s.plan.SecondTargetID)
	}
	for id, target := range notes.Places {
		there[id] = there[id] || left[target]
	}
	return nil
}

func backupAlertKey(siteID int64) string { return fmt.Sprintf("backup:%d", siteID) }

func secondBackupAlertKey(siteID int64) string { return fmt.Sprintf("backup-second:%d", siteID) }

// reportBackups raises or clears the alert of each place. A failure before anything was saved counts for the first.
func reportBackups(ctx context.Context, d *Deps, site db.Site, o backupOutcome) error {
	err := reportBackup(ctx, d, site, errors.Join(o.common, o.first))
	if o.common != nil {
		return err
	}
	if o.second == nil { // it worked, or there is none anymore
		return errors.Join(err, ClearAlert(ctx, d, secondBackupAlertKey(site.ID)))
	}
	return errors.Join(err, RaiseAlert(ctx, d, Alert{
		Key: secondBackupAlertKey(site.ID), Severity: "critical", Title: "The second backup of " + site.Name + " failed", SiteID: &site.ID,
		Detail: "Open the job list to see why. The panel tries again at the next scheduled time.",
	}))
}

func reportBackup(ctx context.Context, d *Deps, site db.Site, failure error) error {
	if failure == nil {
		return ClearAlert(ctx, d, backupAlertKey(site.ID))
	}
	// The reason stays in the job: it can name the repository, and alerts leave the server.
	return raiseBackupAlert(ctx, d, site, "Backup of "+site.Name+" failed", "Open the job list to see why. The panel tries again at the next scheduled time.")
}

func raiseBackupAlert(ctx context.Context, d *Deps, site db.Site, title, detail string) error {
	return RaiseAlert(ctx, d, Alert{Key: backupAlertKey(site.ID), Severity: "critical", Title: title, Detail: detail, SiteID: &site.ID})
}

// alertInterruptedBackup is for a backup that the end of the worker stopped; nothing repeats it before the next day.
func alertInterruptedBackup(ctx context.Context, d *Deps, siteID int64) error {
	site, err := d.Store.GetSite(ctx, siteID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return raiseBackupAlert(ctx, d, site, "Backup of "+site.Name+" was interrupted", "The panel restarted while it ran. Start it again under Backups.")
}

// alertInterruptedBackups runs before the worker marks the jobs of a killed predecessor as failed.
func alertInterruptedBackups(ctx context.Context, d *Deps) error {
	ids, err := d.Store.InterruptedBackups(ctx)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if id != nil {
			if err := alertInterruptedBackup(ctx, d, *id); err != nil {
				return err
			}
		}
	}
	return nil
}

// backupStopped tells a person's cancel, which needs no alert, from the worker shutting down.
func backupStopped(ctx context.Context, r *Run, siteID int64) error {
	job, err := r.Store.GetJob(ctx, r.Job.ID)
	if err == nil && job.Cancel != 0 {
		return nil
	}
	return alertInterruptedBackup(ctx, r.Deps, siteID)
}

func findBackup(list []SavedBackup, prefix string) (SavedBackup, error) {
	var found []SavedBackup
	for _, s := range list {
		if strings.HasPrefix(s.ID, prefix) {
			found = append(found, s)
		}
	}
	if len(found) != 1 {
		return SavedBackup{}, fmt.Errorf("this site has no single backup %s; reload the list", prefix)
	}
	return found[0], nil
}

type databaseDump struct {
	db.Database
	file string // below the site's folder at the time of the snapshot
}

// restorableDatabases matches the databases the site has now with the dumps of a snapshot.
func restorableDatabases(ctx context.Context, r *Run, siteID int64, snapshot string) ([]databaseDump, error) {
	notes, err := readNotes(ctx, r.Store, siteID)
	if err != nil {
		return nil, err
	}
	rows, err := r.Store.DatabasesOfSite(ctx, &siteID)
	if err != nil {
		return nil, err
	}
	var found []databaseDump
	for _, d := range rows {
		file := notes.Dumps[snapshot][dumpKey(d)]
		if d.State != DatabaseActive || file == "" {
			r.Printf("Database %s stays as it is: the panel knows no dump of it in this snapshot", d.Name)
			continue
		}
		found = append(found, databaseDump{d, file})
	}
	if len(found) == 0 {
		return nil, errors.New("nothing was changed: the panel knows no database dump in this snapshot. Unpack the snapshot into a copy folder and import the dump by hand")
	}
	return found, nil
}

// databasesLeft are those of the site that a restore didn't touch.
func databasesLeft(ctx context.Context, r *Run, siteID int64, restored []databaseDump) (names []string, err error) {
	rows, err := r.Store.DatabasesOfSite(ctx, &siteID)
	for _, d := range rows {
		if !slices.ContainsFunc(restored, func(done databaseDump) bool { return done.ID == d.ID }) {
			names = append(names, d.Name)
		}
	}
	return names, err
}

// restoreFiles unpacks over the live files or into a copy. passing marks a copy that is only needed for its database dumps: it may take as
// much as the site itself, because it goes away again.
func restoreFiles(ctx context.Context, r *Run, site db.Site, p *BackupPlace, b SavedBackup, inPlace, passing bool, only string) error {
	most, err := roomOfCustomer(ctx, r.Store.Queries, site.ID)
	if err != nil {
		return err
	}
	if most > 0 {
		if site, most, err = roomMeasured(ctx, r, site); err != nil {
			return err
		}
		if passing {
			most += site.DiskBytes
		}
	}
	if b.Zip != nil {
		return p.restoreZip(ctx, r.Deps, site, *b.Zip, inPlace, most)
	}
	_, err = r.Agent.BackupRestore(ctx, ops.BackupRestoreIn{
		Site: site.Name, Repository: p.Target.Repository, Password: p.Password, Env: p.Env, Cloud: p.Cloud, Snapshot: b.ID, InPlace: inPlace, Path: only, MaxBytes: most,
	})
	return p.settle(ctx, r.Deps, "", err)
}

// roomMeasured counts the site first: the stored size can be a day old, and after a move to this server it is that of the full site.
func roomMeasured(ctx context.Context, r *Run, site db.Site) (db.Site, int64, error) {
	if err := measureSites(ctx, r.Deps, site); err != nil {
		if ctx.Err() != nil {
			return site, 0, err
		}
		r.Log.Warn("measure site before its restore", "site", site.ID, "error", err)
	}
	site, err := r.Store.GetSite(ctx, site.ID)
	if err != nil {
		return site, 0, err
	}
	most, err := roomOfCustomer(ctx, r.Store.Queries, site.ID)
	return site, most, err
}

// copyFolder is where the agent unpacks a snapshot, below the site's files.
func copyFolder(snapshot string) string { return ops.RestoredCopy(snapshot) }

const copyLife = leftoverDays * 24 * time.Hour

// RestoredFolder is the folder that a finished job unpacked a snapshot into, or "" for other jobs and once it is removed. Only the
// result still names it: the arguments of a job are wiped when it ends.
func RestoredFolder(j db.Job, now time.Time) string {
	if j.Kind != "backup.restore" || j.State != "done" || now.Sub(time.Unix(j.FinishedAt, 0)) >= copyLife {
		return ""
	}
	return ops.FindRestoredCopy(j.Result)
}

func restoreBackup(ctx context.Context, r *Run, a RestoreArgs) error {
	site, err := r.Store.GetSite(ctx, a.SiteID)
	if err != nil {
		return err
	}
	if site.State == "trashed" {
		return errors.New("the site is in the trash; restore it first")
	}
	plan, place, err := OpenBackup(ctx, r.Store.Queries, r.Box, site.ID, a.Place)
	if err != nil {
		return err
	}
	list, err := place.List(ctx, r.Deps, site, plan.Format)
	if err != nil {
		return err
	}
	backup, err := findBackup(list, a.Snapshot)
	if err != nil {
		return err
	}
	if backup.Zip != nil {
		defer dropZips(ctx, r, site.Name)
	}
	if a.Path != "" && (a.InPlace || backup.Zip != nil) {
		return errors.New("one file or folder can be restored from a snapshot into a copy folder only")
	}
	if !a.InPlace {
		return unpackCopy(ctx, r, site, place, backup, a.Path)
	}
	return restoreInPlace(ctx, r, site, place, backup, a)
}

// unpackCopy leaves the live site alone.
func unpackCopy(ctx context.Context, r *Run, site db.Site, place *BackupPlace, backup SavedBackup, only string) error {
	id := backup.ID
	notes, err := readNotes(ctx, r.Store, site.ID)
	if err != nil {
		return err
	}
	notes.Copies[id] = time.Now().Unix() // noted first: a later restore must not clean this folder up
	if err := writeNotes(ctx, r, site.ID, notes); err != nil {
		return err
	}
	// Also for an incomplete copy, and after a cancellation.
	defer scheduleCleanup(context.WithoutCancel(ctx), r, site, CleanupArgs{Folders: []string{copyFolder(id)}})
	if err := restoreFiles(ctx, r, site, place, backup, false, false, only); err != nil {
		r.Result = "An incomplete copy may be in the site's files, in the folder " + copyFolder(id)
		return err
	}
	if only != "" {
		r.Result = fmt.Sprintf("%s is in the site's files, in the hidden folder %s/app. The panel removes it after %d days.", only, copyFolder(id), leftoverDays)
		return nil
	}
	r.Result = fmt.Sprintf("The backup is unpacked in the site's files, in the hidden folder %s. The panel removes it after %d days.", copyFolder(id), leftoverDays)
	return nil
}

// safetyCopy goes to one target only: it is for the next hours, not for the case that the server is lost. If the first can't take it, it goes
// where the restore comes from. The next backup there treats it like every other: it stays for two days, then the plan decides.
func safetyCopy(ctx context.Context, r *Run, site db.Site, from string) (id, place string, err error) {
	plan, err := r.Store.GetBackupPlan(ctx, site.ID)
	if err != nil {
		return "", "", err
	}
	source, err := prepareBackup(ctx, r, site, plan)
	defer source.clean(ctx)
	if err != nil {
		return "", "", err
	}
	id, err = source.saveSafety(ctx, FirstPlace)
	if err == nil || from != SecondPlace || ctx.Err() != nil {
		return id, FirstPlace, err
	}
	r.Printf("The first target can't take the safety snapshot: %v", err)
	r.Printf("It goes to the second one instead, where the backup to restore is")
	id, second := source.saveSafety(ctx, SecondPlace)
	if second != nil {
		second = errors.Join(err, second)
	}
	return id, SecondPlace, second
}

func (s *backupSource) saveSafety(ctx context.Context, place string) (string, error) {
	_, p, err := OpenBackup(ctx, s.run.Store.Queries, s.run.Box, s.site.ID, place)
	if err != nil {
		return "", err
	}
	return s.saveTo(ctx, p, place == SecondPlace, true)
}

func restoreInPlace(ctx context.Context, r *Run, site db.Site, place *BackupPlace, snapshot SavedBackup, a RestoreArgs) error {
	var databases []databaseDump
	if a.Databases {
		var err error
		if databases, err = restorableDatabases(ctx, r, site.ID, snapshot.ID); err != nil {
			return err
		}
	}
	r.Printf("Taking a safety snapshot of the current state")
	safety, at, err := safetyCopy(ctx, r, site, a.Place)
	if err != nil {
		return fmt.Errorf("nothing was changed, because the safety snapshot failed: %w", err)
	}
	r.Result = fmt.Sprintf("The state before the restore is in snapshot %.8s.", safety)
	if at == SecondPlace {
		r.Result = fmt.Sprintf("The state before the restore is in snapshot %.8s of the second backup.", safety)
	}
	if err := overwrite(ctx, r, site, place, snapshot, a.Files, databases); err != nil {
		if len(databases) > 0 {
			scheduleCleanup(context.WithoutCancel(ctx), r, site, CleanupArgs{Folders: []string{copyFolder(snapshot.ID)}})
			r.Result += fmt.Sprintf(" A copy of the restored snapshot stays in %s for %d days.", copyFolder(snapshot.ID), leftoverDays)
		}
		return err
	}
	if a.Files {
		r.Result += " Files that are not in the snapshot were kept."
	}
	if a.Databases {
		skipped, err := databasesLeft(ctx, r, site.ID, databases)
		if err != nil {
			return err
		}
		if len(skipped) > 0 {
			r.Result += fmt.Sprintf(" Without a dump in the snapshot, these databases stayed as they are: %s.", strings.Join(skipped, ", "))
		}
	}
	if len(databases) == 0 {
		return nil
	}
	notes, err := readNotes(ctx, r.Store, site.ID)
	if err != nil {
		return err
	}
	if !notes.keeps(snapshot.ID) {
		dropCopy(ctx, r, site.Name, copyFolder(snapshot.ID))
	}
	return nil
}

// overwrite fetches everything it can before it touches the live site.
func overwrite(ctx context.Context, r *Run, site db.Site, place *BackupPlace, backup SavedBackup, files bool, databases []databaseDump) error {
	if len(databases) > 0 {
		r.Printf("Fetching the database dumps")
		if err := restoreFiles(ctx, r, site, place, backup, false, true, ""); err != nil {
			return fmt.Errorf("the live site was not changed: %w", err)
		}
	}
	var applied error
	if files {
		var err error
		if applied, err = replaceFiles(ctx, r, site, place, backup); err != nil {
			return errors.Join(fmt.Errorf("the files may be restored only in part: %w", err), applied)
		}
	}
	for _, d := range databases {
		if err := loadDump(ctx, r, d.Database, site.Name, "app/"+copyFolder(backup.ID)+"/"+d.file); err != nil {
			return fmt.Errorf("database %s may be restored only in part: %w", d.Name, err)
		}
	}
	if site.State == "active" {
		if _, err := r.Agent.SiteRestart(ctx, ops.SiteRestartIn{Name: site.Name}); err != nil {
			r.Printf("The site could not be restarted: %v", err)
		}
	}
	if applied != nil {
		return fmt.Errorf("the files are restored, but the web server may not be able to read them; save the site's settings to repeat that step: %w", applied)
	}
	return nil
}

// replaceFiles keeps the site offline meanwhile. Its code could otherwise put links in the way of the files, which would then land in
// folders that the site itself may not write to.
func replaceFiles(ctx context.Context, r *Run, site db.Site, place *BackupPlace, backup SavedBackup) (applied, err error) {
	runs := !isOffline(site)
	if runs {
		r.Printf("Taking the site offline")
		if err = applyOffline(ctx, r, site); err == nil {
			err = setCron(ctx, r, site, false)
		}
	}
	if err == nil {
		r.Printf("Restoring the files")
		err = restoreFiles(ctx, r, site, place, backup, true, false, "")
	}
	// The restored files replace the access rules that let nginx read them, also when only some were written.
	clean := context.WithoutCancel(ctx)
	if applied = ApplySite(clean, r, site.ID); applied == nil && runs {
		applied = setCron(clean, r, site, true)
	}
	if applied != nil {
		failSite(clean, r.Deps, site.ID, applied)
	}
	return applied, err
}

func isOffline(site db.Site) bool { return site.State == "suspended" || site.Suspended != 0 }

// backupDue is true once per day from the chosen hour on, in the server's time zone. A missed run is made up for.
func backupDue(p db.BackupPlan, now time.Time) bool {
	return p.Enabled != 0 && dueSince(p.Hour, p.LastRunAt, now)
}

func dueSince(hour, lastRun int64, now time.Time) bool {
	window := time.Date(now.Year(), now.Month(), now.Day(), int(hour), 0, 0, 0, now.Location())
	if window.After(now) {
		window = window.AddDate(0, 0, -1)
	}
	return lastRun < window.Unix()
}

func enqueueDueBackups(ctx context.Context, d *Deps, now time.Time) error {
	rows, err := d.Store.ListActiveBackupPlans(ctx)
	if err != nil {
		return err
	}
	rows = slices.DeleteFunc(rows, func(row db.ListActiveBackupPlansRow) bool { return !backupDue(row.BackupPlan, now) })
	if len(rows) == 0 {
		return nil
	}
	if soon, err := restartsSoon(ctx, d, now); err != nil || soon { // they run after the restart
		return err
	}
	for _, row := range rows {
		plan := row.BackupPlan
		err := d.Store.Tx(ctx, func(q *db.Queries) error {
			if err := q.SetBackupStarted(ctx, db.SetBackupStartedParams{LastRunAt: now.Unix(), SiteID: plan.SiteID}); err != nil {
				return err
			}
			_, err := Enqueue(ctx, q, d.Box, Spec{
				Kind: "backup.run", Title: "Back up " + row.Name, Lock: SiteLock(plan.SiteID), Actor: "system", SiteID: &plan.SiteID, Args: BackupArgs{SiteID: plan.SiteID},
			})
			return err
		})
		if err != nil {
			return err
		}
		Wake()
	}
	return nil
}

func init() {
	Handle("backup.setup", func(ctx context.Context, r *Run, _ struct{}) error {
		_, err := r.Agent.ComponentInstall(ctx, ops.ComponentInstallIn{Component: "restic"})
		return err
	})
	Handle("backup.run", func(ctx context.Context, r *Run, a BackupArgs) error {
		site, err := r.Store.GetSite(ctx, a.SiteID)
		if err != nil {
			return err
		}
		if site.State == "trashed" {
			return errors.New("the site is in the trash")
		}
		out := runBackup(ctx, r, site)
		if out.err() != nil && ctx.Err() != nil {
			return errors.Join(out.err(), backupStopped(context.WithoutCancel(ctx), r, site.ID))
		}
		return errors.Join(out.err(), reportBackups(context.WithoutCancel(ctx), r.Deps, site, out))
	})
	Handle("backup.restore", restoreBackup)
	duringPurge = append(duringPurge, func(ctx context.Context, r *Run, site db.Site) error {
		return r.Store.DeleteBackupNotes(ctx, notesKey(site.ID))
	})
	Every("backups", 10*time.Minute, func(ctx context.Context, d *Deps) error { return enqueueDueBackups(ctx, d, clock.Now()) })
}
