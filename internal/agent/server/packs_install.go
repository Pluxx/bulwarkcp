package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/fsx"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/packs/protocol"
	"bulwarkcp/internal/render"
)

const (
	packPreference = "/etc/apt/preferences.d/bulwarkcp-packs"
	packHelloTries = 3
	packHelloPause = 2 * time.Second
	packFileTime   = 15 * time.Minute
	packUndoTime   = 5 * time.Minute // also when the caller has gone
)

// packPreferences keep "apt upgrade" away from packs: only the agent looks into a package before it is installed, and goes back when it
// doesn't work. The installed version comes first, so that apt doesn't want to remove it.
const packPreferences = `# Managed by BulwarkCP
Package: bulwarkcp-pack-*
Pin: release a=now
Pin-Priority: 100

Package: bulwarkcp-pack-*
Pin: release *
Pin-Priority: -1
`

func init() { Helpers["pack-install"] = packInstallHelper }

// packRelease is one version in the signed index.
type packRelease struct {
	version, sha256 string
	protocol        int
}

// offeredPack returns the version, or with "" the newest one, that fits this panel, and nil when there is none.
func offeredPack(ctx context.Context, name, version string) (*packRelease, error) {
	if !exists(panelSource) {
		return nil, nil
	}
	suite, err := panelSuite()
	if err != nil {
		return nil, err
	}
	problem, err := panelIndexProblem(ctx, suite)
	if err != nil {
		return nil, err
	}
	if problem != "" {
		return nil, proto.Errorf("failed", "the package index of BulwarkCP can't be used (%s)", problem)
	}
	text, err := exec.Run(ctx, exec.Cmd{
		Bin: exec.AptCache, Args: append(slices.Clone(panelOnly), "show", "--", packPrefix+name), OKExit: map[int]bool{100: true}, // 100: no such package
	})
	if err != nil {
		return nil, err
	}
	return choosePack(parsePackReleases(text, name), version, suite), nil
}

// parsePackReleases keeps the order of apt, newest first.
func parsePackReleases(text, name string) (releases []packRelease) {
	for record := range strings.SplitSeq(text, "\n\n") {
		fields := controlFields(record)
		if fields["Package"] != packPrefix+name || fields["Filename"] == "" || validate.PanelVersion(fields["Version"]) != nil {
			continue
		}
		speaks, err := strconv.Atoi(fields[protocolField])
		if err != nil {
			continue
		}
		releases = append(releases, packRelease{fields["Version"], fields["SHA256"], speaks})
	}
	return releases
}

func choosePack(releases []packRelease, version, suite string) *packRelease {
	for _, r := range releases {
		preview := suite == "stable" && strings.Contains(r.version, "~")
		if fitsPanel(r.protocol) && !preview && (version == "" || r.version == version) {
			return &r
		}
	}
	return nil
}

func newPack(name string) string  { return packsDir + name + "/new.deb" }
func keptPack(name string) string { return packsDir + name + "/installed.deb" }

func ensurePackDir(name string) error { return os.MkdirAll(packsDir+name, 0o700) }

func downloadPack(ctx context.Context, name string, r packRelease) error {
	progress(ctx, "Downloading the pack %s %s", name, r.version)
	if err := ensurePackDir(name); err != nil {
		return err
	}
	return fetchVersion(ctx, packsDir, packPrefix+name, r.version, r.sha256, newPack(name))
}

