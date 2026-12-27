package siteops

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/lazyre"
)

const (
	maxComposerFile     = 32 << 20 // composer.lock and installed.json of large projects have a few MB
	maxComposerPackages = 1000
)

// ComposerIn goes to a service that runs as the site user. Step is outdated, recover, update, caches, undo or drop.
type ComposerIn struct {
	Site    string `json:"site"`
	Folder  string `json:"folder"`
	Docroot string `json:"docroot"`
	PHP     string `json:"php"`
	Step    string `json:"step"`
	Backup  string `json:"backup"`
	// Writable lists the folders of a site with locked code that the website may change, from the app folder.
	Writable []string `json:"writable"`
}

type ComposerReply struct {
	Packages []ops.ComposerPackage `json:"packages"`
	Swapped  bool                  `json:"swapped"` // the packages from before are back
}

// composerRun starts PHP with a script in a folder of the site. "composer" stands for that of the server.
type composerRun func(ctx context.Context, dir string, command ...string) (printed, all string, err error)

// composerProject is the folder with composer.json, or the copy of it that is updated.
type composerProject struct {
	root   *os.Root
	dir    string // without links
	vendor string // below dir
	noDev  bool
	run    composerRun
	log    func(string)

	writable []string // see ComposerIn
}

// ComposerSandbox shows the app folder read-only unless Composer has to change it.
func ComposerSandbox(site string, write bool) []string {
	props := append(JobSandbox(site), EnvironmentFile(site), "OOMScoreAdjust=500") // Composer ends before the website
	if write {
		return append(props, "RuntimeMaxSec=2100")
	}
	props = slices.DeleteFunc(props, func(p string) bool { return strings.HasPrefix(p, "ReadWritePaths="+AppDir(site)) })
	return append(props, "RuntimeMaxSec=540")
}

// ConfinedSandbox lets code of a site change only these folders, like the website with locked code. What runs there has to check first
// that none of them is a link, because systemd follows those.
func ConfinedSandbox(site string, writable []string) []string {
	var paths []string
	for _, p := range writable {
		paths = append(paths, `"-`+p+`"`) // RelPath allows neither quotes nor backslashes
	}
	return append(ReadingSandbox(site), "ReadWritePaths="+strings.Join(paths, " "), EnvironmentFile(site), "OOMScoreAdjust=500", "RuntimeMaxSec=600")
}

// Composer runs code of the site and of its packages: nothing it says can be trusted.
func Composer(ctx context.Context, root *os.Root, in ComposerIn, log func(string)) (reply ComposerReply, err error) {
	run, clean, err := composerTools(root, in, log)
	if err != nil {
		return reply, err
	}
	defer clean()
	dir, err := resolve(root, in.Folder)
	if err != nil {
		return reply, err
	}
	p := &composerProject{root: root, dir: dir, run: run, log: log, writable: in.Writable}
	switch in.Step {
	case "undo":
		reply.Swapped, err = p.undo(ctx, in.Backup)
		return reply, err
	case "recover":
		if reply.Swapped, err = p.recover(ctx); err != nil {
			err = fmt.Errorf("bring back the packages from before an update that was interrupted: %w", err)
		}
		return reply, err
	case "caches":
		if err = p.read(); err == nil {
			err = p.clearCaches(ctx)
		}
		return reply, err
	case "drop":
		return reply, p.drop(in.Backup)
	case "outdated":
		if err = p.read(); err == nil {
			reply.Packages, err = p.outdated(ctx)
		}
		return reply, err
	case "update":
		if err = p.read(); err == nil {
			reply.Packages, err = p.update(ctx, in)
		}
		return reply, err
	}
	return reply, errors.New("unknown step")
}

func composerTools(root *os.Root, in ComposerIn, log func(string)) (run composerRun, clean func(), err error) {
	php, composer := PHPBinary(in.PHP), lookup("composer")
	if composer == "" {
		return nil, nil, proto.Errorf("not_found", "Composer is not installed on this server")
	}
	if err := executable(php); err != nil {
		return nil, nil, err
	}
	bin, err := os.MkdirTemp("/tmp", "bin-") // private to the service, unlike what TMPDIR may name
	if err != nil {
		return nil, nil, err
	}
	clean = func() { os.RemoveAll(bin) }
	if err := os.Symlink(php, bin+"/php"); err != nil { // scripts start "php" by name
		clean()
		return nil, nil, err
	}
	home := HomeDir(in.Site)
	env := append(composerEnv(os.Environ()), "HOME="+home, "PATH="+SearchPath(bin), "COMPOSER_HOME="+home+"/.composer", "NO_COLOR=1")
	return func(ctx context.Context, dir string, command ...string) (string, string, error) {
		args := append([]string{php}, command...)
		if command[0] == "composer" {
			args[1] = composer
			args = append(args, "--no-interaction")
		}
		printed := &cappedBuffer{max: maxComposerFile}
		all, err := exec.Run(ctx, exec.Cmd{Bin: exec.Env, Args: args, Env: env, Dir: path.Join(root.Name(), dir), Stdout: printed, Log: log})
		if err != nil {
			err = namedError(strings.Join(command[:min(2, len(command))], " "), err)
		}
		return printed.String(), all, err
	}, clean, nil
}

