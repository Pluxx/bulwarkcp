package server

import (
	"archive/tar"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/fsx"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/panelrestore"
	"bulwarkcp/internal/panelupdate"
)

// The return of the panel from a backup. Root starts it on the command line, where no agent is asked: the agent serves the panel, and a
// panel must never be able to exchange its own key.

const (
	panelRestoreUnit = "bulwarkcp-restore.service"
	// maxPanelDatabase ends a stream that is no backup of a panel.
	maxPanelDatabase = 16 << 30
	restoreStep      = 15 * time.Minute
)

// ErrPanelPassword is worth another try.
var ErrPanelPassword = errors.New("this password doesn't open the repository")

// PanelStorage is where the backups of the panel are, with what opens it.
type PanelStorage = ops.PanelBackupListIn

// RestoreLog returns a context whose progress goes to show.
func RestoreLog(ctx context.Context, show func(string)) context.Context {
	return context.WithValue(exec.WithLifetime(ctx), logKey{}, show)
}

func panelRestoreJob(in PanelStorage) (resticJob, error) {
	if err := in.Validate(); err != nil {
		return resticJob{}, err
	}
	job := panelJob("list", in)
	return job, job.check()
}

// PanelSnapshots lists the backups of a panel, newest first.
func PanelSnapshots(ctx context.Context, in PanelStorage) ([]ops.Snapshot, error) {
	job, err := panelRestoreJob(in)
	if err != nil {
		return nil, err
	}
	if name, ok := localRepository(job.Repository); ok && !exists(name) {
		return nil, fmt.Errorf("there is no folder %s. Copy it from the old server first", name)
	}
	var out ops.PanelBackupListOut
	if err := askRestic(ctx, job, &out); err != nil {
		if wrongPassword(err) {
			return nil, ErrPanelPassword
		}
		return nil, err
	}
	slices.SortFunc(out.Snapshots, func(a, b ops.Snapshot) int { return strings.Compare(b.Time, a.Time) }) // UTC, all in one format
	return out.Snapshots, nil
}

// wrongPassword reads only the end of "wrong password or no key found": what somebody typed is hidden in the output, whatever it is.
func wrongPassword(err error) bool {
	var e *exec.Error
	return errors.As(err, &e) && strings.Contains(e.Output, "no key found")
}

// LockPanelRestore lets only one run at a time.
func LockPanelRestore() (unlock func(), err error) {
	if err := os.MkdirAll(panelrestore.Dir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(panelrestore.Dir, "lock"), os.O_RDWR|os.O_CREATE|unix.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return nil, errors.Join(errors.New("another restore is running"), f.Close())
	}
	return func() { _ = f.Close() }, nil
}

func returnFolder(name string) string { return filepath.Join(panelrestore.Dir, name) }

// FetchPanel unpacks a backup into a folder that only root can read, and hands the database to the panel's user. Nothing of the running
// panel changes.
func FetchPanel(ctx context.Context, in PanelStorage, snapshot ops.Snapshot) (m panelrestore.Manifest, err error) {
	job, err := panelRestoreJob(in)
	if err != nil {
		return m, err
	}
	if err := prepareRestoreFolders(snapshot.Size); err != nil {
		return m, err
	}
	job.Action, job.Snapshot, job.Folder = "dump", snapshot.ID, panelStage
	fresh := returnFolder(panelrestore.Fresh)
	bound, err := newRestoreBound(fresh, maxPanelDatabase)
	if err != nil {
		return m, err
	}
	err = pipe(func(w io.Writer) error { return runRestic(ctx, job, w) }, func(r io.Reader) error {
		bound.Reader = r
		return unpackPanel(bound, fresh)
	})
	if err != nil {
		return m, fmt.Errorf("fetch the backup: %w", err)
	}
	raw, err := os.ReadFile(filepath.Join(fresh, copiedManifest))
	if err != nil {
		return m, fmt.Errorf("this backup is incomplete: %w", err)
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return m, fmt.Errorf("the description of the backup: %w", err)
	}
	return m, handOverDatabase()
}

