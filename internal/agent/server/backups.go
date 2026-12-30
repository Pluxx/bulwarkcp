package server

import (
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/fsx"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/siteops"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/sftplink"
)

const (
	localBackups = "/var/lib/bulwarkcp-backups"
	resticCache  = "/var/cache/bulwarkcp-restic"
)

// resticJob travels to the helper through stdin. The environment of a transient unit is no place for the password: every
// local user can read it over D-Bus.
type resticJob struct {
	Action      string
	Site        string
	Stack       string // instead of Site
	Panel       bool   // the panel itself, instead of Site
	Repository  string
	Password    string
	Env         []ops.Env
	KeepDaily   int
	KeepWeekly  int
	KeepMonthly int
	KeepAll     bool
	Host        string // see host
	CutOff      bool   // the last work of this server with the repository did not end, so its lock may be left
	NewPassword string
	Snapshot    string
	Folder      string
	Dumps       []string // that a trial must find
	Path        string   // one file or folder below the site's app folder, "." for all of it
	Offset      int      // the first entry to list
	Keep        bool
	Part, Parts int // which part of the data a check reads
	Cloud       []ops.CloudAccount
	stdin       io.Reader // what follows the job on the helper's stdin, and in the helper what restic reads
}

func (j resticJob) storage() storage { return storage{j.Repository, j.Env, j.Cloud} }

// readsSite is true for the only action that has a site and the repository in reach at once.
func (j resticJob) readsSite() bool { return j.Action == "backup" }

// resticEnv lists the variables a repository may need. Anything else is refused: LD_PRELOAD or RESTIC_PASSWORD_COMMAND
// would run code as root.
var resticEnv = []string{
	"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN", "AWS_DEFAULT_REGION", "AWS_REGION",
	"B2_ACCOUNT_ID", "B2_ACCOUNT_KEY", "RESTIC_REST_USERNAME", "RESTIC_REST_PASSWORD",
	sftplink.HostKeyVar, sftplink.PasswordVar, sftplink.KeyVar,
}

func (j resticJob) check() error {
	if err := checkStorage(j.Repository, j.Env, j.Cloud); err != nil {
		return err
	}
	if j.Panel {
		return nil
	}
	if j.Stack != "" {
		_, err := findStack(j.Stack)
		return err
	}
	return checkSite(j.Site)
}

// checkStorage: an account belongs to cloud storage and to nothing else.
func checkStorage(repository string, env []ops.Env, cloud []ops.CloudAccount) error {
	for _, e := range env {
		if !slices.Contains(resticEnv, e.Name) {
			return proto.Errorf("invalid", "env: %s is not a variable for backup repositories", e.Name)
		}
	}
	if isCloud(repository) != (len(cloud) == 1) {
		return proto.Errorf("failed", "cloud: Google Drive and OneDrive need one account, other targets none")
	}
	return nil
}

func (a *Agent) BackupRun(ctx context.Context, in ops.BackupRunIn) (out ops.BackupRunOut, err error) {
	job := resticJob{
		Action: "backup", Site: in.Site, Repository: in.Repository, Password: in.Password, Env: in.Env, Cloud: in.Cloud,
		KeepDaily: in.KeepDaily, KeepWeekly: in.KeepWeekly, KeepMonthly: in.KeepMonthly, KeepAll: in.KeepAll, Host: in.Host,
	}
	if err := job.check(); err != nil {
		return out, err
	}
	unlock, err := a.locks.lock(ctx, "backup:"+in.Repository) // removing old snapshots needs the repository alone
	if err != nil {
		return out, err
	}
	defer unlock()
	if name, ok := localRepository(in.Repository); ok {
		if err := os.MkdirAll(name, 0o700); err != nil {
			return out, err
		}
		// Only a folder that is there can be hidden from this run, and the first backup of the panel can begin meanwhile.
		if panel, ok := localRepository(validate.PanelRepository(in.Repository)); ok {
			if err := os.MkdirAll(panel, 0o700); err != nil {
				return out, err
			}
		}
	}
	ready, err := prepareRepository(ctx, &job)
	if err != nil {
		return out, err
	}
	err = askRestic(ctx, job, &out)
	out.Token = ready.Token
	return out, job.ended(err)
}

// prepareRepository runs without the site, so that rclone has a place for a new token. The backup then starts with that one.
func prepareRepository(ctx context.Context, job *resticJob) (out ops.BackupRunOut, err error) {
	if err := job.begin(); err != nil {
		return out, err
	}
	first := *job
	first.Action = "prepare"
	if err := askRestic(ctx, first, &out); err != nil {
		if !job.CutOff { // else the lock can be one that we left behind, and the mark has to stay
			err = job.ended(err)
		}
		return out, err
	}
	if out.Token == "" {
		return out, nil
	}
	account := job.Cloud[0]
	account.Token = out.Token
	job.Cloud = []ops.CloudAccount{account}
	return out, nil
}