// composerEnv leaves out what would move the files of Composer to where the panel doesn't look for them.
func composerEnv(env []string) []string {
	return slices.DeleteFunc(env, func(v string) bool {
		name, _, _ := strings.Cut(v, "=")
		return slices.Contains([]string{"COMPOSER", "COMPOSER_VENDOR_DIR", "COMPOSER_BIN_DIR", "COMPOSER_NO_DEV", "COMPOSER_SKIP_SCRIPTS", "COMPOSER_ROOT_VERSION"}, name)
	})
}

// cappedBuffer fails instead of growing past max.
type cappedBuffer struct {
	buffer bytes.Buffer // not embedded: io.Copy would find its ReadFrom, which knows no limit
	max    int
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	if b.buffer.Len()+len(p) > b.max {
		return 0, errors.New("the output is too long")
	}
	return b.buffer.Write(p)
}

func (b *cappedBuffer) String() string { return b.buffer.String() }

// read looks at the project as it is now, and refuses what the panel can't work with.
func (p *composerProject) read() error {
	manifest, err := p.manifest()
	if err != nil {
		return err
	}
	var config struct {
		Vendor string `json:"vendor-dir"`
	}
	if raw := manifest["config"]; raw != nil {
		if err := json.Unmarshal(raw, &config); err != nil {
			return proto.Errorf("invalid", "composer.json has settings that can't be read")
		}
	}
	p.vendor = path.Clean(cmp.Or(config.Vendor, "vendor"))
	if !filepath.IsLocal(p.vendor) || p.vendor == "." || strings.ContainsAny(p.vendor, "$~") {
		return proto.Errorf("invalid", "composer.json puts the packages outside of the project")
	}
	if _, err := p.lstat("composer.lock"); err != nil {
		return proto.Errorf("not_found", "there is no composer.lock next to composer.json, so nobody knows which versions belong to this site")
	}
	real, err := resolve(p.root, path.Join(p.dir, p.vendor))
	if err != nil {
		return err
	}
	if st, err := p.lstat(p.vendor); err != nil || !st.IsDir() || real != path.Join(p.dir, p.vendor) {
		return proto.Errorf("not_found", "the folder %s with the packages is missing or a link. Install them once over SSH", printable(p.vendor))
	}
	_, err = p.installed()
	return err
}

func (p *composerProject) lstat(name string) (fs.FileInfo, error) {
	return p.root.Lstat(path.Join(p.dir, name))
}

func (p *composerProject) manifest() (out map[string]json.RawMessage, err error) {
	raw, err := p.readFile("composer.json")
	if errors.Is(err, fs.ErrNotExist) {
		return nil, proto.Errorf("not_found", "there is no composer.json in this folder")
	}
	if err != nil {
		return nil, err
	}
	if json.Unmarshal(raw, &out) != nil || out == nil {
		return nil, proto.Errorf("invalid", "composer.json is not valid JSON")
	}
	return out, nil
}

func (p *composerProject) readFile(name string) ([]byte, error) {
	f, st, err := openFile(p.root, path.Join(p.dir, name))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if st.Size() > maxComposerFile {
		return nil, proto.Errorf("invalid", "%s is too large", printable(name))
	}
	return io.ReadAll(io.LimitReader(f, maxComposerFile))
}

type installedPackage struct {
	Name string  `json:"name"`
	Path *string `json:"install-path"` // from the folder of the list
}

