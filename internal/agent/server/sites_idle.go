package server

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"bulwarkcp/internal/render"
)

// idleAfter is how long a site must be quiet before its PHP stops.
const idleAfter = 3 * time.Minute

func init() {
	Helpers["idle"] = func([]string) error {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		return errors.Join(stopIdle(ctx, time.Now()), forgiveWorkers(ctx, time.Now()), tidyPageCaches(ctx, time.Now()), rotateLargeLogs(ctx, render.SitesDir))
	}
}

// largeLog is maxsize in logrotate.tmpl.
const largeLog = 100 << 20

func rotateLargeLogs(ctx context.Context, sites string) error {
	if !hasLargeLog(sites) {
		return nil
	}
	return systemctl(ctx, "start", "--no-block", "logrotate.service")
}

func hasLargeLog(sites string) bool {
	logs, _ := filepath.Glob(sites + "*/logs/*.log") // the pattern is valid
	return slices.ContainsFunc(logs, func(file string) bool {
		log, err := os.Lstat(file)
		return err == nil && log.Size() > largeLog
	})
}

// stopIdle ends PHP masters without workers, so that a quiet site uses no memory. Nothing is lost: systemd keeps the
// socket open, and a request that arrives meanwhile waits there and starts PHP again.
func stopIdle(ctx context.Context, now time.Time) error {
	files, err := filepath.Glob(render.UnitDir + "bulwarkcp-site-*.socket")
	if err != nil {
		return err
	}
	units := []string{render.LDBSocket, render.LDBService}
	for _, f := range files {
		socket := filepath.Base(f)
		units = append(units, socket, strings.TrimSuffix(socket, ".socket")+".service")
	}
	table, err := unitTable(ctx, units, "ActiveState", "SubState", "ActiveEnterTimestamp", "ControlGroup")
	if err != nil {
		return err
	}
	var errs []error
	for i := 0; i < len(units); i += 2 {
		socket, service := units[i], units[i+1]
		switch {
		case table[socket]["ActiveState"] == "failed": // PHP failed too often; give it another chance
			errs = append(errs, systemctl(ctx, "reset-failed", socket, service), systemctl(ctx, "start", socket))
		case isIdle(service, table[service], now):
			fmt.Println("stopping", service)
			errs = append(errs, systemctl(ctx, "stop", service))
		}
	}
	return errors.Join(errs...)
}

func isIdle(service string, state map[string]string, now time.Time) bool {
	started, err := strconv.ParseInt(strings.TrimPrefix(state["ActiveEnterTimestamp"], "@"), 10, 64)
	if err != nil || state["ActiveState"] != "active" || now.Sub(time.Unix(started, 0)) < idleAfter {
		return false
	}
	if site, ok := strings.CutPrefix(strings.TrimSuffix(service, ".service"), "bulwarkcp-site-"); ok {
		site, franken := strings.CutSuffix(site, "-frankenphp")
		log, err := os.Stat(render.SitesDir + site + "/logs/access.log")
		if err == nil && now.Sub(log.ModTime()) < idleAfter {
			return false
		}
		if sockets, err := os.ReadFile(unixSockets); franken && (err != nil || socketInUse(string(sockets), render.RunDir+site+"/frankenphp.sock")) {
			return false // its requests are threads, not processes
		}
		if saved, err := readSite(site); err == nil && render.KeepsPHP(saved) {
			return false
		}
	}
	processes, err := os.ReadFile("/sys/fs/cgroup" + state["ControlGroup"] + "/cgroup.procs")
	return err == nil && state["ControlGroup"] != "" && strings.Count(string(processes), "\n") == 1
}
