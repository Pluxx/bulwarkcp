package server

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/lazyre"
	"bulwarkcp/internal/render"
)

func init() { fileOps["site-empty"] = fileOp(emptyAsSite) }

// SiteCheck compares the server with what site.apply would write, start and own.
func (a *Agent) SiteCheck(ctx context.Context, in ops.SiteCheckIn) (out ops.SiteCheckOut, err error) {
	out.Findings = []ops.Finding{}
	unlock, err := a.locks.lock(ctx, "site:"+in.Site.Name) // half a change is no finding
	if err != nil {
		return out, err
	}
	defer unlock()
	account, lost, err := lostSite(in.Site.Name)
	if err != nil || len(lost) > 0 {
		out.Findings = append(out.Findings, lost...)
		return out, err
	}
	input, files, err := siteFiles(ctx, in.Site)
	if err != nil {
		return out, err
	}
	for _, look := range []func() ([]ops.Finding, error){
		func() ([]ops.Finding, error) { return folderFindings(siteRights(in.Site.Name, account)) },
		func() ([]ops.Finding, error) { return siteFileFindings(input, files, account) },
		func() ([]ops.Finding, error) { return siteUnitFindings(ctx, input.Site, files) },
	} {
		found, err := look()
		if err != nil {
			return out, fmt.Errorf("check the site %s: %w", in.Site.Name, err)
		}
		out.Findings = append(out.Findings, found...)
	}
	sortFindings(out.Findings)
	return out, nil
}

// sortFindings gives a list one order, so that two looks can be compared.
func sortFindings(found []ops.Finding) {
	slices.SortFunc(found, func(a, b ops.Finding) int {
		return cmp.Or(cmp.Compare(a.Area, b.Area), cmp.Compare(a.Name, b.Name), cmp.Compare(a.Problem, b.Problem))
	})
}

// lostSite finds what nobody may make anew by itself: with an empty folder or another user number, the site would only look repaired.
func lostSite(name string) (account siteAccount, lost []ops.Finding, err error) {
	account, err = lookupSite(name)
	var refused *proto.Error
	switch {
	case errors.As(err, new(user.UnknownUserError)):
		return account, []ops.Finding{{Area: "user", Name: siteUser(name), Problem: "missing"}}, nil
	case errors.As(err, &refused):
		return account, []ops.Finding{{Area: "user", Name: siteUser(name), Problem: "changed"}}, nil
	case err != nil:
		return account, nil, err
	}
	lost, err = lostFolders(render.SitesDir+name, render.SitesDir+name+"/app")
	return account, lost, err
}

func lostFolders(paths ...string) ([]ops.Finding, error) {
	for _, path := range paths {
		st, err := os.Lstat(path)
		if errors.Is(err, fs.ErrNotExist) {
			return []ops.Finding{{Area: "file", Name: path, Problem: "missing"}}, nil
		}
		if err != nil {
			return nil, err
		}
		if !st.IsDir() {
			return []ops.Finding{{Area: "file", Name: path, Problem: "changed"}}, nil
		}
	}
	return nil, nil
}

// folderRights is a folder with the owner and mode that the panel gives it.
type folderRights struct {
	path     string
	mode     fs.FileMode
	uid, gid int
	// lax: its owner is a site, which may change the mode, but not open it to others.
	lax bool
	// guarded: root works with the files in it, so a site that owned it for a while may have left links there.
	guarded bool
}

// siteRights are the folders of ensureSiteFolder and runtimeFolder. The parent of a folder comes first.
func siteRights(name string, account siteAccount) []folderRights {
	home := render.SitesDir + name
	return []folderRights{
		{path: home, mode: 0o755},
		{path: home + "/app", mode: 0o750, uid: account.uid, gid: account.gid, lax: true},
		{path: home + "/logs", mode: 0o750, gid: account.gid, guarded: true},
		{path: home + "/tmp", mode: 0o700, uid: account.uid, gid: account.gid, lax: true},
		{path: home + "/home", mode: 0o700, uid: account.uid, gid: account.gid, lax: true},
		{path: home + "/backups", mode: 0o700, uid: account.uid, gid: account.gid, lax: true},
		{path: home + "/.bulwarkcp", mode: 0o755, guarded: true},
		{path: render.RunDir + name, mode: 0o771 | fs.ModeSticky, gid: account.gid},
	}
}

