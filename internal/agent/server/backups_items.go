package server

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/validate"
)

// keepTag marks a snapshot that removing old ones never takes, see forget.
const keepTag = "keep"

// browsePage is how many entries of a folder one answer holds.
const browsePage = 500

// snapshotID returns the full ID of a snapshot that belongs to the site, whatever prefix was given.
func (j resticJob) snapshotID(ctx context.Context) (string, error) {
	list, err := j.snapshots(ctx)
	if err != nil {
		return "", err
	}
	return matchSnapshot(list, j.Snapshot)
}

// snapshotPath is where a file of the site's app folder lies in a snapshot.
func (j resticJob) snapshotPath() string { return path.Join(sitePath(j.Site), "app", j.Path) }

// resticNode is a line of "restic ls --json".
type resticNode struct {
	Type    string    `json:"type"` // dir, file or symlink
	Name    string    `json:"name"`
	Path    string    `json:"path"`
	Size    int64     `json:"size"`
	Mode    uint32    `json:"mode"` // an fs.FileMode
	ModTime time.Time `json:"mtime"`
}

// lineWriter hands on whole lines. A line with one node of a snapshot is small.
type lineWriter struct {
	rest []byte
	line func([]byte) error
}

const maxLine = 64 << 10

func (w *lineWriter) Write(p []byte) (int, error) {
	n := len(p)
	for {
		i := bytes.IndexByte(p, '\n')
		if i < 0 {
			break
		}
		if err := w.line(append(w.rest, p[:i]...)); err != nil {
			return 0, err
		}
		w.rest, p = w.rest[:0], p[i+1:]
	}
	if w.rest = append(w.rest, p...); len(w.rest) > maxLine {
		return 0, errors.New("the list of the snapshot has a line that is too long")
	}
	return n, nil
}

// list reports the folder itself and each entry directly in it.
func (j resticJob) list(ctx context.Context, id, folder string, visit func(node resticNode, self bool)) error {
	out := &lineWriter{line: func(line []byte) error {
		var node resticNode
		isNode := json.Unmarshal(line, &node) == nil && node.Path != "" // the first line describes the snapshot
		switch {
		case isNode && node.Path == folder:
			visit(node, true)
		case isNode && path.Dir(node.Path) == folder:
			visit(node, false)
		}
		return nil
	}}
	return j.restic(ctx, out, nil, "ls", "--json", "--no-lock", id, folder)
}

// browse returns a part of one folder of the site's files in a snapshot.
func (j resticJob) browse(ctx context.Context) (out ops.BackupBrowseOut, err error) {
	id, err := j.snapshotID(ctx)
	if err != nil {
		return out, err
	}
	out.Entries = []ops.SnapshotEntry{}
	isFolder, index := false, 0
	err = j.list(ctx, id, j.snapshotPath(), func(node resticNode, self bool) {
		if self {
			isFolder = node.Type == "dir"
			return
		}
		if index >= j.Offset {
			if len(out.Entries) == browsePage {
				out.Next = j.Offset + browsePage
			} else {
				out.Entries = append(out.Entries, ops.SnapshotEntry{
					Name: node.Name, Dir: node.Type == "dir", Link: node.Type == "symlink", Size: node.Size, Modified: node.ModTime.Unix(),
				})
			}
		}
		index++
	})
	if err == nil && !isFolder {
		err = errors.New("this folder is not in the backup")
	}
	out.Token = changedToken(j.Cloud)
	return out, err
}

// node finds one file or folder of the site in a snapshot.
func (j resticJob) node(ctx context.Context, id string) (found resticNode, err error) {
	full := j.snapshotPath()
	err = j.list(ctx, id, path.Dir(full), func(node resticNode, self bool) {
		if !self && node.Path == full {
			found = node
		}
	})
	if err == nil && found.Path == "" {
		err = fmt.Errorf("%s is not in the backup", j.Path)
	}
	return found, err
}

// dumpEntry writes one file or folder as a tar whose names start at the site's folder, like those of a whole snapshot: the copy
// then looks the same.
func (j resticJob) dumpEntry(ctx context.Context, to io.Writer) error {
	if err := validate.FilePath(j.Path); err != nil || j.Path == "." {
		return proto.Errorf("invalid", "not a file or folder of the site")
	}
	id, err := j.snapshotID(ctx)
	if err != nil {
		return err
	}
	node, err := j.node(ctx, id)
	if err != nil {
		return err
	}
	name := path.Join("app", j.Path)
	switch node.Type {
	case "file":
		return j.dumpFile(ctx, to, id, name, node)
	case "dir":
		return j.dumpFolder(ctx, to, id, name, node)
	}
	return fmt.Errorf("%s is a link or special file, which cannot be restored on its own", j.Path)
}

// dumpDatabase writes one database dump of the site as it is.
func (j resticJob) dumpDatabase(ctx context.Context, to io.Writer) error {
	if err := validate.FilePath(j.Dumps[0]); err != nil {
		return err
	}
	id, err := j.snapshotID(ctx)
	if err != nil {
		return err
	}
	return j.restic(ctx, to, nil, "dump", id, path.Join(j.Folder, j.Dumps[0]))
}

