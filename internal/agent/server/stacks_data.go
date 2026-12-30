package server

import (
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
	"syscall"

	"golang.org/x/sys/unix"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/lazyre"
)

func init() { Helpers["stack-data"] = stackDataHelper }

const (
	// stackVolumes is where the stack's Docker keeps its volumes, below the project folder.
	stackVolumes = ".local/share/docker/volumes"
	volumeData   = "_data"
	// restoreFolder has the same layout as the project folder. It lies in it, so that a rename is enough to swap the two.
	restoreFolder = panelFolder + "/restore"
	maxTarNotes   = 20
)

var (
	volumeName = lazyre.New(`\A[a-zA-Z0-9][a-zA-Z0-9_.-]{0,254}\z`)
	// namelessVolume is made for one container, for a folder that its image declares as a volume and the project doesn't mention.
	namelessVolume = lazyre.New(`\A[0-9a-f]{64}\z`)
)

// runData starts the helper "stack-data" as root of the stack's own user namespace: there it may read and write what belongs to the
// containers' users, and outside it is nobody but the stack's user.
func (s stack) runData(ctx context.Context, step string, stdin io.Reader, stdout io.Writer) error {
	// Not NoNewPrivileges=, nor anything that turns it on, such as PrivateDevices=, and no limit for capabilities: newuidmap, which gives
	// the namespace its sub-IDs, is a setuid program.
	props := append(s.confinement(ctx), "PrivateNetwork=yes", "DevicePolicy=closed", "Nice=10")
	if step != "pack" && step != "pack-live" && step != "save-find" && step != "save-pack" {
		props = append(props, "ReadWritePaths="+s.home)
	}
	_, err := exec.Host(ctx, exec.Cmd{
		Bin: exec.Rootlesskit, Args: []string{"--state-dir=/tmp/rootlesskit", exec.Self.String(), "stack-data", step},
		User: s.user, Dir: s.home, Stdin: stdin, Stdout: stdout, Log: logLines(ctx),
	}, props...)
	if failed, ok := errors.AsType[*exec.Error](err); ok {
		failed.Name = "the copy of the stack's files"
	}
	return err
}

func (s stack) askData(ctx context.Context, step string, stdin io.Reader, out any) error {
	var stdout helperAnswer
	if err := s.runData(ctx, step, stdin, &stdout); err != nil {
		return err
	}
	if err := json.Unmarshal(stdout.Bytes(), out); err != nil {
		return fmt.Errorf("read the answer of %s: %w", step, err)
	}
	return nil
}

func stackDataHelper(args []string) error {
	if len(args) != 1 || !inUserNamespace() {
		return errors.New("usage, inside the user namespace of a stack: stack-data pack|pack-live|unpack|swap|clean|own|save-find|save-pack|save-stage|save-swap|save-undo|save-unstage|save-clean")
	}
	ctx, cancel := helperContext()
	defer cancel()
	folder, err := os.Getwd()
	if err != nil {
		return err
	}
	home, err := os.OpenRoot(folder)
	if err != nil {
		return err
	}
	defer home.Close()
	switch args[0] {
	case "pack":
		return packStack(ctx, home, false, os.Stdout)
	case "pack-live":
		return packStack(ctx, home, true, os.Stdout)
	case "unpack":
		missing, err := unpackStack(ctx, home, os.Stdin)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(missing)
	case "swap":
		return json.NewEncoder(os.Stdout).Encode(swapStack(home))
	case "clean":
		return home.RemoveAll(restoreFolder)
	case "save-find":
		return answerSave(findSave(home, os.Stdin))
	case "save-pack":
		return packSave(home, os.Stdin, os.Stdout)
	case "save-stage":
		return answerSave(stageSave(home, os.Stdin))
	case "save-swap":
		return answerSave(swapSave(home))
	case "save-undo":
		return answerSave(undoSave(home))
	case "save-swapped":
		swapped, err := isSwapped(home)
		return errors.Join(err, json.NewEncoder(os.Stdout).Encode(swapped))
	case "save-unstage": // with the mark, nobody has decided about the world from before
		if swapped, err := isSwapped(home); err != nil || swapped {
			return err
		}
		return home.RemoveAll(saveFolder)
	case "save-clean":
		return home.RemoveAll(saveFolder)
	case "config-read", "config-write":
		return stackConfigStep(home, args[0] == "config-write")
	case "own":
		names, err := io.ReadAll(io.LimitReader(os.Stdin, 64<<10))
		if err != nil {
			return err
		}
		return ownVolumes(home, strings.Fields(string(names)))
	}
	return errors.New("unknown step")
}

// inUserNamespace is false for the real root: the first namespace maps every ID to itself.
func inUserNamespace() bool {
	ids, err := os.ReadFile("/proc/self/uid_map")
	return err == nil && os.Geteuid() == 0 && isMapped(string(ids))
}

