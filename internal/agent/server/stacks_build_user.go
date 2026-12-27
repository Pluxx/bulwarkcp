package server

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/fsx"
	"bulwarkcp/internal/agent/proto"
)

const (
	// buildsDir has a disk image per app, with Docker's cache of its last build. The folder below it that a build user has as its home
	// doesn't exist; it only tells the user from a person called b_….
	buildsDir = "/var/lib/bulwarkcp-builds"
	// The numbers lie between those of systemd and those of stacks. The sub-IDs come after the last ones of stacks and stay below 2^31,
	// where some programs stop. They repeat: files with them exist only on the disk of the app, and only one build runs at a time.
	firstBuildUID, lastBuildUID = 66000, 69999
	firstBuildSubID             = 2_068_000_000
	buildSubIDRanges            = 1000
)

var buildNumbers = userNumbers{kind: "builds", build: true, counter: configDir + "/build-uid", folders: buildsDir + "/*", first: firstBuildUID, last: lastBuildUID}

// builder is the user that runs the commands of an app's Dockerfile. It has nothing of the app.
type builder struct {
	app, user string
	uid, gid  int
}

func (b builder) disk() string { return buildsDir + "/" + b.app + ".img" }

// busyDisk is the name while a build works on it. One that is left over is worth nothing: a cache that is full or half written breaks
// all later builds.
func (b builder) busyDisk() string { return buildsDir + "/" + b.app + ".busy" }

func (b builder) runtimeDir() string { return "/run/user/" + strconv.Itoa(b.uid) }

func findBuilder(app string) (builder, error) {
	b := builder{app: app, user: "b_" + app}
	u, err := user.Lookup(b.user)
	if _, missing := errors.AsType[user.UnknownUserError](err); missing {
		return b, proto.Errorf("not_found", "there is no user for builds of %s", app)
	}
	if err != nil {
		return b, err
	}
	uid, err1 := strconv.Atoi(u.Uid)
	gid, err2 := strconv.Atoi(u.Gid)
	if err1 != nil || err2 != nil || !buildNumbers.gives(uid) || u.HomeDir != buildsDir+"/"+app {
		return b, proto.Errorf("conflict", "the system user %s exists but does not belong to a build", b.user)
	}
	b.uid, b.gid = uid, gid
	return b, nil
}

// makeBuilder also loads the network rules, every time: a build without them could reach every service of this server.
func (a *Agent) makeBuilder(ctx context.Context, app string) (builder, error) {
	b, err := findBuilder(app)
	if isNotFound(err) {
		if err := a.createBuilder(ctx, b); err != nil {
			return b, fmt.Errorf("create the user for builds: %w", err)
		}
		b, err = findBuilder(app)
	}
	if err != nil {
		return b, err
	}
	if err := b.giveSubIDs(ctx); err != nil {
		return b, fmt.Errorf("give %s its sub-IDs: %w", b.user, err)
	}
	unlock, err := a.lockLocalPorts(ctx)
	if err != nil {
		return b, err
	}
	defer unlock()
	return b, syncLocalPorts(ctx)
}

func (a *Agent) createBuilder(ctx context.Context, b builder) error {
	unlock, err := a.locks.lock(ctx, "stack-units")
	if err != nil {
		return err
	}
	defer unlock()
	if err := os.MkdirAll(buildsDir, 0o700); err != nil {
		return err
	}
	return buildNumbers.addUser(ctx, b.user, buildsDir+"/"+b.app, "BulwarkCP build")
}

func (b builder) subIDSpan() string {
	first := firstBuildSubID + (b.uid-firstBuildUID)%buildSubIDRanges*stackSubIDs
	return fmt.Sprintf("%d-%d", first, first+stackSubIDs-1)
}

func (b builder) giveSubIDs(ctx context.Context) error {
	var args []string
	for file, flag := range map[string]string{"/etc/subuid": "--add-subuids", "/etc/subgid": "--add-subgids"} {
		if _, _, err := subIDs(file, b.user); err != nil {
			args = append(args, flag, b.subIDSpan())
		}
	}
	if len(args) == 0 {
		return nil
	}
	_, err := exec.Run(ctx, exec.Cmd{Bin: exec.Usermod, Args: append(args, "--", b.user)})
	return err
}

// removeBuilder ends a build of the app and deletes what it kept. It is no error when there is nothing.
func (a *Agent) removeBuilder(ctx context.Context, app string) error {
	if err := a.builds.end(ctx, app); err != nil {
		return err
	}
	b, err := findBuilder(app)
	missing := isNotFound(err)
	if err != nil && !missing {
		return err
	}
	if err := errors.Join(discardBuild(b.busyDisk()), discardBuild(b.disk())); err != nil {
		return fmt.Errorf("delete the disk for builds: %w", err)
	}
	if missing {
		return nil
	}
	return a.releaseTenant(ctx, b.user, func() error {
		_, err := exec.Run(ctx, exec.Cmd{Bin: exec.Userdel, Args: []string{"--", b.user}})
		return err
	})
}

func discardBuild(path string) error {
	if !exists(path) { // the folder may be missing, too
		return nil
	}
	return fsx.Discard(path)
}

