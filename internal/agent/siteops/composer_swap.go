package siteops

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"slices"
	"syscall"

	"golang.org/x/sys/unix"

	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/validate"
)

// What the folder of an update keeps next to the packages.
const (
	keptNote   = "state.json"
	keptLock   = "composer.lock"
	keptVendor = "vendor"
	newLock    = "new.lock" // only to notice changes that somebody made since
)

// keptPackages tells after a crash which of the two folders is in use, by their inode numbers.
type keptPackages struct {
	Vendor string `json:"vendor"`
	Old    uint64 `json:"old"`
	New    uint64 `json:"new"`
}

func (p *composerProject) kept(id string) string { return path.Join(p.dir, composerFolder, id) }

func folderNumber(root *os.Root, name string) (uint64, error) {
	st, err := root.Lstat(name)
	if err != nil {
		return 0, err
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !ok || !st.IsDir() {
		return 0, proto.Errorf("conflict", "%s is not a folder", printable(name))
	}
	return sys.Ino, nil
}

// swap puts the new packages in place with one step each. What the way back needs is on the disk before the first one.
func (p *composerProject) swap(work *composerProject, id string) error {
	if err := validate.ReleaseID(id); err != nil {
		return err
	}
	kept, live, fresh := p.kept(id), path.Join(p.dir, p.vendor), path.Join(work.dir, work.vendor)
	note := keptPackages{Vendor: p.vendor}
	var err error
	if note.Old, err = folderNumber(p.root, live); err != nil {
		return err
	}
	if note.New, err = folderNumber(p.root, fresh); err != nil {
		return err
	}
	raw, err := json.Marshal(note)
	if err != nil {
		return err
	}
	oldLock, err := p.readFile("composer.lock")
	if err != nil {
		return err
	}
	freshLock, err := work.readFile("composer.lock")
	if err != nil {
		return err
	}
	if err := p.root.Mkdir(kept, dirMode); err != nil {
		return err
	}
	for name, data := range map[string][]byte{keptLock: oldLock, newLock: freshLock, keptNote: raw} {
		if err := p.writeSafely(path.Join(kept, name), data); err != nil {
			return err
		}
	}
	if err := renameNew(p.root, fresh, path.Join(kept, keptVendor)); err != nil {
		return err
	}
	if err := exchange(p.root, live, path.Join(kept, keptVendor)); err != nil {
		return err
	}
	return p.root.Rename(path.Join(work.dir, "composer.lock"), path.Join(p.dir, "composer.lock"))
}

// writeSafely survives a power cut.
func (p *composerProject) writeSafely(name string, data []byte) error {
	f, err := p.root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, fileMode)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	return errors.Join(err, f.Sync(), f.Close())
}

// exchange swaps two folders in one step, so there is never a moment without one of them.
func exchange(root *os.Root, a, b string) error {
	aDir, err := openDir(root, path.Dir(a))
	if err != nil {
		return err
	}
	defer aDir.Close()
	bDir, err := openDir(root, path.Dir(b))
	if err != nil {
		return err
	}
	defer bDir.Close()
	if err := unix.Renameat2(int(aDir.Fd()), path.Base(a), int(bDir.Fd()), path.Base(b), unix.RENAME_EXCHANGE); err != nil {
		return &os.LinkError{Op: "exchange", Old: a, New: b, Err: err}
	}
	return nil
}

// undo brings back the packages from before an update, also of one that was killed on its way. Without any it changes nothing.
func (p *composerProject) undo(ctx context.Context, id string) (swapped bool, err error) {
	if err := validate.ReleaseID(id); err != nil {
		return false, err
	}
	if swapped, err = p.putBack(id); err != nil {
		return swapped, err
	}
	if swapped {
		p.log("The packages from before are back")
		// They worked like this before, so a problem here is only worth a line.
		err := p.read()
		if err == nil {
			err = p.finishInPlace(ctx)
		}
		if err != nil {
			p.log(fmt.Sprintf("After going back: %v", err))
		}
	}
	return swapped, p.drop(id)
}

func (p *composerProject) note(id string) (note keptPackages, err error) {
	raw, err := p.root.ReadFile(path.Join(p.kept(id), keptNote))
	if err != nil {
		return note, err
	}
	if json.Unmarshal(raw, &note) != nil || validate.RelPath(note.Vendor) != nil {
		return note, fs.ErrNotExist // killed while it was written, so before the swap
	}
	return note, nil
}

func (p *composerProject) putBack(id string) (swapped bool, err error) {
	note, err := p.note(id)
	if errors.Is(err, fs.ErrNotExist) { // stopped before the swap
		return false, nil
	}
	if err != nil {
		return false, err
	}
	old := path.Join(p.kept(id), keptVendor)
	number, err := folderNumber(p.root, old)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	if err == nil && number == note.Old {
		if err := p.returnVendor(old, note); err != nil {
			return false, err
		}
		swapped = true
	}
	err = p.root.Rename(path.Join(p.kept(id), keptLock), path.Join(p.dir, "composer.lock"))
	if errors.Is(err, fs.ErrNotExist) { // already done by one that was killed after it
		err = nil
	}
	return swapped, err
}

func (p *composerProject) returnVendor(old string, note keptPackages) error {
	live := path.Join(p.dir, note.Vendor)
	now, err := folderNumber(p.root, live)
	if errors.Is(err, fs.ErrNotExist) {
		return renameNew(p.root, old, live)
	}
	if err != nil {
		return err
	}
	if now != note.New {
		return proto.Errorf("conflict", "somebody replaced the folder %s in the meantime, so it stays. The packages from before are in %s", printable(note.Vendor), printable(old))
	}
	return exchange(p.root, live, old)
}

// recover takes back updates that nobody finished, unless somebody has changed the packages since: then those count.
func (p *composerProject) recover(ctx context.Context) (swapped bool, err error) {
	entries, err := readDir(p.root, path.Join(p.dir, composerFolder))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	for _, e := range slices.Backward(entries) {
		id := e.Name()
		if validate.ReleaseID(id) != nil {
			continue
		}
		back := false
		if p.changedSince(id) {
			err = p.drop(id)
		} else {
			p.log("The last update was interrupted. Going back to the packages from before")
			back, err = p.undo(ctx, id)
		}
		if swapped = swapped || back; err != nil {
			return swapped, err
		}
	}
	return swapped, nil
}

func (p *composerProject) changedSince(id string) bool {
	note, err := p.note(id)
	if err != nil {
		return false
	}
	if number, err := folderNumber(p.root, path.Join(p.dir, note.Vendor)); err == nil && number != note.Old && number != note.New {
		return true
	}
	now, err := p.readFile("composer.lock")
	if err != nil {
		return false
	}
	for _, name := range []string{keptLock, newLock} {
		if known, err := p.root.ReadFile(path.Join(p.kept(id), name)); err == nil && bytes.Equal(known, now) {
			return false
		}
	}
	return true
}

// drop deletes what an update kept. The folder for that goes with the last one.
func (p *composerProject) drop(id string) error {
	if err := validate.ReleaseID(id); err != nil {
		return err
	}
	if err := removeTree(p.root, p.kept(id)); err != nil {
		return err
	}
	err := p.root.Remove(path.Join(p.dir, composerFolder))
	if err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, unix.ENOTEMPTY) {
		return err
	}
	return nil
}
