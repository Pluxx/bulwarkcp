package siteops

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
)

// The trash of a site is a folder next to its app folder, so no web server serves it and no backup, copy or deploy takes it along.
// An entry is a folder <unix time>-<depth>-<random>, and below it the deleted entry at the path it had: no file of notes is needed.
const (
	TrashName  = "trash"
	maxTrashed = 500
)

// TrashDir is the trash of a site. The agent creates it, and its parent belongs to root, so the site cannot replace it.
func TrashDir(place string) string { return path.Dir(AppDir(place)) + "/" + TrashName }

// openTrash opens the trash next to the app folder. A missing one is no error: ok is false.
func openTrash(app *os.Root) (trash *os.Root, ok bool, err error) {
	trash, err = os.OpenRoot(path.Join(path.Dir(app.Name()), TrashName))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	return trash, err == nil, err
}

// RemoveMany moves entries of one folder into the trash, or deletes them for good.
func RemoveMany(ctx context.Context, root *os.Root, in ops.FileRemoveManyIn) (out ops.FileRemoveManyOut, err error) {
	folder, err := resolve(root, in.Folder)
	if err != nil {
		return out, err
	}
	if in.Permanent {
		out.Results, err = eachName(ctx, in.Names, func(name string) error {
			return deleteEntry(root, path.Join(folder, name))
		})
		return out, err
	}
	trash, ok, err := openTrash(root)
	if err != nil {
		return out, err
	}
	if !ok {
		return out, errors.New("the trash of the site is missing")
	}
	defer trash.Close()
	out.Results, err = eachName(ctx, in.Names, func(name string) error {
		return throwAway(root, trash, path.Join(folder, name), time.Now())
	})
	return out, err
}

func deleteEntry(root *os.Root, name string) error {
	if _, err := root.Lstat(name); err != nil {
		return err
	}
	return removeAll(root, name)
}

// removeAll also deletes folders that the site has closed to itself.
func removeAll(root *os.Root, name string) error {
	err := root.RemoveAll(name)
	if !errors.Is(err, fs.ErrPermission) {
		return err
	}
	_ = fs.WalkDir(root.FS(), name, func(dir string, e fs.DirEntry, _ error) error {
		if e != nil && e.IsDir() { // a link is no folder here
			_ = root.Chmod(dir, 0o700)
		}
		return nil
	})
	return root.RemoveAll(name)
}

// throwAway moves one entry by renaming it, so nothing is copied and no space is needed.
func throwAway(app, trash *os.Root, name string, now time.Time) error {
	if _, err := app.Lstat(name); err != nil {
		return err
	}
	depth := strings.Count(name, "/") + 1
	if depth > maxDepth {
		return proto.Errorf("invalid", "%s is nested too deeply for the trash; delete it for good", name)
	}
	id := fmt.Sprintf("%010d-%d-%s", now.Unix(), depth, rand.Text()[:12])
	inTrash := path.Join(id, name)
	if err := trash.MkdirAll(path.Dir(inTrash), 0o700); err != nil {
		return err
	}
	if err := renameBetween(app, name, trash, inTrash); err != nil {
		return errors.Join(err, trash.RemoveAll(id))
	}
	return nil
}

// trashEntry is one entry of the trash, found by following the folders of its path.
type trashEntry struct {
	id, original string
	deleted      int64
}

// parseTrashID returns when an entry was deleted and how many parts its path has.
func parseTrashID(id string) (deleted int64, depth int, ok bool) {
	parts := strings.Split(id, "-")
	if len(parts) != 3 {
		return 0, 0, false
	}
	deleted, errTime := strconv.ParseInt(parts[0], 10, 64)
	depth, errDepth := strconv.Atoi(parts[1])
	return deleted, depth, errTime == nil && errDepth == nil && depth > 0
}