// dumpFile: restic writes the content of a single file as it is, so the tar around it is made here.
func (j resticJob) dumpFile(ctx context.Context, to io.Writer, id, name string, node resticNode) error {
	out := tar.NewWriter(to)
	err := out.WriteHeader(&tar.Header{
		Typeflag: tar.TypeReg, Name: name, Size: node.Size, Mode: int64(fs.FileMode(node.Mode).Perm()), ModTime: node.ModTime, Format: tar.FormatPAX,
	})
	if err == nil {
		err = j.restic(ctx, out, nil, "dump", id, j.snapshotPath())
	}
	return errors.Join(err, out.Close())
}

func (j resticJob) dumpFolder(ctx context.Context, to io.Writer, id, name string, node resticNode) error {
	dropped := 0
	err := pipe(func(w io.Writer) error {
		return j.restic(ctx, w, nil, "dump", "--archive", "tar", id+":"+j.snapshotPath(), "/")
	}, func(r io.Reader) error {
		return pipe(func(w io.Writer) (err error) {
			dropped, err = withoutBrokenLinks(w, r)
			return err
		}, func(cleaned io.Reader) error { return below(to, cleaned, name, node) })
	})
	if dropped > 0 {
		note("Left out %d links without a target: they were replaced during the backup", dropped)
	}
	return err
}

// below copies a tar and puts every entry into the folder name, which comes first, so that an empty folder is restored, too.
func below(to io.Writer, from io.Reader, name string, folder resticNode) error {
	in, out := tar.NewReader(from), tar.NewWriter(to)
	mode := int64(fs.FileMode(folder.Mode).Perm() | 0o700)
	if err := out.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: name + "/", Mode: mode, ModTime: folder.ModTime, Format: tar.FormatPAX}); err != nil {
		return err
	}
	for {
		header, err := in.Next()
		if errors.Is(err, io.EOF) {
			if _, err := io.Copy(io.Discard, from); err != nil {
				return err
			}
			return out.Close()
		}
		if err != nil {
			return err
		}
		entry := strings.TrimPrefix(path.Clean("/"+header.Name), "/") // "..": never out of the folder
		header.Name = path.Join(name, entry)
		if header.Typeflag == tar.TypeDir {
			header.Name += "/"
		}
		if header.Typeflag == tar.TypeLink { // names another entry, not a path on the disk
			header.Linkname = path.Join(name, strings.TrimPrefix(path.Clean("/"+header.Linkname), "/"))
		}
		header.Format = tar.FormatPAX
		if err := out.WriteHeader(header); err != nil {
			return fmt.Errorf("pass on %q: %w", header.Name, err)
		}
		if _, err := io.Copy(out, in); err != nil { //nolint:gosec // restoreBound limits what is unpacked
			return fmt.Errorf("pass on %q: %w", header.Name, err)
		}
	}
}

// keep adds or removes the tag and returns the ID the snapshot has afterwards: restic saves a tagged snapshot anew.
func (j resticJob) keep(ctx context.Context) (string, error) {
	before, err := j.found(ctx)
	if err != nil {
		return "", err
	}
	old, err := matchOne(before, j.Snapshot)
	if err != nil {
		return "", err
	}
	if slices.Contains(old.Tags, keepTag) == j.Keep {
		return old.ID, nil
	}
	change := "--add"
	if !j.Keep {
		change = "--remove"
	}
	if err := j.restic(ctx, nil, nil, "tag", change, keepTag, old.ID); err != nil {
		return "", err
	}
	id, err := j.newID(ctx, before, old)
	if err != nil {
		return "", err
	}
	if size := knownSize(old.ID); size > 0 {
		j.rememberSize(backupLog{Snapshot: id, Bytes: size}) // only a figure to show
		_ = os.Remove(sizeFile(old.ID))
	}
	return id, nil
}

// newID goes on after a cancellation and tries again: without the new ID the panel loses what it knows about the snapshot.
func (j resticJob) newID(ctx context.Context, before []resticSnapshot, old resticSnapshot) (id string, err error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Minute)
	defer cancel()
	for try := range 3 {
		if try > 0 {
			time.Sleep(time.Duration(try) * 5 * time.Second)
		}
		after, listErr := j.found(ctx)
		if listErr == nil {
			return renamedSnapshot(before, after, old)
		}
		err = listErr
	}
	return "", err
}

func matchOne(list []resticSnapshot, prefix string) (resticSnapshot, error) {
	var found []resticSnapshot
	for _, s := range list {
		if strings.HasPrefix(s.ID, prefix) {
			found = append(found, s)
		}
	}
	if len(found) != 1 {
		return resticSnapshot{}, fmt.Errorf("there is no single snapshot %s here", prefix)
	}
	return found[0], nil
}

// renamedSnapshot finds the one that is new and was made at the same moment.
func renamedSnapshot(before, after []resticSnapshot, old resticSnapshot) (string, error) {
	i := slices.IndexFunc(after, func(s resticSnapshot) bool {
		return s.Time.Equal(old.Time) && !slices.ContainsFunc(before, func(b resticSnapshot) bool { return b.ID == s.ID })
	})
	if i < 0 {
		return "", errors.New("the snapshot was changed, but it is not found again; reload the list")
	}
	return after[i].ID, nil
}
