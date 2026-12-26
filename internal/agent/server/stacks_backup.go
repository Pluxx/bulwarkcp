package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
)

// Whoever needs both takes the lock of the repository first, then that of the stack. So a stack stays usable while its backup waits for
// that of another.

// StackBackup lets no process have both the files and the repository: tar reads as the stack's user in its user namespace, and the stream
// goes to restic, which is sealed off, see resticUnit.
func (a *Agent) StackBackup(ctx context.Context, in ops.StackBackupIn) (out ops.StackBackupOut, err error) {
	job := resticJob{
		Action: "save", Stack: in.Name, Repository: in.Repository, Password: in.Password, Env: in.Env, Cloud: in.Cloud,
		KeepDaily: in.KeepDaily, KeepWeekly: in.KeepWeekly, KeepMonthly: in.KeepMonthly, KeepAll: in.KeepAll, Host: in.Host,
	}
	if err := job.check(); err != nil {
		return out, err
	}
	s, err := readyStack(in.Name)
	if err != nil {
		return out, err
	}
	unlock, err := a.locks.lock(ctx, "backup:"+in.Repository)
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
	release, err := a.holdStack(ctx, s, in.Stop)
	if err != nil {
		return out, err
	}
	defer func() { _ = release() }() // for the ways out before the end
	step := "pack-live"
	if in.Stop {
		step = "pack"
	}
	watched, watch := watchStream(ctx, idleLimit, false)
	err = filePipe(func(w *os.File) error {
		packed := s.runData(watched, step, nil, w)
		go func() { _ = release() }() // now, because restic may still work for long; the result comes below
		return packed
	}, func(r *os.File) error {
		watch.Reader = r
		job.stdin = &meter{Reader: watch, report: func(n int64) { progress(ctx, "%d MB read", n>>20) }}
		return askRestic(watched, job, &out)
	})
	err = job.ended(watch.verdict(watched, err))
	out.Token = cmp.Or(out.Token, ready.Token)
	if restarted := release(); restarted != nil {
		if err == nil {
			err = fmt.Errorf("snapshot %.8s is saved", out.Snapshot)
		}
		return out, alsoFailed(err, restarted)
	}
	return out, err
}

// alsoFailed is for what people have to know in any case: of joined errors, the panel only shows the first with a code.
func alsoFailed(err, second error) error {
	if second == nil {
		return err
	}
	return proto.Errorf("failed", "%v; %v", err, second)
}

// holdStack keeps changes away from the stack and stops its containers. release takes both back, once.
func (a *Agent) holdStack(ctx context.Context, s stack, stop bool) (release func() error, err error) {
	unlock, err := a.locks.lock(ctx, "stack:"+s.name)
	if err != nil {
		return nil, err
	}
	var paused pausedStack
	if stop {
		if paused, err = s.pause(ctx, false); err != nil {
			unlock()
			return nil, err
		}
	}
	return sync.OnceValue(func() error {
		defer unlock()
		return paused.resume(ctx)
	}), nil
}

func (a *Agent) StackBackupList(ctx context.Context, in ops.StackBackupListIn) (out ops.StackBackupListOut, err error) {
	job := resticJob{Action: "list", Stack: in.Name, Repository: in.Repository, Password: in.Password, Env: in.Env, Cloud: in.Cloud}
	out.Snapshots = []ops.Snapshot{}
	if err := job.check(); err != nil {
		return out, err
	}
	if name, ok := localRepository(in.Repository); ok && !exists(name) {
		return out, nil
	}
	release, err := helperQueue.take(ctx, false, job.tag())
	if err != nil {
		return out, err
	}
	defer release()
	return out, askRestic(ctx, job, &out)
}