// installed also learns whether the packages for development are there.
func (p *composerProject) installed() ([]installedPackage, error) {
	raw, err := p.readFile(path.Join(p.vendor, "composer/installed.json"))
	if err != nil {
		return nil, fmt.Errorf("read the list of installed packages: %w", err)
	}
	var list struct {
		Packages []installedPackage `json:"packages"`
		Dev      *bool              `json:"dev"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, proto.Errorf("invalid", "the packages were installed with Composer 1. Install them once with Composer 2 over SSH")
	}
	p.noDev = list.Dev != nil && !*list.Dev
	return list.Packages, nil
}

// onlyInVendor: Drupal, TYPO3 up to 11 and other projects with installers have packages below the public folder, among files of their own.
// Such a folder can't be swapped.
func (p *composerProject) onlyInVendor() error {
	packages, err := p.installed()
	if err != nil {
		return err
	}
	for _, one := range packages {
		if one.Path == nil {
			continue
		}
		if place := path.Join(p.vendor, "composer", *one.Path); !strings.HasPrefix(place, p.vendor+"/") {
			return proto.Errorf("conflict", "Composer puts %s into %s, among other files of the site. The panel couldn't take such an update back, so update this site over SSH",
				printable(one.Name), printable(place))
		}
	}
	return nil
}

func (p *composerProject) composer(ctx context.Context, dir string, args ...string) (printed, all string, err error) {
	command := append([]string{"composer"}, args...)
	if p.noDev {
		command = append(command, "--no-dev")
	}
	return p.run(ctx, dir, command...)
}

// outdated asks Composer what it would do, and for the newest versions of what the project names itself.
func (p *composerProject) outdated(ctx context.Context) ([]ops.ComposerPackage, error) {
	_, plan, err := p.composer(ctx, p.dir, "update", "--dry-run", "--no-progress", "--no-audit")
	if err != nil && !strings.Contains(plan, "\nBumping dependencies") { // with bump-after-update, it ends with an error after the plan
		return nil, err
	}
	latest, _, err := p.composer(ctx, p.dir, "outdated", "--direct", "--format=json", "--no-scripts")
	if err != nil {
		return nil, err
	}
	return mergeOutdated(plan, latest)
}

var plannedStep = lazyre.New(`(?m)^\s+- (?:Upgrading|Downgrading) (\S{1,200}) \(([^()=]{1,200}) => ([^()=]{1,200})\)`)

func mergeOutdated(plan, latest string) ([]ops.ComposerPackage, error) {
	var direct struct {
		Installed []struct {
			Name    string `json:"name"`
			Version string `json:"version"`
			Latest  string `json:"latest"`
		} `json:"installed"`
	}
	if at := strings.Index(latest, "{"); at >= 0 { // it prints [] without packages
		if err := json.Unmarshal([]byte(latest[at:]), &direct); err != nil {
			return nil, proto.Errorf("failed", "Composer gave no valid answer")
		}
	}
	found := map[string]ops.ComposerPackage{}
	for _, m := range plannedStep.FindAllStringSubmatch(plan, 2*maxComposerPackages) {
		found[m[1]] = ops.ComposerPackage{Name: m[1], Current: m[2], Newest: m[3], Latest: m[3]}
	}
	for _, d := range direct.Installed {
		one, planned := found[d.Name]
		if !planned {
			one = ops.ComposerPackage{Name: d.Name, Current: d.Version, Newest: d.Version}
		}
		one.Latest = cmp.Or(d.Latest, one.Newest)
		if planned || one.Latest != one.Current {
			found[d.Name] = one
		}
	}
	return sortedPackages(found), nil
}

func sortedPackages(byName map[string]ops.ComposerPackage) []ops.ComposerPackage {
	out := make([]ops.ComposerPackage, 0, len(byName))
	for _, one := range byName {
		out = append(out, one)
	}
	slices.SortFunc(out, func(a, b ops.ComposerPackage) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// update leaves the site alone until the new packages are complete. Whoever calls it undoes a half-done one.
func (p *composerProject) update(ctx context.Context, in ComposerIn) (changed []ops.ComposerPackage, err error) {
	if err := p.onlyInVendor(); err != nil {
		return nil, err
	}
	ctx, stop := watchDisk(ctx, path.Join(p.root.Name(), p.dir))
	defer stop()
	defer func() {
		if full := context.Cause(ctx); err != nil && full != nil {
			err = full
		}
	}()
	work, err := p.copyProject(ctx, in.Docroot)
	if err != nil {
		return nil, fmt.Errorf("copy the project: %w", err)
	}
	defer func() { _ = removeTree(p.root, work.dir) }() // the next update tries again
	if changed, err = p.updateCopy(ctx, work); err != nil || len(changed) == 0 {
		return nil, err
	}
	if err := p.swap(work, in.Backup); err != nil {
		return nil, fmt.Errorf("put the new packages in place: %w", err)
	}
	return changed, p.finishInPlace(ctx)
}

func (p *composerProject) updateCopy(ctx context.Context, work *composerProject) ([]ops.ComposerPackage, error) {
	before, err := p.locked()
	if err != nil {
		return nil, err
	}
	p.log("Updating the packages in a copy of the project")
	if _, _, err := work.composer(ctx, work.dir, "update", "--no-progress", "--no-audit"); err != nil {
		return nil, err
	}
	after, err := work.locked()
	if err != nil {
		return nil, err
	}
	changed := changedPackages(before, after)
	if len(changed) == 0 {
		return nil, nil
	}
	if err := work.onlyInVendor(); err != nil {
		return nil, err
	}
	_, _, err = work.composer(ctx, work.dir, "check-platform-reqs")
	return changed, err
}

// finishInPlace builds the class loader for the real folder and does what the project wants after an update. Its scripts may write
// everywhere in the app folder, so they must not start with code that the website left in a cache.
func (p *composerProject) finishInPlace(ctx context.Context) error {
	p.log("Finishing in the folder of the site")
	if err := p.emptyCaches(); err != nil {
		return fmt.Errorf("empty the caches: %w", err)
	}
	speed := "--optimize"
	if loader, err := p.readFile(path.Join(p.vendor, "composer/autoload_real.php")); err == nil && bytes.Contains(loader, []byte("setClassMapAuthoritative(true)")) {
		speed = "--classmap-authoritative"
	}
	if _, _, err := p.composer(ctx, p.dir, "dump-autoload", speed); err != nil {
		return err
	}
	manifest, err := p.manifest()
	if err != nil {
		return err
	}
	var scripts map[string]json.RawMessage
	if json.Unmarshal(manifest["scripts"], &scripts) == nil && scripts["post-update-cmd"] != nil {
		if _, _, err := p.composer(ctx, p.dir, "run-script", "post-update-cmd"); err != nil {
			return err
		}
	}
	return nil
}

// clearCaches uses the commands from the documentation of the frameworks. Others clear theirs in a script of the project. They start the
// app with all that the website could leave in its folders, so with locked code this belongs in the sandbox of ConfinedSandbox.
func (p *composerProject) clearCaches(ctx context.Context) error {
	packages, err := p.installed()
	if err != nil {
		return err
	}
	for _, app := range []struct {
		name    string
		command []string
	}{
		{"symfony/framework-bundle", []string{"bin/console", "cache:clear", "--no-interaction"}},
		{"typo3/cms-core", []string{path.Join(p.vendor, "bin/typo3"), "cache:flush"}},
	} {
		if !slices.ContainsFunc(packages, func(i installedPackage) bool { return i.Name == app.name }) {
			continue
		}
		if st, err := p.root.Stat(path.Join(p.dir, app.command[0])); err != nil || !st.Mode().IsRegular() {
			continue
		}
		if _, _, err := p.run(ctx, p.dir, app.command...); err != nil {
			return err
		}
	}
	return nil
}

type lockedPackage struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Source  struct {
		Reference string `json:"reference"`
	} `json:"source"`
	Dist struct {
		Reference string `json:"reference"`
	} `json:"dist"`
}

// locked returns the versions in composer.lock by the name of the package. Branches have the commit as well.
func (p *composerProject) locked() (map[string]string, error) {
	raw, err := p.readFile("composer.lock")
	if err != nil {
		return nil, fmt.Errorf("read composer.lock: %w", err)
	}
	var lock struct {
		Packages    []lockedPackage `json:"packages"`
		Development []lockedPackage `json:"packages-dev"`
	}
	if err := json.Unmarshal(raw, &lock); err != nil {
		return nil, proto.Errorf("invalid", "composer.lock is not valid")
	}
	if !p.noDev {
		lock.Packages = append(lock.Packages, lock.Development...)
	}
	out := map[string]string{}
	for _, one := range lock.Packages {
		version := one.Version
		if commit := cmp.Or(one.Dist.Reference, one.Source.Reference); strings.Contains(version, "dev") && commit != "" {
			version += " " + commit[:min(len(commit), 7)]
		}
		out[one.Name] = version
	}
	return out, nil
}

func changedPackages(before, after map[string]string) []ops.ComposerPackage {
	changed := map[string]ops.ComposerPackage{}
	for name, version := range after {
		if was, there := before[name]; !there || was != version {
			changed[name] = ops.ComposerPackage{Name: name, Current: was, Newest: version, Latest: version}
		}
	}
	for name, version := range before {
		if _, stays := after[name]; !stays {
			changed[name] = ops.ComposerPackage{Name: name, Current: version}
		}
	}
	return sortedPackages(changed)
}

var composerName = lazyre.New(`\A[A-Za-z0-9][A-Za-z0-9_.-]{0,99}/[A-Za-z0-9][A-Za-z0-9_.-]{0,99}\z`)

// Clean limits what the site can put into the panel.
func (r ComposerReply) Clean() []ops.ComposerPackage {
	out := []ops.ComposerPackage{}
	for _, one := range r.Packages {
		if len(out) == maxComposerPackages {
			break
		}
		if composerName.MatchString(one.Name) {
			out = append(out, ops.ComposerPackage{Name: one.Name, Current: shortText(one.Current), Newest: shortText(one.Newest), Latest: shortText(one.Latest)})
		}
	}
	return out
}