// prepareRestoreFolders leaves nothing of an earlier try, but keeps the way back of the last restore until an exchange really starts.
func prepareRestoreFolders(size int64) error {
	free, err := space(panelrestore.Dir)
	if err != nil {
		return err
	}
	if err := enoughFor(3*size, free); err != nil { // unpacked, with the changes for this server, and in its place
		return err
	}
	id, err := panelIdentity()
	if err != nil {
		return err
	}
	if err := DropPanelRestore(); err != nil {
		return err
	}
	if err := letPanelThrough(panelrestore.Dir, id); err != nil {
		return err
	}
	for _, name := range []string{panelrestore.Fresh, panelrestore.Kept, panelrestore.Databases} {
		if err := os.MkdirAll(returnFolder(name), 0o700); err != nil {
			return err
		}
	}
	return os.Lchown(returnFolder(panelrestore.Databases), id.uid, id.gid)
}

// handOverDatabase: only the panel's user opens databases, so that a damaged one meets no root.
func handOverDatabase() error {
	id, err := panelIdentity()
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(panelrestore.Dir)
	if err != nil {
		return err
	}
	defer root.Close()
	file := panelrestore.Fresh + "/" + copiedDatabase
	if err := root.Lchown(file, id.uid, id.gid); err != nil {
		return fmt.Errorf("this backup is incomplete: %w", err)
	}
	return root.Rename(file, panelrestore.Databases+"/"+filepath.Base(panelrestore.NewDatabase()))
}

// restorableFile returns the most bytes that a file of the backup may have, or 0 for one that has no business here. The rest of
// /etc/bulwarkcp is made again from the database.
func restorableFile(name string) int64 {
	switch name {
	case copiedDatabase:
		return maxPanelDatabase
	case copiedManifest:
		return 1 << 20
	case copiedEtc + "/panel.key":
		return 1 << 10
	}
	folder, site := path.Split(name)
	if (folder == copiedEtc+"/ssh/deploy/" || folder == copiedEtc+"/ssh/hosts/") && validate.SiteName(site) == nil {
		return 1 << 20
	}
	return 0
}

func unpackPanel(r io.Reader, to string) error {
	root, err := os.OpenRoot(to)
	if err != nil {
		return err
	}
	defer root.Close()
	archive := tar.NewReader(r)
	for {
		h, err := archive.Next()
		if errors.Is(err, io.EOF) {
			_, err = io.Copy(io.Discard, r)
			return err
		}
		if err != nil {
			return err
		}
		name := strings.TrimPrefix(path.Clean("/"+h.Name), "/")
		limit := restorableFile(name)
		if h.Typeflag != tar.TypeReg || limit == 0 {
			continue
		}
		if h.Size > limit {
			return fmt.Errorf("%s is larger than it can be in a backup of the panel", name)
		}
		if err := unpackFile(root, name, archive); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
}

func unpackFile(root *os.Root, name string, from io.Reader) error {
	if err := root.MkdirAll(path.Dir(name), 0o700); err != nil {
		return err
	}
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, from)
	return errors.Join(err, f.Sync(), f.Close())
}

// PanelIsNewer says whether a backup comes from a newer panel than the installed one.
func PanelIsNewer(ctx context.Context, m panelrestore.Manifest) (installed string, newer bool, err error) {
	if installed, err = installedPanel(ctx); err != nil {
		return "", false, err
	}
	if err := (ops.PanelUpdateIn{Version: m.Version}).Validate(); err != nil {
		return installed, false, fmt.Errorf("the backup doesn't say which version made it: %w", err)
	}
	newer, err = isNewer(ctx, m.Version, installed)
	return installed, newer, err
}