// problem is empty if the folder is as it should be.
func (r folderRights) problem() (string, error) {
	st, err := os.Lstat(r.path)
	if errors.Is(err, fs.ErrNotExist) {
		return "missing", nil
	}
	if err != nil {
		return "", err
	}
	if !st.IsDir() {
		return "changed", nil
	}
	owner, ok := st.Sys().(*syscall.Stat_t)
	if !ok || int(owner.Uid) != r.uid || int(owner.Gid) != r.gid || !r.fits(st.Mode()) {
		return "wrong_rights", nil
	}
	return "", nil
}

func (r folderRights) fits(mode fs.FileMode) bool {
	if r.lax {
		return mode.Perm()&0o700 == 0o700 && mode.Perm()&0o027 == 0
	}
	return mode == r.mode|fs.ModeDir
}

func folderFindings(folders []folderRights) (found []ops.Finding, err error) {
	for _, f := range folders {
		problem, err := f.problem()
		if err != nil {
			return nil, err
		}
		if problem != "" {
			found = append(found, ops.Finding{Area: areaOf(problem), Name: f.path, Problem: problem, Fixable: problem != "changed"})
		}
	}
	return found, nil
}

func areaOf(problem string) string {
	if problem == "wrong_rights" {
		return "rights"
	}
	return "file"
}

// expectedFile is a file of root with everything that the panel decides about it.
type expectedFile struct {
	path    string
	content []byte
	mode    fs.FileMode
	gid     int
}

func (f expectedFile) problem() (string, error) {
	st, err := os.Lstat(f.path)
	if errors.Is(err, fs.ErrNotExist) {
		return "missing", nil
	}
	if err != nil {
		return "", err
	}
	if !st.Mode().IsRegular() || st.Size() > int64(len(f.content))+1024 {
		return "changed", nil
	}
	data, err := os.ReadFile(f.path)
	if err != nil {
		return "", err
	}
	if !bytes.Equal(withoutNewestNode(data), withoutNewestNode(f.content)) {
		return "changed", nil
	}
	return rightsProblem(st, f.mode, os.Geteuid(), f.gid), nil
}

var nodeInPath = lazyre.New(`(?m)^(Environment="?PATH=(?:[^:\n]*:)*?)/opt/bulwarkcp/runtimes/node/\d+/bin:(/usr/local/bin:)`)

// withoutNewestNode: units name the newest Node.js at the time when they were written. Installing another one changes no site.
func withoutNewestNode(unit []byte) []byte {
	return nodeInPath.ReplaceAll(unit, []byte("$1$2"))
}

func rightsProblem(st fs.FileInfo, mode fs.FileMode, uid, gid int) string {
	owner, ok := st.Sys().(*syscall.Stat_t)
	if !ok || int(owner.Uid) != uid || int(owner.Gid) != gid || st.Mode() != mode {
		return "wrong_rights"
	}
	return ""
}

func fileFindings(files []expectedFile) (found []ops.Finding, err error) {
	for _, f := range files {
		problem, err := f.problem()
		if err != nil {
			return nil, err
		}
		if problem == "" {
			continue
		}
		finding := ops.Finding{Area: areaOf(problem), Name: f.path, Problem: problem, Fixable: replaceable(f.path)}
		if unit, ok := strings.CutPrefix(f.path, render.UnitDir); ok && finding.Area == "file" {
			finding.Area, finding.Name = "unit", unit
		}
		found = append(found, finding)
	}
	return found, nil
}

// replaceable: the panel never writes over a link or a folder, see fsx.
func replaceable(path string) bool {
	st, err := os.Lstat(path)
	return errors.Is(err, fs.ErrNotExist) || err == nil && st.Mode().IsRegular()
}

