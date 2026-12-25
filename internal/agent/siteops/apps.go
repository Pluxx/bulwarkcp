package siteops

import (
	"bytes"
	"context"
	"crypto/rand"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"strings"
	"text/template"
	"time"

	"golang.org/x/sys/unix"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/proto"
)

//go:embed apps
var appFiles embed.FS

func appFile(name string) string {
	data, err := appFiles.ReadFile("apps/" + name)
	if err != nil {
		panic(err) // a typo in this package
	}
	return string(data)
}

const (
	installDir = "install"
	// setupMark is in the app folder while an installation is unfinished, with the name of its database. Only then a retry
	// may remove tables.
	setupMark = ".bcp-setup"
	// minFree stops an installation before it fills the disk.
	minFree = 1 << 30
)

// InstallDir is where a new app is built. It is next to the app folder and its parent belongs to root, so nobody can swap it.
func InstallDir(site string) string { return SiteDir(site) + "/" + installDir }

// installSandbox shows InstallDir as the app folder: every path that a tool writes down is the final one, and the
// installation sees nothing else of the site, neither its files nor its environment.
func installSandbox(site string) []string {
	return append([]string{
		"User=s_" + site,
		"TemporaryFileSystem=/srv/sites:ro",
		"BindPaths=" + InstallDir(site) + ":" + AppDir(site),
		"ReadWritePaths=" + AppDir(site),
		"MemoryMax=768M",
		"MemorySwapMax=0",
		"TasksMax=128",
		"CPUQuota=200%",
		"CPUWeight=20",
		"OOMScoreAdjust=500",
		"LimitFSIZE=1G",
		hiddenSettings,
	}, isolation...)
}

// AppFetchSandbox has the internet, but reaches neither this server nor its network.
func AppFetchSandbox(site string, resolvers []string) []string {
	return append(installSandbox(site), "RuntimeMaxSec=1200",
		"IPAddressDeny="+strings.Join(privateRanges, " "), "IPAddressAllow="+strings.Join(resolvers, " "))
}

// AppSetupSandbox reaches the database and nothing else.
func AppSetupSandbox(site string) []string {
	return append(installSandbox(site), "RuntimeMaxSec=900", "IPAddressDeny=any", "IPAddressAllow=localhost")
}

// AppFetchIn has no secrets: Composer and npm run code of others.
type AppFetchIn struct {
	Site       string `json:"site"`
	App        string `json:"app"`
	PHP        string `json:"php"`
	Constraint string `json:"constraint"`
	Webapp     bool   `json:"webapp"`
}

// AppSetupIn goes to a service that runs as the site user.
type AppSetupIn struct {
	Site     string `json:"site"`
	App      string `json:"app"`
	PHP      string `json:"php"`
	Title    string `json:"title"`
	User     string `json:"user"`
	Email    string `json:"email"`
	Password string `json:"password"`
	// Database has the DatabaseVariables of the site.
	Database map[string]string `json:"database"`
}

type ClearDatabaseIn struct {
	Site     string            `json:"site"`
	PHP      string            `json:"php"`
	Database map[string]string `json:"database"`
	// Ours: the tables are left from an interrupted installation.
	Ours bool `json:"ours"`
}

type AppVersion struct {
	Version string `json:"version"`
}

// DatabaseVariables are the only ones of a site that an installer gets. Others, such as PHP_INI_SCAN_DIR or NODE_OPTIONS,
// could make it run different code.
var DatabaseVariables = []string{"DB_HOST", "DB_PORT", "DB_NAME", "DB_USER", "DB_PASSWORD"}

// appTools runs commands in the new app with an environment that nobody else has a hand in.
type appTools struct {
	dir, php string
	env      []string
	log      func(string)
}