// takeDisk gives a build the disk with the cache of the last one, or a new one. All of its room is taken from the server now, so that no
// build can fill the disk of the server later. What a build deletes goes back at once (discard). If others take it, the build may fail.
func (b builder) takeDisk(ctx context.Context, size int64) error {
	if err := discardBuild(b.busyDisk()); err != nil {
		return err
	}
	before, _ := b.sizeOfDisk()
	kept := before == size
	if kept {
		if err := renameBuild(b.disk(), b.busyDisk()); err != nil {
			return err
		}
	} else if err := discardBuild(b.disk()); err != nil {
		return err
	}
	// Again for a kept one: giveDisk has given its unused room back.
	if err := fsx.Allocate(b.busyDisk(), size); err != nil {
		return errors.Join(err, discardBuild(b.busyDisk()))
	}
	if kept {
		return nil
	}
	// nodiscard: mkfs would give the room back at once.
	_, err := exec.Run(ctx, exec.Cmd{Bin: exec.MkfsExt4, Args: []string{
		"-q", "-F", "-m", "0", "-O", "^has_journal", "-E", fmt.Sprintf("nodiscard,root_owner=%d:%d", b.uid, b.gid), b.busyDisk(),
	}})
	if err != nil {
		return errors.Join(fmt.Errorf("make the disk for the build: %w", err), discardBuild(b.busyDisk()))
	}
	return nil
}

// giveDisk keeps the cache of a build that succeeded, but not the room that the cache doesn't need.
func (b builder) giveDisk(ctx context.Context, succeeded bool) error {
	if !succeeded {
		return discardBuild(b.busyDisk())
	}
	if err := b.releaseRoom(ctx); err != nil {
		progress(ctx, "The room that the cache of the build doesn't need could not be given back: %v", err)
	}
	return renameBuild(b.busyDisk(), b.disk())
}

const (
	loopPoll     = 50 * time.Millisecond
	loopPatience = 10 * time.Second
)

// releaseRoom waits for the kernel, which lets go of the disk a moment after the unit has ended.
func (b builder) releaseRoom(ctx context.Context) error {
	for deadline := time.Now().Add(loopPatience); ; {
		used, err := loopUses("/sys/block", b.busyDisk())
		if err != nil {
			return err
		}
		if !used {
			return fsx.Release(b.busyDisk())
		}
		if time.Now().After(deadline) {
			return errors.New("the disk is still in use")
		}
		if err := sleep(ctx, loopPoll); err != nil {
			return err
		}
	}
}

// loopUses tells whether a loop device has the file.
func loopUses(devices, file string) (bool, error) {
	list, err := filepath.Glob(devices + "/loop*/loop/backing_file")
	if err != nil {
		return false, err
	}
	for _, name := range list {
		backing, err := os.ReadFile(name)
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, unix.ENXIO) { // it was let go just now
			continue
		}
		if err != nil {
			return false, err
		}
		if strings.TrimSpace(string(backing)) == file {
			return true, nil
		}
	}
	return false, nil
}

// sizeOfDisk returns the size of the kept disk and how much of it takes room of the server. 0: there is none.
func (b builder) sizeOfDisk() (size, allocated int64) {
	var st unix.Stat_t
	if err := unix.Lstat(b.disk(), &st); err != nil || st.Mode&unix.S_IFMT != unix.S_IFREG {
		return 0, 0
	}
	return st.Size, st.Blocks * 512
}

func renameBuild(from, to string) error {
	root, err := os.OpenRoot(buildsDir)
	if err != nil {
		return err
	}
	defer root.Close()
	return root.Rename(strings.TrimPrefix(from, buildsDir+"/"), strings.TrimPrefix(to, buildsDir+"/"))
}

// sweepBuilds deletes what an agent that died has left. Without builds there is no folder and nothing to do.
func (a *Agent) sweepBuilds(ctx context.Context, audit *slog.Logger) {
	entries, err := os.ReadDir(buildsDir)
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	if err == nil {
		err = a.sweepBuildFiles(ctx, entries)
	}
	if err != nil && ctx.Err() == nil {
		audit.Error("delete what earlier builds left", "error", clipText(err.Error()))
	}
}

func (a *Agent) sweepBuildFiles(ctx context.Context, entries []fs.DirEntry) error {
	_, release, err := a.builds.take(ctx, "") // its context ends with release, and the locks below need one that goes on
	if err != nil {
		return nil //nolint:nilerr // a new build has begun, which clears its own disk
	}
	err = exec.Stop(buildUnit)
	if err == nil {
		for _, e := range entries {
			if strings.HasSuffix(e.Name(), ".busy") {
				err = errors.Join(err, discardBuild(buildsDir+"/"+e.Name()))
			}
		}
	}
	release()
	if err != nil {
		return err
	}
	apps, err := orphanedBuilds(entries)
	for _, app := range apps {
		err = errors.Join(err, a.sweepBuilder(ctx, app))
	}
	return err
}

// sweepBuilder looks again under the lock: a stack of this name may have been made since.
func (a *Agent) sweepBuilder(ctx context.Context, app string) error {
	unlock, err := a.locks.lock(ctx, "stack:"+app)
	if err != nil {
		return err
	}
	defer unlock()
	if _, err := findStack(app); !isNotFound(err) {
		return err
	}
	return a.removeBuilder(ctx, app)
}

// orphanedBuilds lists the apps whose stack is gone.
func orphanedBuilds(entries []fs.DirEntry) (apps []string, err error) {
	all, err := tenants()
	if err != nil {
		return nil, err
	}
	stacks, seen := map[string]bool{}, map[string]bool{}
	for _, t := range all {
		stacks[strings.TrimPrefix(t.name, "c_")] = stacks[strings.TrimPrefix(t.name, "c_")] || t.stack
	}
	add := func(app string) {
		if !stacks[app] && !seen[app] {
			seen[app] = true
			apps = append(apps, app)
		}
	}
	for _, t := range all {
		if t.build {
			add(strings.TrimPrefix(t.name, "b_"))
		}
	}
	for _, e := range entries {
		if app, ok := strings.CutSuffix(e.Name(), ".img"); ok {
			add(app)
		}
	}
	return apps, nil
}