func siteFileFindings(input render.SiteInput, files []render.File, account siteAccount) ([]ops.Finding, error) {
	webGID, err := groupID(input.Server.Group)
	if err != nil {
		return nil, err
	}
	state, err := json.MarshalIndent(input.Site, "", "  ")
	if err != nil {
		return nil, err
	}
	expected := []expectedFile{{path: statePath(input.Name), content: append(state, '\n'), mode: 0o600}}
	workers, err := workerFiles(input.Name)
	if err != nil {
		return nil, err
	}
	obsolete := append(render.SitePaths(input.Name), workers...)
	for _, f := range files {
		gid := map[render.Group]int{render.GroupSite: account.gid, render.GroupWeb: webGID}[f.Group]
		expected = append(expected, expectedFile{f.Path, []byte(f.Content), f.Mode, gid})
		obsolete = slices.DeleteFunc(obsolete, func(path string) bool { return path == f.Path })
	}
	found, err := fileFindings(expected)
	if err != nil {
		return nil, err
	}
	for _, path := range obsolete {
		if _, err := os.Lstat(path); err == nil {
			found = append(found, ops.Finding{Area: "file", Name: path, Problem: "changed", Fixable: replaceable(path)})
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
	}
	return found, nil
}

// siteUnitFindings asks for the units that siteUnits and the workers have. Which of them have to run follows from the rendered files.
func siteUnitFindings(ctx context.Context, site ops.Site, files []render.File) ([]ops.Finding, error) {
	workers, err := enabledWorkers(site.Name)
	if err != nil {
		return nil, err
	}
	wanted := workerUnits(site)
	units := append(siteUnits(site.Name), wanted...)
	for _, unit := range workers {
		if !slices.Contains(wanted, unit) {
			units = append(units, unit)
		}
	}
	states, err := unitTable(ctx, units, "LoadState", "ActiveState", "SubState", "Result", "UnitFileState")
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		if filepath.Dir(f.Path)+"/" == render.UnitDir {
			wanted = append(wanted, filepath.Base(f.Path))
		}
	}
	found, needCode := judgeSiteUnits(site, units, wanted, states)
	if len(needCode) == 0 {
		return found, nil
	}
	empty, err := asSite[emptyOut](ctx, site.Name, "site-empty", emptyIn{Docroot: site.Docroot})
	if err != nil {
		return nil, err
	}
	if !empty.Empty {
		found = append(found, needCode...)
	}
	return found, nil
}

// judgeSiteUnits puts aside what only counts for a site that has code: site.apply starts no app without it.
func judgeSiteUnits(site ops.Site, units, wanted []string, states map[string]map[string]string) (found, needCode []ops.Finding) {
	for _, unit := range units {
		state := states[unit]
		if state["LoadState"] != "loaded" { // its file is a finding already
			continue
		}
		finding, phpMain := ops.Finding{Area: "unit", Name: unit}, site.Kind == "php" && unit == render.ProcessUnit(site)
		switch {
		case site.Suspended || !slices.Contains(wanted, unit):
			finding.Problem = unwantedProblem(state)
		case phpMain:
			finding.Problem = onDemandProblem(state, render.KeepsPHP(site))
		default:
			finding.Problem = unitProblem(state)
		}
		if finding.Problem == "" {
			continue
		}
		// site.apply starts what has given up, but not PHP, which waits for its next visitor, nor what systemd starts over and over.
		finding.Fixable = finding.Problem != "failed" || state["ActiveState"] == "failed" && !phpMain
		if !site.Suspended && finding.Problem != "failed" && runsCode(site.Name, unit) {
			needCode = append(needCode, finding)
			continue
		}
		found = append(found, finding)
	}
	return found, needCode
}

// runsCode is true for everything but the sockets and the caches.
func runsCode(site, unit string) bool {
	return strings.HasSuffix(unit, ".service") && unit != render.MemcachedUnit(site) && unit != render.RedisUnit(site)
}

// unitFailed: a program that ends as planned and is started again hasn't.
func unitFailed(state map[string]string) bool {
	return state["ActiveState"] == "failed" || strings.HasPrefix(state["SubState"], "auto-restart") && state["Result"] != "success"
}

func unitRuns(state map[string]string) bool {
	return slices.Contains([]string{"active", "activating", "reloading"}, state["ActiveState"])
}

// unitProblem is about a unit that has to run now and after a restart of the server.
func unitProblem(state map[string]string) string {
	switch {
	case unitFailed(state):
		return "failed"
	case !unitRuns(state):
		return "stopped"
	case state["UnitFileState"] != "enabled":
		return "changed"
	}
	return ""
}

// onDemandProblem is about PHP, which its socket starts and the idle timer stops.
func onDemandProblem(state map[string]string, enabled bool) string {
	switch {
	case unitFailed(state):
		return "failed"
	case (state["UnitFileState"] == "enabled") != enabled:
		return "changed"
	}
	return ""
}

func unwantedProblem(state map[string]string) string {
	if unitRuns(state) || state["UnitFileState"] == "enabled" {
		return "changed"
	}
	return ""
}

type (
	emptyIn struct {
		Docroot string `json:"docroot"`
	}
	emptyOut struct {
		Empty bool `json:"empty"`
	}
)

func emptyAsSite(_ context.Context, root *os.Root, in emptyIn) (out emptyOut, err error) {
	out.Empty, err = isEmpty(root, in.Docroot)
	return out, err
}
