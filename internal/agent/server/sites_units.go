package server

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/render"
)

const (
	appStartTimeout   = 20 * time.Second
	cacheStartTimeout = 5 * time.Second
	startPoll         = 200 * time.Millisecond
)

type unitState struct{ loaded, active, enabled bool }

// siteUnits lists the units of a site in the order they start.
func siteUnits(site string) []string {
	return []string{
		render.SocketUnit(site), render.MainUnit(site), render.FrankenSocketUnit(site), render.FrankenUnit(site),
		render.MemcachedUnit(site), render.RedisUnit(site), render.PageCacheSocketUnit(site), render.MailSocketUnit(site),
	}
}

func unitStates(ctx context.Context, units ...string) (map[string]unitState, error) {
	blocks, err := unitTable(ctx, units, "LoadState", "ActiveState", "SubState", "UnitFileState")
	out := map[string]unitState{}
	for unit, v := range blocks {
		// A unit that crashes over and over counts as active, so that going back starts it again.
		active := v["ActiveState"] == "active" || v["ActiveState"] == "activating"
		out[unit] = unitState{loaded: v["LoadState"] == "loaded", active: active, enabled: v["UnitFileState"] == "enabled"}
	}
	return out, err
}

// unitTable asks systemd about several units at once.
func unitTable(ctx context.Context, units []string, names ...string) (map[string]map[string]string, error) {
	args := append([]string{"show", "--timestamp=unix", "--property=Id," + strings.Join(names, ","), "--"}, units...)
	text, err := exec.Run(ctx, exec.Cmd{Bin: exec.Systemctl, Args: args})
	if err != nil {
		return nil, err
	}
	out := map[string]map[string]string{}
	for block := range strings.SplitSeq(strings.TrimSpace(text), "\n\n") {
		values := parseProperties(block)
		out[values["Id"]] = values
	}
	return out, nil
}

// units brings the processes of the site in line with the written files. noCode: an app has nothing to run yet.
func (c *siteChange) units(ctx context.Context, noCode bool) error {
	name, site := c.site.Name, c.site
	online := !site.Suspended
	main := render.ProcessUnit(site.Site)
	run := map[string]bool{
		render.PHPSocketUnit(site.Site):  online && site.Kind == "php",
		main:                             online && (site.Kind == "php" || site.Kind == "app" && !noCode),
		render.MemcachedUnit(name):       online && site.MemcachedMB > 0,
		render.RedisUnit(name):           online && site.RedisMB > 0,
		render.PageCacheSocketUnit(name): site.PageCache(),
		render.MailSocketUnit(name):      site.SendsMail(),
	}
	var later []string
	if other, files := otherPHP(site.Site); online && site.Kind == "php" && c.before[other[0]].active {
		c.retiring, later = true, slices.Concat(other, files)
	}
	for _, unit := range siteUnits(name) {
		was := c.before[unit]
		if !run[unit] && !slices.Contains(later, unit) && was.loaded && (was.active || was.enabled) {
			c.tx.Dirty = true // undo has something to do even if no file changed
			if err := systemctl(ctx, "disable", "--now", unit); err != nil {
				return err
			}
		}
	}
	if err := c.stopWorkers(ctx); err != nil {
		return err
	}
	for _, path := range c.obsolete {
		if slices.Contains(later, path) {
			continue
		}
		removed, err := c.tx.Remove(path)
		if err != nil {
			return err
		}
		c.changed[path] = removed
	}
	for path, changed := range c.changed {
		if changed && strings.HasPrefix(path, render.UnitDir) {
			if err := systemctl(ctx, "daemon-reload"); err != nil {
				return err
			}
			break
		}
	}
	if err := c.runtimeFolder(); err != nil {
		return err
	}
	if site.Suspended {
		return c.suspend(ctx)
	}
	if err := systemctl(ctx, "enable", "--now", render.IdleTimer); err != nil {
		return err
	}
	if err := c.allowSFTP(); err != nil {
		return err
	}
	for _, unit := range []string{render.MemcachedUnit(name), render.RedisUnit(name)} {
		if !run[unit] {
			continue
		}
		if err := c.startCache(ctx, unit); err != nil {
			return err
		}
	}
	if site.PageCache() {
		if err := c.startPageCacheSocket(ctx); err != nil {
			return err
		}
	}
	if site.SendsMail() {
		if err := c.startMailSocket(ctx); err != nil {
			return err
		}
	}
	switch {
	case !run[main]:
		if site.Kind == "app" && online {
			progress(ctx, "There is no code yet, so the app was not started")
		}
		return nil
	case site.Kind == "php":
		return c.startPHP(ctx, noCode)
	}
	return c.startApp(ctx)
}

