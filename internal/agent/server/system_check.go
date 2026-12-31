package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/render"
	"bulwarkcp/internal/sshlogin"
)

const (
	panelLogs = "/var/log/bulwarkcp"
	// siteLockPatience: a site that works on something long must not hold up the repair of the others.
	siteLockPatience = 20 * time.Second
	nginxConfig      = "nginx: configuration"
)

func (a *Agent) SystemCheck(ctx context.Context, _ ops.SystemCheckIn) (out ops.SystemCheckOut, err error) {
	out.Findings, err = a.systemFindings(ctx)
	return out, err
}

// SystemRepair takes the steps of setup that belong to the panel alone. The firewall, SSH and data are for people. A step that fails
// must not keep the others from their work: what counts is the look afterwards.
func (a *Agent) SystemRepair(ctx context.Context, _ ops.SystemRepairIn) (out ops.SystemRepairOut, err error) {
	out.Fixed, out.Left = []ops.Finding{}, []ops.Finding{}
	before, err := a.systemFindings(ctx)
	if err != nil {
		return out, err
	}
	if err := a.repairFolders(ctx); err != nil {
		progress(ctx, "Folders: %v", err)
	}
	if slices.ContainsFunc(before, func(f ops.Finding) bool { return f.Fixable }) {
		a.repairSystem(ctx, before)
	}
	if err := ctx.Err(); err != nil {
		return out, err
	}
	if out.Left, err = a.systemFindings(ctx); err != nil {
		return out, err
	}
	for _, f := range before {
		if !slices.Contains(out.Left, f) {
			out.Fixed = append(out.Fixed, f)
		}
	}
	return out, nil
}

// systemFindings makes a finding of a part that can't be read, so that the others still get their look.
func (a *Agent) systemFindings(ctx context.Context) ([]ops.Finding, error) {
	unlock, err := a.locks.lock(ctx, nginxLock) // half a change is no finding
	if err != nil {
		return nil, err
	}
	defer unlock()
	found := []ops.Finding{}
	for _, look := range []struct {
		name string
		run  func() ([]ops.Finding, error)
	}{
		{"folders", func() ([]ops.Finding, error) { return folderFindings(panelFolders()) }},
		{"secrets", secretFindings},
		{"files", func() ([]ops.Finding, error) { return panelFileFindings(ctx) }},
		{"services", func() ([]ops.Finding, error) { return serviceFindings(ctx) }},
	} {
		more, err := look.run()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			progress(ctx, "The %s of the panel can't be checked: %v", look.name, err)
			more = []ops.Finding{{Area: "service", Name: "check of the " + look.name, Problem: "failed"}}
		}
		found = append(found, more...)
	}
	if err := testNginx(ctx, ""); err != nil {
		progress(ctx, "%v", err)
		found = append(found, ops.Finding{Area: "service", Name: nginxConfig, Problem: "failed", Fixable: true})
	}
	sortFindings(found)
	return found, nil
}

// panelFolders are those of setupFolders, and the folder for logs, which systemd makes.
func panelFolders() []folderRights {
	return []folderRights{
		{path: configDir, mode: 0o755}, {path: configDir + "/nginx", mode: 0o755}, {path: configDir + "/nginx/sites", mode: 0o700},
		{path: configDir + "/nginx/auth", mode: 0o755}, {path: configDir + "/nginx/pages", mode: 0o755},
		{path: configDir + "/nginx/placeholder", mode: 0o700}, {path: configDir + "/certs", mode: 0o700}, {path: configDir + "/env", mode: 0o700},
		{path: configDir + "/firewall", mode: 0o755}, {path: configDir + "/sites", mode: 0o700}, {path: sshDir, mode: 0o755},
		{path: sshDir + "/keys", mode: 0o755}, {path: configDir + "/ldb", mode: 0o755}, {path: render.NftablesDropInDir, mode: 0o755},
		{path: configDir + "/php", mode: 0o711}, {path: render.FrankenDir, mode: 0o711},
		{path: strings.TrimSuffix(render.SitesDir, "/"), mode: 0o755}, {path: strings.TrimSuffix(trashDir, "/"), mode: 0o700},
		{path: panelLogs, mode: 0o750},
	}
}

