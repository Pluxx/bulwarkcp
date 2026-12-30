package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/fsx"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/distro"
	"bulwarkcp/internal/panelrestore"
)

const (
	panelTag  = "panel"
	panelEtc  = "/etc/bulwarkcp"
	panelData = "/var/lib/bulwarkcp"
	// panelStage holds the copy that restic reads, only while a backup runs. The backup unit must never see the real key, see checkSealed.
	panelStage = "/var/lib/bulwarkcp-panel-backup"
	// maxPanelFile is far more than any file in panelEtc has.
	maxPanelFile = 16 << 20
)

// PanelDatabaseCopy is where the command line writes the copy of the database, as the panel's user.
const PanelDatabaseCopy = panelStage + "/" + copiedDatabase

const (
	copiedDatabase = "db/panel.db"
	copiedManifest = "manifest.json"
	copiedEtc      = "etc"
)

// PanelBackup copies first and stores then: the database and the key must be those of the same moment, and restic must not run where the
// real ones are.
func (a *Agent) PanelBackup(ctx context.Context, in ops.PanelBackupIn) (out ops.PanelBackupOut, err error) {
	job := resticJob{
		Action: "panel", Panel: true, Host: in.Host, Repository: validate.PanelRepository(in.Repository), Password: in.Password, Env: in.Env, Cloud: in.Cloud,
		KeepDaily: in.KeepDaily, KeepWeekly: in.KeepWeekly, KeepMonthly: in.KeepMonthly,
	}
	if err := job.check(); err != nil {
		return out, err
	}
	unlock, err := a.locks.lock(ctx, "backup:"+job.Repository) // removing old snapshots needs the repository alone
	if err != nil {
		return out, err
	}
	defer unlock()
	unlockStage, err := a.locks.lock(ctx, "panel-backup")
	if err != nil {
		return out, err
	}
	defer unlockStage()
	if err := removePanelCopy(); err != nil {
		return out, err
	}
	if err := roomForPanelCopy(ctx); err != nil {
		return out, err
	}
	defer func() { err = errors.Join(err, removePanelCopy()) }()
	progress(ctx, "Copying the database and the settings of the panel")
	if err := a.copyPanel(ctx); err != nil {
		return out, fmt.Errorf("copy the panel: %w", err)
	}
	if name, ok := localRepository(job.Repository); ok {
		if err := os.MkdirAll(name, 0o700); err != nil {
			return out, err
		}
	}
	ready, err := prepareRepository(ctx, &job)
	if err != nil {
		return out, notOurs(err)
	}
	if err = askRestic(ctx, job, &out); out.Token == "" {
		out.Token = ready.Token
	}
	return out, job.ended(err)
}

// notOurs explains the only way in which a repository can be there that the password of the plan doesn't open.
func notOurs(err error) error {
	if !wrongPassword(err) {
		return err
	}
	return proto.Errorf("denied", "somebody else's repository is where the panel keeps its backups, or its password was changed elsewhere. Nothing was stored. Choose another target, or enter the password of this repository in the plan")
}

// PanelBackupPassword doesn't lock out who has the old password and an old copy of the repository: the data stays encrypted with the same key.
func (a *Agent) PanelBackupPassword(ctx context.Context, in ops.PanelBackupPasswordIn) (out ops.PanelBackupPasswordOut, err error) {
	job := resticJob{
		Action: "password", Panel: true, Repository: validate.PanelRepository(in.Repository), Password: in.Password, NewPassword: in.NewPassword, Env: in.Env, Cloud: in.Cloud,
	}
	if err := job.check(); err != nil {
		return out, err
	}
	unlock, err := a.locks.lock(ctx, "backup:"+job.Repository)
	if err != nil {
		return out, err
	}
	defer unlock()
	if name, ok := localRepository(job.Repository); ok && !exists(name) { // nothing was ever stored
		return out, nil
	}
	if !exists(exec.Restic.String()) {
		return out, proto.Errorf(ops.ResticMissing, "restic is missing, so the password can't be changed. The next backup installs it; try again after that")
	}
	if err := job.begin(); err != nil {
		return out, err
	}
	return out, notOurs(job.ended(askRestic(ctx, job, &out)))
}

func (a *Agent) PanelBackupList(ctx context.Context, in ops.PanelBackupListIn) (out ops.PanelBackupListOut, err error) {
	job := panelJob("list", in)
	out.Snapshots = []ops.Snapshot{}
	if err := job.check(); err != nil {
		return out, err
	}
	if name, ok := localRepository(job.Repository); ok && !exists(name) {
		return out, nil
	}
	release, err := helperQueue.take(ctx, false, panelTag)
	if err != nil {
		return out, err
	}
	defer release()
	return out, notOurs(askRestic(ctx, job, &out))
}

func panelJob(action string, in ops.PanelBackupListIn) resticJob {
	return resticJob{Action: action, Panel: true, Repository: validate.PanelRepository(in.Repository), Password: in.Password, Env: in.Env, Cloud: in.Cloud}
}

// removePanelCopy also runs when the agent starts, because a killed one leaves the key and the database there.
func removePanelCopy() error {
	if err := os.RemoveAll(panelStage); err != nil {
		return fmt.Errorf("remove the copy of the panel: %w", err)
	}
	return nil
}

func roomForPanelCopy(ctx context.Context) error {
	size, err := diskUsage(ctx, panelEtc)
	if err != nil {
		return err
	}
	for _, name := range []string{"panel.db", "panel.db-wal"} {
		st, err := os.Lstat(filepath.Join(panelData, name))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		size += st.Size()
	}
	free, err := space(filepath.Dir(panelStage))
	if err != nil {
		return err
	}
	return enoughFor(size, free)
}

