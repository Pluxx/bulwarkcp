package server

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/fsx"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/lazyre"
)

// Changed config files are kept.
var dpkgOptions = []string{"--force-confdef", "--force-confold"}

// aptEnv: needrestart only lists services. Restarting them on its own could end the agent in the middle of an operation.
var aptEnv = []string{"DEBIAN_FRONTEND=noninteractive", "NEEDRESTART_MODE=l", "LC_ALL=C.UTF-8", "PATH=/usr/sbin:/usr/bin:/sbin:/bin"}

// noAptCache: apt would write about 100 MB of cache files with every look for updates, even when nothing is new, and need three times the memory.
var noAptCache = []string{"-o", "Dir::Cache::pkgcache=", "-o", "Dir::Cache::srcpkgcache="}

// aptGet runs apt outside the sandbox, because it needs the network, and never stops it halfway: that would leave packages
// unpacked but not configured.
func aptGet(ctx context.Context, args ...string) error {
	options := []string{
		"--yes", "--no-install-recommends", "-o", "DPkg::Lock::Timeout=300", "-o", "APT::Color=0", "-o", "Dpkg::Use-Pty=0",
		"-o", "APT::Update::Error-Mode=any",
	}
	options = append(options, noAptCache...)
	for _, o := range dpkgOptions {
		options = append(options, "-o", "Dpkg::Options::="+o)
	}
	_, err := exec.HostToEnd(ctx, exec.PackageUnit, exec.Cmd{Bin: exec.AptGet, Args: append(options, args...), Log: logLines(ctx), Env: aptEnv})
	var failed *exec.Error
	if errors.As(err, &failed) {
		if m := expiredSource.FindStringSubmatch(failed.Output); m != nil {
			return expiredKey(m[1])
		}
	}
	return err
}

// packagesReady comes before every operation that changes packages. It waits for one that outlived the last agent, and
// repairs what a power cut or a kill left behind: apt refuses all work until then.
func packagesReady(ctx context.Context) error {
	if err := exec.WaitFor(ctx, exec.PackageUnit, logLines(ctx)); err != nil {
		return err
	}
	interrupted, err := dpkgInterrupted(ctx)
	if err != nil || !interrupted {
		return err
	}
	progress(ctx, "An earlier package installation was interrupted. Finishing it with dpkg --configure -a")
	args := append(slices.Clone(dpkgOptions), "--configure", "-a")
	_, err = exec.HostToEnd(ctx, exec.PackageUnit, exec.Cmd{Bin: exec.Dpkg, Args: args, Log: logLines(ctx), Env: aptEnv})
	var failed *exec.Error
	if errors.As(err, &failed) {
		progress(ctx, "dpkg could not finish it alone")
	} else if err != nil {
		return err
	}
	// Cut off while unpacking, some packages have their new version and others don't, which only apt can sort out. It also waits
	// for another program that holds the lock. Nothing is removed for it.
	return aptGet(ctx, "--fix-broken", "--no-remove", "install")
}

func dpkgInterrupted(ctx context.Context) (bool, error) {
	updates, err := os.ReadDir("/var/lib/dpkg/updates")
	if err != nil {
		return false, err
	}
	if slices.ContainsFunc(updates, func(e fs.DirEntry) bool { return strings.Trim(e.Name(), "0123456789") == "" }) {
		return true, nil
	}
	audit, err := exec.Run(ctx, exec.Cmd{Bin: exec.Dpkg, Args: []string{"--audit"}, OKExit: map[int]bool{1: true}})
	return strings.TrimSpace(audit) != "", err
}

// GPG error: https://packages.sury.org/php noble InRelease: The following signatures were invalid: EXPKEYSIG B188E2B695BD4743
var expiredSource = lazyre.New(`GPG error: (\S+) .*EXPKEYSIG`)

func expiredKey(source string) error {
	return proto.Errorf("failed", "the signing key of %s has expired, so its packages can't be trusted. Update BulwarkCP to get the renewed key", source)
}