// StackRestore unpacks next to the live data while the containers still run, and stops them only for the swap. After an error the stack
// is as it was, and what ran runs again.
func (a *Agent) StackRestore(ctx context.Context, in ops.StackRestoreIn) (out ops.StackRestoreOut, err error) {
	out.Skipped = []string{}
	job := resticJob{Action: "list", Stack: in.Name, Repository: in.Repository, Password: in.Password, Env: in.Env, Cloud: in.Cloud}
	if err := job.check(); err != nil {
		return out, err
	}
	if name, ok := localRepository(in.Repository); ok && !exists(name) {
		return out, proto.Errorf("not_found", "there is no local repository with this name")
	}
	s, err := readyStack(in.Name)
	if err != nil {
		return out, err
	}
	unlockRepository, err := a.locks.lock(ctx, "backup:"+in.Repository)
	if err != nil {
		return out, err
	}
	defer unlockRepository()
	held, err := exec.Hold(ctx, exec.PackageUnit, logLines(ctx)) // an update of Docker or systemd would end the work halfway
	if err != nil {
		return out, err
	}
	defer held()
	unlock, err := a.locks.lock(ctx, "stack:"+in.Name)
	if err != nil {
		return out, err
	}
	defer unlock()

	snapshot, token, err := job.find(ctx, in.Snapshot)
	out.Token = token
	if err != nil {
		return out, err
	}
	job.Action, job.Snapshot = "load", snapshot.ID
	defer func() {
		if err != nil && ops.ErrorCode(err) != ops.FilesReplaced { // then the old files may be what is left there
			err = errors.Join(err, s.cleanRestore(context.WithoutCancel(ctx)))
		}
	}()
	missing, err := s.unpack(ctx, job, snapshot.Size)
	if err != nil {
		return out, err
	}
	if err := s.createVolumes(ctx, missing); err != nil {
		return out, err
	}
	paused, err := s.pause(ctx, true)
	if err != nil {
		return out, err
	}
	progress(ctx, swapStarts)
	if err := lastCall(ctx); err != nil {
		return out, alsoFailed(err, paused.resume(ctx))
	}
	out.Skipped, err = s.swap(ctx)
	if ops.ErrorCode(err) == ops.FilesReplaced { // containers must not start on a mix of old and new
		return out, alsoReplaced(err, paused.forget())
	}
	if err != nil {
		return out, alsoFailed(err, paused.resume(ctx))
	}
	if len(out.Skipped) > 0 {
		progress(ctx, "Not restored, because the stack has no such volumes: %s", clamped(strings.Join(out.Skipped, ", ")))
	}
	// The data is there, so nothing below is an error any more.
	if err := errors.Join(paused.forget(), s.cleanRestore(ctx)); err != nil {
		progress(ctx, "The restore left something behind: %v", err)
	}
	return out, nil
}

// swapStarts is the line that says that the restore can't be canceled from here on. The caller has to wait for the answer then: it is
// what says which data the stack has.
const swapStarts = "Replacing the files"

// callTime is much longer than a cancel takes from the caller, who hasn't read that line yet, to here.
const callTime = time.Second

func lastCall(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(callTime):
		return ctx.Err()
	}
}

// swapTimeout is long for a few renames.
const swapTimeout = 2 * time.Minute

// swap goes on when the operation is canceled, because its result has to be known. An error with the code FilesReplaced means that the
// stack may have some of the old files and some of the new ones.
func (s stack) swap(ctx context.Context) (skipped []string, err error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), swapTimeout)
	defer cancel()
	var answer swapAnswer
	if err := s.askData(ctx, "swap", nil, &answer); err != nil {
		answer = swapAnswer{Failed: err.Error(), Half: true}
	}
	if answer.Half {
		return []string{}, proto.Errorf(ops.FilesReplaced, "only some of the files were replaced: %s", clamped(answer.Failed))
	}
	if answer.Failed != "" {
		return []string{}, proto.Errorf("failed", "%s", clamped(answer.Failed))
	}
	return answer.Skipped, nil
}

func alsoReplaced(err, second error) error {
	if second == nil {
		return err
	}
	return proto.Errorf(ops.FilesReplaced, "%v; %v", err, second)
}