func isMapped(ids string) bool {
	fields := strings.Fields(ids)
	return len(fields) >= 3 && fields[0] == "0" && fields[1] != "0"
}

// volumesIn lists the named volumes that have a data folder.
func volumesIn(home *os.Root, base string) (names []string, nameless int, err error) {
	entries, err := fs.ReadDir(home.FS(), path.Join(base, stackVolumes))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, fmt.Errorf("list the volumes: %w", err)
	}
	for _, e := range entries {
		if !e.IsDir() || !volumeName.MatchString(e.Name()) {
			continue
		}
		if namelessVolume.MatchString(e.Name()) {
			nameless++
			continue
		}
		st, err := home.Lstat(path.Join(base, volumePath(e.Name())))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, 0, fmt.Errorf("look at the volume %s: %w", e.Name(), err)
		}
		if !st.IsDir() {
			return nil, 0, fmt.Errorf("the volume %s has no folder with data", e.Name())
		}
		names = append(names, e.Name())
	}
	return names, nameless, nil
}

func volumePath(name string) string { return path.Join(stackVolumes, name, volumeData) }

// projectEntries lists what projects may mount, see composeLinter.pathInProject. Hidden names and the Compose file are the panel's.
func projectEntries(home *os.Root, base string) (names []string, err error) {
	entries, err := fs.ReadDir(home.FS(), base)
	if err != nil {
		return nil, fmt.Errorf("list the project folder: %w", err)
	}
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), ".") && e.Name() != composeFile {
			names = append(names, e.Name())
		}
	}
	return names, nil
}

// packStack writes the archive as blocks. live allows files that change meanwhile.
func packStack(ctx context.Context, home *os.Root, live bool, to io.Writer) error {
	names, err := projectEntries(home, ".")
	if err != nil {
		return err
	}
	volumes, nameless, err := volumesIn(home, ".")
	if err != nil {
		return err
	}
	if nameless > 0 {
		note("%d volumes without a name are not in the backup: name them in the Compose file to keep their data", nameless)
	}
	names = append([]string{composeFile, envFile}, names...)
	for _, v := range volumes {
		names = append(names, volumePath(v))
	}
	out := blockWriter{to}
	_, err = exec.Run(ctx, exec.Cmd{
		Bin: exec.Tar, Dir: home.Name(), Stdin: strings.NewReader(strings.Join(names, "\x00") + "\x00"), Stdout: out, Log: fewNotes(),
		Args: []string{
			"--create", "--file=-", "--sort=name", "--numeric-owner", "--one-file-system", "--sparse", "--exclude-caches",
			// Times of access would make every archive different, and restic store it anew.
			"--format=posix", "--pax-option=exthdr.name=%d/PaxHeaders/%f,delete=atime,delete=ctime", "--acls", "--xattrs", "--xattrs-include=*",
			"--null", "--files-from=-", // the options before them count for these files only at this place
		},
		OKExit: map[int]bool{1: live},
	})
	if err != nil {
		return err
	}
	return out.end()
}

// fewNotes keeps a stack with a million odd files from filling the log.
func fewNotes() func(string) {
	count := 0
	return func(line string) {
		if count++; count <= maxTarNotes {
			note("%s", line)
		}
	}
}

// unpackStack puts the archive next to the live data and returns the volumes that the stack doesn't have.
func unpackStack(ctx context.Context, home *os.Root, blocks io.Reader) (missing []string, err error) {
	if err := home.RemoveAll(restoreFolder); err != nil {
		return nil, fmt.Errorf("remove what an earlier restore left: %w", err)
	}
	if err := home.MkdirAll(restoreFolder, 0o700); err != nil {
		return nil, err
	}
	archive := &tarEnd{Reader: &blockReader{from: blocks}}
	_, err = exec.Run(ctx, exec.Cmd{
		Bin: exec.Tar, Dir: home.Name() + "/" + restoreFolder, Stdin: archive, Log: fewNotes(),
		Args: []string{
			"--extract", "--file=-", "--numeric-owner", "--same-owner", "--preserve-permissions", "--delay-directory-restore",
			"--acls", "--xattrs", "--xattrs-include=*",
		},
	})
	if err != nil {
		return nil, err
	}
	if _, err := io.Copy(io.Discard, archive); err != nil { // up to the end mark
		return nil, err
	}
	if !archive.complete() {
		return nil, errBrokenOff
	}
	if err := syncFiles(home); err != nil {
		return nil, err
	}
	stored, _, err := volumesIn(home, restoreFolder)
	if err != nil {
		return nil, err
	}
	live, _, err := volumesIn(home, ".")
	if err != nil {
		return nil, err
	}
	missing = []string{}
	for _, name := range stored {
		if !slices.Contains(live, name) {
			missing = append(missing, name)
		}
	}
	for _, name := range live {
		if slices.Contains(stored, name) {
			continue
		}
		if err := emptyVolume(home, name); err != nil {
			return nil, err
		}
		note("The volume %s will be empty: it did not exist when the backup was made", name)
	}
	return missing, nil
}

