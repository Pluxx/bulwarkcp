package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/fsx"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/siteops"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/render"
	"bulwarkcp/internal/sshports"
)

// Sites and stacks share the loopback interface. An nftables table of its own, apart from the user's firewall, keeps them
// off each other's ports. It is always rendered from all sites and stacks; see ADR 008.
const (
	// localPortsLock is held from the first change of the table until the state it was rendered from is saved.
	// Lock order: "site:…", nginxLock or "stack:…", "stack-units", then localPortsLock.
	localPortsLock = "local-ports"
	localLockFile  = firewallDir + "/local.lock"
	// stackPortsDir holds what each stack publishes, because the Compose file itself belongs to the stack.
	stackPortsDir = firewallDir + "/stacks"
)

type publishedPort = validate.PublishedPort

// stackPorts is the saved claim of a stack. Its old ports stay closed to others until the new version runs.
type stackPorts struct {
	Current []publishedPort `json:"current"`
	Old     []publishedPort `json:"old,omitempty"`
	// Loopback are those of Current that only this server may reach; nil: saved by a version that didn't know.
	Loopback []publishedPort `json:"loopback"`
	// Open are those of Loopback that the last version offers to everybody until it is replaced.
	Open []publishedPort `json:"open,omitempty"`
	// OldLoopback are those of Old that only this server may reach, as long as the last version may still offer them.
	OldLoopback []publishedPort `json:"old_loopback,omitempty"`
}

// closed lists what the table refuses from outside.
func (p stackPorts) closed() []publishedPort {
	closed := slices.DeleteFunc(slices.Clone(p.Loopback), func(port publishedPort) bool { return slices.Contains(p.Open, port) })
	return append(closed, p.OldLoopback...)
}

// portClaims maps the Linux user of a site or stack to its ports.
type portClaims map[string][]publishedPort

// tenant is a site, a stack, a workspace or the user that builds for a stack, with every user ID its processes can have.
type tenant struct {
	name  string
	stack bool
	build bool
	// workspace is the user of coding agents.
	workspace bool
	uid       int
	extra     []render.UIDRange
}

func (t tenant) String() string {
	if t.build {
		return "the build of the app " + strings.TrimPrefix(t.name, "b_")
	}
	if t.workspace {
		return "the workspace " + strings.TrimPrefix(t.name, "a_")
	}
	if t.stack {
		return "the stack " + strings.TrimPrefix(t.name, "c_")
	}
	return "the site " + strings.TrimPrefix(t.name, "s_")
}

func (t tenant) has(uid int) bool {
	return t.uid == uid || slices.ContainsFunc(t.extra, func(r render.UIDRange) bool { return r.First <= uid && uid <= r.Last })
}

// lockLocalPorts also excludes setup, which is another process.
func (a *Agent) lockLocalPorts(ctx context.Context) (unlock func(), err error) {
	free, err := a.locks.lock(ctx, localPortsLock)
	if err != nil {
		return nil, err
	}
	release, err := lockLocalFile()
	if err != nil {
		free()
		return nil, err
	}
	return func() { release(); free() }, nil
}

func lockLocalFile() (unlock func(), err error) {
	if err := os.MkdirAll(firewallDir, 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(localLockFile, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		f.Close()
		return nil, fmt.Errorf("lock the local port rules: %w", err)
	}
	return func() { f.Close() }, nil
}

// tenants reads /etc/passwd. Name and home folder must both fit, so a person called s_miller is no tenant.
func tenants() ([]tenant, error) {
	passwd, err := os.ReadFile("/etc/passwd")
	if err != nil {
		return nil, err
	}
	subuid, err := os.ReadFile("/etc/subuid")
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	return parseTenants(string(passwd), string(subuid))
}

func parseTenants(passwd, subuid string) ([]tenant, error) {
	var out []tenant
	for line := range strings.Lines(passwd) {
		f := strings.Split(strings.TrimSpace(line), ":")
		if len(f) != 7 {
			continue
		}
		site := strings.HasPrefix(f[0], "s_") && f[5] == render.SitesDir+f[0][2:]
		stack := strings.HasPrefix(f[0], "c_") && f[5] == stacksDir+"/"+f[0][2:]
		build := strings.HasPrefix(f[0], "b_") && f[5] == buildsDir+"/"+f[0][2:]
		workspace := strings.HasPrefix(f[0], "a_") && f[5] == siteops.WorkspaceDir(f[0][2:])
		if !site && !stack && !build && !workspace {
			continue
		}
		uid, err := strconv.Atoi(f[2])
		if err != nil || uid <= 0 {
			return nil, fmt.Errorf("/etc/passwd: %s has the user ID %q", f[0], f[2])
		}
		out = append(out, tenant{name: f[0], stack: stack, build: build, workspace: workspace, uid: uid, extra: subUIDs(subuid, f[0], f[2])})
	}
	return out, nil
}

// subUIDs lists the ranges of a user, who may be named by name or by number. Ranges of real accounts are left out.
func subUIDs(subuid, name, uid string) []render.UIDRange {
	var out []render.UIDRange
	for line := range strings.Lines(subuid) {
		f := strings.Split(strings.TrimSpace(line), ":")
		if len(f) != 3 || f[0] != name && f[0] != uid {
			continue
		}
		first, err1 := strconv.Atoi(f[1])
		count, err2 := strconv.Atoi(f[2])
		if err1 == nil && err2 == nil && first >= 100000 && count > 0 {
			out = append(out, render.UIDRange{First: first, Last: first + count - 1})
		}
	}
	return out
}

// savedClaims reads the ports of every site and stack from their saved states.
func savedClaims() (portClaims, error) {
	claims := portClaims{}
	sites, err := otherSites("")
	if err != nil {
		return nil, err
	}
	for _, s := range sites {
		claims[siteUser(s.Name)] = sitePorts(s)
	}
	files, err := filepath.Glob(stackPortsDir + "/c_*.json")
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".json")
		saved, err := readStackPorts(name)
		if err != nil {
			return nil, err
		}
		claims[name] = joinPortLists(saved.Current, saved.Old)
	}
	return claims, nil
}

