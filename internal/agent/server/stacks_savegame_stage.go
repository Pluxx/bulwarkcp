package server

import (
	"archive/zip"
	"bufio"
	"compress/flate"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
	"syscall"
	"time"
)

const (
	maxSaveFiles  = 200_000
	maxSaveHeader = 8 << 10
)

// stageSave checks the upload and lays it out next to the volume, so that the containers stop only for a rename.
func stageSave(home *os.Root, stdin io.Reader) error {
	in := bufio.NewReaderSize(stdin, maxSaveHeader)
	header, err := in.ReadSlice('\n')
	if err != nil {
		return fmt.Errorf("read the call: %w", err)
	}
	var plan savegame
	if err := json.Unmarshal(header, &plan); err != nil {
		return fmt.Errorf("read the call: %w", err)
	}
	// Nobody has decided about the world from before, so it may be the only copy.
	if swapped, err := isSwapped(home); err != nil {
		return err
	} else if swapped {
		if err := home.Rename(saveFolder, fmt.Sprintf("%s%d", saveKept, time.Now().Unix())); err != nil {
			return err
		}
	}
	if err := errors.Join(home.RemoveAll(saveFolder), home.MkdirAll(saveFolder, 0o700)); err != nil {
		return err
	}
	if plan.Room < 0 {
		return saveRefused("There is not enough free disk space for this savegame.")
	}
	if err := receiveSave(home, in, plan.Size); err != nil {
		return err
	}
	target, owner, err := plan.locate(home)
	if err != nil {
		return err
	}
	if err := plan.unpack(home, target); err != nil {
		return err
	}
	for i := range plan.Moves {
		plan.Moves[i].Old = fmt.Sprintf("%s/old%d", saveFolder, i)
		if made := plan.Moves[i].New; made != "" {
			if err := ownSave(home, made, owner); err != nil {
				return err
			}
		}
	}
	data, err := json.Marshal(plan)
	if err != nil {
		return err
	}
	return errors.Join(home.WriteFile(savePlanned, data, 0o600), syncFiles(home))
}

