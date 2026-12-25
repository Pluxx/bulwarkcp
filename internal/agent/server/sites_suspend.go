package server

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"time"

	"bulwarkcp/internal/agent/fsx"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/render"
)

const (
	activeKeys = sshDir + "/keys/"
	// parkedKeys holds the SFTP keys of suspended sites, where sshd doesn't look.
	parkedKeys = sshDir + "/suspended/"
)

// isSuspended reads what site.apply stored. A site that was never applied is not suspended.
func isSuspended(name string) (bool, error) {
	site, err := readSite(name)
	if isNotFound(err) {
		return false, nil
	}
	return site.Suspended, err
}

// notSuspended refuses work that would run the site's code. The caller holds the site's lock.
func notSuspended(name string) error {
	suspended, err := isSuspended(name)
	if err == nil && suspended {
		err = proto.Errorf("conflict", "the site %s is suspended", name)
	}
	return err
}

func cronTimers(site string) ([]string, error) {
	files, err := filepath.Glob(unitDir + "bulwarkcp-cron-" + site + "-*.timer")
	for i, f := range files {
		files[i] = filepath.Base(f)
	}
	return files, err
}

// suspend ends everything that runs as the site, for good: keys and timers go first, so nothing starts again. The panel
// switches the timers on again when it resumes the site.
func (c *siteChange) suspend(ctx context.Context) error {
	name := c.site.Name
	if err := moveFile(&c.tx, activeKeys+siteUser(name), parkedKeys+siteUser(name), c.account.gid); err != nil {
		return err
	}
	for _, timer := range c.timers {
		if was := c.before[timer]; !was.active && !was.enabled {
			continue
		}
		c.tx.Dirty = true
		if err := systemctl(ctx, "disable", "--now", timer); err != nil {
			return err
		}
	}
	// Scheduled commands that run now are in the slice, too.
	if err := systemctl(ctx, "stop", render.SliceUnit(name)); err != nil {
		return err
	}
	for _, unit := range siteUnits(name) {
		_ = systemctl(ctx, "reset-failed", unit) // the idle timer starts failed sockets again; fails when there is nothing to reset
	}
	return endProcesses(ctx, name, c.account.uid)
}

// endProcesses ends what is outside the slice, such as SFTP sessions. A process that hangs in the kernel can't be ended, which
// is no reason to bring the site back online.
func endProcesses(ctx context.Context, name string, uid int) error {
	for deadline := time.Now().Add(2 * killTimeout); time.Now().Before(deadline); {
		killSite(ctx, name)
		left, err := processesOf(func(other int) bool { return other == uid })
		if err != nil || len(left) == 0 {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(startPoll):
		}
	}
	progress(ctx, "Warning: some processes of the site could not be ended yet")
	return nil
}

// allowSFTP brings the keys back that suspend took away.
func (c *siteChange) allowSFTP() error {
	return moveFile(&c.tx, parkedKeys+siteUser(c.site.Name), activeKeys+siteUser(c.site.Name), c.account.gid)
}

func moveFile(tx *fsx.Txn, from, to string, gid int) error {
	data, err := os.ReadFile(from)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := ensureConfigDir(filepath.Dir(to)); err != nil {
		return err
	}
	if _, err := tx.Write(to, data, 0o640, gid); err != nil {
		return err
	}
	_, err = tx.Remove(from)
	return err
}

// unitNames lists all units that a change may touch.
func (c *siteChange) unitNames() []string { return slices.Concat(siteUnits(c.site.Name), c.timers) }