// PanelFacts looks at this server.
func PanelFacts(m panelrestore.Manifest) (f panelrestore.Facts, err error) {
	f = panelrestore.Facts{Backup: m, Components: componentNames(), Sites: []string{}, Stacks: []string{}}
	sites, err := filepath.Glob(configDir + "/sites/*.json")
	if err != nil {
		return f, err
	}
	for _, file := range sites {
		f.Sites = append(f.Sites, strings.TrimSuffix(filepath.Base(file), ".json"))
	}
	stacks, err := os.ReadDir(stacksDir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return f, err
	}
	for _, s := range stacks {
		if s.IsDir() && validate.StackName(s.Name()) == nil {
			f.Stacks = append(f.Stacks, s.Name())
		}
	}
	return f, nil
}

// PanelStep does one thing as the panel's user, in the command line's own program. in reaches it as JSON.
func PanelStep(ctx context.Context, name string, in any, args ...string) (string, error) {
	raw, err := json.Marshal(in)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, restoreStep)
	defer cancel()
	var out strings.Builder
	_, err = exec.Run(ctx, exec.Cmd{Bin: exec.Panel, Args: append([]string{"restore-step", name}, args...), Stdin: strings.NewReader(string(raw)), Stdout: &out})
	if failed, ok := errors.AsType[*exec.Error](err); ok {
		return "", errors.New(strings.TrimPrefix(strings.TrimSpace(failed.Output), "bulwarkcp: "))
	}
	return out.String(), err
}

// PanelWork names the running jobs, one in a line. Without the worker nothing runs, and what it left behind must not block the way back of a
// broken panel.
func PanelWork(ctx context.Context) (string, error) {
	state, err := exec.Run(ctx, exec.Cmd{Bin: exec.Systemctl, Args: []string{"show", "--property=ActiveState", "--value", "--", "bulwarkcp-worker.service"}})
	if err == nil && slices.Contains([]string{"inactive", "failed"}, strings.TrimSpace(state)) {
		return "", nil
	}
	work := ""
	if err == nil {
		work, err = PanelStep(ctx, "work", nil)
	}
	if err != nil {
		return "", fmt.Errorf("look for running work: %w", err)
	}
	return strings.TrimSpace(work), nil
}

// StartPanelRestore exchanges database and key in a unit of its own: neither a closed terminal nor a power cut leaves half of it. version
// is the one that the backup was prepared for. The answer is the ID of the plan.
func StartPanelRestore(ctx context.Context, version string) (string, error) {
	installed, err := installedPanel(ctx)
	if err != nil {
		return "", err
	}
	if installed != version {
		return "", errors.New("BulwarkCP was updated meanwhile. Start again")
	}
	return startReturn(ctx, panelrestore.Plan{Version: version, Step: panelrestore.Swap})
}

// UndoPanelRestore brings back what was here before the last restore.
func UndoPanelRestore(ctx context.Context) (string, error) {
	last, err := panelrestore.Last()
	if err != nil {
		return "", err
	}
	if last == nil || !exists(panelrestore.OldKey()) {
		return "", errors.New("there is no restore to undo")
	}
	version, err := installedPanel(ctx)
	if err != nil {
		return "", err
	}
	return startReturn(ctx, panelrestore.Plan{Version: version, Step: panelrestore.Rollback, Kept: true, Added: last.Added, Reason: "It was undone on the command line."})
}

// startReturn looks for an update after its own plan is there. PanelUpdate does it the other way round, so never both go on.
func startReturn(ctx context.Context, plan panelrestore.Plan) (string, error) {
	var err error
	if plan.Boot, err = bootID(); err != nil {
		return "", err
	}
	plan.ID = rand.Text()
	if err := saveRestoreState(panelrestore.PlanFile, plan); err != nil {
		return "", err
	}
	updating, err := panelupdate.Current()
	if err == nil && updating != nil {
		err = errors.New("BulwarkCP is being updated. Try again when that has ended")
	}
	if err == nil {
		err = runRestoreUnit(ctx)
	}
	if err != nil {
		return "", errors.Join(err, os.Remove(returnFolder(panelrestore.PlanFile)))
	}
	return plan.ID, nil
}

