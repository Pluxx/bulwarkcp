package server

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/render"
)

const cgroupRoot = "/sys/fs/cgroup/"

func siteCgroup(site, unit string) string {
	return cgroupRoot + "bulwarkcpsite.slice/" + render.SliceUnit(site) + "/" + unit
}

// outdatedSites lists the sites whose running PHP, app or worker, or a library it uses, was replaced on disk. Packages only restart the
// services they bring themselves, so without a restart a busy site keeps the hole that an update closed.
func outdatedSites() []string {
	names := []string{}
	for pattern, unit := range map[string]func(string) string{
		render.PHPPath("*"): render.MainUnit, render.FrankenPath("*"): render.FrankenUnit,
	} {
		files, _ := filepath.Glob(pattern) // fails only on a bad pattern
		for _, file := range files {
			name := strings.TrimSuffix(filepath.Base(file), filepath.Ext(file))
			if runsReplacedPHP(siteCgroup(name, unit(name))) {
				names = append(names, name)
			}
		}
	}
	files, _ := filepath.Glob(configDir + "/sites/*.json")
	for _, file := range files {
		name := strings.TrimSuffix(filepath.Base(file), ".json")
		site, err := readSite(name)
		if err != nil {
			continue
		}
		units := workerUnits(site)
		if site.Kind == "app" {
			units = append(units, render.MainUnit(name))
		}
		if slices.ContainsFunc(units, func(unit string) bool { return runsReplaced(siteCgroup(name, unit), false) }) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// restartOutdated gives them the new version and names those that did not start. Requests that arrive meanwhile wait in the socket, which systemd keeps open.
func (a *Agent) restartOutdated(ctx context.Context) (failed []string, err error) {
	if runsReplacedPHP(cgroupRoot + "system.slice/" + render.LDBService) {
		err = systemctl(ctx, "try-restart", render.LDBService)
	}
	err = errors.Join(err, restartOutdatedServices(ctx))
	failed = []string{}
	for _, name := range outdatedSites() {
		progress(ctx, "Restarting %s, which still runs an old version", name)
		if _, err := a.SiteRestart(ctx, ops.SiteRestartIn{Name: name}); err != nil {
			progress(ctx, "%s: %v", name, err)
			failed = append(failed, name)
		}
	}
	return failed, err
}

// libraryUsers are services that keep an old OpenSSL or C library in use, because its package restarts none of them. The rest,
// such as systemd itself, gets the new one with the next restart of the server.
func libraryUsers() []string {
	units := []string{"nginx.service", "ssh.service", "mariadb.service"}
	clusters, _ := filepath.Glob(cgroupRoot + "system.slice/system-postgresql.slice/postgresql@*.service") // fails only on a bad pattern
	for _, cluster := range clusters {
		units = append(units, "system-postgresql.slice/"+filepath.Base(cluster))
	}
	return units
}

func restartOutdatedServices(ctx context.Context) (err error) {
	for _, path := range libraryUsers() {
		if !runsReplaced(cgroupRoot+"system.slice/"+path, false) {
			continue
		}
		unit := filepath.Base(path)
		if unit == "nginx.service" {
			if broken := testNginx(ctx, ""); broken != nil { // it would not come back
				err = errors.Join(err, broken)
				continue
			}
		}
		progress(ctx, "Restarting %s, which still uses a library that was replaced", strings.TrimSuffix(unit, ".service"))
		err = errors.Join(err, systemctl(ctx, "try-restart", unit))
	}
	return err
}

// The site decides how many processes it starts and how much they map, so both are limited.
const (
	maxServers = 4
	maxMaps    = 4 << 20
)

func runsReplacedPHP(cgroup string) bool { return runsReplaced(cgroup, true) }

func runsReplaced(cgroup string, onlyPHP bool) bool {
	pids, _ := os.ReadFile(cgroup + "/cgroup.procs") // missing: nothing runs
	return slices.ContainsFunc(serverProcesses(strings.Fields(string(pids)), onlyPHP), func(pid string) bool {
		maps, err := os.Open("/proc/" + pid + "/maps")
		if err != nil {
			return false
		}
		defer maps.Close()
		return usesReplacedFile(io.LimitReader(maps, maxMaps))
	})
}

func isPHP(exe string) bool {
	return strings.HasPrefix(exe, "/usr/sbin/php-fpm") || strings.TrimSuffix(exe, " (deleted)") == "/usr/bin/frankenphp"
}

func serverProcesses(pids []string, onlyPHP bool) (servers []string) {
	for _, pid := range pids {
		exe, _ := os.Readlink("/proc/" + pid + "/exe")
		if !onlyPHP || isPHP(exe) {
			servers = append(servers, pid)
		}
		if len(servers) == maxServers {
			break
		}
	}
	return servers
}

// usesReplacedFile looks for deleted programs and libraries among the files a process has mapped.
func usesReplacedFile(maps io.Reader) bool {
	lines := bufio.NewScanner(maps)
	for lines.Scan() {
		fields := strings.Fields(lines.Text())
		if len(fields) == 7 && fields[6] == "(deleted)" && strings.HasPrefix(fields[5], "/usr/") {
			return true
		}
	}
	return false
}