func sitePorts(s ops.Site) []publishedPort {
	if s.Kind != "app" {
		return nil // a proxy only points at the port of somebody else
	}
	return []publishedPort{{Protocol: "tcp", Port: s.Port}}
}

func stackPortsFile(username string) string { return stackPortsDir + "/" + username + ".json" }

func readStackPorts(username string) (saved stackPorts, err error) {
	data, err := os.ReadFile(stackPortsFile(username))
	if errors.Is(err, fs.ErrNotExist) {
		return saved, nil
	}
	if err != nil {
		return saved, err
	}
	if err := json.Unmarshal(data, &saved); err != nil {
		return saved, fmt.Errorf("saved ports of %s: %w", username, err)
	}
	return saved, nil
}

func writeStackPorts(tx *fsx.Txn, username string, ports stackPorts) error {
	data, err := json.Marshal(ports)
	if err != nil {
		return err
	}
	if err := ensureConfigDir(stackPortsDir); err != nil {
		return err
	}
	_, err = tx.Write(stackPortsFile(username), append(data, '\n'), 0o600, 0)
	return err
}

func joinPortLists(a, b []publishedPort) []publishedPort {
	out := slices.Clone(a)
	for _, p := range b {
		if !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

// check refuses ports for a user that the server or somebody else has.
func (c portClaims) check(username string, ports []publishedPort) error {
	for _, p := range ports {
		if service, ok := validate.ServicePortIn(p.Port, p.Port); ok {
			return proto.Errorf("conflict", "port %d belongs to %s", p.Port, service.Owner)
		}
		for other, taken := range c {
			if other != username && slices.Contains(taken, p) {
				return proto.Errorf("conflict", "port %d/%s belongs to another site or stack", p.Port, p.Protocol)
			}
		}
	}
	return nil
}

func localPorts(claims portClaims, all []tenant, ssh []int, vpn int) render.LocalPorts {
	out := render.LocalPorts{SSH: ssh, VPN: vpn}
	for _, t := range all {
		ids := append([]render.UIDRange{{First: t.uid, Last: t.uid}}, t.extra...)
		switch {
		case t.build:
			out.Builds = append(out.Builds, ids...)
		case t.workspace:
			out.Workspaces = append(out.Workspaces, t.uid)
		case t.stack:
			out.Stacks = append(out.Stacks, ids...)
		default:
			out.Sites = append(out.Sites, ids...)
		}
		for _, p := range claims[t.name] {
			if _, ok := validate.ServicePortIn(p.Port, p.Port); ok || slices.Contains(ssh, p.Port) || p.Port == vpn {
				continue // saved before these ports were refused: it can't answer, and all others keep their rules
			}
			out.Ports = append(out.Ports, render.OwnedPort{UID: t.uid, Protocol: p.Protocol, Port: p.Port})
		}
	}
	return out
}

// applyClaims writes the table for these claims and loads it. The caller holds the lock and rolls tx back on an error, then
// calls loadLocalPorts. without is a user that is about to be deleted.
func applyClaims(ctx context.Context, tx *fsx.Txn, claims portClaims, without string) error {
	all, err := tenants()
	if err != nil {
		return err
	}
	all = slices.DeleteFunc(all, func(t tenant) bool { return t.name == without })
	ssh, err := knownSSHPorts(ctx)
	if err != nil {
		return err
	}
	vpn, err := vpnPort()
	if err != nil {
		return err
	}
	rules := localPorts(claims, all, ssh, vpn)
	if rules.StorageGID, err = storageGroup(); err != nil {
		return err
	}
	if rules.Reviewer, err = reviewUID(); err != nil {
		return err
	}
	if rules.Loopback, err = loopbackPorts(all, rules.Ports); err != nil {
		return err
	}
	file, err := render.LocalPortsFile(rules)
	if err != nil {
		return err
	}
	if err := writeRendered(tx, file); err != nil {
		return err
	}
	before := sshports.Read()
	if _, err := tx.Write(sshports.File, []byte(sshports.Format(ssh)), 0o644, 0); err != nil {
		return err
	}
	return loadLocalPorts(ctx, slices.DeleteFunc(before, func(p int) bool { return slices.Contains(ssh, p) })...)
}

// loopbackPorts reads the saved states, which the caller has written already. Only ports that the table gives to the stack count.
func loopbackPorts(all []tenant, owned []render.OwnedPort) (out []render.OwnedPort, err error) {
	for _, t := range all {
		if !t.stack {
			continue
		}
		saved, err := readStackPorts(t.name)
		if err != nil {
			return nil, err
		}
		for _, p := range saved.closed() {
			if port := (render.OwnedPort{UID: t.uid, Protocol: p.Protocol, Port: p.Port}); slices.Contains(owned, port) {
				out = append(out, port)
			}
		}
	}
	return out, nil
}

// storageGroup marks the connections of storageNetwork for nftables. No other process of root has this group.
func storageGroup() (int, error) {
	panel, err := panelIdentity()
	return panel.gid, err
}

// loadLocalPorts brings the kernel in line with the file. released are ports that SSH has given up.
func loadLocalPorts(ctx context.Context, released ...int) error {
	rules, err := os.ReadFile(render.LocalPortsPath)
	if errors.Is(err, fs.ErrNotExist) {
		rules, err = []byte("add table inet bulwarkcp_local\ndelete table inet bulwarkcp_local\n"), nil
	}
	if err != nil {
		return err
	}
	if _, err := hostNft(ctx, string(rules), "-f", "-"); err != nil {
		return fmt.Errorf("load the rules for local ports: %w", err)
	}
	loadSSHGuard(ctx, released)
	return nil
}

// updateLocalPorts applies the claims on its own: all of it or nothing.
func updateLocalPorts(ctx context.Context, tx *fsx.Txn, claims portClaims, without string) error {
	if err := applyClaims(ctx, tx, claims, without); err != nil {
		undo, cancel := context.WithTimeout(context.WithoutCancel(ctx), undoTimeout)
		defer cancel()
		return errors.Join(err, tx.Rollback(), loadLocalPorts(undo))
	}
	tx.Commit()
	return nil
}

// syncLocalPorts renders the table from the saved states. The caller holds the lock.
func syncLocalPorts(ctx context.Context) error {
	claims, err := savedClaims()
	if err != nil {
		return err
	}
	return updateLocalPorts(ctx, new(fsx.Txn), claims, "")
}

// claimStackPorts gives the published ports of a Compose project to a stack, before anything of it starts. The ports of its
// last version stay with it until settleStackPorts.
func (a *Agent) claimStackPorts(ctx context.Context, username, compose string) error {
	ports, err := validate.ComposePorts(compose)
	if err != nil {
		return proto.Errorf("invalid", "compose: %v", err)
	}
	loopback, err := validate.ComposeLoopbackPorts(compose)
	if err != nil {
		return proto.Errorf("invalid", "compose: %v", err)
	}
	unlock, err := a.lockLocalPorts(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	claims, err := savedClaims()
	if err != nil {
		return err
	}
	if err := errors.Join(claims.check(username, ports), checkSSHFree(ctx, ports), checkVPNFree(ports)); err != nil {
		return err
	}
	before, err := readStackPorts(username)
	if err != nil {
		return err
	}
	return saveStackPorts(ctx, username, before.next(ports, loopback), claims)
}

// next is the state in which the last version may still run.
func (p stackPorts) next(ports, loopback []publishedPort) stackPorts {
	out := stackPorts{Current: ports, Loopback: append([]publishedPort{}, loopback...)}
	closed := p.closed()
	for _, old := range joinPortLists(p.Current, p.Old) {
		switch {
		case !slices.Contains(ports, old):
			out.Old = append(out.Old, old)
			if slices.Contains(closed, old) {
				out.OldLoopback = append(out.OldLoopback, old)
			}
		case slices.Contains(loopback, old) && !slices.Contains(closed, old):
			out.Open = append(out.Open, old)
		}
	}
	return out
}

// settleStackPorts gives up the ports of the last version. Call it when the new one runs.
func (a *Agent) settleStackPorts(ctx context.Context, username string) error {
	unlock, err := a.lockLocalPorts(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	saved, err := readStackPorts(username)
	if err != nil || len(saved.Old)+len(saved.Open) == 0 {
		return err
	}
	claims, err := savedClaims()
	if err != nil {
		return err
	}
	return saveStackPorts(ctx, username, stackPorts{Current: saved.Current, Loopback: saved.Loopback}, claims)
}

func saveStackPorts(ctx context.Context, username string, ports stackPorts, claims portClaims) error {
	var tx fsx.Txn
	if err := writeStackPorts(&tx, username, ports); err != nil {
		return errors.Join(err, tx.Rollback())
	}
	claims[username] = joinPortLists(ports.Current, ports.Old)
	return updateLocalPorts(ctx, &tx, claims, "")
}

// releaseTenant takes a user out of the table before remove deletes the account, because the next account can get the same
// user ID. No process of the user may be left.
func (a *Agent) releaseTenant(ctx context.Context, username string, remove func() error) error {
	unlock, err := a.lockLocalPorts(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	return releaseLocked(ctx, username, remove)
}

func releaseLocked(ctx context.Context, username string, remove func() error) error {
	claims, err := savedClaims()
	if err != nil {
		return err
	}
	delete(claims, username)
	var tx fsx.Txn
	if _, err := tx.Remove(stackPortsFile(username)); err != nil {
		return err
	}
	if err := updateLocalPorts(ctx, &tx, claims, username); err != nil {
		return err
	}
	if err := remove(); err != nil {
		undo, cancel := context.WithTimeout(context.WithoutCancel(ctx), undoTimeout)
		defer cancel()
		return errors.Join(err, syncLocalPorts(undo))
	}
	return nil
}

// tenantOf finds the site or stack a process belongs to.
func tenantOf(uid int) (t tenant, found bool) {
	all, _ := tenants() // only for error messages
	i := slices.IndexFunc(all, func(t tenant) bool { return t.has(uid) })
	if i < 0 {
		return t, false
	}
	return all[i], true
}

// portHolder names the owner of a process for an error message, so that an admin knows whom to suspend.
func portHolder(uid int) string {
	if t, ok := tenantOf(uid); ok {
		return t.String()
	}
	if u, err := user.LookupId(strconv.Itoa(uid)); err == nil {
		return "the user " + u.Username
	}
	return "the user ID " + strconv.Itoa(uid)
}

// portTaken explains why a service doesn't start: any site can listen on its port while it is stopped.
func portTaken(service string) error {
	port, ok := map[string]int{"mariadb": 3306, "postgresql": 5432, "crowdsec": validate.CrowdSecPort}[service]
	if !ok {
		return nil
	}
	uid, used := listener(port)
	if !used {
		return nil
	}
	if t, ok := tenantOf(uid); ok {
		return proto.Errorf("conflict", "%s can't use its port %d, because %s listens on it; suspend that first", service, port, t)
	}
	return nil
}

// setupLocalPorts runs in the setup helper, also after each upgrade.
func setupLocalPorts(ctx context.Context) error {
	unlock, err := lockLocalFile()
	if err != nil {
		return err
	}
	defer unlock()
	if err := learnLoopbackPorts(ctx); err != nil {
		return err
	}
	if err := syncLocalPorts(ctx); err != nil {
		return err
	}
	return systemctl(ctx, "enable", "--now", render.LocalPortsUnit)
}

// learnLoopbackPorts reads the projects of stacks from versions that didn't save which ports are for this server alone. Without an answer
// the ports stay open, as they were.
func learnLoopbackPorts(ctx context.Context) error {
	all, err := tenants()
	if err != nil {
		return err
	}
	for _, t := range all {
		saved, err := readStackPorts(t.name)
		if err != nil {
			return err
		}
		if !t.stack || saved.Loopback != nil || len(saved.Current) == 0 {
			continue
		}
		s, err := findStack(strings.TrimPrefix(t.name, "c_"))
		if err == nil {
			saved.Loopback, err = s.loopbackInProject(ctx, saved.Current)
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "find out which ports of %s are for this server alone: %v\n", t, err)
			continue
		}
		var tx fsx.Txn
		if err := writeStackPorts(&tx, t.name, saved); err != nil {
			return errors.Join(err, tx.Rollback())
		}
		tx.Commit()
	}
	return nil
}

// loopbackInProject reads as the stack's user, whose file it is.
func (s stack) loopbackInProject(ctx context.Context, current []publishedPort) ([]publishedPort, error) {
	project := &limitedBuffer{max: 1 << 20}
	_, err := exec.Run(ctx, exec.Cmd{Bin: exec.Self, Args: []string{"stack-files", "show"}, User: s.user, Dir: s.home, Stdout: project})
	if err != nil {
		return nil, err
	}
	ports, err := validate.ComposeLoopbackPorts(project.String())
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(append([]publishedPort{}, ports...), func(p publishedPort) bool { return !slices.Contains(current, p) }), nil
}