// PanelRestoreRuns says whether the unit is at work, or about to be.
func PanelRestoreRuns(ctx context.Context) (bool, error) {
	state, err := exec.Run(ctx, exec.Cmd{Bin: exec.Systemctl, Args: []string{"show", "--property=ActiveState", "--value", "--", panelRestoreUnit}})
	return !slices.Contains([]string{"inactive", "failed"}, strings.TrimSpace(state)), err
}

// ForgetPanelRestore is for a plan that never began.
func ForgetPanelRestore() error {
	return errors.Join(os.Remove(returnFolder(panelrestore.PlanFile)), DropPanelRestore())
}

// ResumePanelRestore is for one that was cut off and that systemd gave up on. It can only go back.
func ResumePanelRestore(ctx context.Context) error { return runRestoreUnit(ctx) }

func runRestoreUnit(ctx context.Context) error {
	_ = systemctl(ctx, "reset-failed", "--", panelRestoreUnit)
	return systemctl(ctx, "start", "--no-block", "--", panelRestoreUnit)
}

// DropPanelRestore removes what a restore has prepared, and takes the way back out of the reach of the panel.
func DropPanelRestore() error {
	if err := errors.Join(os.RemoveAll(returnFolder(panelrestore.Fresh)), removeRestoreDatabase(panelrestore.NewDatabase())); err != nil {
		return err
	}
	return shareRestore(owner{})
}