func newAppTools(site, php string, log func(string)) (t appTools, clean func(), err error) {
	home, err := os.MkdirTemp("/var/tmp", "install-") // private to the service
	if err != nil {
		return t, nil, err
	}
	clean = func() { os.RemoveAll(home) }
	if php != "" {
		err = executable(PHPBinary(php))
		if err == nil { // composer starts "php" by name
			err = errors.Join(os.Mkdir(home+"/bin", 0o700), os.Symlink(PHPBinary(php), home+"/bin/php"))
		}
	}
	if err != nil {
		clean()
		return t, nil, err
	}
	return appTools{dir: AppDir(site), php: PHPBinary(php), log: log, env: []string{
		"HOME=" + home, "TMPDIR=" + home, "PATH=" + SearchPath(home+"/bin"), "CI=1", "ASTRO_TELEMETRY_DISABLED=1", "NO_COLOR=1",
	}}, clean, nil
}

func (t appTools) run(ctx context.Context, env []string, stdin []byte, command ...string) (string, error) {
	return exec.Run(ctx, exec.Cmd{
		Bin: exec.Env, Args: command, Env: append(append([]string{}, t.env...), env...), Stdin: bytes.NewReader(stdin), Dir: t.dir, Log: t.log,
	})
}

// script runs PHP code of ours that ends with "done".
func (t appTools) script(ctx context.Context, env []string, stdin []byte, name string) error {
	return installed(t.run(ctx, env, stdin, append(phpCommand(t.php), "-r", appFile(name))...))
}

func phpCommand(php string) []string {
	return []string{php, "-d", "display_errors=0", "-d", "log_errors=0", "-d", "zend.exception_ignore_args=1", "-d", "memory_limit=512M"}
}

func installed(out string, err error) error {
	if err == nil && strings.HasSuffix(out, "\ndone\n") {
		return nil
	}
	return proto.Errorf("failed", "%s", installerError(out))
}

var projects = map[string]string{
	"typo3": "typo3/cms-base-distribution", "drupal": "drupal/recommended-project", "symfony": "symfony/skeleton",
}

// FetchApp creates the project with its official template. Composer refuses packages with known security holes, but
// has no hashes for most of them and relies on HTTPS; npm checks hashes and signatures.
func FetchApp(ctx context.Context, in AppFetchIn, log func(string)) (v AppVersion, err error) {
	t, clean, err := newAppTools(in.Site, in.PHP, log)
	if err != nil {
		return v, err
	}
	defer clean()
	ctx, stop := watchDisk(ctx, t.dir)
	defer stop()
	root, err := os.OpenRoot(t.dir)
	if err != nil {
		return v, err
	}
	defer root.Close()
	for i, command := range fetchSteps(in) {
		if in.App == "typo3" && i == 1 { // Composer starts TYPO3, which needs these settings in the sandbox
			if err := addTYPO3Settings(root); err != nil {
				return v, fmt.Errorf("write the settings of TYPO3: %w", err)
			}
		}
		if _, err := t.run(ctx, nil, nil, command...); err != nil {
			if full := context.Cause(ctx); full != nil {
				return v, full
			}
			return v, namedError(strings.Join(command[:2], " "), err)
		}
	}
	v.Version, err = appVersion(root, in.App)
	return v, err
}

func namedError(name string, err error) error {
	var failed *exec.Error
	if errors.As(err, &failed) {
		failed.Name = name
	}
	return err
}

func fetchSteps(in AppFetchIn) [][]string {
	if in.App == "astro" {
		return [][]string{
			{"npm", "create", "--yes", "astro@latest", "--", ".", "--template", "minimal", "--no-install", "--no-git", "--skip-houston", "--yes"},
			{"npm", "install", "--ignore-scripts", "--no-fund", "--no-audit"},
			{"npm", "audit", "signatures"},
		}
	}
	options := []string{"--no-interaction", "--no-progress"}
	if in.App == "typo3" {
		return [][]string{
			append(append([]string{"composer", "create-project", "--no-install", "--remove-vcs"}, options...), projects[in.App]+":"+in.Constraint, "."),
			append(append([]string{"composer", "require", "--update-no-dev"}, options...), "typo3/cms-scheduler:"+in.Constraint),
		}
	}
	steps := [][]string{append(append([]string{"composer", "create-project", "--no-dev", "--remove-vcs"}, options...),
		projects[in.App]+":"+in.Constraint, ".")}
	if in.App == "symfony" && in.Webapp {
		steps = append(steps, append(append([]string{"composer", "require", "--update-no-dev"}, options...), "webapp"))
	}
	return steps
}