func (a *Agent) PackageList(ctx context.Context, in ops.PackageListIn) (out ops.PackageListOut, err error) {
	unlock, err := a.locks.lock(ctx, "apt")
	if err != nil {
		return out, err
	}
	defer unlock()
	if in.Refresh {
		if err := packagesReady(ctx); err != nil {
			return out, err
		}
		keepPHP(ctx) // the new list may not have the installed version any more
		if err := aptGet(ctx, "update"); err != nil {
			return out, err
		}
	}
	state := packageState(aptFiles)
	if a.packages.state != state || state == "" {
		if out, err = listUpdates(ctx); err != nil {
			return out, err
		}
		a.packages = packageAnswer{state: state, list: out}
	}
	out = a.packages.list
	out.Packages, out.Held = slices.Clone(out.Packages), slices.Clone(out.Held)
	return out, nil
}

func listUpdates(ctx context.Context) (out ops.PackageListOut, err error) {
	if out.Packages, err = pendingUpdates(ctx); err != nil {
		return out, err
	}
	if out.Held, err = heldPackages(ctx); err != nil || len(out.Held) == 0 {
		return out, err
	}
	waiting, err := heldUpdates(ctx, out.Packages)
	out.Packages = append(out.Packages, waiting...)
	return out, err
}

// packageAnswer saves asking apt again, which takes seconds on a small server, while nothing that it reads has changed.
type packageAnswer struct {
	state string
	list  ops.PackageListOut
}

var aptFiles = []string{
	"/var/lib/dpkg/status", "/var/lib/apt/extended_states", "/var/lib/apt/lists/*_*", "/etc/apt/*", "/etc/apt/*.d/*",
}

// packageState changes with every one of the files. It is empty without any. A look that finds nothing new leaves them as they are.
func packageState(patterns []string) string {
	sum, found := sha256.New(), false
	for _, pattern := range patterns {
		files, _ := filepath.Glob(pattern) // the patterns are valid
		for _, file := range files {
			if info, err := os.Stat(file); err == nil {
				found = true
				_, _ = fmt.Fprintln(sum, file, info.Size(), info.ModTime().UnixNano())
			}
		}
	}
	if !found {
		return ""
	}
	return string(sum.Sum(nil))
}

// pendingUpdates asks for a dry run, so held back and phased packages are left out as in the real upgrade.
func pendingUpdates(ctx context.Context) ([]ops.Package, error) {
	packages, err := simulateUpgrade(ctx)
	if err != nil {
		return nil, err
	}
	return packages, markManaged(ctx, packages)
}

func simulateUpgrade(ctx context.Context, options ...string) ([]ops.Package, error) {
	var stdout strings.Builder
	args := slices.Concat([]string{"--simulate", "-o", "Debug::NoLocking=1", "--with-new-pkgs"}, noAptCache, options)
	if _, err := exec.Run(ctx, exec.Cmd{Bin: exec.AptGet, Args: append(args, "upgrade"), Stdout: &stdout}); err != nil {
		return nil, fmt.Errorf("ask apt for the waiting updates: %w", err)
	}
	return parseSimulation(stdout.String()), nil
}

// managedRepos are the repositories that the panel adds. They publish security fixes together with others and mark neither, so
// the only way to get the first in time is to take every update. PHP can't jump to another minor version, which has packages of its own;
// of Docker and CrowdSec only the newest version gets fixes at all.
var managedRepos = []string{dockerRepo + "ubuntu", dockerRepo + "debian", crowdsecRepo, suryRepo, frankenRepo}

// markManaged counts updates from the panel's repositories as security updates. The simulation doesn't name those reliably.
func markManaged(ctx context.Context, packages []ops.Package) error {
	args := append(slices.Clone(noAptCache), "madison", "--")
	fixed := len(args)
	for _, p := range packages {
		if !p.Security {
			args = append(args, p.Name)
		}
	}
	if len(args) == fixed {
		return nil
	}
	var stdout strings.Builder
	if _, err := exec.Run(ctx, exec.Cmd{Bin: exec.AptCache, Args: args, Stdout: &stdout}); err != nil {
		return fmt.Errorf("find the source of the updates: %w", err)
	}
	managed := managedVersions(stdout.String())
	for i, p := range packages {
		packages[i].Security = p.Security || managed[p.Name+" "+p.Candidate]
	}
	return nil
}