// unfinishedMark is there from the start of a backup or restore until one succeeds, also when the server stops in between.
func (j resticJob) unfinishedMark() string {
	return filepath.Join(resticCache, fmt.Sprintf("unfinished-%x", sha256.Sum256([]byte(j.Repository))))
}

func (j *resticJob) begin() error {
	if err := os.MkdirAll(resticCache, 0o700); err != nil {
		return err
	}
	j.CutOff = exists(j.unfinishedMark())
	return fsx.WriteFile(j.unfinishedMark(), nil, 0o600, 0)
}

func (j resticJob) ended(err error) error {
	if err != nil && !lockedByOthers(err) {
		return err
	}
	if err == nil && j.CutOff && slices.Contains([]string{"dump", "list", "load", "trial"}, j.Action) { // these leave the old lock where it is
		return nil
	}
	if gone := os.Remove(j.unfinishedMark()); gone != nil && !errors.Is(gone, fs.ErrNotExist) { // a restore can end at the same time
		return errors.Join(err, gone)
	}
	return err
}

// lockedByOthers: our own locks were removed before, so this one isn't ours, and the next run must not take it for that.
func lockedByOthers(err error) bool {
	var e *exec.Error
	return errors.As(err, &e) && strings.Contains(e.Output, "repository is already locked")
}

func (a *Agent) BackupList(ctx context.Context, in ops.BackupListIn) (out ops.BackupListOut, err error) {
	job := resticJob{Action: "list", Site: in.Site, Repository: in.Repository, Password: in.Password, Env: in.Env, Cloud: in.Cloud}
	out.Snapshots = []ops.Snapshot{}
	if err := job.check(); err != nil {
		return out, err
	}
	if name, ok := localRepository(in.Repository); ok && !exists(name) {
		return out, nil
	}
	release, err := helperQueue.take(ctx, false, in.Site) // people of one site must not use up the agent's connections
	if err != nil {
		return out, err
	}
	defer release()
	return out, askRestic(ctx, job, &out)
}

// BackupRestore never writes as root into folders the site controls, where a symlink could lead anywhere. The site user can't
// read the repository either, so the work is split: restic, sealed off, writes a tar stream to a pipe, and tar unpacks it as the
// site user. Neither process has both the password and write access to the site. In place, files that the snapshot doesn't have
// stay.
func (a *Agent) BackupRestore(ctx context.Context, in ops.BackupRestoreIn) (out ops.BackupRestoreOut, err error) {
	job := resticJob{
		Action: "dump", Site: in.Site, Repository: in.Repository, Password: in.Password, Env: in.Env, Cloud: in.Cloud, Snapshot: in.Snapshot,
		Folder: sitePath(in.Site), Path: in.Path,
	}
	if err := job.check(); err != nil {
		return out, err
	}
	if in.Path != "" && (in.InPlace || in.Path == ".") {
		return out, proto.Errorf("invalid", "one file or folder goes into a copy folder only")
	}
	if name, ok := localRepository(in.Repository); ok && !exists(name) {
		return out, proto.Errorf("not_found", "there is no local repository with this name")
	}
	if in.InPlace {
		job.Folder += "/app"
	}
	limit, err := roomForRestore(ctx, in.Site, in.InPlace, in.MaxBytes)
	if err != nil {
		return out, err
	}
	return out, a.unpackSite(ctx, in.Site, in.Snapshot, in.InPlace, limit, func(w io.Writer) error { return runRestic(ctx, job, w) })
}

// BackupBrowse lists one folder of a snapshot, for a restore of one file or folder.
func (a *Agent) BackupBrowse(ctx context.Context, in ops.BackupBrowseIn) (out ops.BackupBrowseOut, err error) {
	job := resticJob{
		Action: "browse", Site: in.Site, Repository: in.Repository, Password: in.Password, Env: in.Env, Cloud: in.Cloud,
		Snapshot: in.Snapshot, Path: in.Path, Offset: in.Offset,
	}
	out.Entries = []ops.SnapshotEntry{}
	if err := job.check(); err != nil {
		return out, err
	}
	if name, ok := localRepository(in.Repository); ok && !exists(name) {
		return out, proto.Errorf("not_found", "there is no local repository with this name")
	}
	release, err := helperQueue.take(ctx, false, in.Site)
	if err != nil {
		return out, err
	}
	defer release()
	return out, askRestic(ctx, job, &out)
}

