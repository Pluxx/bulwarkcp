package jobs

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/secrets"
	"bulwarkcp/internal/store/db"
)

// The format of a plan.
const (
	FormatSnapshots = "snapshots"
	FormatZip       = "zip"
)

// The two targets a plan can have.
const (
	FirstPlace  = "first"
	SecondPlace = "second"
)

// BackupPlace is a target with everything needed to use it.
type BackupPlace struct {
	Target   db.BackupTarget
	Password string
	Env      []ops.Env
	Cloud    []ops.CloudAccount // one for Google Drive and OneDrive, else none
}

func TargetLabel(name, field string) string { return "backup_targets:" + name + ":" + field }

func ZipPasswordLabel(siteID int64) string { return fmt.Sprintf("backup_plans:%d:zip", siteID) }

func filePasswordLabel(targetID int64, name string) string {
	return fmt.Sprintf("backup_files:%d:%s:password", targetID, name)
}

// OpenBackup returns sql.ErrNoRows for a site without a plan, or without a second target.
func OpenBackup(ctx context.Context, q *db.Queries, box *secrets.Box, siteID int64, place string) (plan db.BackupPlan, p *BackupPlace, err error) {
	if plan, err = q.GetBackupPlan(ctx, siteID); err != nil {
		return plan, nil, err
	}
	id := plan.TargetID
	if place == SecondPlace {
		if plan.SecondTargetID == nil {
			return plan, nil, sql.ErrNoRows
		}
		id = *plan.SecondTargetID
	}
	target, err := q.GetBackupTarget(ctx, id)
	if err != nil {
		return plan, nil, err
	}
	p, err = OpenTarget(box, target)
	return plan, p, err
}

func OpenTarget(box *secrets.Box, target db.BackupTarget) (*BackupPlace, error) {
	p := &BackupPlace{Target: target}
	password, err := box.Open(TargetLabel(target.Name, "password"), target.PasswordEnc)
	if err != nil {
		return nil, err
	}
	p.Password = string(password)
	if err := box.OpenJSON(TargetLabel(target.Name, "env"), target.EnvEnc, &p.Env); err != nil {
		return nil, err
	}
	if len(target.CloudEnc) == 0 {
		return p, nil
	}
	p.Cloud = make([]ops.CloudAccount, 1)
	return p, box.OpenJSON(TargetLabel(target.Name, "cloud"), target.CloudEnc, &p.Cloud[0])
}

func IsCloud(repository string) bool {
	return slices.Contains([]string{"gdrive", "onedrive"}, validate.RepositoryKind(repository))
}

// NeedsCloud says whether a target needs the feature for this format: restic speaks S3 and B2 itself, for ZIP files rclone does it.
func NeedsCloud(repository, format string) bool {
	return IsCloud(repository) || format == FormatZip && slices.Contains([]string{"s3", "b2"}, validate.RepositoryKind(repository))
}

// ErrCloudOff is for work that needs the feature while it is off.
var ErrCloudOff = errors.New("cloud storage is switched off. An owner can switch it on under Settings, Features")

// ErrCloudInUse is why the feature can't be switched off.
var ErrCloudInUse = errors.New("Active backup plans still need cloud storage. Choose another target or format for them, or switch them off first") //nolint:staticcheck // shown to people

func (p *BackupPlace) ready(ctx context.Context, d *Deps, format string) error {
	if NeedsCloud(p.Target.Repository, format) && !features.Enabled(ctx, d.Store, "cloud") {
		return ErrCloudOff
	}
	return nil
}

// CloudUnused returns ErrCloudInUse while an active plan needs the feature.
func CloudUnused(ctx context.Context, q *db.Queries) error {
	rows, err := q.ListActivePlanTargets(ctx)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(rows, func(t db.ListActivePlanTargetsRow) bool { return NeedsCloud(t.Repository, t.Format) }) {
		return ErrCloudInUse
	}
	stacks, err := q.ListActiveStackPlanTargets(ctx)
	if err != nil {
		return err
	}
	panel, err := q.ActivePanelPlanTarget(ctx)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(append(stacks, panel...), func(repository string) bool { return NeedsCloud(repository, FormatSnapshots) }) {
		return ErrCloudInUse
	}
	return nil
}