// secret is a file whose rights matter more than its content, which only its owner knows.
type secret struct {
	path     string
	mode     fs.FileMode
	uid, gid int
	needed   bool
	// remade: setup writes a new one if it is missing.
	remade bool
}

// panelSecrets come with the folder that holds them first: with that in wrong hands, the file could be swapped.
func panelSecrets() ([]folderRights, []secret, error) {
	id, err := panelIdentity()
	if err != nil {
		return nil, nil, err
	}
	folders := []folderRights{{path: panelHome, mode: 0o750, uid: id.uid, gid: id.gid}}
	files := []secret{
		{path: configDir + "/panel.key", mode: 0o600, needed: true},
		{path: configDir + "/nginx/placeholder/key.pem", mode: 0o600, needed: true, remade: true},
		{path: configDir + "/nginx/placeholder/fullchain.pem", mode: 0o600, needed: true, remade: true},
		{path: vpnServerPath, mode: 0o600}, {path: vpnStatePath, mode: 0o600},
	}
	if exists(vpnDir) {
		folders = append(folders, folderRights{path: vpnDir, mode: 0o700})
	}
	for _, name := range []string{"panel.db", "panel.db-wal", "panel.db-shm"} {
		files = append(files, secret{path: panelHome + "/" + name, mode: 0o600, uid: id.uid, gid: id.gid, needed: name == "panel.db"})
	}
	certificates, err := filepath.Glob(configDir + "/certs/*")
	if err != nil {
		return nil, nil, err
	}
	for _, dir := range certificates {
		folders = append(folders, folderRights{path: dir, mode: 0o700})
		for _, name := range []string{"key.pem", "fullchain.pem"} {
			files = append(files, secret{path: dir + "/" + name, mode: 0o600, needed: true})
		}
	}
	if !hasLDB() {
		return folders, files, nil
	}
	ldb, err := groupID(ldbUser)
	if err != nil {
		return nil, nil, err
	}
	return folders, append(files, secret{path: ldbSecret, mode: 0o640, gid: id.gid, needed: true, remade: true},
		secret{path: ldbConfig, mode: 0o640, gid: ldb, needed: true, remade: true}), nil
}

func (s secret) finding() (*ops.Finding, error) {
	st, err := os.Lstat(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		if !s.needed {
			return nil, nil
		}
		return &ops.Finding{Area: "file", Name: s.path, Problem: "missing", Fixable: s.remade}, nil
	}
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return &ops.Finding{Area: "file", Name: s.path, Problem: "changed"}, nil
	}
	if problem := rightsProblem(st, s.mode, s.uid, s.gid); problem != "" {
		return &ops.Finding{Area: "rights", Name: s.path, Problem: problem, Fixable: true}, nil
	}
	return nil, nil
}

func secretFindings() ([]ops.Finding, error) {
	folders, files, err := panelSecrets()
	if err != nil {
		return nil, err
	}
	found, err := folderFindings(folders)
	if err != nil {
		return nil, err
	}
	for _, s := range files {
		finding, err := s.finding()
		if err != nil {
			return nil, err
		}
		if finding != nil {
			found = append(found, *finding)
		}
	}
	return found, nil
}

// hasLDB also holds when a part of its files is gone. Switching it off removes all of them.
func hasLDB() bool { return slices.ContainsFunc(render.LDBPaths, exists) }

// panelFileFindings compares the files that setup renders.
func panelFileFindings(ctx context.Context) ([]ops.Finding, error) {
	server, err := nginxServer(ctx)
	if err != nil {
		return nil, err
	}
	files, err := panelFiles(server)
	if err != nil {
		return nil, err
	}
	found, err := fileFindings(ownedByRoot(files))
	if err != nil {
		return nil, err
	}
	if st, err := os.Lstat(panelHome + "/acme-challenge"); err != nil || !st.IsDir() {
		found = append(found, ops.Finding{Area: "file", Name: panelHome + "/acme-challenge", Problem: "missing", Fixable: errors.Is(err, fs.ErrNotExist)})
	}
	others, err := guardedFiles()
	if err != nil {
		return nil, err
	}
	guarded, err := fileFindings(ownedByRoot(others))
	if err != nil {
		return nil, err
	}
	for _, f := range guarded {
		f.Fixable = false
		found = append(found, f)
	}
	return found, nil
}

