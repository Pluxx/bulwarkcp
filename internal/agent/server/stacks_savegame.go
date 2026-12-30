package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"
	"time"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/fsx"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
)

const (
	maxSavegame  = 4 << 30
	savegameLife = 24 * time.Hour // of an upload that nobody used
)

// savegames holds one upload per stack until it is loaded. Only root reads it.
var savegames = "/var/lib/bulwarkcp-savegames"

func savegameFile(stack string) string { return savegames + "/" + stack }

// StackSaveWrite takes an upload in pieces. It goes into the stack only with StackSaveLoad.
func (a *Agent) StackSaveWrite(ctx context.Context, in ops.StackSaveWriteIn) (out ops.StackSaveWriteOut, err error) {
	if _, err := readyStack(in.Name); err != nil {
		return out, err
	}
	unlock, err := a.locks.lock(ctx, "savegame:"+in.Name)
	if err != nil {
		return out, err
	}
	defer unlock()
	if in.Offset > maxSavegame-int64(len(in.Data)) {
		return out, proto.Errorf("invalid", "the savegame is larger than %d GB", maxSavegame>>30)
	}
	if in.Offset == 0 {
		if err := os.MkdirAll(savegames, 0o700); err != nil {
			return out, err
		}
		dropOldSavegames(time.Now())
		expireSavegames(savegameLife)
	}
	free, err := space(savegames)
	if err != nil {
		return out, err
	}
	if free < diskReserve {
		return out, proto.Errorf("failed", "the disk is nearly full")
	}
	err = fsx.WriteAt(savegameFile(in.Name), in.Data, in.Offset)
	if errors.Is(err, fsx.ErrOffset) {
		return out, proto.Errorf("conflict", "the upload was interrupted; start it again")
	}
	return out, err
}

func dropOldSavegames(now time.Time) {
	files, _ := os.ReadDir(savegames)
	for _, f := range files {
		if st, err := f.Info(); err == nil && now.Sub(st.ModTime()) > savegameLife {
			_ = os.Remove(savegames + "/" + f.Name())
		}
	}
}

// expireSavegames deletes later what is too old then. The agent calls it at its start, too, because a restart ends the wait.
func expireSavegames(after time.Duration) {
	time.AfterFunc(after, func() { dropOldSavegames(time.Now()) })
}

// dropSavegames keeps a later stack of the same name from getting the world of this one.
func dropSavegames(stack string) error {
	return errors.Join(ignoreMissing(os.Remove(savegameFile(stack))), ignoreMissing(os.Remove(packedFile(stack))),
		ignoreMissing(os.Remove(unfinishedFile(stack))))
}

// StackSaveLoad puts the upload into a volume while the containers are stopped. What was there before waits next to it until
// StackSaveEnd says which of the two stays.
func (a *Agent) StackSaveLoad(ctx context.Context, in ops.StackSaveLoadIn) (out ops.StackSaveLoadOut, err error) {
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
	upload, err := os.Open(savegameFile(in.Name))
	if errors.Is(err, fs.ErrNotExist) {
		return out, proto.Errorf("not_found", "there is no uploaded savegame; upload it again")
	}
	if err != nil {
		return out, err
	}
	defer upload.Close()
	defer os.Remove(savegameFile(in.Name))
	st, err := upload.Stat()
	if err != nil {
		return out, err
	}
	free, err := space(s.home)
	if err != nil {
		return out, err
	}
	header, err := json.Marshal(savegame{
		Volume: in.Name + "_" + in.Volume, Path: in.Path, Marker: in.Marker, Siblings: in.Siblings, Size: st.Size(), Room: free - diskReserve - st.Size(),
	})
	if err != nil {
		return out, err
	}
	progress(ctx, "Checking the savegame")
	if err := s.askSave(ctx, "save-stage", io.MultiReader(strings.NewReader(string(header)+"\n"), upload)); err != nil {
		return out, errors.Join(err, s.runData(context.WithoutCancel(ctx), "save-unstage", nil, nil))
	}
	if err := s.whilePaused(ctx, "save-swap", "save-undo"); err != nil {
		return out, errors.Join(err, s.undoSavegame(context.WithoutCancel(ctx)))
	}
	return out, nil
}

// StackSaveEnd keeps the savegame or brings back what was there before it.
func (a *Agent) StackSaveEnd(ctx context.Context, in ops.StackSaveEndIn) (out ops.StackSaveEndOut, err error) {
	s, done, err := a.savegameWork(ctx, in.Name)
	if err != nil {
		return out, err
	}
	defer done()
	if !in.Keep {
		return out, s.undoSavegame(ctx)
	}
	return out, s.runData(ctx, "save-clean", nil, nil)
}

// undoSavegame deletes nothing if it fails: the only copy of the old world may be there.
func (s stack) undoSavegame(ctx context.Context) error {
	var swapped bool
	if err := s.askData(ctx, "save-swapped", nil, &swapped); err != nil {
		return err
	}
	if !swapped { // the game need not stop
		return s.runData(ctx, "save-clean", nil, nil)
	}
	if err := s.whilePaused(ctx, "save-undo", ""); err != nil {
		return fmt.Errorf("the world from before is still in %s of the stack's folder: %w", saveFolder, err)
	}
	return s.runData(ctx, "save-clean", nil, nil)
}

