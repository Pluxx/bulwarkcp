package server

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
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
	Repository  string
	Password    string
	Env         []ops.Env
	KeepDaily   int
	KeepWeekly  int
	KeepMonthly int
	KeepAll     bool
	Snapshot    string
	Folder      string
	Cloud       []ops.CloudAccount
}

func (j resticJob) storage() storage { return storage{j.Repository, j.Env, j.Cloud} }

// readsSite is true for the only action that has a site and the repository in reach at once.
func (j resticJob) readsSite() bool { return j.Action == "backup" }

// resticEnv lists the variables a repository may need. Anything else is refused: LD_PRELOAD or RESTIC_PASSWORD_COMMAND
// would run code as root.
var resticEnv = []string{
	"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN", "AWS_DEFAULT_REGION", "AWS_REGION",
	"B2_ACCOUNT_ID", "B2_ACCOUNT_KEY", "RESTIC_REST_USERNAME", "RESTIC_REST_PASSWORD",
}

func (j resticJob) check() error {
	if err := checkStorage(j.Repository, j.Env, j.Cloud); err != nil {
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
		KeepDaily: in.KeepDaily, KeepWeekly: in.KeepWeekly, KeepMonthly: in.KeepMonthly, KeepAll: in.KeepAll,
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
	}
	ready, err := prepareRepository(ctx, &job)
	if err != nil {
		return out, err
	}
	err = askRestic(ctx, job, &out)
	out.Token = ready.Token
	return out, err
}

// prepareRepository runs without the site, so that rclone has a place for a new token. The backup then starts with that one.
func prepareRepository(ctx context.Context, job *resticJob) (out ops.BackupRunOut, err error) {
	first := *job
	first.Action = "prepare"
	if err := askRestic(ctx, first, &out); err != nil || out.Token == "" {
		return out, err
	}
	account := job.Cloud[0]
	account.Token = out.Token
	job.Cloud = []ops.CloudAccount{account}
	return out, nil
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
		Folder: sitePath(in.Site),
	}
	if err := job.check(); err != nil {
		return out, err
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
	} else {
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
		_, err := exec.Run(ctx, exec.Cmd{Bin: exec.Tar, Args: args, User: siteUser(site), Stdin: stream})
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
	if err := os.MkdirAll(resticCache, 0o700); err != nil {
		return err
	}
	return resticUnit(job).run(ctx, stdout)
}

func askRestic(ctx context.Context, job resticJob, out any) error {
	if err := os.MkdirAll(resticCache, 0o700); err != nil {
		return err
	}
	return resticUnit(job).ask(ctx, out)
}

func resticUnit(job resticJob) sealedUnit {
	u := sealedUnit{helper: "restic", job: job, readable: []string{exec.Restic.String()}, writable: []string{resticCache}, secrets: storageSecrets(job.Env, job.Cloud)}
	u.secrets = append(u.secrets, job.Password)
	if job.readsSite() {
		site := sitePath(job.Site)
		u.site = []string{site + "/app", site + "/backups", "-" + siteState(job.Site)}
	}
	if name, ok := localRepository(job.Repository); ok {
		u.writable, u.offline = append(u.writable, name), true
	}
	u.rclone = isCloud(job.Repository)
	return u
}

func siteState(site string) string { return "/etc/bulwarkcp/sites/" + site + ".json" }