func readEntry(trash *os.Root, id string) (entry trashEntry, err error) {
	deleted, depth, ok := parseTrashID(id)
	if !ok || depth > maxDepth {
		return entry, proto.Errorf("not_found", "not an entry of the trash")
	}
	current := id
	for range depth {
		st, err := trash.Lstat(current)
		if err != nil || !st.IsDir() {
			return entry, cmp.Or(err, fs.ErrNotExist)
		}
		d, err := openDir(trash, current)
		if err != nil {
			return entry, err
		}
		names, _ := d.Readdirnames(2)
		d.Close()
		if len(names) != 1 {
			return entry, fs.ErrNotExist
		}
		current = path.Join(current, names[0])
	}
	return trashEntry{id: id, original: strings.TrimPrefix(current, id+"/"), deleted: deleted}, nil
}

// trashIDs returns the entries of the trash, newest first.
func trashIDs(trash *os.Root) ([]string, error) {
	d, err := openDir(trash, ".")
	if err != nil {
		return nil, err
	}
	defer d.Close()
	names, err := d.Readdirnames(maxDirNames)
	if err != nil && len(names) == 0 {
		if errors.Is(err, io.EOF) {
			return nil, nil
		}
		return nil, err
	}
	slices.SortFunc(names, func(a, b string) int { return strings.Compare(b, a) })
	return names, nil
}

func TrashList(_ context.Context, root *os.Root, _ ops.FileTrashListIn) (out ops.FileTrashListOut, err error) {
	out.Entries = []ops.TrashEntry{}
	trash, ok, err := openTrash(root)
	if err != nil || !ok {
		return out, err
	}
	defer trash.Close()
	ids, err := trashIDs(trash)
	if err != nil {
		return out, err
	}
	size := 0
	for _, id := range ids {
		entry, err := readEntry(trash, id)
		if err != nil {
			continue // half made or half removed
		}
		st, err := trash.Lstat(path.Join(id, entry.original))
		if err != nil {
			continue
		}
		item := ops.TrashEntry{ID: id, Path: entry.original, Dir: st.IsDir(), Link: st.Mode()&fs.ModeSymlink != 0, Deleted: entry.deleted}
		if st.Mode().IsRegular() {
			item.Size = st.Size()
		}
		if size += len(item.Path) + 128; size > maxReply || len(out.Entries) == maxTrashed {
			out.Truncated = true
			break
		}
		out.Entries = append(out.Entries, item)
	}
	return out, nil
}

// TrashRestore puts entries back where they were. Links of the site on the way are followed only inside its app folder.
func TrashRestore(ctx context.Context, root *os.Root, in ops.FileTrashRestoreIn) (out ops.FileTrashRestoreOut, err error) {
	trash, ok, err := openTrash(root)
	if err != nil {
		return out, err
	}
	if !ok {
		return out, proto.Errorf("not_found", "the trash is empty")
	}
	defer trash.Close()
	out.Results, err = eachName(ctx, in.Ids, func(id string) error {
		entry, err := readEntry(trash, id)
		if err != nil {
			return errors.New("this entry is not in the trash any more")
		}
		return putBack(root, trash, entry)
	})
	return out, err
}

func putBack(app, trash *os.Root, entry trashEntry) error {
	parent, err := resolve(app, path.Dir(entry.original))
	if err != nil {
		return err
	}
	if err := app.MkdirAll(parent, dirMode); err != nil {
		return err
	}
	target := path.Join(parent, path.Base(entry.original))
	if err := renameBetween(trash, path.Join(entry.id, entry.original), app, target); err != nil {
		return err
	}
	return trash.RemoveAll(entry.id) // only empty folders are left
}

// TrashDrop deletes entries of the trash for good: the named ones, those deleted before a time, or all.
func TrashDrop(ctx context.Context, root *os.Root, in ops.FileTrashDropIn) (out ops.FileTrashDropOut, err error) {
	trash, ok, err := openTrash(root)
	if err != nil || !ok {
		return out, err
	}
	defer trash.Close()
	ids := in.Ids
	if in.All || in.Before > 0 {
		if ids, err = trashIDs(trash); err != nil {
			return out, err
		}
	}
	var failures []error
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		deleted, _, valid := parseTrashID(id)
		if !in.All && in.Before > 0 && (!valid || deleted >= in.Before) {
			continue
		}
		if _, err := trash.Lstat(id); err != nil {
			continue
		}
		if err := removeAll(trash, id); err != nil {
			failures = append(failures, err)
			continue
		}
		out.Removed++
	}
	return out, errors.Join(failures...)
}
