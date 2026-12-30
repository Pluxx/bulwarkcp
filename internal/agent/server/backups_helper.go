package server

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/fsx"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/validate"
)

func init() { Helpers["restic"] = resticHelper }

// resticHost replaces the server's name. A panel that came back from a backup has its own instead: the one it comes from may still run,
// and none must delete the backups of the other.
const resticHost = "bulwarkcp"

func (j resticJob) host() string { return cmp.Or(j.Host, resticHost) }

// cacheFolders can be rebuilt by the applications and would only grow the backup.
var cacheFolders = []string{
	"app/**/var/cache", "app/**/storage/framework/cache", "app/**/storage/framework/views", "app/**/wp-content/cache",
	"app/**/typo3temp/var/cache", "app/**/node_modules/.cache", "app/**/.npm", "app/**/.cache", "app/.restore-*", "backups/restore-*", "backups/*.part",
}

// resticHelper runs inside the unit that runRestic describes: result on stdout, progress on stderr.
func resticHelper([]string) error {
	if err := checkSealed(); err != nil {
		return err
	}
	var j resticJob
	input := json.NewDecoder(os.Stdin)
	if err := input.Decode(&j); err != nil {
		return err
	}
	ctx, stop := helperContext()
	defer stop()
	if err := checkStorageHost(ctx, j.Repository, net.DefaultResolver.LookupNetIP); err != nil {
		return err
	}
	if isCloud(j.Repository) && !j.readsSite() {
		if err := j.storage().configure(); err != nil {
			return err
		}
	}
	switch j.Action {
	case "prepare":
		if err := j.prepare(ctx); err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(ops.BackupRunOut{Token: changedToken(j.Cloud)})
	case "backup":
		return j.backup(ctx)
	case "panel":
		return j.panel(ctx)
	case "password":
		if err := j.changePassword(ctx); err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(ops.PanelBackupPasswordOut{Token: changedToken(j.Cloud)})
	case "list":
		list, err := j.snapshots(ctx)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(ops.BackupListOut{Snapshots: list, Token: changedToken(j.Cloud)})
	case "dump":
		if j.Path != "" {
			return j.dumpEntry(ctx, os.Stdout)
		}
		if len(j.Dumps) == 1 {
			return j.dumpDatabase(ctx, os.Stdout)
		}
		return j.dump(ctx, os.Stdout)
	case "browse":
		out, err := j.browse(ctx)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(out)
	case "keep":
		id, err := j.keep(ctx)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(ops.BackupKeepOut{Snapshot: id, Token: changedToken(j.Cloud)})
	case "check":
		if err := j.checkRepository(ctx); err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(ops.BackupCheckOut{Token: changedToken(j.Cloud)})
	case "trial":
		return j.trial(ctx)
	case "save":
		return j.save(ctx, io.MultiReader(input.Buffered(), os.Stdin))
	case "load":
		return j.load(ctx)
	}
	return errors.New("unknown action")
}

// restic gets its secrets in the environment. Without /proc a backup can't pick them up there, see sealedUnit.
func (j resticJob) restic(ctx context.Context, stdout io.Writer, log func(string), args ...string) error {
	repository := j.Repository
	if name, ok := localRepository(repository); ok {
		repository = name
	}
	args = append([]string{"--cache-dir", resticCache, "--retry-lock", "10m"}, args...)
	if isCloud(repository) { // restic starts rclone and hands on its environment
		_, folder, _ := strings.Cut(repository, ":")
		repository = "rclone:" + remoteName + ":" + folder
		args = append([]string{"-o", "rclone.program=" + exec.Rclone.String()}, args...)
	}
	if validate.RepositoryKind(repository) == "sftp" { // restic hands on its environment, see sftpHelper
		args = append([]string{"-o", "sftp.command=" + exec.Self.String() + " sftp"}, args...)
	}
	env, err := j.rcloneEnv()
	if err != nil {
		return err
	}
	env = append(env, "RESTIC_REPOSITORY="+repository, "RESTIC_PASSWORD="+j.Password, "RESTIC_PROGRESS_FPS=0.3", sftpAddressVar+"="+j.Repository)
	for _, e := range j.Env {
		env = append(env, e.Name+"="+e.Value)
	}
	_, err = exec.Run(ctx, exec.Cmd{
		Bin: exec.Restic, Args: args,
		Env: env, Stdin: j.stdin, Stdout: stdout, Log: log,
		OKExit: map[int]bool{3: slices.Contains(args, "backup") && j.stdin == nil && !j.Panel}, // some files vanished or could not be read
	})
	return err
}