// managedVersions reads lines such as "docker-ce | 5:29.1.0 | https://download.docker.com/linux/ubuntu noble/stable amd64 Packages".
func managedVersions(table string) map[string]bool {
	found := map[string]bool{}
	for line := range strings.Lines(table) {
		columns := strings.Split(line, "|")
		if len(columns) != 3 {
			continue
		}
		uri, _, _ := strings.Cut(strings.TrimSpace(columns[2]), " ")
		if slices.Contains(managedRepos, strings.TrimSuffix(uri, "/")) {
			found[strings.TrimSpace(columns[0])+" "+strings.TrimSpace(columns[1])] = true
		}
	}
	return found
}

// Inst curl [8.5.0-2ubuntu10] (8.5.0-2ubuntu10.6 Ubuntu:24.04/noble-updates, Ubuntu:24.04/noble-security [amd64])
var instLine = lazyre.New(`(?m)^Inst (\S+)(?: \[([^\]]*)\])? \((\S+) ([^)]*)\)`)

func parseSimulation(text string) []ops.Package {
	packages := []ops.Package{}
	for _, m := range instLine.FindAllStringSubmatch(text, -1) {
		packages = append(packages, ops.Package{Name: m[1], Current: m[2], Candidate: m[3], Security: strings.Contains(m[4], "-security")})
	}
	return packages
}

func (a *Agent) PackageUpgrade(ctx context.Context, in ops.PackageUpgradeIn) (out ops.PackageUpgradeOut, err error) {
	if out.PHP, err = a.upgradePackages(ctx, in.SecurityOnly); err != nil {
		if ctx.Err() == nil {
			_, _ = a.restartOutdated(ctx) // some packages may be new already; the first error says more
		}
		return out, err
	}
	out.SitesFailed, err = a.restartOutdated(ctx)
	return out, err
}

func (a *Agent) upgradePackages(ctx context.Context, securityOnly bool) ([]ops.PHPUpdate, error) {
	unlock, err := a.locks.lock(ctx, "apt")
	if err != nil {
		return nil, err
	}
	defer unlock()
	// Glob fails only on a bad pattern.
	authorities, _ := filepath.Glob(caddyCertificates)
	defer func() { // also after a failure, which may come after Docker was replaced
		if err := noNewAuthority(authorities); err != nil {
			progress(ctx, "Warning: %v", err)
		}
		if stale := outdatedStacks(); len(stale) > 0 {
			progress(ctx, "These stacks still run the old Docker version until you restart them: %s", strings.Join(stale, ", "))
		}
	}()
	if err := packagesReady(ctx); err != nil {
		return nil, err
	}
	keepPHP(ctx)
	before, err := installedPHP(ctx)
	if err == nil {
		err = forgetPreviousPHP(before)
	}
	if err != nil {
		return nil, err
	}
	if err := installUpdates(ctx, securityOnly); err != nil {
		return nil, err
	}
	after, err := installedPHP(ctx)
	if err != nil {
		return nil, err
	}
	updates := phpUpdates(before, after)
	var skipped fsx.Txn
	for _, u := range updates {
		if u.From == u.To { // only an extension changed; the version to skip is still the newest
			continue
		}
		if _, err := skipped.Remove(skipPath(u.PHP)); err != nil {
			return nil, errors.Join(err, skipped.Rollback())
		}
	}
	skipped.Commit()
	if len(updates) > 0 {
		keepPHP(ctx)
	}
	return updates, nil
}

func installUpdates(ctx context.Context, securityOnly bool) error {
	if err := aptGet(ctx, "update"); err != nil {
		return err
	}
	if !securityOnly {
		return aptGet(ctx, "--with-new-pkgs", "upgrade")
	}
	packages, err := pendingUpdates(ctx)
	if err != nil {
		return err
	}
	args := []string{"install", "--only-upgrade", "--"}
	fixed := len(args)
	for _, p := range packages {
		if p.Security && p.Current != "" {
			args = append(args, p.Name+"="+p.Candidate)
		}
	}
	if len(args) == fixed {
		progress(ctx, "No security updates pending")
		return nil
	}
	return aptGet(ctx, args...)
}