// watchDisk ends the context when the disk gets full.
func watchDisk(ctx context.Context, dir string) (context.Context, func()) {
	ctx, cancel := context.WithCancelCause(ctx)
	go func() {
		tick := time.NewTicker(2 * time.Second)
		defer tick.Stop()
		for {
			var st unix.Statfs_t
			if err := unix.Statfs(dir, &st); err != nil {
				cancel(err)
			} else if st.Bavail*uint64(st.Bsize) < minFree { //nolint:gosec // never negative
				cancel(proto.Errorf("failed", "less than 1 GB is free on the disk of the sites"))
			}
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
	}()
	return ctx, func() { cancel(nil) }
}

var versionPackages = map[string]string{"typo3": "typo3/cms-core", "drupal": "drupal/core", "symfony": "symfony/framework-bundle"}

// appVersion reads what was installed.
func appVersion(root *os.Root, app string) (string, error) {
	type named struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	}
	if app == "astro" {
		var p named
		err := readJSON(root, "node_modules/astro/package.json", &p)
		return p.Version, err
	}
	var list struct {
		Packages []named `json:"packages"`
	}
	if err := readJSON(root, "vendor/composer/installed.json", &list); err != nil {
		return "", err
	}
	for _, p := range list.Packages {
		if p.Name == versionPackages[app] {
			return strings.TrimPrefix(p.Version, "v"), nil
		}
	}
	return "", fmt.Errorf("composer did not install %s", versionPackages[app])
}

func readJSON(root *os.Root, name string, into any) error {
	data, err := root.ReadFile(name)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, into)
}

// SetupApp brings the project into the state that visitors may see. No output of it goes to a log.
func SetupApp(ctx context.Context, in AppSetupIn) error {
	t, clean, err := newAppTools(in.Site, in.PHP, nil)
	if err != nil {
		return err
	}
	defer clean()
	root, err := os.OpenRoot(t.dir)
	if err != nil {
		return err
	}
	defer root.Close()
	ctx, stop := watchDisk(ctx, t.dir)
	defer stop()
	database := databaseEnv(in.Database)
	switch in.App {
	case "typo3":
		err = setupTYPO3(ctx, t, root, in, database)
	case "drupal":
		err = setupDrupal(ctx, t, root, in, database)
	case "symfony":
		err = setupSymfony(ctx, t, root)
	case "astro":
		_, err = t.run(ctx, nil, nil, "npm", "run", "build")
	default:
		err = fmt.Errorf("unknown app %s", in.App)
	}
	if err == nil {
		return nil
	}
	return proto.Errorf("failed", "%s", hide(err.Error(), in.Password, in.Database["DB_PASSWORD"])) // whatever a tool printed
}

func hide(text string, secrets ...string) string {
	for _, s := range secrets {
		if s != "" {
			text = strings.ReplaceAll(text, s, "•••")
		}
	}
	return text
}

func databaseEnv(values map[string]string) []string {
	out := make([]string, 0, len(DatabaseVariables))
	for _, name := range DatabaseVariables {
		out = append(out, name+"="+values[name])
	}
	return out
}

// ClearDatabase leaves an empty database, or refuses one with tables of others.
func ClearDatabase(ctx context.Context, in ClearDatabaseIn) error {
	t, clean, err := newAppTools(in.Site, in.PHP, nil)
	if err != nil {
		return err
	}
	defer clean()
	env := databaseEnv(in.Database)
	if in.Ours {
		env = append(env, "BCP_CLEAR=1")
	}
	return t.script(ctx, env, nil, "clear.php")
}

func addTYPO3Settings(root *os.Root) error {
	if err := root.MkdirAll("config/system", dirMode); err != nil {
		return err
	}
	return writeNew(root, "config/system/additional.php", appFile("typo3-additional.php"), 0o640)
}