func (j resticJob) rcloneEnv() ([]string, error) {
	if !isCloud(j.Repository) {
		return nil, nil
	}
	if !j.readsSite() {
		return []string{"RCLONE_CONFIG=" + rcloneConfig, "RCLONE_CACHE_DIR=" + rcloneFolder + "/cache"}, nil
	}
	options, _, err := j.storage().settings()
	return rcloneEnv(options), err
}

func note(format string, args ...any) { fmt.Fprintf(os.Stderr, format+"\n", args...) }

func (j resticJob) backup(ctx context.Context) error {
	site := sitePath(j.Site)
	args := []string{"backup", "--json", "--one-file-system", "--exclude-caches", "--host", j.host(), "--tag", j.tag()}
	for _, folder := range cacheFolders {
		args = append(args, "--exclude", filepath.Join(site, folder))
	}
	args = append(args, "--", site+"/app", site+"/backups")
	if exists(statePath(j.Site)) {
		args = append(args, statePath(j.Site))
	}
	var result backupLog
	if err := j.restic(ctx, nil, result.line, args...); err != nil {
		return err
	}
	if err := j.saved(ctx, result); err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(ops.BackupRunOut{Snapshot: result.Snapshot, Stored: j.stored(ctx)})
}

// saved does what follows a new snapshot.
func (j resticJob) saved(ctx context.Context, result backupLog) error {
	if result.Snapshot == "" {
		return errors.New("restic reported no snapshot")
	}
	j.rememberSize(result)
	note("Snapshot %.8s saved, %d MB in %d files", result.Snapshot, result.Bytes>>20, result.Files)
	if j.KeepAll { // the safety snapshot before a restore must not push out the one to restore
		return nil
	}
	if err := j.forget(ctx); err != nil {
		return fmt.Errorf("snapshot %.8s is saved, but removing old ones failed: %w", result.Snapshot, err)
	}
	return nil
}

// stored is what the site or stack takes in the repository, where equal data of its snapshots counts once. It only informs, so
// a failure doesn't spoil the backup.
func (j resticJob) stored(ctx context.Context) int64 {
	var stdout bytes.Buffer
	if err := j.restic(ctx, &stdout, nil, "stats", "--json", "--no-lock", "--mode", "raw-data", "--tag", j.tag()); err != nil {
		note("The size of the backups could not be measured: %v", err)
		return -1
	}
	return storedSize(stdout.Bytes())
}

func storedSize(answer []byte) int64 {
	var stats struct {
		Size *int64 `json:"total_size"`
	}
	if json.Unmarshal(answer, &stats) != nil || stats.Size == nil {
		return -1
	}
	return *stats.Size
}

func (j resticJob) tag() string {
	if j.Panel {
		return panelTag
	}
	if j.Stack != "" {
		return "stack:" + j.Stack
	}
	return "site:" + j.Site
}

// prepare creates a missing repository and removes locks that a crash left.
func (j resticJob) prepare(ctx context.Context) error {
	err := j.restic(ctx, nil, nil, "cat", "config")
	if missingRepository(err) {
		note("Creating the repository")
		return j.restic(ctx, nil, nil, "init")
	}
	if err != nil {
		return err
	}
	return j.unlock(ctx)
}

// freshLock is how long restic itself trusts a lock without a sign of life.
const freshLock = 30 * time.Minute

type resticLock struct {
	Time time.Time `json:"time"`
	Host string    `json:"hostname"`
}

func (l resticLock) held(name string, now time.Time) bool {
	return l.Host == name && now.Sub(l.Time) < freshLock
}