// runtimeFolder is root's and sticky, so the site can add sockets but not replace the one nginx uses.
func (c *siteChange) runtimeFolder() error {
	const mode = 0o771 | fs.ModeSticky
	path := c.site.Run()
	if err := ensureFolder(strings.TrimSuffix(render.RunDir, "/"), 0o755, 0, 0); err != nil {
		return err
	}
	if err := ensureFolder(path, mode, 0, c.account.gid); err != nil {
		return err
	}
	st, err := os.Lstat(path)
	if err != nil {
		return err
	}
	owner, ok := st.Sys().(*syscall.Stat_t)
	if ok && owner.Uid == 0 && int(owner.Gid) == c.account.gid && st.Mode() == mode|fs.ModeDir {
		return nil
	}
	return setOwner(path, mode, 0, c.account.gid)
}

func (c *siteChange) startCache(ctx context.Context, unit string) error {
	if c.before[unit].active && !c.changed[render.UnitDir+unit] {
		return nil
	}
	c.tx.Dirty = true
	socket := c.site.Run() + "/memcached.sock"
	if unit == render.RedisUnit(c.site.Name) {
		socket = c.site.Run() + "/redis.sock"
	}
	if err := enableAndRestart(ctx, unit); err != nil {
		return err
	}
	return waitFor(ctx, unit, cacheStartTimeout, func() (bool, error) { return exists(socket), nil })
}

func (c *siteChange) startPageCacheSocket(ctx context.Context) error {
	name, socket := c.site.Name, render.PageCacheSocketUnit(c.site.Name)
	if c.before[socket].active && c.before[socket].enabled && !c.changed[render.UnitDir+socket] {
		return nil
	}
	c.tx.Dirty = true
	if err := systemctl(ctx, "stop", render.PageCacheUnit(name)); err != nil {
		return err
	}
	return enableAndRestart(ctx, socket)
}

// startPHP starts PHP once to prove that its config works. Later the socket starts it when a request comes in.
func (c *siteChange) startPHP(ctx context.Context, noCode bool) error {
	name, site := c.site.Name, c.site.Site
	socket, main, config := render.PHPSocketUnit(site), render.ProcessUnit(site), render.PHPPath(name)
	if c.site.FrankenPHP() {
		config = render.FrankenPath(name)
	}
	if !c.before[socket].active || !c.before[socket].enabled || c.changed[render.UnitDir+socket] {
		c.tx.Dirty = true
		if err := systemctl(ctx, "stop", main, socket); err != nil {
			return err
		}
		if err := os.Remove(c.site.Socket()); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if err := enableAndRestart(ctx, socket); err != nil {
			return err
		}
	} else if c.before[main].enabled == c.site.Fast() && !c.changed[render.UnitDir+main] && !c.changed[config] && !c.changed[render.EnvPath(name)] {
		return nil
	}
	if err := c.startWithServer(ctx, main); err != nil {
		return err
	}
	if noCode && c.site.FrankenPHP() {
		progress(ctx, "There is no code yet, so FrankenPHP starts with the first request after that")
		return nil
	}
	if err := restartPHP(ctx, site); err != nil {
		return err
	}
	if was := c.before[main]; was.loaded && !was.active && !c.site.Fast() { // nobody visits it now: don't keep its memory until the idle timer comes
		return systemctl(ctx, "stop", main)
	}
	return nil
}

// startWithServer is for the PHP that stays ready. The other waits for its socket after a boot.
func (c *siteChange) startWithServer(ctx context.Context, unit string) error {
	if c.before[unit].enabled == c.site.Fast() {
		return nil
	}
	c.tx.Dirty = true
	if c.site.Fast() {
		return systemctl(ctx, "enable", unit)
	}
	return systemctl(ctx, "disable", unit)
}

func restartPHP(ctx context.Context, site ops.Site) error {
	unit := render.ProcessUnit(site)
	_ = systemctl(ctx, "reset-failed", unit)
	if err := systemctl(ctx, "restart", unit); err != nil { // Type=notify: returns once PHP is ready
		return unitError(ctx, unit, "PHP did not start")
	}
	if !render.UsesFrankenPHP(site) {
		return nil
	}
	// FrankenPHP reports that it is ready before a worker script has proved to work.
	socket := render.SiteInput{Site: site}.Socket()
	return waitFor(ctx, unit, frankenStartTimeout, func() (bool, error) { return answersHTTP(ctx, socket), nil })
}

func (c *siteChange) startApp(ctx context.Context) error {
	unit := render.MainUnit(c.site.Name)
	if c.before[unit].active && c.before[unit].enabled && !c.changed[render.UnitDir+unit] && !c.changed[render.EnvPath(c.site.Name)] {
		return nil
	}
	c.tx.Dirty = true
	return startAppUnit(ctx, unit, c.site.Port, c.account.uid)
}