// tarEnd remembers the end of a tar stream. tar itself takes one that ends between two files for complete.
type tarEnd struct {
	io.Reader
	last []byte
}

const tarEndMark = 1024 // two empty blocks

func (t *tarEnd) Read(p []byte) (int, error) {
	n, err := t.Reader.Read(p)
	t.last = append(t.last, p[max(0, n-tarEndMark):n]...)
	t.last = t.last[max(0, len(t.last)-tarEndMark):]
	return n, err
}

func (t *tarEnd) complete() bool { return bytes.Equal(t.last, make([]byte, tarEndMark)) }

// syncFiles comes before the old data goes: after a power cut the new files must not be empty.
func syncFiles(home *os.Root) error {
	folder, err := home.Open(".")
	if err != nil {
		return err
	}
	defer folder.Close()
	if err := unix.Syncfs(int(folder.Fd())); err != nil {
		return fmt.Errorf("write the files to the disk: %w", err)
	}
	return nil
}

// swapAnswer says what the stack has now: without Failed the files of the backup, with it those from before, and with Half some of both.
type swapAnswer struct {
	Skipped []string
	Failed  string
	Half    bool
}

func swapStack(home *os.Root) swapAnswer {
	skipped, half, err := swapFiles(home)
	if err != nil {
		return swapAnswer{Failed: err.Error(), Half: half}
	}
	return swapAnswer{Skipped: skipped}
}

// swapFiles trades the live data for what unpackStack has put next to it. A volume that Compose has created since then and the backup
// doesn't have keeps what its image put there. All of it or, after an error, nothing.
// The old files are in restoreFolder then.
func swapFiles(home *os.Root) (skipped []string, half bool, err error) {
	stored, _, err := volumesIn(home, restoreFolder)
	if err != nil {
		return nil, false, err
	}
	live, _, err := volumesIn(home, ".")
	if err != nil {
		return nil, false, err
	}
	skipped = []string{}
	var paths []string
	for _, name := range stored {
		if slices.Contains(live, name) {
			paths = append(paths, volumePath(name))
		} else {
			skipped = append(skipped, name)
		}
	}
	for _, base := range []string{".", restoreFolder} {
		names, err := projectEntries(home, base)
		if err != nil {
			return nil, false, err
		}
		paths = append(paths, names...)
	}
	slices.Sort(paths)
	half, err = tradeAll(home, slices.Compact(paths))
	return skipped, half, err
}

// emptyVolume prepares an empty folder with the owner and the mode of the live one.
func emptyVolume(home *os.Root, name string) error {
	st, err := home.Stat(volumePath(name))
	if err != nil {
		return err
	}
	owner, ok := st.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Errorf("the owner of the volume %s is unknown", name)
	}
	staged := path.Join(restoreFolder, volumePath(name))
	if err := errors.Join(home.MkdirAll(staged, 0o700), home.Chown(staged, int(owner.Uid), int(owner.Gid)), home.Chmod(staged, st.Mode())); err != nil {
		return fmt.Errorf("prepare the volume %s: %w", name, err)
	}
	return nil
}

// tradeAll trades back what it has done when it fails. half means that it could not.
func tradeAll(home *os.Root, paths []string) (half bool, err error) {
	for i, p := range paths {
		err := trade(home, p)
		if err == nil {
			continue
		}
		err = fmt.Errorf("replace %s: %w", p, err)
		for _, done := range slices.Backward(paths[:i]) {
			if undo := trade(home, done); undo != nil {
				half, err = true, errors.Join(err, fmt.Errorf("bring back %s: %w", done, undo))
			}
		}
		return half, err
	}
	return false, nil
}

// trade swaps a file or folder with the one that waits in restoreFolder. One of the two may be missing. Doing it twice changes nothing.
func trade(home *os.Root, name string) error {
	live, err := home.Open(path.Dir(name))
	if err != nil {
		return err
	}
	defer live.Close()
	staged, err := home.Open(path.Join(restoreFolder, path.Dir(name)))
	if err != nil {
		return err
	}
	defer staged.Close()
	base, from, to := path.Base(name), int(staged.Fd()), int(live.Fd())
	err = unix.Renameat2(from, base, to, base, unix.RENAME_EXCHANGE)
	if errors.Is(err, unix.ENOENT) {
		err = unix.Renameat2(from, base, to, base, unix.RENAME_NOREPLACE)
	}
	if errors.Is(err, unix.ENOENT) {
		err = unix.Renameat2(to, base, from, base, unix.RENAME_NOREPLACE)
	}
	return err
}