// unlock: "restic unlock" takes a lock of this server's name for a dead one if no process has its number here. Another server of the
// same name may hold it, and without it one of the two deletes what the other is just writing.
func (j resticJob) unlock(ctx context.Context) error {
	var list helperAnswer
	if err := j.restic(ctx, &list, nil, "list", "locks", "--no-lock"); err != nil {
		return err
	}
	ids := strings.Fields(string(list.Bytes()))
	if len(ids) == 0 {
		return nil
	}
	name, err := os.Hostname()
	if err != nil {
		return err
	}
	if !j.CutOff && slices.ContainsFunc(ids, func(id string) bool { return j.lock(ctx, id).held(name, time.Now()) }) {
		note("Another process uses the repository")
		return nil // the next step waits for it
	}
	return j.restic(ctx, nil, nil, "unlock")
}

// lock returns an empty one if it was released meanwhile.
func (j resticJob) lock(ctx context.Context, id string) (lock resticLock) {
	var out helperAnswer
	if err := j.restic(ctx, &out, nil, "cat", "lock", id, "--no-lock"); err == nil {
		_ = json.Unmarshal(out.Bytes(), &lock)
	}
	return lock
}

// changePassword can run again: after an interruption the repository may have the new one already.
func (j resticJob) changePassword(ctx context.Context) error {
	next := j
	next.Password = j.NewPassword
	err := next.restic(ctx, nil, nil, "cat", "config")
	switch {
	case err == nil:
		return j.dropOldKey(ctx, next)
	case neverUsed(err):
		return nil
	case !wrongPassword(err):
		return err
	}
	if err := j.unlock(ctx); err != nil {
		return err
	}
	j.stdin = strings.NewReader(j.NewPassword + "\n")
	return j.restic(ctx, nil, nil, "key", "passwd")
}

// dropOldKey ends a change that was interrupted: restic adds the new key before it removes the old one.
func (j resticJob) dropOldKey(ctx context.Context, next resticJob) error {
	if j.Password == next.Password {
		return nil
	}
	var list helperAnswer
	if err := j.restic(ctx, &list, nil, "key", "list", "--json", "--no-lock"); err != nil {
		if wrongPassword(err) {
			return nil
		}
		return err
	}
	id, err := currentKey(list.Bytes())
	if err != nil {
		return err
	}
	return next.restic(ctx, nil, nil, "key", "remove", id)
}

func currentKey(list []byte) (string, error) {
	var keys []struct {
		ID      string `json:"id"`
		Current bool   `json:"current"`
	}
	if err := json.Unmarshal(list, &keys); err != nil {
		return "", fmt.Errorf("list the keys of the repository: %w", err)
	}
	for _, k := range keys {
		if k.Current && k.ID != "" {
			return k.ID, nil
		}
	}
	return "", errors.New("restic doesn't say which key the old password opens")
}

// missingRepository reads the message, because restic has no exit code for this before 0.17. A wrong guess is harmless:
// init refuses to touch an existing repository.
func missingRepository(err error) bool {
	var e *exec.Error
	return errors.As(err, &e) && (e.Code == 10 || strings.Contains(e.Output, "Is there a repository at the following location?"))
}

// neverUsed is stricter: restic asks the same question when it can't reach the storage, and then "no backups" would be a lie.
func neverUsed(err error) bool {
	var e *exec.Error
	if !missingRepository(err) || !errors.As(err, &e) {
		return false
	}
	reason, _, _ := strings.Cut(e.Output, "Is there a repository")
	return e.Code == 10 || strings.Contains(reason, "does not exist") || strings.Contains(reason, "no such file or directory")
}

func (j resticJob) forget(ctx context.Context) error {
	args := []string{"forget", "--prune", "--tag", j.tag(), "--host", j.host(), "--group-by", "host",
		// Of each day only the last snapshot counts as the daily one. The one from this morning and the safety copy before a restore
		// have to survive the next backup, too.
		"--keep-within", "2d", "--keep-daily", strconv.Itoa(j.KeepDaily), "--keep-tag", keepTag}
	if j.KeepWeekly > 0 {
		args = append(args, "--keep-weekly", strconv.Itoa(j.KeepWeekly))
	}
	if j.KeepMonthly > 0 {
		args = append(args, "--keep-monthly", strconv.Itoa(j.KeepMonthly))
	}
	return j.restic(ctx, nil, nil, args...)
}

// backupLog reads the JSON lines of "restic backup".
type backupLog struct {
	Snapshot string
	Bytes    int64
	Files    int64
	next     time.Time
}