// find looks up a snapshot and goes on with the new token of the storage, if there is one.
func (j *resticJob) find(ctx context.Context, prefix string) (found ops.Snapshot, token string, err error) {
	var list ops.BackupListOut
	if err := askRestic(ctx, *j, &list); err != nil {
		return found, "", err
	}
	if list.Token != "" {
		account := j.Cloud[0]
		account.Token = list.Token
		j.Cloud = []ops.CloudAccount{account}
	}
	id, err := matchSnapshot(list.Snapshots, prefix)
	if err != nil {
		return found, list.Token, proto.Errorf("not_found", "%v", err)
	}
	i := slices.IndexFunc(list.Snapshots, func(s ops.Snapshot) bool { return s.ID == id })
	return list.Snapshots[i], list.Token, nil
}

// unpack returns the volumes of the snapshot that the stack doesn't have yet.
func (s stack) unpack(ctx context.Context, job resticJob, size int64) (missing []string, err error) {
	if err := s.cleanRestore(ctx); err != nil { // before the free space is measured
		return nil, err
	}
	free, err := space(s.home)
	if err != nil {
		return nil, err
	}
	room := max(free-diskReserve, 0)
	if size > room {
		return nil, proto.Errorf("failed", "the restore needs %d MB for a second copy of the data, and only %d MB have room", size>>20, room>>20)
	}
	bound, err := newRestoreBound(s.home, room)
	if err != nil {
		return nil, err
	}
	bound.floor = diskReserve // the live data stays until the end, so nothing gets free meanwhile
	watched, watch := watchStream(ctx, idleLimit, true)
	err = filePipe(func(w *os.File) error { return runRestic(watched, job, w) }, func(r *os.File) error {
		watch.Reader = r
		bound.Reader = watch
		stream := &meter{Reader: bound, report: func(n int64) { progress(ctx, "%d MB unpacked", n>>20) }}
		return s.askData(watched, "unpack", stream, &missing)
	})
	err = watch.verdict(watched, err)
	if bound.reached != nil {
		return nil, bound.reached
	}
	return missing, err
}

// cleanTimeout: many small files take their time.
const cleanTimeout = 5 * time.Minute

func (s stack) cleanRestore(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, cleanTimeout)
	defer cancel()
	if err := s.runData(ctx, "clean", nil, nil); err != nil {
		return fmt.Errorf("the files of a restore still take room; the next one deletes them: %w", err)
	}
	return nil
}

// createTimeout leaves time to download the images.
const createTimeout = 30 * time.Minute

// createVolumes lets Compose create what the project declares but never had, as after an apply without start.
func (s stack) createVolumes(ctx context.Context, missing []string) (err error) {
	if len(missing) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, createTimeout)
	defer cancel()
	text, err := s.composeOutput(ctx, "config", "--format", "json", "--no-env-resolution")
	if err != nil {
		return err
	}
	declared, err := declaredVolumes(text)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(missing, func(name string) bool { return slices.Contains(declared, name) }) {
		return nil
	}
	if !s.daemonRuns(ctx) {
		defer func() {
			undo, cancel := context.WithTimeout(context.WithoutCancel(ctx), undoTimeout)
			defer cancel()
			err = errors.Join(err, s.endProcesses(undo))
		}()
		if err := s.startDaemon(ctx); err != nil {
			return err
		}
	}
	progress(ctx, "Creating the volumes")
	_, err = s.compose(ctx, "create")
	return err
}

func declaredVolumes(config string) (names []string, err error) {
	var project struct {
		Volumes map[string]struct {
			Name     string
			External bool
		}
	}
	if err := json.Unmarshal([]byte(config), &project); err != nil {
		return nil, fmt.Errorf("read the volumes of the project: %w", err)
	}
	for _, v := range project.Volumes {
		if !v.External {
			names = append(names, v.Name)
		}
	}
	return names, nil
}
