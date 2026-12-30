package server

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"golang.org/x/sys/unix"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/fsx"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/coding"
)

const (
	codingLock = "coding"
	// codingFreeMB stays free after a tool is unpacked.
	codingFreeMB = 2048
)

func (a *Agent) CodingToolInstall(ctx context.Context, in ops.CodingToolInstallIn) (out ops.CodingToolInstallOut, err error) {
	tool, _ := coding.Find(in.Tool)
	if tool.ID == coding.Shell {
		return out, nil // bash is always there
	}
	unlock, err := a.locks.lock(ctx, "coding-tool:"+tool.ID)
	if err != nil {
		return out, err
	}
	defer unlock()
	if err := codingRoom(tool); err != nil {
		return out, err
	}
	if !tool.Unpacked() {
		return out, a.installApt(ctx, tool.ID)
	}
	return out, installUnpacked(ctx, tool)
}

// codingRoom counts the archive as well, which lies next to the unpacked files for a while.
func codingRoom(tool coding.Tool) error {
	var disk unix.Statfs_t
	if err := unix.Statfs("/opt", &disk); err != nil {
		return err
	}
	free := disk.Bavail * uint64(disk.Bsize) >> 20                 //nolint:gosec // never negative
	if need := tool.DiskMB*2 + codingFreeMB; free < uint64(need) { //nolint:gosec // our own numbers
		return proto.Errorf("conflict", "%s needs %d MB of free disk space for its installation, so that 2 GB stay free, and there are %d MB", tool.Name, need, free)
	}
	return nil
}

// toolRelease is the newest version of a tool, not downloaded yet.
type toolRelease struct {
	version string
	// install puts it into an empty folder.
	install func(target string) error
}

func newestTool(ctx context.Context, tool coding.Tool, dir string) (toolRelease, error) {
	if tool.Direct != nil {
		return newestDirect(ctx, tool, dir)
	}
	if tool.Github != nil {
		return newestGithub(ctx, tool, dir, runtime.GOARCH)
	}
	if tool.Python != nil {
		return newestPython(ctx, tool, dir, runtime.GOARCH)
	}
	build, ok := tool.Npm.Builds[runtime.GOARCH]
	if !ok {
		return toolRelease{}, noBuild(tool)
	}
	name := build.Package
	if build.Baseline != "" && !hasAVX2() {
		name = build.Baseline
	}
	version, err := npmNewest(ctx, dir, name, build.Suffix)
	return toolRelease{version, func(target string) error {
		archive, err := npmDownload(ctx, dir, name, version+build.Suffix, tool.Npm.MaxMB)
		if err != nil {
			return err
		}
		return unpackRelease(ctx, archive, target, tool.Npm.Strip)
	}}, err
}

func noBuild(tool coding.Tool) error {
	return proto.Errorf("conflict", "%s has no version for this processor", tool.Name)
}

func newestDirect(ctx context.Context, tool coding.Tool, dir string) (toolRelease, error) {
	manifest, ok := tool.Direct.Manifests[runtime.GOARCH]
	if !ok {
		return toolRelease{}, noBuild(tool)
	}
	data, err := downloadBytes(ctx, manifest, filepath.Join(dir, "manifest.json"))
	if err != nil {
		return toolRelease{}, err
	}
	version, address, sum, err := toolManifest(data, tool.Direct.Files)
	if err != nil {
		return toolRelease{}, fmt.Errorf("%s: %w", tool.Name, err)
	}
	return toolRelease{version, func(target string) error {
		archive, folder := filepath.Join(dir, "package.tgz"), target+"/bin"
		if err := download(ctx, address, archive, tool.Direct.MaxMB); err != nil {
			return err
		}
		if err := checkIntegrity(archive, "sha512-"+base64.StdEncoding.EncodeToString(sum)); err != nil {
			return err
		}
		if err := os.Mkdir(folder, 0o755); err != nil {
			return err
		}
		return unpackRelease(ctx, archive, folder, 0)
	}}, nil
}

// toolManifest lets the vendor's server name only a finished version from its usual place.
func toolManifest(data []byte, files string) (version, address string, sum []byte, err error) {
	var m struct{ Version, URL, SHA512 string }
	if err := json.Unmarshal(data, &m); err != nil {
		return "", "", nil, err
	}
	sum, err = hex.DecodeString(m.SHA512)
	if err != nil || len(sum) != 64 || !finishedVersion.MatchString(m.Version) || !strings.HasPrefix(m.URL, files) {
		return "", "", nil, errors.New("its server describes the newest version in an unexpected way")
	}
	return m.Version, m.URL, sum, nil
}

