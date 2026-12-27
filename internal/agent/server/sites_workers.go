package server

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/siteops"
	"bulwarkcp/internal/render"
)

const enabledUnits = unitDir + "multi-user.target.wants/"

// steadyAfter is how long a worker has to run before its next end counts as the first one again.
const steadyAfter = 30 * time.Second

// planWorkers resolves the commands as for a schedule. The code of the site may come later, so nothing in its folder is looked at.
func planWorkers(site ops.Site) ([]render.WorkerUnit, error) {
	if !workersRun(site) {
		return nil, nil
	}
	var out []render.WorkerUnit
	for _, w := range site.Workers {
		command, inApp, err := siteops.ResolveCommand(site.Name, phpProgram(site), w.Command)
		if err != nil {
			return nil, fmt.Errorf("worker %s: %w", w.Name, err)
		}
		if inApp && !strings.Contains(w.Command[0], "/") {
			return nil, proto.Errorf("invalid", "worker %s: the program %s is not installed. Write ./%[2]s for a file in the app folder", w.Name, w.Command[0])
		}
		out = append(out, render.WorkerUnit{
			Worker: w, Site: site.Name, Exec: command, Path: siteops.SearchPath(), Home: siteops.HomeDir(site.Name),
			Sandbox: siteops.JobSandbox(site.Name), EnvFile: siteops.EnvironmentFile(site.Name),
		})
	}
	return out, nil
}

func workersRun(site ops.Site) bool { return !site.Suspended && !site.Maintenance }

// workerUnits lists the processes that the settings ask for.
func workerUnits(site ops.Site) []string {
	if !workersRun(site) {
		return nil
	}
	var out []string
	for _, w := range site.Workers {
		out = append(out, render.WorkerNames(site.Name, w)...)
	}
	return out
}

// enabledWorkers lists the processes that start with the server. "*" stands for all sites.
func enabledWorkers(site string) ([]string, error) {
	return unitGlob(enabledUnits + render.WorkerInstances(site))
}

func workerFiles(site string) ([]string, error) {
	files, err := unitGlob(unitDir + render.WorkerFiles(site))
	for i, file := range files {
		files[i] = unitDir + file
	}
	return files, err
}

func unitGlob(pattern string) ([]string, error) {
	files, err := filepath.Glob(pattern)
	for i, file := range files {
		files[i] = filepath.Base(file)
	}
	return files, err
}

// logUnits are the units that write the log of the app.
func logUnits(site string) []string { return append(siteUnits(site), render.WorkerInstances(site)) }

// stopWorkers ends those that the settings no longer have. It doesn't wait: a process that takes its time would hold up other sites.
func (c *siteChange) stopWorkers(ctx context.Context) error {
	wanted := workerUnits(c.site.Site)
	gone := slices.DeleteFunc(slices.Clone(c.workers), func(unit string) bool {
		return slices.Contains(wanted, unit) || !c.before[unit].loaded
	})
	if len(gone) == 0 {
		return nil
	}
	c.tx.Dirty = true
	if err := systemctl(ctx, append([]string{"disable"}, gone...)...); err != nil {
		return err
	}
	return systemctl(ctx, append([]string{"stop", "--no-block"}, gone...)...)
}

// startWorkers also gives the running ones a new unit or environment. It doesn't wait for them: whether the program works is up to the site.
func (c *siteChange) startWorkers(ctx context.Context) error {
	var start []string
	for _, w := range c.site.WorkerUnits {
		changed := c.changed[unitDir+render.WorkerFile(w.Site, w.Name)] || c.changed[render.EnvPath(w.Site)]
		for _, unit := range render.WorkerNames(w.Site, w.Worker) {
			if changed || !c.before[unit].active || !c.before[unit].enabled {
				start = append(start, unit)
			}
		}
	}
	if len(start) == 0 {
		return nil
	}
	c.tx.Dirty = true
	if err := systemctl(ctx, append([]string{"enable"}, start...)...); err != nil {
		return err
	}
	return launchWorkers(ctx, start)
}

// undoWorkers brings back those of before. The files are the old ones again.
func (c *siteChange) undoWorkers(ctx context.Context) error {
	var again []string
	for _, unit := range c.workers {
		if c.before[unit].enabled {
			again = append(again, unit)
		}
	}
	if len(again) == 0 {
		return nil
	}
	return errors.Join(systemctl(ctx, append([]string{"enable"}, again...)...), launchWorkers(ctx, again))
}

// dropNewWorkers comes before the files of before are back, because systemd needs the unit to switch it off.
func (c *siteChange) dropNewWorkers(ctx context.Context) {
	fresh := slices.DeleteFunc(slices.Clone(c.workers), func(unit string) bool { return c.before[unit].enabled })
	if len(fresh) > 0 { // fails if they were never written
		_ = systemctl(ctx, append([]string{"disable"}, fresh...)...)
		_ = systemctl(ctx, append([]string{"stop", "--no-block"}, fresh...)...)
	}
}

// endWorkers switches off all workers of a site and waits for them, all at once because each may take its time.
func endWorkers(ctx context.Context, site string) error {
	units, err := enabledWorkers(site)
	if err != nil || len(units) == 0 {
		return err
	}
	states, err := unitStates(ctx, units...)
	if err != nil {
		return err
	}
	units = slices.DeleteFunc(units, func(unit string) bool { return !states[unit].loaded })
	if len(units) == 0 {
		return nil
	}
	return systemctl(ctx, append([]string{"disable", "--now"}, units...)...)
}

func launchWorkers(ctx context.Context, units []string) error {
	_ = systemctl(ctx, append([]string{"reset-failed"}, units...)...) // starts the count of the pauses anew
	return systemctl(ctx, append([]string{"restart", "--no-block"}, units...)...)
}

// restartWorkers lets them load new code.
func restartWorkers(ctx context.Context, site ops.Site) error {
	units := workerUnits(site)
	if len(units) == 0 {
		return nil
	}
	if err := launchWorkers(ctx, units); err != nil {
		return fmt.Errorf("restart the workers: %w", err)
	}
	return nil
}

// forgiveWorkers makes the pause before the next start short again for workers that run. systemd counts every end until somebody
// resets it, also those of a worker that stops itself once an hour.
func forgiveWorkers(ctx context.Context, now time.Time) error {
	units, err := enabledWorkers("*")
	if err != nil || len(units) == 0 {
		return err
	}
	table, err := unitTable(ctx, units, "ActiveState", "ActiveEnterTimestamp", "NRestarts")
	if err != nil {
		return err
	}
	steady := slices.DeleteFunc(units, func(unit string) bool { return !isSteady(table[unit], now) })
	if len(steady) == 0 {
		return nil
	}
	return systemctl(ctx, append([]string{"reset-failed"}, steady...)...)
}

func isSteady(state map[string]string, now time.Time) bool {
	restarts, _ := strconv.Atoi(state["NRestarts"])
	started, err := strconv.ParseInt(strings.TrimPrefix(state["ActiveEnterTimestamp"], "@"), 10, 64)
	return err == nil && restarts > 0 && state["ActiveState"] == "active" && now.Sub(time.Unix(started, 0)) >= steadyAfter
}