// BackupKeep tags a snapshot so that removing old ones leaves it, or takes the tag away. restic then gives it a new ID.
func (a *Agent) BackupKeep(ctx context.Context, in ops.BackupKeepIn) (out ops.BackupKeepOut, err error) {
	job := resticJob{
		Action: "keep", Site: in.Site, Repository: in.Repository, Password: in.Password, Env: in.Env, Cloud: in.Cloud,
		Snapshot: in.Snapshot, Keep: in.Keep,
	}
	if err := job.check(); err != nil {
		return out, err
	}
	if name, ok := localRepository(in.Repository); ok && !exists(name) {
		return out, proto.Errorf("not_found", "there is no local repository with this name")
	}
	unlock, err := a.locks.lock(ctx, "backup:"+in.Repository)
	if err != nil {
		return out, err
	}
	defer unlock()
	ready, err := prepareRepository(ctx, &job)
	if err != nil {
		return out, err
	}
	err = askRestic(ctx, job, &out)
	out.Token = cmp.Or(out.Token, ready.Token)
	return out, job.ended(err)
}

// unpackSite takes a tar stream from a process that can read the backup, and unpacks it as the site user, over the live files or into
// the folder of a copy.
func (a *Agent) unpackSite(ctx context.Context, site, id string, inPlace bool, limit int64, source func(io.Writer) error) error {
	release, err := exec.Hold(ctx, exec.PackageUnit, logLines(ctx)) // else an update could leave the live files half replaced
	if err != nil {
		return err
	}
	defer release()
	target := sitePath(site) + "/app"
	if inPlace {
		unlock, err := a.locks.lock(ctx, "site:"+site)
		if err != nil {
			return err
		}
		defer unlock()
	}
	// At its limit, a site would be left with half of its live files. Its own limit bounds the room: the panel doesn't let more come back.
	done, err := giveRoom(ctx, site, func(own int64) (int64, error) { return min(limit, own), nil })
	if err != nil {
		return err
	}
	defer done()
	if !inPlace {
		target += "/" + ops.RestoredCopy(id)
		// Only the site's user may enter: the copy also holds what lies outside of the document root, and database dumps.
		if _, err := exec.Run(ctx, exec.Cmd{Bin: exec.Env, Args: []string{"mkdir", "-p", "--mode=0700", "--", target}, User: siteUser(site)}); err != nil {
			return err
		}
		if _, err := exec.Run(ctx, exec.Cmd{Bin: exec.Env, Args: []string{"chmod", "0700", "--", target}, User: siteUser(site)}); err != nil { // of an earlier restore
			return err
		}
	}
	args := []string{"--extract", "--preserve-permissions", "--no-same-owner", "--delay-directory-restore", "--file=-", "--directory=" + target}
	bound, err := newRestoreBound(sitePath(site)+"/app", limit)
	if err != nil {
		return err
	}
	err = pipe(source, func(r io.Reader) error {
		bound.Reader = r
		stream := &meter{Reader: bound, report: func(n int64) { progress(ctx, "%d MB restored", n>>20) }}
		// The sandbox bounds where links lead that the site puts in the way.
		_, err := exec.Host(ctx, exec.Cmd{Bin: exec.Tar, Args: args, Stdin: stream}, siteops.Sandbox(site)...)
		return err
	})
	if bound.reached != nil { // what the programs say about the end of the stream explains nothing
		return bound.reached
	}
	return err
}

func localRepository(repository string) (string, bool) {
	name, ok := strings.CutPrefix(repository, "local:")
	return filepath.Join(localBackups, name), ok
}

// runRestic starts the helper as root with a single capability: reading all files.
func runRestic(ctx context.Context, job resticJob, stdout io.Writer) error {
	if err := job.begin(); err != nil {
		return err
	}
	return job.ended(resticUnit(job).run(ctx, stdout))
}

func askRestic(ctx context.Context, job resticJob, out any) error {
	if err := os.MkdirAll(resticCache, 0o700); err != nil {
		return err
	}
	return resticUnit(job).ask(ctx, out)
}

func resticUnit(job resticJob) sealedUnit {
	u := sealedUnit{helper: "restic", job: job, stdin: job.stdin, readable: []string{exec.Restic.String()}, writable: []string{resticCache}, secrets: storageSecrets(job.Env, job.Cloud)}
	u.secrets = append(u.secrets, job.Password, job.NewPassword)
	if job.readsSite() {
		site := sitePath(job.Site)
		u.site = []string{site + "/app", site + "/backups", "-" + statePath(job.Site)}
	}
	if job.Action == "panel" {
		u.readable = append(u.readable, panelStage)
	}
	if name, ok := localRepository(job.Repository); ok {
		u.writable, u.offline = append(u.writable, name), true
		if panel, ok := localRepository(validate.PanelRepository(job.Repository)); ok { // has a password of its own, which a site could try to guess
			u.hidden = []string{"-" + panel}
		}
	}
	u.rclone = isCloud(job.Repository)
	return u
}