func startAppUnit(ctx context.Context, unit string, port, uid int) error {
	if err := foreignPort(port, uid); err != nil {
		return err
	}
	if err := enableAndRestart(ctx, unit); err != nil {
		return err
	}
	return waitForPort(ctx, unit, port, uid)
}

func waitForPort(ctx context.Context, unit string, port, uid int) error {
	return waitFor(ctx, unit, appStartTimeout, func() (bool, error) {
		owner, used := listener(port)
		return used && owner == uid, foreignPort(port, uid)
	})
}

func foreignPort(port, uid int) error {
	if owner, used := listener(port); used && owner != uid {
		return proto.Errorf("conflict", "port %d is in use by %s", port, portHolder(owner))
	}
	return nil
}

func enableAndRestart(ctx context.Context, unit string) error {
	_ = systemctl(ctx, "reset-failed", unit)
	if err := systemctl(ctx, "enable", unit); err != nil {
		return err
	}
	if err := systemctl(ctx, "restart", unit); err != nil {
		return unitError(ctx, unit, unit+" did not start")
	}
	return nil
}

// waitFor polls until ready, and gives up early when the unit ends.
func waitFor(ctx context.Context, unit string, limit time.Duration, ready func() (bool, error)) error {
	deadline := time.Now().Add(limit)
	for {
		if ok, err := ready(); ok || err != nil {
			return err
		}
		state, err := unitProperties(ctx, unit, "ActiveState")
		if err != nil {
			return err
		}
		if state["ActiveState"] != "active" {
			return unitError(ctx, unit, unit+" stopped right after its start")
		}
		if time.Now().After(deadline) {
			return unitError(ctx, unit, unit+" runs, but does not listen on its port or socket")
		}
		if err := sleep(ctx, startPoll); err != nil {
			return err
		}
	}
}

// sleep ends early with an error when ctx does.
func sleep(ctx context.Context, pause time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(pause):
		return nil
	}
}

// unitError adds what the unit wrote last.
func unitError(ctx context.Context, unit, message string) error {
	lines, err := exec.Run(ctx, exec.Cmd{Bin: exec.Journalctl, Args: []string{
		"--unit=" + unit, "--lines=15", "--output=cat", "--no-pager", "--quiet",
	}})
	if err != nil {
		return errors.Join(errors.New(message), err)
	}
	return proto.Errorf("failed", "%s. Its last messages:\n%s", message, clip(strings.TrimSpace(lines)))
}

// listener finds the user whose program accepts connections on a TCP port. The agent's own network namespace is
// empty, so it asks for the one of process 1.
func listener(port int) (uid int, found bool) {
	tcp, _ := os.ReadFile("/proc/1/net/tcp")
	tcp6, _ := os.ReadFile("/proc/1/net/tcp6")
	return parseListener(string(tcp)+string(tcp6), port)
}

// parseListener prefers root, because several programs can share a port on different addresses.
func parseListener(table string, port int) (uid int, found bool) {
	const listening = "0A"
	for line := range strings.Lines(table) {
		f := strings.Fields(line)
		if len(f) < 8 || f[3] != listening {
			continue
		}
		_, hex, _ := strings.Cut(f[1], ":")
		if p, err := strconv.ParseUint(hex, 16, 16); err != nil || int(p) != port {
			continue
		}
		holder, err := strconv.Atoi(f[7])
		if err != nil {
			continue
		}
		if holder == 0 {
			return 0, true
		}
		if !found {
			uid, found = holder, true
		}
	}
	return uid, found
}

func restartMain(ctx context.Context, site ops.Site) error {
	switch site.Kind {
	case "php":
		return restartPHP(ctx, site)
	case "app":
		account, err := lookupSite(site.Name)
		if err != nil {
			return err
		}
		return startAppUnit(ctx, render.MainUnit(site.Name), site.Port, account.uid)
	}
	return proto.Errorf("invalid", "a %s site has no process of its own", site.Kind)
}

func (a *Agent) SiteRestart(ctx context.Context, in ops.SiteRestartIn) (out ops.SiteRestartOut, err error) {
	unlock, err := a.locks.lock(ctx, "site:"+in.Name)
	if err != nil {
		return out, err
	}
	defer unlock()
	site, err := readSite(in.Name)
	if err != nil {
		return out, err
	}
	if site.Suspended {
		return out, proto.Errorf("conflict", "the site is suspended")
	}
	defer pagesChanged(ctx, site)
	if render.UsesFrankenPHP(site) || site.LockCode { // the code may have changed over SFTP: a script or writable folder is gone
		return out, releaseChanged(ctx, in.Name)
	}
	if site.Kind != "static" || len(site.Workers) == 0 {
		if err := restartMain(ctx, site); err != nil {
			return out, err
		}
	}
	return out, restartWorkers(ctx, site)
}