func ownedByRoot(files []render.File) []expectedFile {
	out := make([]expectedFile, len(files))
	for i, f := range files {
		out[i] = expectedFile{path: f.Path, content: []byte(f.Content), mode: f.Mode}
	}
	return out
}

func panelFiles(server render.Server) ([]render.File, error) {
	files, err := render.SetupFiles(server)
	if err != nil {
		return nil, err
	}
	panel, err := panelState()
	if err != nil {
		return nil, err
	}
	unnamed, err := render.DefaultTLS(panel)
	if err != nil {
		return nil, err
	}
	files = append(files, unnamed)
	if hasLDB() {
		more, err := ldbFilesNow(server)
		if err != nil {
			return nil, fmt.Errorf("LDB: %w", err)
		}
		files = append(files, more...)
	}
	if panel.Hostname == "" {
		return files, nil
	}
	file, err := panelFile(panel, server, hasLDB())
	return append(files, file), err
}

// ldbFilesNow is ldbFiles without its user, whom only a setup may create.
func ldbFilesNow(server render.Server) ([]render.File, error) {
	versions := phpVersions()
	if len(versions) == 0 {
		return nil, errors.New("PHP is not installed")
	}
	version := phpForLDB(versions, time.Now())
	if !slices.Contains(versions, version) {
		version = slices.Max(versions)
	}
	return render.LDBFiles(server, version)
}

// guardedFiles decide who gets into the server. A repair only reports them.
func guardedFiles() ([]render.File, error) {
	files, err := render.FirewallUnits()
	if err != nil || !exists("/etc/ssh/sshd_config.d") {
		return files, err
	}
	_, noAccount := sshlogin.LookupAccount()
	file, err := render.SSHD(noAccount == nil)
	return append(files, file), err
}

// panelUnit is a unit that the panel looks after.
type panelUnit struct {
	name string
	// optional: switched off, it is no finding.
	optional bool
	// idle: it only has to be ready for the next start of the server.
	idle bool
	// guarded: see guardedFiles.
	guarded bool
}

func panelUnits() ([]panelUnit, error) {
	units := []panelUnit{
		{name: "nginx.service"}, {name: "bulwarkcp-agent.service"}, {name: "bulwarkcp-api.socket"}, {name: "bulwarkcp-api.service"}, {name: "bulwarkcp-worker.service"},
		{name: "bulwarkcp-update.service", idle: true}, {name: "bulwarkcp-restore.service", idle: true},
		{name: render.LocalPortsUnit, guarded: true}, {name: render.FirewallUnit, idle: true, guarded: true}, {name: render.BlocksUnit, idle: true, guarded: true},
		{name: render.VPNRulesUnit, optional: true, idle: true, guarded: true}, {name: render.VPNUnit, optional: true, idle: true, guarded: true}, {name: render.VPNWatch, optional: true, guarded: true},
		{name: render.LDBSocket, optional: true}, {name: "crowdsec.service", optional: true}, {name: crowdsecBouncerUnit, optional: true}, {name: "fail2ban.service", optional: true},
	}
	for _, s := range databaseServers {
		units = append(units, panelUnit{name: s.unit, optional: true})
	}
	sites, err := otherSites("")
	if err != nil {
		return nil, err
	}
	// The first site switches the timer on.
	return append(units, panelUnit{name: render.IdleTimer, optional: !slices.ContainsFunc(sites, func(s ops.Site) bool { return !s.Suspended })}), nil
}

func serviceFindings(ctx context.Context) ([]ops.Finding, error) {
	units, err := panelUnits()
	if err != nil {
		return nil, err
	}
	names := make([]string, len(units))
	for i, u := range units {
		names[i] = u.name
	}
	states, err := unitTable(ctx, append(names, postgresClusters), "LoadState", "ActiveState", "SubState", "Result", "UnitFileState")
	if err != nil {
		return nil, err
	}
	return judgePanelUnits(units, states), nil
}