func receiveSave(home *os.Root, in io.Reader, size int64) (err error) {
	f, err := home.OpenFile(saveUpload, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	if n, err := io.Copy(f, io.LimitReader(in, size)); err != nil || n != size {
		return errors.Join(err, errors.New("the savegame did not arrive completely"))
	}
	return nil
}

type fileOwner struct{ uid, gid int }

func ownersOf(st fs.FileInfo) (fileOwner, error) {
	if s, ok := st.Sys().(*syscall.Stat_t); ok {
		return fileOwner{int(s.Uid), int(s.Gid)}, nil
	}
	return fileOwner{}, errors.New("the owner of the folder is unknown")
}

// locate finds the place in the volume and creates the folders on the way. The savegame gets the owner of the folder that it lands in.
func (plan *savegame) locate(home *os.Root) (target string, owner fileOwner, err error) {
	at := volumePath(plan.Volume)
	volume, err := openFolder(home, at)
	if errors.Is(err, fs.ErrNotExist) {
		return "", owner, saveRefused("The game has not started yet, so there is no place for the savegame. Start the stack once, then try again.")
	}
	if err != nil {
		return "", owner, err
	}
	defer func() { volume.Close() }()
	st, err := volume.Stat(".")
	if err != nil {
		return "", owner, err
	}
	if owner, err = ownersOf(st); err != nil {
		return "", owner, err
	}
	folder, last := path.Split(plan.Path)
	for part := range strings.SplitSeq(strings.TrimSuffix(folder, "/"), "/") {
		if part == "" {
			break
		}
		at = path.Join(at, part)
		next, of, err := enterFolder(volume, part, owner)
		if err != nil {
			return "", owner, err
		}
		_ = volume.Close()
		volume, owner = next, of
	}
	if last == "*" {
		if last, err = newestFolder(volume, "."); err != nil {
			return "", owner, err
		}
	}
	return path.Join(at, last), owner, nil
}

// enterFolder holds the folder that it returns, because the containers run meanwhile and could put a link in its place.
func enterFolder(at *os.Root, part string, owner fileOwner) (*os.Root, fileOwner, error) {
	made := at.Mkdir(part, 0o755)
	if made != nil && !errors.Is(made, fs.ErrExist) {
		return nil, owner, made
	}
	next, err := openPart(at, part)
	if err != nil {
		return nil, owner, err
	}
	if made == nil {
		err = next.Lchown(".", owner.uid, owner.gid)
	} else {
		var st fs.FileInfo
		if st, err = next.Stat("."); err == nil {
			owner, err = ownersOf(st)
		}
	}
	if err != nil {
		return nil, owner, errors.Join(err, next.Close())
	}
	return next, owner, nil
}

func newestFolder(home *os.Root, name string) (newest string, err error) {
	entries, err := fs.ReadDir(home.FS(), name)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	var at time.Time
	for _, e := range entries {
		if st, err := e.Info(); err == nil && st.IsDir() && st.ModTime().After(at) {
			newest, at = e.Name(), st.ModTime()
		}
	}
	if newest == "" {
		return "", saveRefused("The game has not made a world yet. Wait until it has started completely, then try again.")
	}
	return newest, nil
}

// unpack notes what goes where. A single file stays as it is; if it should be a ZIP, it is only checked.
func (plan *savegame) unpack(home *os.Root, target string) error {
	if plan.Marker == "" && !strings.HasSuffix(plan.Path, ".zip") {
		plan.Moves = []saveMove{{New: saveUpload, Target: target}}
		return nil
	}
	f, err := home.Open(saveUpload)
	if err != nil {
		return err
	}
	defer f.Close()
	archive, err := zip.NewReader(f, plan.Size)
	if err != nil || len(archive.File) == 0 {
		return saveRefused("This is not a ZIP file, or it is damaged.")
	}
	if plan.Marker == "" {
		plan.Moves = []saveMove{{New: saveUpload, Target: target}}
		return nil
	}
	if len(archive.File) > maxSaveFiles {
		return saveRefused("There are too many files in this ZIP.")
	}
	world, err := folderWith(archive, plan.Marker, plan.Siblings)
	if err != nil {
		return err
	}
	for i, ending := range append([]string{""}, plan.Siblings...) {
		if world == "" && ending != "" { // the world is the ZIP itself, so nothing lies next to it
			plan.Moves = append(plan.Moves, saveMove{Target: target + ending})
			continue
		}
		to := fmt.Sprintf("%s/new%d", saveFolder, i)
		found, err := plan.extractFolder(home, archive, besides(world, ending), to)
		if err != nil {
			return err
		}
		if !found {
			to = ""
		}
		plan.Moves = append(plan.Moves, saveMove{New: to, Target: target + ending})
	}
	return home.Remove(saveUpload)
}

// besides returns "a/world_nether/" for "a/world/".
func besides(folder, ending string) string {
	if folder == "" {
		return ""
	}
	return strings.TrimSuffix(folder, "/") + ending + "/"
}

func (plan *savegame) extractFolder(home *os.Root, archive *zip.Reader, folder, to string) (found bool, err error) {
	for _, entry := range archive.File {
		name, inside := strings.CutPrefix(zipName(entry), folder)
		if !inside || name == "" {
			continue
		}
		if !found {
			if err := home.Mkdir(to, 0o755); err != nil {
				return false, err
			}
			found = true
		}
		if err := extractSave(home, entry, to, name, &plan.Room); err != nil {
			return false, err
		}
	}
	return found, nil
}

// zipName: some programs on Windows write backslashes.
func zipName(f *zip.File) string { return strings.ReplaceAll(f.Name, `\`, "/") }

// folderWith returns the topmost folder that has the file, with a slash at its end, or "" if that is the ZIP itself.
// Folders with one of the endings belong to another one.
func isMarker(marker, name string) bool {
	ok, err := path.Match(marker, name)
	return ok && err == nil
}

func folderWith(archive *zip.Reader, marker string, siblings []string) (string, error) {
	found := []string{}
	for _, entry := range archive.File {
		if name := zipName(entry); isMarker(marker, path.Base(name)) && !strings.HasSuffix(name, "/") && !strings.HasPrefix(name, "__MACOSX/") {
			if folder := strings.TrimSuffix(name, path.Base(name)); !slices.Contains(found, folder) || !strings.Contains(marker, "*") {
				found = append(found, folder)
			}
		}
	}
	if len(found) == 0 {
		return "", saveRefused("There is no " + marker + " in this ZIP, so it doesn't hold a world of this game.")
	}
	all := slices.Clone(found)
	found = slices.DeleteFunc(found, func(name string) bool {
		return slices.ContainsFunc(siblings, func(ending string) bool {
			world, ok := strings.CutSuffix(name, ending+"/")
			return ok && slices.Contains(all, world+"/")
		})
	})
	depth := func(name string) int { return strings.Count(name, "/") }
	slices.SortFunc(found, func(a, b string) int { return depth(a) - depth(b) })
	if len(found) > 1 && depth(found[0]) == depth(found[1]) {
		return "", saveRefused("There is more than one world in this ZIP. Pack only the one that you want to use.")
	}
	return found[0], nil
}

func extractSave(home *os.Root, entry *zip.File, folder, name string, room *int64) (err error) {
	clean := strings.TrimSuffix(name, "/")
	if !fs.ValidPath(clean) || strings.ContainsRune(clean, 0) {
		return saveRefused("The ZIP has a file with a name that is not allowed.")
	}
	to := path.Join(folder, clean)
	if strings.HasSuffix(name, "/") {
		return home.MkdirAll(to, 0o755)
	}
	if !entry.Mode().IsRegular() {
		return saveRefused("The ZIP has links or special files, which are not allowed.")
	}
	if err := home.MkdirAll(path.Dir(to), 0o755); err != nil {
		return err
	}
	from, err := entry.Open()
	if err != nil {
		return saveRefused("The ZIP is damaged or has a password.")
	}
	defer from.Close()
	f, err := home.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, fs.ErrExist) {
		return saveRefused("The ZIP has the same file twice.")
	}
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	n, err := io.Copy(f, io.LimitReader(from, *room+1)) // what the ZIP says about its size may be wrong
	if _, corrupt := errors.AsType[flate.CorruptInputError](err); corrupt || errors.Is(err, zip.ErrChecksum) || errors.Is(err, zip.ErrFormat) || errors.Is(err, io.ErrUnexpectedEOF) {
		return saveRefused("The ZIP is damaged.")
	}
	if err != nil {
		return err
	}
	if *room -= n; *room < 0 {
		return saveRefused("There is not enough free disk space for this savegame.")
	}
	return nil
}

func ownSave(home *os.Root, name string, owner fileOwner) error {
	return fs.WalkDir(home.FS(), name, func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		mode := fs.FileMode(0o644)
		if d.IsDir() {
			mode = 0o755
		}
		return errors.Join(home.Chmod(name, mode), home.Lchown(name, owner.uid, owner.gid))
	})
}
