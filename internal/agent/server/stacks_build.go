package server

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"time"

	"golang.org/x/sys/unix"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/siteops"
)

const (
	// buildUnit has a fixed name, so that a new agent can end what the last one left.
	buildUnit = "bulwarkcp-build.service"
	buildRoot = "/srv/build" // where the unit sees its disk, inside an empty /srv
	// buildReserve stays free: sites and databases need the disk of the server, too.
	buildReserve = 2 << 30
	buildTasks   = 512
)

// StackBuild takes the lock of the stack only for the preparation: the app goes on, and can be stopped or changed, while its next release
// is built.
func (a *Agent) StackBuild(ctx context.Context, in ops.StackBuildIn) (out ops.StackBuildOut, err error) {
	if err := buildReady(); err != nil {
		return out, err
	}
	if _, overSSH := siteops.RepositoryHost(in.Repository); overSSH && in.KeyOf == "" {
		return out, proto.Errorf("invalid", "an address of this kind needs the deploy key of a site")
	}
	if _, err := findStack(in.Name); err != nil {
		return out, err
	}
	ctx, release, err := a.builds.take(ctx, in.Name)
	if err != nil {
		return out, err
	}
	defer release()
	if in.Fresh { // first, because its room counts for the new one
		if err := discardBuild((builder{app: in.Name}).disk()); err != nil {
			return out, fmt.Errorf("throw the cache of earlier builds away: %w", err)
		}
	}
	if in.DiskMB, err = buildDisk(in); err != nil {
		return out, err
	}
	s, b, err := a.prepareBuild(ctx, in)
	if err != nil {
		return out, err
	}
	succeeded := false
	defer func() { err = errors.Join(err, b.giveDisk(ctx, succeeded)) }()
	if err := b.takeDisk(ctx, int64(in.DiskMB)<<20); err != nil {
		return out, err
	}
	job := imageBuild{in: in, stack: s, builder: b}
	if out.Commit, err = job.run(ctx); err != nil {
		if errors.Is(context.Cause(ctx), errBuildEnded) {
			return out, proto.Errorf("canceled", "%v", errBuildEnded)
		}
		return out, err
	}
	succeeded = true
	out.ImageID, out.Size = job.image.ID, job.image.Size
	return out, nil
}

func buildReady() error {
	if err := dockerReady(); err != nil {
		return err
	}
	for _, file := range []string{"/usr/libexec/docker/cli-plugins/docker-buildx", "/usr/bin/pasta", exec.MkfsExt4.String()} {
		if !exists(file) {
			return proto.Errorf("conflict", "%s is missing, so nothing can be built here. Install the Docker component again", file)
		}
	}
	return nil
}

func (a *Agent) prepareBuild(ctx context.Context, in ops.StackBuildIn) (s stack, b builder, err error) {
	unlock, err := a.locks.lock(ctx, "stack:"+in.Name)
	if err != nil {
		return s, b, err
	}
	defer unlock()
	if s, err = findStack(in.Name); err != nil { // it may have been deleted meanwhile
		return s, b, err
	}
	if err := checkBuildRoom(in); err != nil {
		return s, b, err
	}
	if err := s.startDaemon(ctx); err != nil {
		return s, b, err
	}
	b, err = a.makeBuilder(ctx, in.Name)
	return s, b, err
}

// smallestBuildDisk in MB is enough for the Go image, the modules and the cache of a usual app.
const smallestBuildDisk = 3072

// buildDisk makes the disk smaller where the server has less room.
func buildDisk(in ops.StackBuildIn) (mb int, err error) {
	kept, allocated := (builder{app: in.Name}).sizeOfDisk()
	free, err := space(parentOf(buildsDir))
	if err != nil {
		return 0, err
	}
	return sizeForBuild(int(kept>>20), in.DiskMB, int((free+allocated-buildReserve)>>20)-roomForImage(in.ImageMB)), nil
}

// sizeForBuild keeps the size of a disk with a cache, because another size loses the cache. Such a disk has given its unused room back, so
// the server may no longer have enough for all of it.
func sizeForBuild(kept, wanted, room int) int {
	if kept >= smallestBuildDisk && kept <= min(wanted, room) {
		return kept
	}
	return fittingDisk(wanted, room)
}

// fittingDisk rounds down to whole GB, so that a little less room doesn't mean another size each time.
func fittingDisk(wanted, room int) int {
	return min(wanted, max(smallestBuildDisk, room/1024*1024))
}

// roomForImage in MB is what an image usually needs. A larger one is refused when it leaves too little room, see loadImage.
func roomForImage(limit int) int { return min(limit, 512) }

// checkBuildRoom refuses before anything starts. A server without memory would end the processes of sites instead.
func checkBuildRoom(in ops.StackBuildIn) error {
	memory, err := readMemory()
	if err != nil {
		return err
	}
	_, allocated := (builder{app: in.Name}).sizeOfDisk() // takeDisk uses it again or deletes it first
	need := []diskNeed{
		{parentOf(buildsDir), int64(in.DiskMB)<<20 - allocated},
		{stacksDir, int64(roomForImage(in.ImageMB)) << 20},
	}
	return errors.Join(enoughMemory(memory.available, int64(in.MemoryMB)<<20), enoughDisk(need))
}

func enoughMemory(available, need int64) error {
	if available < need {
		return proto.Errorf("conflict", "the build may use %d MB of memory, and only %d MB are free. Lower its limit or stop something else first", need>>20, available>>20)
	}
	return nil
}

type diskNeed struct {
	folder string
	bytes  int64
}