// postgresClusters are what postgresql.service starts; it counts as active itself even if none of them runs.
const postgresClusters = "postgresql@*.service"

func judgePanelUnits(units []panelUnit, states map[string]map[string]string) (found []ops.Finding) {
	for _, u := range units {
		if problem := u.problem(states[u.name]); problem != "" {
			found = append(found, ops.Finding{Area: "service", Name: strings.TrimSuffix(u.name, ".service"), Problem: problem, Fixable: !u.guarded && problem != "missing"})
		}
	}
	for name, state := range states {
		if strings.HasPrefix(name, "postgresql@") && states["postgresql.service"]["UnitFileState"] == "enabled" && unitFailed(state) {
			found = append(found, ops.Finding{Area: "service", Name: strings.TrimSuffix(name, ".service"), Problem: "failed", Fixable: true})
		}
	}
	return found
}

func (u panelUnit) problem(state map[string]string) string {
	if u.optional && (state["LoadState"] != "loaded" || state["UnitFileState"] != "enabled") {
		return ""
	}
	switch {
	case state["LoadState"] == "masked":
		return "changed"
	case state["LoadState"] != "loaded":
		return "missing"
	case !u.idle:
		return unitProblem(state)
	case unitFailed(state):
		return "failed"
	case state["UnitFileState"] != "enabled":
		return "changed"
	}
	return ""
}

func (a *Agent) repairSystem(ctx context.Context, found []ops.Finding) {
	step := func(name string, run func() error) {
		if ctx.Err() != nil {
			return
		}
		if err := run(); err != nil {
			progress(ctx, "%s: %v", name, err)
		}
	}
	step("Rights", repairRights)
	step("Placeholder certificate", placeholderCertificate)
	if hasLDB() {
		step("LDB", repairLDB)
	}
	server, err := nginxServer(ctx)
	if err != nil {
		progress(ctx, "nginx: %v", err)
	} else {
		step("Groups", func() error { return setupGroups(ctx, server) })
		step("ACME folder", func() error { return prepareACME(ctx, server) })
		step("nginx", func() error { return a.repairNginx(ctx, server) })
	}
	for _, f := range found {
		if f.Area == "service" && f.Fixable && f.Name != nginxConfig {
			step(f.Name, func() error { return startPanelUnit(ctx, f.Name) })
		}
	}
}

func (a *Agent) repairNginx(ctx context.Context, server render.Server) error {
	unlock, err := a.locks.lock(ctx, nginxLock) // setupNginx itself takes the lock file
	if err != nil {
		return err
	}
	defer unlock()
	return setupNginx(ctx, server, hasLDB(), false)
}

// repairLDB leaves files alone that are there: a new secret would only be needed for a missing one.
func repairLDB() error {
	if _, err := user.Lookup(ldbUser); err != nil {
		return err
	}
	return configureLDB()
}

func repairRights() error {
	folders, files, err := panelSecrets()
	if err != nil {
		return err
	}
	failed := []error{setRights(append([]folderRights{{path: panelLogs, mode: 0o750}}, folders...))}
	for _, s := range files {
		finding, err := s.finding()
		if err == nil && finding != nil && finding.Area == "rights" {
			err = s.takeBack()
		}
		failed = append(failed, err)
	}
	return errors.Join(failed...)
}

