package server

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path"
	"slices"
	"strings"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
)

func (a *Agent) BackupCheck(ctx context.Context, in ops.BackupCheckIn) (out ops.BackupCheckOut, err error) {
	job := resticJob{Action: "check", Repository: in.Repository, Password: in.Password, Env: in.Env, Cloud: in.Cloud, Part: in.Part, Parts: in.Parts}
	if in.Part > in.Parts {
		return out, proto.Errorf("invalid", "part: there are only %d", in.Parts)
	}
	if err := checkStorage(in.Repository, in.Env, in.Cloud); err != nil {
		return out, err
	}
	if err := hasLocalRepository(in.Repository); err != nil {
		return out, err
	}
	return out, askRestic(ctx, job, &out)
}

// BackupTrial takes the way of a restore as far as the pipe to the site: what restic can deliver there, it can deliver in an emergency.
func (a *Agent) BackupTrial(ctx context.Context, in ops.BackupTrialIn) (out ops.BackupTrialOut, err error) {
	job := resticJob{
		Action: "trial", Site: in.Site, Repository: in.Repository, Password: in.Password, Env: in.Env, Cloud: in.Cloud, Snapshot: in.Snapshot,
		Folder: sitePath(in.Site), Dumps: in.Dumps,
	}
	if err := job.check(); err != nil {
		return out, err
	}
	if err := hasLocalRepository(in.Repository); err != nil {
		return out, err
	}
	if err := job.begin(); err != nil { // restic leaves its lock behind if it is stopped
		return out, err
	}
	return out, job.ended(askRestic(ctx, job, &out))
}

func hasLocalRepository(repository string) error {
	if name, ok := localRepository(repository); ok && !exists(name) {
		return proto.Errorf("not_found", "there is no local repository with this name")
	}
	return nil
}

// checkRepository never creates a repository: an empty place where backups should be is a fault. It takes no lock, because restic would
// keep every restore out for hours. The panel removes no old snapshots meanwhile, but another server with the same repository can, and
// that looks like damage; so only what fails twice counts.
func (j resticJob) checkRepository(ctx context.Context) error {
	if err := j.restic(ctx, nil, nil, "cat", "config", "--no-lock"); err != nil {
		return err
	}
	log := func(line string) { note("%s", line) }
	check := func() error {
		return j.restic(ctx, nil, log, "check", "--no-lock", fmt.Sprintf("--read-data-subset=%d/%d", j.Part, j.Parts))
	}
	if err := check(); err == nil || ctx.Err() != nil {
		return err
	}
	note("The check found faults and runs once more")
	return check()
}

func (j resticJob) trial(ctx context.Context) error {
	var out ops.BackupTrialOut
	err := pipe(func(w io.Writer) error { return j.dump(ctx, w) }, func(r io.Reader) (err error) {
		out, err = tryArchive(&meter{Reader: r, report: func(n int64) { note("%d MB read", n>>20) }}, j.Dumps)
		return err
	})
	if err != nil {
		return err
	}
	out.Token = changedToken(j.Cloud)
	return json.NewEncoder(os.Stdout).Encode(out)
}

// tryArchive reads the tar stream of a restore to its end, also after a fault: restic must not find the pipe closed, or it leaves its
// lock behind. dumps must be in it, whole.
func tryArchive(from io.Reader, dumps []string) (out ops.BackupTrialOut, err error) {
	defer func() {
		if _, rest := io.Copy(io.Discard, from); err == nil {
			err = rest
		}
	}()
	var faults []error
	entries := 0
	missing := map[string]bool{}
	for _, d := range dumps {
		missing[d] = true
	}
	in := tar.NewReader(from)
	for {
		header, err := in.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return out, fmt.Errorf("read the backup: %w", err)
		}
		entries++
		if header.Typeflag != tar.TypeReg {
			continue
		}
		out.Files++
		out.Bytes += header.Size
		if name := strings.TrimPrefix(path.Clean("/"+header.Name), "/"); missing[name] {
			if err := tryDump(in); err != nil {
				faults = append(faults, fmt.Errorf("database dump %s: %w", name, err))
			}
			delete(missing, name)
		}
		if _, err := io.Copy(io.Discard, in); err != nil { //nolint:gosec // nothing is kept
			return out, fmt.Errorf("read %q: %w", header.Name, err)
		}
	}
	if len(missing) > 0 {
		faults = append(faults, fmt.Errorf("the backup lacks these database dumps: %s", strings.Join(slices.Sorted(maps.Keys(missing)), ", ")))
	}
	if entries == 0 { // a new site has only folders
		faults = append(faults, errors.New("the backup is empty"))
	}
	return out, errors.Join(faults...)
}

// dumpEnds are the last comments of mariadb-dump and pg_dump. Without one the dump was cut off, which SQL itself doesn't show.
var dumpEnds = [][]byte{[]byte("\n-- Dump completed"), []byte("\n-- PostgreSQL database dump complete")}

func tryDump(from io.Reader) error {
	unpacked, err := decompress(from)
	if err != nil {
		return err
	}
	var end lastBytes
	if _, err := io.Copy(&end, unpacked); err != nil { //nolint:gosec // only its end is kept
		return err
	}
	if !slices.ContainsFunc(dumpEnds, func(mark []byte) bool { return bytes.Contains(end.last, mark) }) {
		return errors.New("its end is missing")
	}
	return nil
}

// lastBytes keeps the last bytes of what is written to it.
type lastBytes struct{ last []byte }

const tailSize = 1 << 10

func (t *lastBytes) Write(p []byte) (int, error) {
	t.last = append(t.last, p[max(0, len(p)-tailSize):]...)
	t.last = append(t.last[:0], t.last[max(0, len(t.last)-tailSize):]...)
	return len(p), nil
}