func setupTYPO3(ctx context.Context, t appTools, root *os.Root, in AppSetupIn, database []string) error {
	// https://docs.typo3.org/permalink/t3start:install: every question of the setup has a variable.
	typo3 := append(phpCommand(t.php), "vendor/bin/typo3")
	if out, err := t.run(ctx, []string{
		"TYPO3_DB_DRIVER=mysqli", "TYPO3_DB_HOST=" + in.Database["DB_HOST"], "TYPO3_DB_PORT=" + in.Database["DB_PORT"],
		"TYPO3_DB_DBNAME=" + in.Database["DB_NAME"], "TYPO3_DB_USERNAME=" + in.Database["DB_USER"], "TYPO3_DB_PASSWORD=" + in.Database["DB_PASSWORD"],
		"TYPO3_SETUP_ADMIN_USERNAME=" + in.User, "TYPO3_SETUP_ADMIN_EMAIL=" + in.Email, "TYPO3_SETUP_ADMIN_PASSWORD=" + in.Password,
		"TYPO3_PROJECT_NAME=" + in.Title, "TYPO3_SETUP_CREATE_SITE=http://localhost/", "TYPO3_SERVER_TYPE=other",
	}, nil, append(typo3, "setup", "--no-interaction", "--force")...); err != nil {
		return fmt.Errorf("typo3 setup: %s", printable(strings.Join(strings.Fields(hide(out, in.Password, in.Database["DB_PASSWORD"])), " ")))
	}
	if err := t.script(ctx, nil, nil, "typo3.php"); err != nil {
		return fmt.Errorf("finish the settings of TYPO3: %w", err)
	}
	if err := errors.Join(
		writeNew(root, "public/.user.ini", "; TYPO3 asks for at least 1500.\nmax_input_vars = 1500\n", 0o644),
		root.RemoveAll("public/_assets"), // links
	); err != nil {
		return err
	}
	for _, command := range []string{"asset:publish", "cache:flush"} {
		if _, err := t.run(ctx, database, nil, append(typo3, command)...); err != nil {
			return namedError("typo3 "+command, err)
		}
	}
	return nil
}

var drupalSettings = template.Must(template.New("").Parse(appFile("drupal-settings.tmpl")))

func setupDrupal(ctx context.Context, t appTools, root *os.Root, in AppSetupIn, database []string) error {
	settings, err := root.ReadFile("web/sites/default/default.settings.php")
	if err != nil {
		return err
	}
	text := bytes.NewBuffer(settings)
	if err := drupalSettings.Execute(text, rand.Text()+rand.Text()); err != nil {
		return err
	}
	// Drupal takes over the settings only if the folder exists; otherwise it adds the password of the database to them.
	if err := root.MkdirAll("config/sync", dirMode); err != nil {
		return err
	}
	if err := writeNew(root, "web/sites/default/settings.php", text.String(), 0o640); err != nil {
		return err
	}
	input, err := json.Marshal(in) //nolint:gosec // the password goes to stdin
	if err != nil {
		return err
	}
	return t.script(ctx, database, input, "drupal.php")
}

func setupSymfony(ctx context.Context, t appTools, root *os.Root) error {
	if err := root.MkdirAll("src/Controller", dirMode); err != nil {
		return err
	}
	if err := writeNew(root, "src/Controller/HomeController.php", appFile("HomeController.php"), fileMode); err != nil {
		return err
	}
	// The site gets its own secret from the panel. Nothing of this one stays in the cache.
	env := []string{"APP_ENV=prod", "APP_DEBUG=0", "APP_SECRET=" + rand.Text()}
	_, err := t.run(ctx, env, nil, append(phpCommand(t.php), "bin/console", "cache:clear", "--no-interaction")...)
	return namedError("bin/console cache:clear", err)
}

func writeNew(root *os.Root, name, text string, mode fs.FileMode) error {
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	_, err = f.WriteString(text)
	return errors.Join(err, f.Close())
}

