package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"time"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/ops"
)

// trialDatabase and its user exist only while a check loads a dump. The name is fixed, so that the next check finds what a crash left.
const trialDatabase = "bulwarkcp_backup_trial"

var errDiskFilled = errors.New("the disk was filling up")

// BackupLoad loads one database dump of a snapshot into a database of its own, and removes that again.
func (a *Agent) BackupLoad(ctx context.Context, in ops.BackupLoadIn) (out ops.BackupLoadOut, err error) {
	job := resticJob{
		Action: "dump", Site: in.Site, Repository: in.Repository, Password: in.Password, Env: in.Env, Cloud: in.Cloud, Snapshot: in.Snapshot,
		Folder: sitePath(in.Site), Dumps: []string{in.File},
	}
	if err := errors.Join(job.check(), hasLocalRepository(in.Repository)); err != nil {
		return out, err
	}
	unlock, err := a.locks.lock(ctx, "backup-load")
	if err != nil {
		return out, err
	}
	defer unlock()
	e := engine(in.Engine)
	size, err := databaseBytes(ctx, e, in.Name)
	if errors.Is(err, fs.ErrNotExist) {
		out.Skipped = in.Engine + " is not installed"
		return out, nil
	}
	if err != nil {
		return out, err
	}
	// First, because what a crash left may be what fills the disk.
	if err := a.dropTrial(ctx, in.Engine); err != nil {
		return out, err
	}
	free, err := space("/var/lib")
	if err != nil {
		return out, err
	}
	if need := size + size/2; free-diskReserve < need {
		out.Skipped = fmt.Sprintf("this needs about %d MB for a moment, and only %d MB are free", need>>20, max(free-diskReserve, 0)>>20)
		return out, nil
	}
	password := rand.Text()
	defer func() {
		clean, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
		defer cancel()
		err = errors.Join(err, a.dropTrial(clean, in.Engine))
	}()
	if _, err := a.DBCreate(ctx, ops.DBCreateIn{Engine: in.Engine, Name: trialDatabase, User: trialDatabase, Password: password}); err != nil {
		return out, err
	}
	loading, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	go stopWhenFull(loading, stop)
	err = pipe(func(w io.Writer) error { return runRestic(loading, job, w) }, func(r io.Reader) error {
		err := loadTrial(loading, in.Site, in.Engine, password, r)
		_, rest := io.Copy(io.Discard, r) // restic must not find the pipe closed, or it leaves its lock behind
		return errors.Join(err, rest)
	})
	if errors.Is(context.Cause(loading), errDiskFilled) {
		out.Skipped = errDiskFilled.Error()
		return out, nil
	}
	return out, err
}

// dropTrial leaves a database alone that somebody else gave this name: DBDrop refuses it.
func (a *Agent) dropTrial(ctx context.Context, engine string) error {
	_, err := a.DBDrop(ctx, ops.DBDropIn{Engine: engine, Name: trialDatabase, User: trialDatabase})
	return err
}

func stopWhenFull(ctx context.Context, stop context.CancelCauseFunc) {
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if free, err := space("/var/lib"); err == nil && free < diskReserve {
				stop(errDiskFilled)
				return
			}
		}
	}
}

// loadTrial takes the way of an import: a dump can contain client commands, so the client runs as the site's user in a sandbox.
func loadTrial(ctx context.Context, site, engine, password string, dump io.Reader) error {
	job, err := json.Marshal(ops.DBImportIn{Site: site, Engine: engine, Name: trialDatabase, User: trialDatabase, Password: password}) //nolint:gosec // goes to stdin of the helper
	if err != nil {
		return err
	}
	_, err = exec.Host(ctx, exec.Cmd{
		Bin: exec.Self, Args: []string{"db-import", "stdin"}, Stdin: io.MultiReader(bytes.NewReader(job), dump),
	}, importSandbox(site, engine)...)
	return err
}
