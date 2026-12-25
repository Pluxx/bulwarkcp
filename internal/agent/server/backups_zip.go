package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/sitezip"
	"bulwarkcp/internal/agent/validate"
)

// A ZIP is packed once into zipOutbox and copied from there to each target. Two units share the work: the one that reads the site
// has no network, and the one with the network can't see the site.
const (
	zipOutbox = localBackups + "/.outbox"
	// zipKept has a folder for each target on this server. It is outside of the repositories: restic has a whole one in reach while it
	// reads a site.
	zipKept = localBackups + "/.zip"
	// zipFolderName keeps the files apart from the repository of restic at a target far away.
	zipFolderName = "zip"
	// diskReserve stays free, because databases stop when the disk is full.
	diskReserve = 1 << 30
)

func waitingZips(site string) string { return zipOutbox + "/" + site }

func checkZip(site string, names ...string) error {
	for _, name := range names {
		if !strings.HasPrefix(name, site+"-") {
			return proto.Errorf("invalid", "%s is not a file of this site", name)
		}
	}
	return checkSite(site)
}

func (a *Agent) lockZips(ctx context.Context, site string) (func(), error) {
	return a.locks.lock(ctx, "zip:"+site)
}

// localZips returns the folder of a site at a target on this server.
func localZips(repository, site string) (string, bool) {
	folder, ok := localRepository(repository)
	return filepath.Join(zipKept, filepath.Base(folder), site), ok
}

type zipJob struct {
	Action   string // pack or unpack
	Site     string
	File     string
	Password string
	SHA256   string
	Size     int64
	Folder   string
	MaxBytes int64
}

func (a *Agent) BackupZip(ctx context.Context, in ops.BackupZipIn) (out ops.BackupZipOut, err error) {
	if err := checkZip(in.Site); err != nil {
		return out, err
	}
	unlock, err := a.lockZips(ctx, in.Site)
	if err != nil {
		return out, err
	}
	defer unlock()
	folder := waitingZips(in.Site)
	if err := errors.Join(os.RemoveAll(folder), os.MkdirAll(folder, 0o700)); err != nil {
		return out, err
	}
	made, err := nextSecond(ctx)
	if err != nil {
		return out, err
	}
	out.Name = in.Site + "-" + made.UTC().Format("20060102T150405Z") + ".zip"
	site := sitePath(in.Site)
	unit := sealedUnit{
		helper: "zip", job: zipJob{Action: "pack", Site: in.Site, File: filepath.Join(folder, out.Name), Password: in.Password},
		site: []string{site + "/app", site + "/backups"}, writable: []string{folder}, offline: true, secrets: []string{in.Password},
	}
	name := out.Name
	if err := unit.ask(ctx, &out); err != nil {
		return out, errors.Join(err, os.RemoveAll(folder))
	}
	out.Name = name
	return out, nil
}

// nextSecond waits for one to begin. The files are named by the second, and a target refuses a name it has: so two backups in a row, under
// the lock of the site, get different ones.
func nextSecond(ctx context.Context) (time.Time, error) {
	next := time.Now().Truncate(time.Second).Add(time.Second)
	select {
	case <-ctx.Done():
		return next, ctx.Err()
	case <-time.After(time.Until(next)):
		return next, nil
	}
}

func (a *Agent) BackupZipDrop(ctx context.Context, in ops.BackupZipDropIn) (out ops.BackupZipDropOut, err error) {
	unlock, err := a.lockZips(ctx, in.Site)
	if err != nil {
		return out, err
	}
	defer unlock()
	return out, os.RemoveAll(waitingZips(in.Site))
}