type appMark struct {
	Database string `json:"database"`
}

// PrepareApp runs in the app folder. It refuses files of others, and reports whether the tables in the database are left
// from an interrupted installation. Empty folders are fine: the panel creates the writable ones.
func PrepareApp(ctx context.Context, root *os.Root, database string) (clear bool, err error) {
	err = walk(ctx, root, ".", func(name string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if e.IsDir() || !strings.Contains(name, "/") && isOwnFile(name) {
			return nil
		}
		return proto.Errorf("conflict", "the folder of the site is not empty: it contains %s. Move its content away first", printable(name))
	})
	if err != nil || database == "" {
		return false, err
	}
	var mark appMark
	if err := readJSON(root, setupMark, &mark); err == nil && mark.Database == database {
		return true, nil
	}
	return false, nil
}

// MarkApp says that tables in the database are ours from now on. Call it once the database was found empty.
func MarkApp(root *os.Root, database string) error {
	text, err := json.Marshal(appMark{database})
	if err != nil {
		return err
	}
	if err := root.Remove(setupMark); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return writeNew(root, setupMark, string(text), 0o600)
}

// ActivateApp moves the finished app into place. site is the parent of both folders. The front controller goes last, so
// visitors get either nothing or a complete site.
func ActivateApp(site *os.Root, docroot string) error {
	index := docroot + "/index.php"
	if _, err := site.Lstat(installDir + "/" + index); errors.Is(err, fs.ErrNotExist) {
		index = docroot + "/index.html"
	}
	m := mover{root: site, last: index}
	err := m.merge(".")
	if err == nil {
		err = m.move(index)
	}
	if err != nil {
		return errors.Join(err, m.undo())
	}
	if err := site.Remove("app/" + setupMark); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

type mover struct {
	root *os.Root
	last string
	done []string
}

// merge moves what is new as a whole and looks into folders that exist on both sides.
func (m *mover) merge(dir string) error {
	entries, err := readDir(m.root, path.Join(installDir, dir))
	if err != nil {
		return err
	}
	for _, e := range entries {
		name := path.Join(dir, e.Name())
		if name == m.last {
			continue
		}
		if e.IsDir() && strings.HasPrefix(m.last, name+"/") { // the folder of the front controller
			if err := m.root.MkdirAll("app/"+name, dirMode); err != nil {
				return err
			}
		}
		if err := m.move(name); err != nil {
			return err
		}
	}
	return nil
}

func (m *mover) move(name string) error {
	from, to := path.Join(installDir, name), path.Join("app", name)
	there, err := m.root.Lstat(to)
	if errors.Is(err, fs.ErrNotExist) {
		if err := m.root.Rename(from, to); err != nil {
			return err
		}
		m.done = append(m.done, name)
		return nil
	}
	if err != nil {
		return err
	}
	st, err := m.root.Lstat(from)
	if err != nil {
		return err
	}
	if !st.IsDir() || !there.IsDir() {
		return proto.Errorf("conflict", "%s exists in the folder of the site already", printable(name))
	}
	// Drupal protects the folder of its settings, also from this.
	if err := m.root.Chmod(from, 0o755); err != nil {
		return err
	}
	if err := m.merge(name); err != nil {
		return err
	}
	return m.root.Chmod(to, st.Mode().Perm())
}

func (m *mover) undo() (err error) {
	for i := len(m.done) - 1; i >= 0; i-- {
		name := m.done[i]
		if dir := path.Dir(name); dir != "." {
			_ = m.root.Chmod("app/"+dir, 0o755)
		}
		err = errors.Join(err, m.root.Rename(path.Join("app", name), path.Join(installDir, name)))
	}
	return err
}

// DiscardApp empties the folder of an installation. Its parent belongs to root, which removes the folder itself.
func DiscardApp(site *os.Root) error {
	entries, err := readDir(site, installDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range entries {
		err = errors.Join(err, removeTree(site, installDir+"/"+e.Name()))
	}
	return err
}