func enoughFor(size, free int64) error {
	usable := free - min(diskReserve, free/2)
	if usable < size {
		return proto.Errorf("failed", "the backup needs %d MB on this server for a moment, and only %d MB are free", size>>20+1, max(usable, 0)>>20)
	}
	return nil
}

func (a *Agent) copyPanel(ctx context.Context) error {
	id, err := panelIdentity()
	if err != nil {
		return err
	}
	if err := os.Mkdir(panelStage, 0o700); err != nil {
		return err
	}
	if err := letPanelThrough(panelStage, id); err != nil {
		return err
	}
	if err := copyPanelDatabase(ctx, id); err != nil {
		return fmt.Errorf("database: %w", err)
	}
	if err := copyPanelFiles(panelEtc, panelStage); err != nil {
		return fmt.Errorf("settings: %w", err)
	}
	manifest, err := a.manifest(ctx)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(manifest)
	if err != nil {
		return err
	}
	return fsx.WriteFile(filepath.Join(panelStage, copiedManifest), raw, 0o600, 0)
}

type owner struct{ uid, gid int }

func panelIdentity() (o owner, err error) {
	u, err := user.Lookup(panelUser)
	if err != nil {
		return o, err
	}
	if o.uid, err = strconv.Atoi(u.Uid); err != nil {
		return o, err
	}
	o.gid, err = strconv.Atoi(u.Gid)
	return o, err
}

// letPanelThrough opens a folder of root just enough for the panel's user to reach its own folder inside.
func letPanelThrough(folder string, id owner) error {
	root, err := os.OpenRoot(folder)
	if err != nil {
		return err
	}
	defer root.Close()
	return errors.Join(root.Lchown(".", 0, id.gid), root.Chmod(".", 0o710))
}

// copyPanelDatabase leaves the reading to the panel's user, who controls the folder of the database: as root, a planted link could lead
// anywhere. Afterwards the copy is out of that user's reach.
func copyPanelDatabase(ctx context.Context, id owner) error {
	root, err := os.OpenRoot(panelStage)
	if err != nil {
		return err
	}
	defer root.Close()
	folder := filepath.Dir(copiedDatabase)
	if err := errors.Join(root.Mkdir(folder, 0o700), root.Lchown(folder, id.uid, id.gid)); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	if _, err := exec.Run(ctx, exec.Cmd{Bin: exec.Panel, Args: []string{"copy-database"}, User: panelUser}); err != nil {
		return err
	}
	if err := errors.Join(root.Lchown(folder, 0, 0), root.Chmod(folder, 0o700), root.Lchown(".", 0, 0), root.Chmod(".", 0o700)); err != nil {
		return err
	}
	st, err := root.Lstat(copiedDatabase)
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() || st.Size() == 0 {
		return errors.New("the copy is not a file")
	}
	if sys, ok := st.Sys().(*syscall.Stat_t); !ok || sys.Nlink != 1 { // the other name could be anywhere
		return errors.New("the copy has a second name")
	}
	return errors.Join(root.Lchown(copiedDatabase, 0, 0), root.Chmod(copiedDatabase, 0o600))
}

// copyPanelFiles takes only what a restore reads, see restorableFile, and no links. Certificates, passwords of mail and the like stay
// here: the database has them, encrypted.
func copyPanelFiles(etc, stage string) error {
	return filepath.WalkDir(etc, func(path string, entry fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) { // a site was deleted meanwhile
			return nil
		}
		if err != nil {
			return err
		}
		below, err := filepath.Rel(etc, path)
		if err != nil {
			return err
		}
		name := filepath.Join(copiedEtc, below)
		if !entry.Type().IsRegular() || restorableFile(name) == 0 {
			return nil
		}
		target := filepath.Join(stage, name)
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return err
		}
		return copyPanelFile(path, target)
	})
}

func copyPanelFile(from, to string) error {
	data, err := readDownload(from, maxPanelFile)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return fsx.WriteFile(to, data, 0o600, 0)
}

func (a *Agent) manifest(ctx context.Context) (m panelrestore.Manifest, err error) {
	m = panelrestore.Manifest{Version: a.Version, MadeAt: time.Now().Unix(), Components: componentNames(), PHPExtensions: map[string][]string{}}
	if m.Hostname, err = os.Hostname(); err != nil {
		return m, err
	}
	sets, err := installedPHP(ctx)
	if err != nil {
		return m, fmt.Errorf("list the PHP packages: %w", err)
	}
	for version, set := range sets {
		if extra := extraExtensions(version, set); len(extra) > 0 {
			m.PHPExtensions[version] = extra
		}
	}
	return m, nil
}

// componentNames are the names that component.install knows.
func componentNames() []string {
	names := installedComponents()
	for _, v := range phpVersions() {
		names = append(names, "php"+v)
	}
	for _, v := range nodeVersions() {
		names = append(names, "node"+v)
	}
	slices.Sort(names)
	return names
}

func extraExtensions(version string, installed phpSet) (extra []string) {
	prefix := "php" + version + "-"
	usual := phpComponent(version, distro.Release{}).packages
	for name := range installed {
		if short, ok := strings.CutPrefix(name, prefix); ok && isExtension(short) && !slices.Contains(usual, name) {
			extra = append(extra, short)
		}
	}
	slices.Sort(extra)
	return extra
}

// panel runs in the unit, where only the copy is in reach.
func (j resticJob) panel(ctx context.Context) error {
	var result backupLog
	if err := j.restic(ctx, nil, result.line, "backup", "--json", "--one-file-system", "--host", j.host(), "--tag", j.tag(), "--", panelStage); err != nil {
		return err
	}
	if err := j.saved(ctx, result); err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(ops.PanelBackupOut{Snapshot: result.Snapshot, Stored: j.stored(ctx), Token: changedToken(j.Cloud)})
}