// enoughDisk adds up what lands on the same file system.
func enoughDisk(needs []diskNeed) error {
	total := map[uint64]int64{}
	for _, n := range needs {
		var st unix.Stat_t
		if err := unix.Stat(n.folder, &st); err != nil {
			return fmt.Errorf("look at the disk of %s: %w", n.folder, err)
		}
		total[st.Dev] += max(n.bytes, 0)
		free, err := space(n.folder)
		if err != nil {
			return err
		}
		if free-buildReserve < total[st.Dev] {
			return proto.Errorf("conflict", "this needs %d MB on the disk of the server, where %d MB more have to stay free, and only %d MB are free",
				total[st.Dev]>>20, buildReserve>>20, free>>20)
		}
	}
	return nil
}

// parentOf is for a folder that may not exist yet.
func parentOf(folder string) string {
	if exists(folder) {
		return folder
	}
	return "/var/lib"
}

// imageBuild leads the files of a commit through the unit of the build into the Docker of the stack. The agent only connects the ends:
// it reads neither the files nor the image, which strangers have made.
type imageBuild struct {
	in      ops.StackBuildIn
	stack   stack
	builder builder
	image   loadedImage
}

func (j *imageBuild) run(ctx context.Context) (commit string, err error) {
	props, err := fetchProperties(j.in.KeyOf, j.in.KeyOf, j.in.Repository)
	if err != nil {
		return "", err
	}
	progress(ctx, "Fetching %s", j.in.Ref)
	return codeFetch{
		FetchIn: siteops.FetchIn{Repository: j.in.Repository, Ref: j.in.Ref}, props: props, site: j.in.KeyOf, receive: j.build,
	}.run(ctx)
}

// build is successful only if the whole image has arrived: the unit of a canceled build can end without an error.
func (j *imageBuild) build(ctx context.Context, code *os.File) error {
	progress(ctx, "Building the image")
	limit := time.Duration(j.in.Minutes) * time.Minute
	limited, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	log := &buildLog{out: logLines(ctx), left: maxBuildLog}
	r, w, err := os.Pipe()
	if err != nil {
		return err
	}
	built := make(chan error, 1)
	go func() {
		err := j.runUnit(limited, code, w, log.line)
		_ = w.Close()
		built <- err
	}()
	var loadErr error
	watched, stop := watchRoom(limited, stacksDir)
	defer stop()
	j.image, loadErr = j.stack.loadImage(watched, releaseImage(j.in.Name, j.in.Number), int64(j.in.ImageMB)<<20, r)
	_ = r.Close() // ends a build whose image was refused
	buildErr := <-built
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case limited.Err() != nil:
		return proto.Errorf("failed", "the build was ended, because it took longer than %d minutes", j.in.Minutes)
	case errors.Is(context.Cause(watched), errDiskFull):
		return imageLeftNoRoom()
	case loadErr != nil && !errors.Is(loadErr, errImageCut):
		return loadErr
	case buildErr != nil || loadErr != nil:
		log.end()
		return log.explain(j.in, buildErr)
	}
	return nil
}

func (j *imageBuild) runUnit(ctx context.Context, code, image *os.File, log func(string)) error {
	_, err := exec.HostAs(ctx, buildUnit, exec.Cmd{
		Bin: exec.Self, Args: []string{"stack-build", releaseImage(j.in.Name, j.in.Number), j.in.Folder, j.in.Dockerfile, j.in.Package},
		User: j.builder.user, Stdin: code, Stdout: image, Log: log,
		Env: []string{"HOME=" + j.builder.runtimeDir(), "XDG_RUNTIME_DIR=" + j.builder.runtimeDir()},
	}, j.builder.confinement(j.in)...)
	return err
}

// confinement: rootless Docker needs setuid programs and namespaces, so nothing here may turn on NoNewPrivileges. pasta works only below
// /run/user, where its AppArmor profile lets it. What the unit starts can't outlive it, nor the agent.
func (b builder) confinement(in ops.StackBuildIn) []string {
	const small = "nr_inodes=10k"
	open := func(folder string) string { return folder + ":size=64M,mode=1777," + small }
	return []string{
		"BindsTo=bulwarkcp-agent.service", "After=bulwarkcp-agent.service",
		"MountImages=" + b.busyDisk() + ":" + buildRoot + ":root:nosuid,nodev,noatime,discard",
		"ProtectSystem=strict", "PrivateIPC=yes", "DevicePolicy=closed", "DeviceAllow=/dev/net/tun rw",
		"InaccessiblePaths=/home /root -/etc/bulwarkcp -/var/lib/bulwarkcp -/var/log -/var/lib/docker -" + buildsDir,
		"TemporaryFileSystem=/srv:ro /run:ro,mode=0755 " + open("/tmp") + " " + open("/var/tmp") + " " + open("/dev/shm") + " " +
			b.runtimeDir() + ":size=64M,mode=0700," + small + ",uid=" + strconv.Itoa(b.uid) + ",gid=" + strconv.Itoa(b.gid),
		"BindReadOnlyPaths=-/run/systemd/resolve/stub-resolv.conf -/run/systemd/resolve/resolv.conf",
		"CapabilityBoundingSet=CAP_SETUID CAP_SETGID CAP_DAC_OVERRIDE CAP_SYS_ADMIN",
		fmt.Sprintf("MemoryMax=%dM", in.MemoryMB), "MemorySwapMax=0", fmt.Sprintf("TasksMax=%d", buildTasks), "OOMPolicy=continue",
		"CPUQuota=200%", "CPUWeight=20", "IOWeight=20", "Nice=10", "LimitCORE=0", "UMask=0077",
		fmt.Sprintf("RuntimeMaxSec=%d", in.Minutes*60+30), // the agent ends it before, with a reason
	}
}

// releaseImage is what the images of an app are called in the Docker of its stack.
func releaseImage(app string, number int) string {
	return "bulwarkcp/" + app + ":r" + strconv.Itoa(number)
}
