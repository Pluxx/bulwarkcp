package server

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/render"
)

var (
	// notExtensions are packages of a PHP version that are programs or for building PHP.
	notExtensions = []string{"cgi", "cli", "common", "dev", "fpm", "litespeed", "phpdbg"}
	// neededExtensions can't be removed: PHP is slow or unusable without them, or the panel's own tools need them.
	neededExtensions = []string{"mbstring", "mysql", "opcache", "pgsql", "readline"}
)

const removalTimeout = 5 * time.Minute

// PHPExtensions lists what the package sources offer for one installed version of PHP.
func (a *Agent) PHPExtensions(ctx context.Context, in ops.PHPExtensionsIn) (out ops.PHPExtensionsOut, err error) {
	sets, err := installedPHP(ctx)
	if err != nil {
		return out, err
	}
	if sets[in.PHP] == nil {
		return out, phpMissing(in.PHP)
	}
	var stdout strings.Builder
	_, err = exec.Run(ctx, exec.Cmd{
		Bin: exec.AptCache, Args: append(slices.Clone(noAptCache), "--names-only", "search", "--", `^php`+strings.ReplaceAll(in.PHP, ".", `\.`)+"-"), Stdout: &stdout,
	})
	out.Extensions = parseExtensions(stdout.String(), in.PHP, sets[in.PHP])
	return out, err
}

func phpMissing(php string) error { return proto.Errorf("not_found", "PHP %s is not installed", php) }

// parseExtensions reads lines such as "php8.4-solr - PHP extension for Apache Solr". Installed ones that no source offers any more are listed, too.
func parseExtensions(text, php string, installed phpSet) []ops.PHPExtension {
	prefix := "php" + php + "-"
	about := map[string]string{}
	for line := range strings.Lines(text) {
		name, description, _ := strings.Cut(strings.TrimSpace(line), " - ")
		if short, ok := strings.CutPrefix(name, prefix); ok && isExtension(short) {
			about[short] = strings.ToValidUTF8(description, "?")
		}
	}
	for name := range installed {
		if short, ok := strings.CutPrefix(name, prefix); ok && isExtension(short) {
			about[short] += ""
		}
	}
	out := make([]ops.PHPExtension, 0, len(about))
	for name, description := range about {
		_, there := installed[prefix+name]
		out = append(out, ops.PHPExtension{Name: name, Description: description, Installed: there, Needed: slices.Contains(neededExtensions, name)})
	}
	slices.SortFunc(out, func(a, b ops.PHPExtension) int { return strings.Compare(a.Name, b.Name) })
	return out
}

func isExtension(name string) bool {
	return !strings.HasSuffix(name, "-dbgsym") && !slices.Contains(notExtensions, name)
}

// PHPExtension installs or removes one. If a site of this version doesn't start with a new extension, it is removed again.
func (a *Agent) PHPExtension(ctx context.Context, in ops.PHPExtensionIn) (out ops.PHPExtensionOut, err error) {
	if !isExtension(in.Name) {
		return out, proto.Errorf("invalid", "%s is no extension of PHP", in.Name)
	}
	if !in.Installed && slices.Contains(neededExtensions, in.Name) {
		return out, proto.Errorf("invalid", "%s is needed by PHP or by the panel", in.Name)
	}
	changed, err := a.changeExtension(ctx, in)
	if err != nil || !changed {
		return out, err
	}
	failed := a.restartPHP(ctx, in.PHP)
	if len(failed) == 0 {
		return out, nil
	}
	if !in.Installed {
		return out, proto.Errorf("failed", "%s was removed, but these sites don't start without it: %s", in.Name, strings.Join(failed, ", "))
	}
	progress(ctx, "Removing %s again, because sites don't start with it", in.Name)
	undo, cancel := context.WithTimeout(context.WithoutCancel(ctx), removalTimeout)
	defer cancel()
	in.Installed = false
	_, undone := a.changeExtension(undo, in)
	a.restartPHP(undo, in.PHP)
	return out, errors.Join(proto.Errorf("failed", "these sites don't start with %s: %s", in.Name, strings.Join(failed, ", ")), undone)
}

func (a *Agent) changeExtension(ctx context.Context, in ops.PHPExtensionIn) (changed bool, err error) {
	unlock, err := a.locks.lock(ctx, "apt")
	if err != nil {
		return false, err
	}
	defer unlock()
	sets, err := installedPHP(ctx)
	if err != nil {
		return false, err
	}
	if sets[in.PHP] == nil {
		return false, phpMissing(in.PHP)
	}
	name := "php" + in.PHP + "-" + in.Name
	if _, there := sets[in.PHP][name]; there == in.Installed {
		return false, nil
	}
	if err := packagesReady(ctx); err != nil {
		return false, err
	}
	if in.Installed {
		if err := aptGet(ctx, "update"); err != nil {
			return false, err
		}
		err = aptGet(ctx, "--no-remove", "install", "--", name)
	} else {
		if err := onlyRemoves(ctx, name); err != nil {
			return false, err
		}
		err = aptGet(ctx, "remove", "--", name)
	}
	if err != nil {
		return false, err
	}
	keepPHP(ctx) // the way back from an update needs exactly the installed packages
	return true, nil
}

// onlyRemoves refuses to take other packages along, such as solr with xml.
func onlyRemoves(ctx context.Context, name string) error {
	var stdout strings.Builder
	_, err := exec.Run(ctx, exec.Cmd{Bin: exec.AptGet, Args: []string{"--simulate", "-o", "Debug::NoLocking=1", "remove", "--", name}, Stdout: &stdout})
	if err != nil {
		return err
	}
	if others := removedWith(stdout.String(), name); len(others) > 0 {
		return proto.Errorf("conflict", "these packages need it, remove them first: %s", strings.Join(others, ", "))
	}
	return nil
}

func removedWith(simulation, name string) (others []string) {
	for line := range strings.Lines(simulation) {
		if f := strings.Fields(line); len(f) > 1 && (f[0] == "Remv" || f[0] == "Purg") && f[1] != name {
			others = append(others, f[1])
		}
	}
	return others
}

// restartPHP restarts the running sites of one version and names those that fail. Idle ones start with their next visit anyway.
func (a *Agent) restartPHP(ctx context.Context, php string) (failed []string) {
	files, _ := filepath.Glob(configDir + "/sites/*.json") // fails only on a bad pattern
	for _, file := range files {
		name := strings.TrimSuffix(filepath.Base(file), ".json")
		site, err := readSite(name)
		if err != nil || site.Kind != "php" || site.PHPVersion != php || site.Suspended || render.UsesFrankenPHP(site) {
			continue
		}
		pids, _ := os.ReadFile(cgroupRoot + "bulwarkcpsite.slice/" + render.SliceUnit(name) + "/" + render.MainUnit(name) + "/cgroup.procs")
		if len(pids) == 0 {
			continue
		}
		if _, err := a.SiteRestart(ctx, ops.SiteRestartIn{Name: name}); err != nil {
			progress(ctx, "%s: %v", name, err)
			failed = append(failed, name)
		}
	}
	return failed
}
