package server

import (
	"archive/zip"
	"compress/flate"
	"context"
	"encoding/json"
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

// maxWorld counts the files before they are packed: a container can make huge empty ones, which take hours but hardly any room.
const maxWorld = 4 * maxSavegame

func packedFile(stack string) string { return savegameFile(stack) + ".out" }

// unfinishedFile becomes the packedFile only when it is complete.
func unfinishedFile(stack string) string { return savegameFile(stack) + ".part" }

// StackSavePack copies the world out of the volume, in the form that an upload has. The containers stop meanwhile, because a game
// writes its files whenever it likes.
func (a *Agent) StackSavePack(ctx context.Context, in ops.StackSavePackIn) (out ops.StackSavePackOut, err error) {
	s, done, err := a.savegameWork(ctx, in.Name)
	if err != nil {
		return out, err
	}
	defer done()
	unlock, err := a.locks.lock(ctx, "savegame:"+in.Name)
	if err != nil {
		return out, err
	}
	defer unlock()
	call, err := json.Marshal(savegame{Volume: in.Name + "_" + in.Volume, Path: in.Path, Marker: in.Marker, Siblings: in.Siblings})
	if err != nil {
		return out, err
	}
	if err := s.askSave(ctx, "save-find", strings.NewReader(string(call))); err != nil { // before anything stops
		return out, err
	}
	file, err := newPacked(in.Name)
	if err != nil {
		return out, err
	}
	defer os.Remove(unfinishedFile(in.Name))
	defer file.Close()
	paused, err := s.pause(ctx, true)
	if err != nil {
		return out, err
	}
	err = s.runData(ctx, "save-pack", strings.NewReader(string(call)), file)
	if file.left < 0 {
		err = proto.Errorf("failed", "the world is larger than %d GB, or the disk is nearly full", maxSavegame>>30)
	}
	if resumed := paused.resume(context.WithoutCancel(ctx)); err == nil {
		err = resumed
	} else {
		err = alsoFailed(err, resumed)
	}
	if err != nil {
		return out, err
	}
	st, err := file.Stat()
	if err != nil {
		return out, err
	}
	if err := errors.Join(file.Sync(), file.Close()); err != nil {
		return out, err
	}
	if err := os.Rename(unfinishedFile(in.Name), packedFile(in.Name)); err != nil { //nolint:forbidigo // in a folder that only root can enter
		return out, err
	}
	expireSavegames(savegameLife)
	return ops.StackSavePackOut{Size: st.Size()}, nil
}

// limitedFile fails instead of filling the disk.
type limitedFile struct {
	*os.File
	left int64
}

func (f *limitedFile) Write(p []byte) (int, error) {
	if f.left -= int64(len(p)); f.left < 0 {
		return 0, errors.New("the file is too large")
	}
	return f.File.Write(p)
}

// ReadFrom hides the one of os.File, which knows no limit.
func (f *limitedFile) ReadFrom(r io.Reader) (int64, error) {
	return io.Copy(struct{ io.Writer }{f}, r)
}

func newPacked(stack string) (*limitedFile, error) {
	if err := os.MkdirAll(savegames, 0o700); err != nil {
		return nil, err
	}
	dropOldSavegames(time.Now())
	name := unfinishedFile(stack)
	if err := ignoreMissing(os.Remove(name)); err != nil {
		return nil, err
	}
	free, err := space(savegames)
	if err != nil {
		return nil, err
	}
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	return &limitedFile{f, max(0, min(maxSavegame, free-diskReserve))}, err
}

// StackSaveRead hands the packed world out in pieces.
func (a *Agent) StackSaveRead(_ context.Context, in ops.StackSaveReadIn) (out ops.StackSaveReadOut, err error) {
	f, err := os.Open(packedFile(in.Name))
	if errors.Is(err, fs.ErrNotExist) {
		return out, proto.Errorf("not_found", "there is no copy of the savegame to download. Make one first")
	}
	if err != nil {
		return out, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return out, err
	}
	if time.Since(st.ModTime()) > savegameLife {
		return out, proto.Errorf("not_found", "the copy of the savegame is older than a day. Make a new one")
	}
	data := make([]byte, in.Length)
	n, err := f.ReadAt(data, in.Offset)
	if err != nil && !errors.Is(err, io.EOF) {
		return out, err
	}
	return ops.StackSaveReadOut{Data: data[:n], Size: st.Size(), ETag: strconv.FormatInt(st.ModTime().UnixNano(), 36)}, nil
}

func readSaveCall(in io.Reader) (plan savegame, err error) {
	return plan, json.NewDecoder(io.LimitReader(in, maxSaveHeader)).Decode(&plan)
}

// find returns what belongs to the world: files or folders, by their names in the ZIP.
func (plan savegame) find(home *os.Root) (parts map[string]string, err error) {
	none := saveRefused("The game has not made a world yet. Wait until it has started completely, then try again.")
	folder, last := path.Split(path.Join(volumePath(plan.Volume), plan.Path))
	folder = strings.TrimSuffix(folder, "/")
	if err := noLinks(home, folder); errors.Is(err, fs.ErrNotExist) {
		return nil, none
	} else if err != nil {
		return nil, err
	}
	if last == "*" {
		if last, err = newestFolder(home, folder); err != nil {
			return nil, err
		}
	}
	isFile := func(name string) bool {
		st, err := home.Lstat(name)
		return err == nil && st.Mode().IsRegular()
	}
	isDir := func(name string) bool {
		st, err := home.Lstat(name)
		return err == nil && st.IsDir()
	}
	world := path.Join(folder, last)
	parts = map[string]string{}
	switch plan.Marker {
	case "":
		if !isFile(world) {
			return nil, none
		}
		parts[last] = world
	default:
		if !isDir(world) || !hasMarker(home, world, plan.Marker) {
			return nil, none
		}
		for _, ending := range append([]string{""}, plan.Siblings...) {
			if isDir(world + ending) {
				parts[last+ending] = world + ending
			}
		}
	}
	return parts, checkWorldSize(home, parts)
}

func checkWorldSize(home *os.Root, parts map[string]string) error {
	left := int64(maxWorld)
	for _, at := range parts {
		err := fs.WalkDir(home.FS(), at, func(_ string, d fs.DirEntry, err error) error {
			if err != nil || !d.Type().IsRegular() {
				return err
			}
			st, err := d.Info()
			if err != nil {
				return err
			}
			if left -= st.Size(); left < 0 {
				return saveRefused(fmt.Sprintf("The world is larger than %d GB.", int64(maxWorld)>>30))
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func hasMarker(home *os.Root, folder, marker string) bool {
	entries, err := fs.ReadDir(home.FS(), folder)
	return err == nil && slices.ContainsFunc(entries, func(e fs.DirEntry) bool { return e.Type().IsRegular() && isMarker(marker, e.Name()) })
}

func findSave(home *os.Root, stdin io.Reader) error {
	plan, err := readSaveCall(stdin)
	if err == nil {
		_, err = plan.find(home)
	}
	return err
}

func packSave(home *os.Root, stdin io.Reader, out io.Writer) error {
	plan, err := readSaveCall(stdin)
	if err != nil {
		return err
	}
	parts, err := plan.find(home)
	if err != nil {
		return err
	}
	if plan.Marker == "" {
		for _, file := range parts {
			return copySaved(home, file, out)
		}
	}
	archive := zip.NewWriter(out)
	archive.RegisterCompressor(zip.Deflate, func(w io.Writer) (io.WriteCloser, error) { return flate.NewWriter(w, flate.BestSpeed) })
	for name, at := range parts {
		if err := addSaved(home, archive, name, at); err != nil {
			return err
		}
	}
	return archive.Close()
}

// addSaved leaves out links and special files, which no upload may have either.
func addSaved(home *os.Root, archive *zip.Writer, name, at string) error {
	return fs.WalkDir(home.FS(), at, func(file string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		st, err := d.Info()
		if err != nil {
			return err
		}
		to, err := archive.CreateHeader(&zip.FileHeader{Name: name + strings.TrimPrefix(file, at), Method: zip.Deflate, Modified: st.ModTime()})
		if err != nil {
			return err
		}
		return copySaved(home, file, to)
	})
}

func copySaved(home *os.Root, file string, to io.Writer) error {
	f, err := home.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		return errors.Join(err, fmt.Errorf("%s is not a file", path.Base(file)))
	}
	_, err = io.Copy(to, f)
	return err
}