func installUnpacked(ctx context.Context, tool coding.Tool) (err error) {
	base := coding.ToolsDir + tool.ID
	if err := os.MkdirAll(base, 0o755); err != nil {
		return err
	}
	if err := dropUnfinished(base, ".new-"); err != nil {
		return err
	}
	dir, err := os.MkdirTemp(base, ".new-") // not in /tmp, which can be in memory
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	if err := os.Chmod(dir, 0o755); err != nil { //nolint:gosec,forbidigo // a new folder of root; the first start in it is as another user
		return err
	}
	newest, err := newestTool(ctx, tool, dir)
	if err != nil {
		return err
	}
	version, current := newest.version, unpackedVersion(tool)
	if current == version {
		progress(ctx, "%s %s is the newest version already", tool.Name, version)
		return nil
	}
	if current != "" && olderVersion(version, current) {
		return fmt.Errorf("the newest version of %s is said to be %s, which is older than the installed %s", tool.Name, version, current)
	}
	progress(ctx, "Downloading %s %s", tool.Name, version)
	target := filepath.Join(base, version)       // already its final place, because a Python knows its own
	if err := os.RemoveAll(target); err != nil { // left from an installation that was cut off
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.RemoveAll(target))
		}
	}()
	if err := os.Mkdir(target, 0o755); err != nil {
		return err
	}
	if err := newest.install(target); err != nil {
		return err
	}
	if err := tryTool(ctx, tool, target); err != nil {
		return err
	}
	if err := switchTool(base, version); err != nil {
		return err
	}
	if err := dropOtherVersions(base, version); err != nil { // the new one is in use already, so this is no failure
		progress(ctx, "An old version of %s could not be deleted: %v", tool.Name, err)
	}
	return nil
}

// dropUnfinished deletes what an installation left that was cut off. The caller holds the lock of these installations.
func dropUnfinished(base, prefix string) error {
	left, err := filepath.Glob(filepath.Join(base, prefix+"*"))
	for _, dir := range left {
		err = errors.Join(err, os.RemoveAll(dir))
	}
	return err
}

func tryTool(ctx context.Context, tool coding.Tool, target string) error {
	program := filepath.Join(target, strings.TrimPrefix(toolProgram(tool), coding.ToolsDir+tool.ID+"/current/"))
	st, err := os.Lstat(program)
	if err != nil || !st.Mode().IsRegular() || st.Mode()&0o111 == 0 {
		return fmt.Errorf("the package of %s has no program where it is expected", tool.Name)
	}
	if _, err := exec.Host(ctx, exec.Cmd{Bin: exec.Env, Args: []string{"HOME=/tmp", program, "--version"}}, "DynamicUser=yes", "PrivateNetwork=yes", "ProtectHome=yes", "MemoryMax=1G", "RuntimeMaxSec=60"); err != nil {
		return fmt.Errorf("the new %s does not start: %w", tool.Name, err)
	}
	return nil
}

// switchTool lets new consoles use this version. Those that run keep the files of the old one open, also after dropOtherVersions.
func switchTool(base, version string) error {
	next := filepath.Join(base, ".link")
	if err := os.Remove(next); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.Symlink(version, next); err != nil {
		return err
	}
	return os.Rename(next, filepath.Join(base, "current")) //nolint:forbidigo // a link in a folder of root
}

func dropOtherVersions(base, version string) error {
	entries, err := os.ReadDir(base)
	for _, e := range entries {
		if e.IsDir() && e.Name() != version && !strings.HasPrefix(e.Name(), ".new-") {
			err = errors.Join(err, os.RemoveAll(filepath.Join(base, e.Name())))
		}
	}
	return err
}

// toolProgram is the first absolute path of the command; words before it set variables.
func toolProgram(tool coding.Tool) string {
	for _, word := range tool.Command {
		if filepath.IsAbs(word) {
			return word
		}
	}
	return ""
}

// unpackedVersion is empty when the tool isn't there.
func unpackedVersion(tool coding.Tool) string {
	version, _ := os.Readlink(coding.ToolsDir + tool.ID + "/current")
	return version
}

func toolVersion(ctx context.Context, tool coding.Tool) (string, error) {
	if tool.ID == coding.Shell || !toolInstalled(tool) {
		return "", nil
	}
	if tool.Unpacked() {
		return unpackedVersion(tool), nil
	}
	text, err := exec.Run(ctx, exec.Cmd{Bin: exec.DpkgQuery, Args: []string{"--show", "--showformat=${Version}", "--", tool.ID}})
	version, _, _ := strings.Cut(strings.TrimSpace(text), "-")
	return version, err
}

func toolInstalled(tool coding.Tool) bool { return exists(toolProgram(tool)) }

func (a *Agent) CodingToolRemove(ctx context.Context, in ops.CodingToolRemoveIn) (out ops.CodingToolRemoveOut, err error) {
	tool, _ := coding.Find(in.Tool)
	if tool.ID == coding.Shell {
		return out, proto.Errorf("invalid", "the shell belongs to the system")
	}
	unlock, err := a.locks.lock(ctx, "coding-tool:"+tool.ID)
	if err != nil {
		return out, err
	}
	defer unlock()
	if tool.Unpacked() {
		return out, os.RemoveAll(coding.ToolsDir + tool.ID)
	}
	return out, a.removeApt(ctx, tool.ID)
}

// removeApt also forgets the repository, so that apt no longer asks its server.
func (a *Agent) removeApt(ctx context.Context, name string) error {
	unlock, err := a.locks.lock(ctx, "apt")
	if err != nil {
		return err
	}
	defer unlock()
	if err := packagesReady(ctx); err != nil {
		return err
	}
	if err := aptGet(ctx, "purge", "--", name); err != nil {
		return err
	}
	var tx fsx.Txn
	for _, file := range repoFiles(name) {
		if _, err := tx.Remove(file); err != nil {
			return errors.Join(err, tx.Rollback())
		}
	}
	tx.Commit()
	return nil
}

func hasAVX2() bool {
	cpu, err := os.ReadFile("/proc/cpuinfo")
	return err == nil && strings.Contains(string(cpu), " avx2")
}