func (b *backupLog) line(text string) {
	var m struct {
		Type     string  `json:"message_type"`
		Percent  float64 `json:"percent_done"`
		Item     string  `json:"item"`
		Snapshot string  `json:"snapshot_id"`
		Bytes    int64   `json:"total_bytes_processed"`
		Files    int64   `json:"total_files_processed"`
	}
	if json.Unmarshal([]byte(text), &m) != nil {
		note("%s", text)
		return
	}
	switch m.Type {
	case "status":
		if now := time.Now(); now.After(b.next) {
			note("%.0f %% saved", m.Percent*100)
			b.next = now.Add(3 * time.Second)
		}
	case "error":
		note("Could not read %q", m.Item)
	case "summary":
		b.Snapshot, b.Bytes, b.Files = m.Snapshot, m.Bytes, m.Files
	}
}

type resticSnapshot struct {
	ID      string    `json:"id"`
	Tags    []string  `json:"tags"`
	Time    time.Time `json:"time"`
	Host    string    `json:"hostname"`
	Summary struct {
		Bytes int64 `json:"total_bytes_processed"`
	} `json:"summary"`
}

// found returns the snapshots of this site or stack as restic has them.
func (j resticJob) found(ctx context.Context) ([]resticSnapshot, error) {
	var stdout helperAnswer
	err := j.restic(ctx, &stdout, nil, "snapshots", "--json", "--no-lock", "--tag", j.tag())
	if neverUsed(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var found []resticSnapshot
	if err := json.Unmarshal(stdout.Bytes(), &found); err != nil {
		return nil, fmt.Errorf("restic snapshots: %w", err)
	}
	return found, nil
}

// snapshots lists only those of this site or stack: several can share a repository. Those of a panel that this one comes from count, too.
func (j resticJob) snapshots(ctx context.Context) ([]ops.Snapshot, error) {
	list := []ops.Snapshot{}
	found, err := j.found(ctx)
	if err != nil {
		return nil, err
	}
	for _, s := range found {
		size := s.Summary.Bytes
		if size == 0 {
			size = knownSize(s.ID)
		}
		list = append(list, ops.Snapshot{ID: s.ID, Time: s.Time.UTC().Format(time.RFC3339), Size: size, Host: s.Host, Kept: slices.Contains(s.Tags, keepTag)})
	}
	return list, nil
}

// restic stores the size in the snapshot since 0.17. Until then the cache remembers it; 0 means unknown.
func sizeFile(id string) string { return filepath.Join(resticCache, "size-"+filepath.Base(id)) }

func (j resticJob) rememberSize(b backupLog) {
	if err := fsx.WriteFile(sizeFile(b.Snapshot), []byte(strconv.FormatInt(b.Bytes, 10)), 0o600, 0); err != nil {
		note("The size of the snapshot was not stored: %v", err)
	}
}

func knownSize(id string) int64 {
	data, err := os.ReadFile(sizeFile(id))
	if err != nil {
		return 0
	}
	size, _ := strconv.ParseInt(string(data), 10, 64)
	return size
}

// dump writes a folder of a snapshot as tar, after checking that the snapshot belongs to the site.
func (j resticJob) dump(ctx context.Context, to io.Writer) error {
	list, err := j.snapshots(ctx)
	if err != nil {
		return err
	}
	id, err := matchSnapshot(list, j.Snapshot)
	if err != nil {
		return err
	}
	dropped := 0
	err = pipe(func(w io.Writer) error {
		return j.restic(ctx, w, nil, "dump", "--archive", "tar", id+":"+j.Folder, "/")
	}, func(r io.Reader) (err error) {
		dropped, err = withoutBrokenLinks(to, r)
		return err
	})
	if dropped > 0 {
		note("Left out %d links without a target: they were replaced during the backup", dropped)
	}
	return err
}

func matchSnapshot(list []ops.Snapshot, prefix string) (string, error) {
	id := ""
	for _, s := range list {
		if !strings.HasPrefix(s.ID, prefix) {
			continue
		}
		if id != "" {
			return "", fmt.Errorf("%s matches more than one snapshot", prefix)
		}
		id = s.ID
	}
	if id == "" {
		return "", fmt.Errorf("there is no snapshot %s here", prefix)
	}
	return id, nil
}