// takeBack works on the open file, because the panel's user controls the folder of the database. A second name of the file could mean
// that this user has linked one of somebody else there.
func (s secret) takeBack() error {
	f, err := os.OpenFile(s.path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if owner, ok := st.Sys().(*syscall.Stat_t); !ok || !st.Mode().IsRegular() || owner.Nlink != 1 {
		return fmt.Errorf("%s is not a file of its own", s.path)
	}
	return errors.Join(f.Chown(s.uid, s.gid), f.Chmod(s.mode)) // the owner first, because that clears special mode bits
}

// setRights goes from the parent down: only below a folder that root alone can change, nobody can swap the next one.
func setRights(folders []folderRights) error {
	for _, f := range folders {
		problem, err := f.problem()
		if err == nil && problem == "wrong_rights" {
			err = f.takeBack()
		}
		if err != nil {
			return fmt.Errorf("rights of %s: %w", f.path, err)
		}
	}
	return nil
}

// takeBack closes a folder of root first, so that nobody can add to it while it is cleaned. It gets its mode last: until then it stays a finding.
func (f folderRights) takeBack() error {
	if f.guarded {
		if err := setOwner(f.path, 0o700, f.uid, f.gid); err != nil {
			return err
		}
		if err := f.clean(); err != nil {
			return err
		}
	}
	return setOwner(f.path, f.mode, f.uid, f.gid)
}

// clean deletes what could lead root to a file elsewhere: links, second names of files, and what is neither file nor folder. A folder in
// the place of a log goes too, since nginx could not start. The files that stay are only for root to write from now on.
func (f folderRights) clean() error {
	root, err := os.OpenRoot(f.path)
	if err != nil {
		return err
	}
	defer root.Close()
	dir, err := root.Open(".")
	if err != nil {
		return err
	}
	defer dir.Close()
	for {
		names, err := dir.Readdirnames(256) // the site may have made any number
		for _, name := range names {
			if err := cleanEntry(root, name, f.uid); err != nil {
				return err
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func cleanEntry(root *os.Root, name string, uid int) error {
	st, err := root.Lstat(name)
	if err != nil {
		return err
	}
	if st.IsDir() {
		if strings.HasSuffix(name, ".log") {
			return root.RemoveAll(name)
		}
		return nil
	}
	if owner, ok := st.Sys().(*syscall.Stat_t); !st.Mode().IsRegular() || !ok || owner.Nlink != 1 {
		return root.Remove(name)
	}
	file, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer file.Close()
	return errors.Join(file.Chown(uid, -1), file.Chmod(st.Mode().Perm()&^0o022))
}

// startPanelUnit never restarts what runs: this may be the worker that asked for the repair, or the agent.
func startPanelUnit(ctx context.Context, name string) error {
	unit := name
	if !strings.HasSuffix(unit, ".socket") && !strings.HasSuffix(unit, ".timer") {
		unit += ".service"
	}
	_ = systemctl(ctx, "reset-failed", "--", unit) // fails when there is nothing to reset
	switch {
	case unit == "bulwarkcp-update.service" || unit == "bulwarkcp-restore.service":
		return systemctl(ctx, "enable", "--", unit)
	case strings.HasPrefix(unit, "postgresql@"): // its package decides when it starts
		return systemctl(ctx, "start", "--", unit)
	}
	if err := systemctl(ctx, "enable", "--now", "--", unit); err != nil {
		return errors.Join(portTaken(name), err)
	}
	return nil
}

// repairFolders comes before nginx, which can't start with a folder in the place of a log. Those of the sites are here because site.apply
// leaves the folders that exist as they are.
func (a *Agent) repairFolders(ctx context.Context) error {
	if err := setupFolders(); err != nil {
		return err
	}
	sites, err := otherSites("")
	if err != nil {
		return err
	}
	var failed []error
	for _, site := range sites {
		if err := a.repairSiteRights(ctx, site.Name); err != nil {
			failed = append(failed, fmt.Errorf("the site %s: %w", site.Name, err))
		}
	}
	return errors.Join(failed...)
}

func (a *Agent) repairSiteRights(ctx context.Context, name string) error {
	account, lost, err := lostSite(name)
	if err != nil || len(lost) > 0 {
		return err
	}
	folders := siteRights(name, account)
	wrong, err := folderFindings(folders)
	if err != nil || !slices.ContainsFunc(wrong, func(f ops.Finding) bool { return f.Area == "rights" }) {
		return err
	}
	waiting, cancel := context.WithTimeout(ctx, siteLockPatience)
	defer cancel()
	unlock, err := a.locks.lock(waiting, "site:"+name)
	if err != nil {
		return err
	}
	defer unlock()
	return setRights(folders)
}