func signInAlertKey(targetID int64) string { return fmt.Sprintf("backup-login:%d", targetID) }

// ForgetSignInAlert is for a target that works again, or is gone.
func ForgetSignInAlert(ctx context.Context, d *Deps, targetID int64) error {
	return ClearAlert(ctx, d, signInAlertKey(targetID))
}

// settle runs after each operation that used the target: it stores a token that changed, and tells people about a sign-in that ended.
func (p *BackupPlace) settle(ctx context.Context, d *Deps, token string, failure error) error {
	if len(p.Cloud) == 0 {
		return failure
	}
	ctx = context.WithoutCancel(ctx)
	if ops.ErrorCode(failure) == "sign_in" {
		return errors.Join(failure, p.signedOut(ctx, d))
	}
	if failure != nil || token == "" && p.Target.SignedOut == 0 {
		return failure
	}
	account := p.Cloud[0]
	if token != "" {
		account.Token = token
	}
	sealed, err := d.Box.SealJSON(TargetLabel(p.Target.Name, "cloud"), account)
	if err != nil {
		return err
	}
	n, err := d.Store.SetCloudToken(ctx, db.SetCloudTokenParams{CloudEnc: sealed, ID: p.Target.ID, Old: p.Target.CloudEnc})
	if err != nil {
		return fmt.Errorf("store the new token: %w", err)
	}
	if n == 0 {
		return p.reload(ctx, d)
	}
	p.Cloud[0], p.Target.CloudEnc, p.Target.SignedOut = account, sealed, 0
	return ForgetSignInAlert(ctx, d, p.Target.ID)
}