func (a *Agent) BackupZipStore(ctx context.Context, in ops.BackupZipStoreIn) (out ops.BackupZipStoreOut, err error) {
	if err := errors.Join(checkStorage(in.Repository, in.Env, in.Cloud), checkZip(in.Site, in.Name)); err != nil {
		return out, err
	}
	unlock, err := a.lockZips(ctx, in.Site)
	if err != nil {
		return out, err
	}
	defer unlock()
	file := filepath.Join(waitingZips(in.Site), in.Name)
	if !exists(file) {
		return out, proto.Errorf("not_found", "the ZIP is gone; start the backup again")
	}
	if folder, ok := localZips(in.Repository, in.Site); ok {
		return out, keepZip(file, folder)
	}
	job := rcloneJob{Action: "put", storage: storage{in.Repository, in.Env, in.Cloud}, File: file, Names: []string{in.Name}}
	done, err := runRclone(ctx, in.Site, job, sealedUnit{readable: []string{file}})
	out.Token = done.Token
	return out, err
}

// keepZip takes no extra space if the target is on the same disk.
func keepZip(file, folder string) error {
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return err
	}
	target := filepath.Join(folder, filepath.Base(file))
	err := os.Link(file, target)
	if errors.Is(err, unix.EXDEV) {
		err = copyZip(file, target)
	}
	if err != nil {
		return fmt.Errorf("store the ZIP: %w", err)
	}
	return nil
}