func (a *Agent) savegameWork(ctx context.Context, name string) (s stack, done func(), err error) {
	if s, err = readyStack(name); err != nil {
		return s, nil, err
	}
	held, err := exec.Hold(ctx, exec.PackageUnit, logLines(ctx)) // like StackRestore
	if err != nil {
		return s, nil, err
	}
	unlock, err := a.locks.lock(ctx, "stack:"+name)
	if err != nil {
		held()
		return s, nil, err
	}
	return s, func() { unlock(); held() }, nil
}

// whilePaused takes back a failed step before the containers start again. If that fails, too, they stay stopped: a game would go on with half a world.
func (s stack) whilePaused(ctx context.Context, step, undo string) error {
	paused, err := s.pause(ctx, true)
	if err != nil {
		return err
	}
	work, cancel := context.WithTimeout(context.WithoutCancel(ctx), swapTimeout) // half a swap would help nobody
	defer cancel()
	if err := s.askSave(work, step, nil); err != nil {
		if undo != "" {
			again, cancel := context.WithTimeout(context.WithoutCancel(ctx), swapTimeout) // the first may have used up its time
			defer cancel()
			if failed := s.askSave(again, undo, nil); failed != nil {
				return alsoFailed(err, failed)
			}
		}
		return alsoFailed(err, paused.resume(ctx))
	}
	return paused.resume(ctx)
}

// saveAnswer has the reason in words for people. Without one, the program itself failed.
type saveAnswer struct{ Refused string }

func (s stack) askSave(ctx context.Context, step string, stdin io.Reader) error {
	var answer saveAnswer
	if err := s.askData(ctx, step, stdin, &answer); err != nil {
		return err
	}
	if answer.Refused != "" {
		return proto.Errorf("invalid", "%s", clamped(answer.Refused))
	}
	return nil
}

func answerSave(err error) error {
	var answer saveAnswer
	if refused, ok := errors.AsType[saveRefused](err); ok {
		answer.Refused = string(refused)
	} else if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(answer)
}

type saveRefused string

func (e saveRefused) Error() string { return string(e) }

// savegame says where an upload goes. Without a Marker it is one file. With one it is a ZIP, and the folder in it that has this file
// replaces the one at Path, whose last part "*" stands for the folder that the game has made itself.
type savegame struct {
	Volume, Path, Marker string
	// Siblings are endings of folders that belong to the world, such as "_nether" for "world_nether".
	Siblings   []string
	Size, Room int64
	Moves      []saveMove // found by stageSave
}

// saveMove puts New at Target and keeps in Old what was there. An empty New only takes away.
type saveMove struct{ New, Target, Old string }

const (
	saveFolder  = panelFolder + "/savegame"
	saveUpload  = saveFolder + "/upload"
	savePlanned = saveFolder + "/plan.json"
	saveSwapped = saveFolder + "/swapped" // from here on, the old files are in saveFolder
	saveKept    = saveFolder + "-kept-"   // with the time: an old world that could not go back
)

func isSwapped(home *os.Root) (bool, error) {
	_, err := home.Lstat(saveSwapped)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func readSavegame(home *os.Root) (plan savegame, err error) {
	data, err := home.ReadFile(savePlanned)
	if err == nil {
		err = json.Unmarshal(data, &plan)
	}
	return plan, err
}

// swapSave moves the savegame to its place while no container runs. undoSave repairs it if it ends halfway.
func swapSave(home *os.Root) error {
	plan, err := readSavegame(home)
	if err != nil {
		return err
	}
	for _, m := range plan.Moves {
		if err := noLinks(home, path.Dir(m.Target)); err != nil { // the containers could change them until now
			return err
		}
	}
	if err := home.WriteFile(saveSwapped, nil, 0o600); err != nil {
		return err
	}
	now := time.Now()
	for _, m := range plan.Moves {
		if err := home.Rename(m.Target, m.Old); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if m.New == "" {
			continue
		}
		// Factorio starts with the newest file, and it has just saved the old map.
		if err := errors.Join(home.Chtimes(m.New, now, now), home.Rename(m.New, m.Target)); err != nil {
			return err
		}
	}
	return syncFiles(home)
}

// undoSave may run after any step of swapSave, also twice.
func undoSave(home *os.Root) error {
	if swapped, err := isSwapped(home); err != nil || !swapped {
		return err
	}
	plan, err := readSavegame(home)
	if err != nil {
		return err
	}
	for _, m := range plan.Moves {
		if err := undoMove(home, m); err != nil {
			return err
		}
	}
	return errors.Join(syncFiles(home), home.Remove(saveSwapped))
}

func undoMove(home *os.Root, m saveMove) error {
	if err := noLinks(home, path.Dir(m.Target)); err != nil {
		return err
	}
	if m.New != "" { // back to where it waited, so that a second undo sees that this one is done
		if _, err := home.Lstat(m.New); errors.Is(err, fs.ErrNotExist) {
			if err := home.Rename(m.Target, m.New); err != nil && !errors.Is(err, fs.ErrNotExist) { // the game may have deleted it
				return err
			}
		} else if err != nil {
			return err
		}
	}
	if _, err := home.Lstat(m.Old); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	if err := home.RemoveAll(m.Target); err != nil { // what the game has made there meanwhile
		return err
	}
	return home.Rename(m.Old, m.Target)
}

// noLinks refuses a path that a container leads somewhere else.
func noLinks(home *os.Root, name string) error {
	at := ""
	for part := range strings.SplitSeq(name, "/") {
		at = path.Join(at, part)
		st, err := home.Lstat(at)
		if err != nil {
			return err
		}
		if !st.IsDir() {
			return fmt.Errorf("%s is not a folder", part)
		}
	}
	return nil
}