// packInstallHelper is behind "bulwarkcp pack install", because only root may choose a file.
func packInstallHelper(args []string) error {
	if len(args) != 1 || os.Geteuid() != 0 {
		return errors.New("usage, as root: pack-install <file>")
	}
	ctx, cancel := context.WithTimeout(context.WithValue(context.Background(), logKey{}, func(line string) { fmt.Println(line) }), packFileTime)
	defer cancel()
	unlock, err := lockPackFile(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	if err := noPanelUpdate(); err != nil {
		return err
	}
	name, err := takePackFile(ctx, args[0])
	if err != nil {
		return err
	}
	out, err := installPack(ctx, name)
	if err != nil {
		return err
	}
	fmt.Printf("The pack %s %s is installed.\n", name, out.Version)
	return nil
}

// takePackFile copies a file to where nobody else can change it between the check and the installation.
func takePackFile(ctx context.Context, path string) (name string, err error) {
	data, err := readPackFile(path)
	if err != nil {
		return "", err
	}
	incoming := packsDir + "incoming.deb"
	if err := fsx.WriteFile(incoming, data, 0o600, 0); err != nil {
		return "", err
	}
	defer func() { _ = os.Remove(incoming) }()
	text, err := exec.Run(ctx, exec.Cmd{Bin: exec.DpkgDeb, Args: []string{"--field", incoming, "Package"}})
	if err != nil {
		return "", fmt.Errorf("%s is not a package: %w", path, err)
	}
	name, ok := strings.CutPrefix(strings.TrimSpace(text), packPrefix)
	if !ok || !slices.Contains(packNames, name) {
		return "", fmt.Errorf("%s is not a pack of BulwarkCP", path)
	}
	if err := ensurePackDir(name); err != nil {
		return "", err
	}
	return name, fsx.WriteFile(newPack(name), data, 0o600, 0)
}

func readPackFile(path string) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0) // a pipe would block
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a file", path)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxPackFile+1))
	if err == nil && len(data) > maxPackFile {
		err = fmt.Errorf("%s is too large for a pack", path)
	}
	return data, err
}

// installPack installs what newPack holds, and goes back to what was there when it doesn't answer.
func installPack(ctx context.Context, name string) (out ops.PackInstallOut, err error) {
	defer func() {
		if !errors.Is(err, exec.ErrLeft) { // otherwise the next agent goes on, see settlePack
			err = errors.Join(err, removeIfThere(newPack(name)))
		}
	}()
	m, err := checkPack(ctx, newPack(name), name)
	if err != nil {
		return out, err
	}
	if !fitsPanel(m.Protocol) {
		return out, proto.Errorf("conflict", "the pack %s %s doesn't fit this version of BulwarkCP (protocol %d instead of %d). Update both", name, m.Version, m.Protocol, protocol.Version)
	}
	if out.Previous, err = replaceablePack(ctx, name, m.Version); err != nil {
		return out, err
	}
	if err := preparePack(ctx, name); err != nil {
		return out, err
	}
	progress(ctx, "Installing the pack %s %s", name, m.Version)
	if err = dpkgInstall(ctx, newPack(name)); err == nil {
		err = finishPack(ctx, name, m.Version)
	}
	if errors.Is(err, exec.ErrLeft) {
		return out, err
	}
	if err != nil {
		return out, goBackToPack(ctx, name, m.Version, err)
	}
	out.Version = m.Version
	return out, nil
}

// replaceablePack returns the installed version, which must not be newer.
func replaceablePack(ctx context.Context, name, version string) (previous string, err error) {
	installed, err := installedPack(ctx, name)
	if err != nil {
		return "", err
	}
	if installed == nil { // what may be left of an earlier one is no way back
		return "", removeIfThere(keptPack(name))
	}
	older, err := isNewer(ctx, installed.version, version)
	if err == nil && older {
		err = proto.Errorf("conflict", "version %s is older than the installed %s. Remove the pack first if you really want it", version, installed.version)
	}
	return installed.version, err
}

func preparePack(ctx context.Context, name string) error {
	own, err := ownAddresses(ctx)
	if err != nil {
		return err
	}
	if err := packagesReady(ctx); err != nil {
		return err
	}
	return changePackUnits(ctx, func(tx *fsx.Txn) error {
		if _, err := tx.Write(packPreference, []byte(packPreferences), 0o644, 0); err != nil {
			return err
		}
		return writePackUnits(ctx, tx, name, own)
	})
}

// finishPack keeps the package as the way back of the next update once the pack has answered.
func finishPack(ctx context.Context, name, version string) error {
	if err := startPack(ctx, name, version); err != nil {
		return err
	}
	return os.Rename(newPack(name), keptPack(name)) //nolint:forbidigo // in a folder that only root can enter
}

func dpkgInstall(ctx context.Context, file string) error {
	return runDpkg(ctx, append(slices.Clone(dpkgOptions), "--install", file)...)
}

func runDpkg(ctx context.Context, args ...string) error {
	return patiently(ctx, func() error {
		_, err := exec.HostToEnd(ctx, exec.PackageUnit, exec.Cmd{Bin: exec.Dpkg, Args: args, Log: logLines(ctx), Env: aptEnv})
		return err
	})
}