// reload takes over what another job or a new sign-in stored in the meantime.
func (p *BackupPlace) reload(ctx context.Context, d *Deps) error {
	target, err := d.Store.GetBackupTarget(ctx, p.Target.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	fresh, err := OpenTarget(d.Box, target)
	if err == nil {
		fresh.Password = p.Password // the panel's own backup has another one than the target
		*p = *fresh
	}
	return err
}

func (p *BackupPlace) signedOut(ctx context.Context, d *Deps) error {
	n, err := d.Store.SetSignedOut(ctx, db.SetSignedOutParams{ID: p.Target.ID, Old: p.Target.CloudEnc})
	if err != nil || n == 0 { // 0: somebody signed in again meanwhile
		return err
	}
	service := "Google Drive"
	if validate.RepositoryKind(p.Target.Repository) == "onedrive" {
		service = "OneDrive"
	}
	// Without a site, so that only admins see it.
	return RaiseAlert(ctx, d, Alert{
		Key: signInAlertKey(p.Target.ID), Severity: "critical", Title: service + " no longer accepts the sign-in for backups",
		Detail: "Backups don't get there until you connect the target again under Backups. The ones that are there stay.",
	})
}

// SavedBackup is a snapshot of restic or a ZIP. The ID of a ZIP is its SHA-256.
type SavedBackup struct {
	ID   string
	Time string
	Size int64
	Host string         // see settingBackupHost, empty for a file
	Zip  *db.BackupFile // nil for a snapshot
	Kept bool           // retention never removes it
	Note string
}

// List returns all backups of a site at this place, newest first, also those in the format that the plan had before.
func (p *BackupPlace) List(ctx context.Context, d *Deps, site db.Site, format string) ([]SavedBackup, error) {
	files, err := d.Store.ListBackupFiles(ctx, db.ListBackupFilesParams{SiteID: site.ID, TargetID: p.Target.ID})
	if err != nil {
		return nil, err
	}
	found, err := p.storedFiles(ctx, d, site, files)
	if err != nil {
		return nil, err
	}
	marks, err := backupMarks(ctx, d.Store.Queries, site.ID, p.Target.ID)
	if err != nil {
		return nil, err
	}
	for i := range found {
		found[i].Kept, found[i].Note = marks[found[i].ID].Keep != 0, marks[found[i].ID].Note
	}
	snapshots, err := hasSnapshots(ctx, d, site.ID, format)
	if err != nil || !snapshots {
		return found, err
	}
	list, err := p.snapshots(ctx, d, site)
	if err != nil {
		return nil, err
	}
	for _, s := range list {
		// The tag in the repository decides what restic keeps.
		found = append(found, SavedBackup{ID: s.ID, Time: s.Time, Size: s.Size, Host: s.Host, Kept: s.Kept, Note: marks[s.ID].Note})
	}
	slices.SortStableFunc(found, func(a, b SavedBackup) int { return b.at().Compare(a.at()) })
	return found, nil
}

func (b SavedBackup) at() time.Time {
	t, _ := time.Parse(time.RFC3339, b.Time)
	return t
}

// hasSnapshots saves a start of restic, which takes seconds with a target far away, for sites that never had snapshots.
func hasSnapshots(ctx context.Context, d *Deps, siteID int64, format string) (bool, error) {
	if format == FormatSnapshots {
		return true, nil
	}
	notes, err := readNotes(ctx, d.Store, siteID)
	if err != nil || len(notes.Dumps) == 0 {
		return false, err
	}
	zips, err := zipIDs(ctx, d, siteID)
	for id := range notes.Dumps {
		if !zips[id] {
			return true, err
		}
	}
	return false, err
}

func zipIDs(ctx context.Context, d *Deps, siteID int64) (map[string]bool, error) {
	list, err := d.Store.ListBackupFileIDs(ctx, siteID)
	ids := map[string]bool{}
	for _, id := range list {
		ids[id] = true
	}
	return ids, err
}

func (p *BackupPlace) snapshots(ctx context.Context, d *Deps, site db.Site) ([]ops.Snapshot, error) {
	if err := p.ready(ctx, d, FormatSnapshots); err != nil {
		return nil, err
	}
	out, err := d.Agent.BackupList(ctx, ops.BackupListIn{Site: site.Name, Repository: p.Target.Repository, Password: p.Password, Env: p.Env, Cloud: p.Cloud})
	if err = p.settle(ctx, d, out.Token, err); err != nil {
		return nil, err
	}
	return ownSnapshots(ctx, d.Store.Queries, site, out.Snapshots)
}

// ownSnapshots leaves out those of a deleted site that had the same name on this server. On a new server the name was never used, and
// there people do want the backups of the lost one.
func ownSnapshots(ctx context.Context, q *db.Queries, site db.Site, list []ops.Snapshot) ([]ops.Snapshot, error) {
	reused, err := q.IsRetiredName(ctx, site.Name)
	if err != nil || reused == 0 {
		return list, err
	}
	return slices.DeleteFunc(list, func(s ops.Snapshot) bool {
		at, err := time.Parse(time.RFC3339, s.Time)
		return err != nil || at.Before(time.Unix(site.CreatedAt, 0))
	}), nil
}

// storedFiles leaves out what somebody deleted at the target. Files the panel didn't make are not its business.
func (p *BackupPlace) storedFiles(ctx context.Context, d *Deps, site db.Site, files []db.BackupFile) ([]SavedBackup, error) {
	found := []SavedBackup{}
	if len(files) == 0 {
		return found, nil
	}
	there := map[string]int64{}
	off := p.ready(ctx, d, FormatZip)
	if off == nil {
		out, err := d.Agent.BackupZipList(ctx, ops.BackupZipListIn{Site: site.Name, Repository: p.Target.Repository, Env: p.Env, Cloud: p.Cloud})
		if err = p.settle(ctx, d, out.Token, err); err != nil {
			return nil, err
		}
		for _, f := range out.Files {
			there[f.Name] = f.Size
		}
	}
	for _, f := range files {
		// With the feature off nobody can look. The files are still shown, and a restore says what is missing.
		if size, ok := there[f.Name]; ok && size == f.Size || off != nil {
			found = append(found, SavedBackup{ID: f.Sha256, Time: time.Unix(f.CreatedAt, 0).UTC().Format(time.RFC3339), Size: f.Size, Zip: &f})
		}
	}
	return found, nil
}