// shareRestore gives the databases and the way to them to the panel's user, or, with root as the owner, takes both back. While the panel runs, a
// hijacked one could otherwise change what a restore or its undoing puts in place.
func shareRestore(id owner) error {
	root, err := os.OpenRoot(panelrestore.Dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	mode := fs.FileMode(0o700)
	if id != (owner{}) {
		mode = 0o710
	}
	if err := errors.Join(root.Lchown(".", 0, id.gid), root.Chmod(".", mode)); err != nil {
		return err
	}
	// The files change hands only while the folder is root's: then nobody can exchange them for a link.
	folder := panelrestore.Databases
	if err := root.Lchown(folder, 0, 0); err != nil {
		return ignoreMissing(err)
	}
	if err := root.Chmod(folder, 0o700); err != nil {
		return err
	}
	for _, file := range []string{panelrestore.NewDatabase(), panelrestore.OldDatabase()} {
		name := folder + "/" + filepath.Base(file)
		if st, err := root.Lstat(name); errors.Is(err, fs.ErrNotExist) || err == nil && !st.Mode().IsRegular() {
			continue
		}
		if err := errors.Join(root.Lchown(name, id.uid, id.gid), root.Chmod(name, 0o600)); err != nil {
			return err
		}
	}
	return root.Lchown(folder, id.uid, id.gid)
}

// SealPanelRestore: until the exchange, nobody but root needs what was prepared.
func SealPanelRestore() error { return shareRestore(owner{}) }

// removeRestoreDatabase stays inside the folder: its owner could put a link there.
func removeRestoreDatabase(file string) error {
	root, err := os.OpenRoot(filepath.Dir(file))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	for _, name := range []string{filepath.Base(file), filepath.Base(file) + "-wal", filepath.Base(file) + "-shm", filepath.Base(file) + ".new"} {
		if err := root.RemoveAll(name); err != nil {
			return err
		}
	}
	return nil
}

func saveRestoreState(name string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return fsx.WriteFile(returnFolder(name), raw, 0o600, 0)
}

type panelReturn struct{ plan panelrestore.Plan }

// RunPanelRestore runs in bulwarkcp-restore.service. An exchange that was interrupted doesn't go on but goes back.
func RunPanelRestore(ctx context.Context) error {
	ctx = RestoreLog(ctx, func(line string) { fmt.Println(line) })
	plan, err := panelrestore.Current()
	if err != nil || plan == nil {
		return err
	}
	boot, err := bootID()
	if err != nil {
		return err
	}
	updating, err := panelupdate.Current()
	if err != nil {
		return err
	}
	if !plan.Started && (updating != nil || plan.Boot != boot) { // cut off in startReturn, or nobody waits for it any more
		fmt.Println("The restore never began. Nothing was changed")
		return ForgetPanelRestore()
	}
	p := &panelReturn{plan: *plan}
	first := !p.plan.Started
	p.plan.Started = true
	if err := p.save(); err != nil {
		return err
	}
	if p.plan.Step == panelrestore.Swap && first {
		err := p.swap(ctx)
		if err == nil {
			return p.finish(panelrestore.Restored)
		}
		if interrupted(ctx, err) {
			return err
		}
		progress(ctx, "The restore failed: %v", err)
		p.plan.Reason = reason(err)
	}
	if p.plan.Reason == "" {
		p.plan.Reason = "It was interrupted."
	}
	p.plan.Step = panelrestore.Rollback
	if err := p.save(); err != nil {
		return err
	}
	outcome, err := p.rollback(ctx)
	if err != nil {
		return err
	}
	return p.finish(outcome)
}

func (p *panelReturn) save() error { return saveRestoreState(panelrestore.PlanFile, p.plan) }

func (p *panelReturn) finish(outcome string) error {
	result := panelrestore.Result{ID: p.plan.ID, Outcome: outcome, Added: p.plan.Added, FinishedAt: time.Now().Unix()}
	if outcome != panelrestore.Restored {
		result.Reason = p.plan.Reason
	}
	untouched := outcome == panelrestore.RolledBack && !p.plan.Kept // so the way back of the restore before this one still counts
	if untouched {
		if last, err := panelrestore.Last(); err == nil && last != nil {
			result.Added = last.Added
		}
	}
	if err := saveRestoreState(panelrestore.ResultFile, result); err != nil {
		return err
	}
	if err := DropPanelRestore(); err != nil {
		return err
	}
	// First of all: with a plan but without the way back, a run after a power cut would stop the panel and never get it going again.
	if err := os.Remove(returnFolder(panelrestore.PlanFile)); err != nil || outcome != panelrestore.RolledBack || untouched {
		return err
	}
	return errors.Join(os.RemoveAll(returnFolder(panelrestore.Kept)), os.RemoveAll(returnFolder(panelrestore.Databases))) // it is in use again
}

var panelServices = []string{"--", "bulwarkcp-api.service", "bulwarkcp-worker.service"}

func stopPanel(ctx context.Context) error {
	return systemctl(ctx, append([]string{"stop"}, panelServices...)...)
}

func (p *panelReturn) startPanel(ctx context.Context) error {
	if err := systemctl(ctx, append([]string{"reset-failed"}, panelServices...)...); err != nil { // else they could refuse to start
		return err
	}
	// At a boot this unit comes before them, and an ordinary start would wait for its end.
	if err := systemctl(ctx, append([]string{"start", "--job-mode=ignore-dependencies"}, panelServices...)...); err != nil {
		return err
	}
	progress(ctx, "Checking the panel")
	_, err := PanelStep(ctx, "check", nil, p.plan.Version)
	return err
}

func (p *panelReturn) swap(ctx context.Context) error {
	// Something may have begun since the command looked. Stopped, a job counts as ended, so afterwards it would be too late.
	work, err := PanelWork(ctx)
	if err != nil {
		return err
	}
	if work != "" {
		return fmt.Errorf("this began meanwhile: %s", strings.ReplaceAll(work, "\n", ", "))
	}
	progress(ctx, "Stopping the panel")
	if err := stopPanel(ctx); err != nil {
		return err
	}
	id, err := panelIdentity()
	if err != nil {
		return err
	}
	if err := shareRestore(id); err != nil {
		return err
	}
	progress(ctx, "Keeping what is here now")
	if err := p.keep(ctx); err != nil {
		return fmt.Errorf("keep the state before: %w", err)
	}
	progress(ctx, "Putting the database and the key in place")
	if _, err := PanelStep(ctx, "put", nil); err != nil {
		return fmt.Errorf("database: %w", err)
	}
	if err := putKey(panelrestore.NewKey()); err != nil {
		return err
	}
	if err := p.addSSHFiles(); err != nil {
		return err
	}
	return p.startPanel(ctx)
}

func (p *panelReturn) keep(ctx context.Context) error {
	// Without its key, an older way back can't be mixed up with this one.
	if err := os.Remove(panelrestore.OldKey()); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if _, err := PanelStep(ctx, "keep", nil); err != nil {
		return err
	}
	key, err := os.ReadFile(panelEtc + "/panel.key")
	if err != nil {
		return err
	}
	if err := fsx.WriteFile(panelrestore.OldKey(), key, 0o600, 0); err != nil {
		return err
	}
	p.plan.Kept = true
	return p.save()
}

func putKey(from string) error {
	key, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	return fsx.WriteFile(panelEtc+"/panel.key", key, 0o600, 0)
}

// addSSHFiles brings the deploy keys, which nothing else has. Those that this server has already stay.
func (p *panelReturn) addSSHFiles() error {
	names, err := newSSHFiles(filepath.Join(returnFolder(panelrestore.Fresh), copiedEtc), panelEtc)
	if err != nil {
		return err
	}
	p.plan.Added = names // stored first: going back removes them, also those that were never written
	if err := p.save(); err != nil {
		return err
	}
	for _, dir := range []string{"/deploy", "/hosts"} {
		if err := ensureConfigDir(sshDir + dir); err != nil {
			return err
		}
	}
	for _, name := range names {
		data, err := os.ReadFile(filepath.Join(returnFolder(panelrestore.Fresh), copiedEtc, name))
		if err != nil {
			return err
		}
		if err := fsx.WriteFile(filepath.Join(panelEtc, name), data, 0o600, 0); err != nil {
			return err
		}
	}
	return nil
}

func newSSHFiles(from, here string) ([]string, error) {
	names := []string{}
	for _, dir := range []string{"ssh/deploy", "ssh/hosts"} {
		files, err := os.ReadDir(filepath.Join(from, dir))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		for _, f := range files {
			name := dir + "/" + f.Name()
			if _, err := os.Lstat(filepath.Join(here, name)); errors.Is(err, fs.ErrNotExist) {
				names = append(names, name)
			} else if err != nil {
				return nil, err
			}
		}
	}
	return names, nil
}

func (p *panelReturn) rollback(ctx context.Context) (outcome string, err error) {
	progress(ctx, "Going back to the state before")
	for range rollbackTries {
		if err = p.goBack(ctx); err == nil {
			return panelrestore.RolledBack, nil
		}
		if interrupted(ctx, err) {
			return "", err
		}
		progress(ctx, "Going back failed: %v", err)
		if err := sleep(ctx, 5*time.Second); err != nil {
			return "", err
		}
	}
	p.plan.Reason += "\nGoing back failed: " + reason(err)
	return panelrestore.Broken, nil
}

// goBack can run again at any point. Until the way back was complete, nothing had been replaced.
func (p *panelReturn) goBack(ctx context.Context) error {
	if !p.plan.Kept {
		return p.startPanel(ctx)
	}
	if err := stopPanel(ctx); err != nil {
		return err
	}
	id, err := panelIdentity()
	if err != nil {
		return err
	}
	if err := shareRestore(id); err != nil {
		return err
	}
	if err := putKey(panelrestore.OldKey()); err != nil {
		return fmt.Errorf("key: %w", err)
	}
	if _, err := PanelStep(ctx, "back", nil); err != nil {
		return fmt.Errorf("database: %w", err)
	}
	for _, name := range p.plan.Added {
		if err := removeAdded(name); err != nil {
			return err
		}
	}
	return p.startPanel(ctx)
}

func removeAdded(name string) error {
	if !strings.HasPrefix(name, "ssh/") || restorableFile(copiedEtc+"/"+name) == 0 {
		return proto.Errorf("invalid", "%s was not added by a restore", name)
	}
	return ignoreMissing(os.Remove(filepath.Join(panelEtc, name)))
}