func copyZip(file, target string) (err error) {
	if exists(target) { // as with a link: a kept ZIP is never replaced
		return fs.ErrExist
	}
	in, err := os.Open(file)
	if err != nil {
		return err
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil {
		return err
	}
	if err := hasRoom(filepath.Dir(target), st.Size()); err != nil {
		return err
	}
	part := target + ".part"
	if err := os.Remove(part); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	out, err := os.OpenFile(part, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if err = errors.Join(err, out.Sync(), out.Close()); err == nil {
		err = os.Rename(part, target) //nolint:forbidigo // only root can change this folder
	}
	if err != nil {
		return errors.Join(err, os.Remove(part))
	}
	return nil
}

func hasRoom(folder string, size int64) error {
	free, err := space(folder)
	if err != nil {
		return err
	}
	if free-diskReserve < size {
		return proto.Errorf("failed", "the ZIP needs %d MB on this server for a moment, and only %d MB are free", size>>20, max(free-diskReserve, 0)>>20)
	}
	return nil
}

func space(folder string) (free int64, err error) {
	var st unix.Statfs_t
	if err := unix.Statfs(folder, &st); err != nil {
		return 0, fmt.Errorf("measure the free space: %w", err)
	}
	return int64(st.Bavail) * st.Bsize, nil
}

func (a *Agent) BackupZipList(ctx context.Context, in ops.BackupZipListIn) (out ops.BackupZipListOut, err error) {
	out.Files = []ops.StoredFile{}
	if err := errors.Join(checkStorage(in.Repository, in.Env, in.Cloud), checkZip(in.Site)); err != nil {
		return out, err
	}
	if folder, ok := localZips(in.Repository, in.Site); ok {
		out.Files, err = keptZips(folder, in.Site)
		return out, err
	}
	release, err := helperQueue.take(ctx, false, in.Site) // as for BackupList
	if err != nil {
		return out, err
	}
	defer release()
	return runRclone(ctx, in.Site, rcloneJob{Action: "list", storage: storage{in.Repository, in.Env, in.Cloud}}, sealedUnit{})
}

func keptZips(folder, site string) ([]ops.StoredFile, error) {
	files := []ops.StoredFile{}
	entries, err := os.ReadDir(folder)
	if errors.Is(err, fs.ErrNotExist) {
		return files, nil
	}
	if err != nil {
		return files, err
	}
	for _, e := range entries {
		if validate.ZipName(e.Name()) != nil || !strings.HasPrefix(e.Name(), site+"-") || !e.Type().IsRegular() {
			continue
		}
		st, err := e.Info()
		if errors.Is(err, fs.ErrNotExist) { // deleted meanwhile
			continue
		}
		if err != nil {
			return files, err
		}
		files = append(files, ops.StoredFile{Name: e.Name(), Size: st.Size()})
	}
	return files, nil
}

func (a *Agent) BackupZipDelete(ctx context.Context, in ops.BackupZipDeleteIn) (out ops.BackupZipDeleteOut, err error) {
	if err := errors.Join(checkStorage(in.Repository, in.Env, in.Cloud), checkZip(in.Site, in.Names...)); err != nil {
		return out, err
	}
	folder, ok := localZips(in.Repository, in.Site)
	if !ok {
		done, err := runRclone(ctx, in.Site, rcloneJob{Action: "delete", storage: storage{in.Repository, in.Env, in.Cloud}, Names: in.Names}, sealedUnit{})
		out.Token = done.Token
		return out, err
	}
	for _, name := range in.Names {
		if err := os.Remove(filepath.Join(folder, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return out, fmt.Errorf("delete an old ZIP: %w", err)
		}
	}
	return out, nil
}

func (a *Agent) BackupZipRead(_ context.Context, in ops.BackupZipReadIn) (out ops.BackupZipReadOut, err error) {
	if err := checkZip(in.Site, in.Name); err != nil {
		return out, err
	}
	folder, ok := localZips(in.Repository, in.Site)
	if !ok {
		return out, proto.Errorf("failed", "only files on this server can be downloaded from the panel")
	}
	f, err := os.Open(filepath.Join(folder, in.Name))
	if errors.Is(err, fs.ErrNotExist) {
		return out, proto.Errorf("not_found", "this ZIP is no longer there")
	}
	if err != nil {
		return out, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return out, err
	}
	out.Data, out.Size = make([]byte, in.Length), st.Size()
	n, err := f.ReadAt(out.Data, in.Offset)
	out.Data = out.Data[:n]
	if errors.Is(err, io.EOF) {
		err = nil
	}
	return out, err
}

// BackupZipRestore works like BackupRestore: a sealed unit reads the ZIP, and tar unpacks as the site user. The file of another server is
// fetched first and stays until BackupZipDrop, because a restore with databases needs it twice.
func (a *Agent) BackupZipRestore(ctx context.Context, in ops.BackupZipRestoreIn) (out ops.BackupZipRestoreOut, err error) {
	if err := errors.Join(checkStorage(in.Repository, in.Env, in.Cloud), checkZip(in.Site, in.Name)); err != nil {
		return out, err
	}
	unlock, err := a.lockZips(ctx, in.Site)
	if err != nil {
		return out, err
	}
	defer unlock()
	file, err := fetchZip(ctx, in)
	if err != nil {
		return out, err
	}
	limit, err := roomForRestore(ctx, in.Site, in.InPlace, in.MaxBytes)
	if err != nil {
		return out, err
	}
	job := zipJob{Action: "unpack", Site: in.Site, File: file, Password: in.Password, SHA256: in.Sha256, Size: in.Size, MaxBytes: limit}
	if in.InPlace {
		job.Folder = "app"
	}
	unit := sealedUnit{helper: "zip", job: job, readable: []string{file}, offline: true, secrets: []string{in.Password}}
	return out, a.unpackSite(ctx, in.Site, in.Sha256, in.InPlace, limit, func(w io.Writer) error { return unit.run(ctx, w) })
}

func fetchZip(ctx context.Context, in ops.BackupZipRestoreIn) (string, error) {
	if folder, ok := localZips(in.Repository, in.Site); ok {
		file := filepath.Join(folder, in.Name)
		if !exists(file) {
			return "", proto.Errorf("not_found", "this ZIP is no longer there")
		}
		return file, nil
	}
	folder := waitingZips(in.Site)
	file := filepath.Join(folder, in.Name)
	if exists(file) {
		return file, nil // fetched a moment ago; its checksum is compared again
	}
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return "", err
	}
	if err := hasRoom(folder, in.Size); err != nil {
		return "", err
	}
	progress(ctx, "Fetching %s, %d MB", in.Name, in.Size>>20)
	job := rcloneJob{Action: "get", storage: storage{in.Repository, in.Env, in.Cloud}, File: file, Names: []string{in.Name}}
	// The size is the one of the backup, whatever the storage sends. rclone needs some for its configuration.
	unit := sealedUnit{writable: []string{folder}, maxFile: max(in.Size, 1<<20)}
	if _, err := runRclone(ctx, in.Site, job, unit); err != nil {
		return "", errors.Join(err, os.RemoveAll(folder))
	}
	return file, nil
}

func runRclone(ctx context.Context, site string, job rcloneJob, unit sealedUnit) (out ops.BackupZipListOut, err error) {
	if _, _, err := job.settings(); err != nil {
		return out, proto.Errorf("failed", "%v", err) // not "invalid": that text reaches people who must not learn where backups go
	}
	job.Site, job.Folder = site, zipFolderName+"/"+site
	unit.helper, unit.job, unit.rclone, unit.secrets = "rclone", job, true, storageSecrets(job.Env, job.Cloud)
	return out, unit.ask(ctx, &out)
}

func init() { Helpers["zip"] = zipHelper }

func zipHelper([]string) error {
	if err := checkSealed(); err != nil {
		return err
	}
	var j zipJob
	if err := json.NewDecoder(os.Stdin).Decode(&j); err != nil {
		return err
	}
	ctx, stop := helperContext()
	defer stop()
	switch j.Action {
	case "pack":
		return j.pack(ctx)
	case "unpack":
		return j.unpack(ctx)
	}
	return errors.New("unknown action")
}

func (j zipJob) pack(ctx context.Context) error {
	app, err := os.OpenRoot(sitePath(j.Site) + "/app")
	if err != nil {
		return err
	}
	defer app.Close()
	dumps, err := os.OpenRoot(sitePath(j.Site) + "/backups")
	if err != nil {
		return err
	}
	defer dumps.Close()
	f, err := os.OpenFile(j.File, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	sum := sha256.New()
	w := &roomyWriter{file: f, folder: filepath.Dir(j.File)}
	packer := sitezip.Packer{Password: j.Password, Exclude: cacheFolders, Note: note}
	files, err := packer.Pack(ctx, io.MultiWriter(w, sum), sitezip.Folder{Name: "app", Root: app}, sitezip.Folder{Name: "backups", Root: dumps})
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	note("%d files packed, %d MB", files, w.written>>20)
	return json.NewEncoder(os.Stdout).Encode(ops.BackupZipOut{Size: w.written, Sha256: hex.EncodeToString(sum.Sum(nil))})
}

// roomyWriter stops before the disk is full. Nobody knows the size of the ZIP in advance.
type roomyWriter struct {
	file    *os.File
	folder  string
	written int64
	next    int64
}

func (w *roomyWriter) Write(p []byte) (int, error) {
	if w.written >= w.next {
		free, err := space(w.folder)
		if err != nil {
			return 0, err
		}
		if free < diskReserve {
			return 0, errors.New("the disk is almost full, so the ZIP was not finished; free some space or use snapshots, which need less")
		}
		if w.written > 0 {
			note("%d MB packed", w.written>>20)
		}
		w.next = w.written + 128<<20
	}
	n, err := w.file.Write(p)
	w.written += int64(n)
	return n, err
}

// unpack compares the whole file with the checksum of the backup first, so a changed or damaged one replaces nothing.
func (j zipJob) unpack(ctx context.Context) error {
	f, err := os.Open(j.File)
	if err != nil {
		return err
	}
	defer f.Close()
	sum := sha256.New()
	n, err := io.Copy(sum, io.LimitReader(f, j.Size+1))
	if err != nil {
		return err
	}
	if n != j.Size || hex.EncodeToString(sum.Sum(nil)) != j.SHA256 {
		return errors.New("this ZIP is not the file that was saved: it is damaged, or somebody changed it. Nothing was unpacked")
	}
	return sitezip.Unpacker{Password: j.Password, Folder: j.Folder, MaxBytes: j.MaxBytes}.Tar(ctx, os.Stdout, f, n)
}