// startPack opens the socket and asks the pack who it is.
func startPack(ctx context.Context, name, version string) (err error) {
	if err := systemctl(ctx, "enable", "--", render.PackSocketUnit(name)); err != nil {
		return err
	}
	if err := systemctl(ctx, "restart", "--", render.PackSocketUnit(name)); err != nil {
		return err
	}
	for try := 1; ; try++ {
		if err = askPack(ctx, name, version); err == nil || try == packHelloTries {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(packHelloPause):
		}
	}
}

func askPack(ctx context.Context, name, version string) error {
	hello, err := protocol.Client{Socket: render.PackSocket(name)}.Hello(ctx)
	if err != nil {
		return fmt.Errorf("the pack doesn't answer: %w", err)
	}
	if hello.Name != name || hello.Version != version {
		return fmt.Errorf("the pack answers as %q %q instead of %s %s", hello.Name, hello.Version, name, version)
	}
	return nil
}

// goBackToPack puts the previous package back, or removes everything when there was none. It always returns an error: cause, and what
// else went wrong.
func goBackToPack(ctx context.Context, name, failed string, cause error) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), packUndoTime)
	defer cancel()
	progress(ctx, "The pack %s %s doesn't work: %v", name, failed, cause)
	if !exists(keptPack(name)) {
		if err := removePack(ctx, name); err != nil {
			return fmt.Errorf("the pack %s %s doesn't work, and it could not be removed: %w", name, failed, errors.Join(cause, err))
		}
		return proto.Errorf("failed", "the pack %s %s doesn't work and was removed again: %v", name, failed, cause)
	}
	old, err := checkPack(ctx, keptPack(name), name)
	if err == nil {
		err = dpkgInstall(ctx, keptPack(name))
	}
	if err == nil {
		err = startPack(ctx, name, old.Version)
	}
	if err != nil {
		return fmt.Errorf("the pack %s %s doesn't work, and going back failed: %w", name, failed, errors.Join(cause, err))
	}
	return proto.Errorf("failed", "the pack %s %s doesn't work, so version %s is back: %v", name, failed, old.Version, cause)
}

// settlePack ends an installation that was running when the last agent stopped.
func settlePack(ctx context.Context, name string) error {
	if err := exec.WaitFor(ctx, exec.PackageUnit, nil); err != nil {
		return err
	}
	m, err := checkPack(ctx, newPack(name), name)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return errors.Join(err, removeIfThere(newPack(name)))
	}
	installed, err := installedPack(ctx, name)
	if err != nil {
		return err
	}
	if installed == nil || installed.version != m.Version { // dpkg never came to it
		return removeIfThere(newPack(name))
	}
	err = finishPack(ctx, name, m.Version)
	if err == nil || ctx.Err() != nil {
		return errors.Join(err, ctx.Err())
	}
	return errors.Join(goBackToPack(ctx, name, m.Version, err), removeIfThere(newPack(name)))
}

// removePack leaves nothing behind. It can run again after a failure.
func removePack(ctx context.Context, name string) error {
	if err := stopPack(ctx, name); err != nil {
		return err
	}
	installed, err := installedPack(ctx, name)
	if err != nil {
		return err
	}
	if installed == nil {
		return forgetPack(ctx, name)
	}
	if err := packagesReady(ctx); err != nil {
		return err
	}
	progress(ctx, "Removing the pack %s", name)
	if err := runDpkg(ctx, "--force-remove-reinstreq", "--purge", "--", packPrefix+name); err != nil {
		return fmt.Errorf("remove the pack %s: %w", name, err)
	}
	return forgetPack(ctx, name)
}

// forgetPack deletes what the agent has written for a pack whose package is gone.
func forgetPack(ctx context.Context, name string) error {
	if err := errors.Join(removePackUnits(ctx, name), removeIfThere(packServerFile(name)), os.RemoveAll(packsDir+name), os.RemoveAll(render.PackFolder(name))); err != nil {
		return err
	}
	if slices.ContainsFunc(packNames, hasPackUnits) {
		return nil
	}
	return errors.Join(removeIfThere(packPreference), os.RemoveAll(packConfigDir))
}

func removeIfThere(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("delete %s: %w", filepath.Base(path), err)
	}
	return nil
}
