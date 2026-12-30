package siteops

import (
	_ "embed"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"text/template"
	"time"

	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/validate"
)

const (
	nodeRuntimes = "/opt/bulwarkcp/runtimes/node"
	systemPath   = "/usr/local/bin:/usr/bin:/bin"
)

// isolation is what every command outside the panel gets. It matches internal/render/templates/sandbox.tmpl.
var isolation = []string{
	"UMask=0022",
	"NoNewPrivileges=yes",
	// The website runs as the same user, but may be able to write to less. Without a capability that it lacks it could get at the
	// files of this command through /proc/<pid>/root. This one only lets a process keep the computer from going to sleep. The agent's
	// helpers have another one, which this command lacks in turn, see exec.helperCapability.
	"CapabilityBoundingSet=CAP_BLOCK_SUSPEND",
	"AmbientCapabilities=CAP_BLOCK_SUSPEND",
	"ProtectSystem=strict",
	"ProtectHome=yes",
	"PrivateTmp=yes",
	"PrivateDevices=yes",
	"ProtectProc=invisible",
	"ProtectHostname=yes",
	"ProtectClock=yes",
	"ProtectKernelTunables=yes",
	"ProtectKernelModules=yes",
	"ProtectKernelLogs=yes",
	"ProtectControlGroups=yes",
	"RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6 AF_NETLINK",
	"RestrictNamespaces=yes",
	"RestrictRealtime=yes",
	"LockPersonality=yes",
	"KeyringMode=private",
	"RemoveIPC=yes",
	"PrivateIPC=yes",
	"TemporaryFileSystem=/dev/shm:mode=1777",
	// Who signed in to the server, and from where. The units of others tell their names and commands, also through D-Bus and Varlink.
	"InaccessiblePaths=-/run/utmp -/var/log/wtmp -/var/log/lastlog -/var/log/btmp -/var/lib/wtmpdb -/var/lib/lastlog -/run/systemd/sessions -/run/systemd/users -/run/systemd/seats -/run/dbus -/run/systemd/units -/run/systemd/transient -/run/systemd/io.systemd.Manager -/run/systemd/io.systemd.Login -/etc/systemd/system",
	"SystemCallArchitectures=native",
	"SystemCallFilter=@system-service",
	"SystemCallErrorNumber=EPERM",
}

// Sandbox lists the systemd properties for commands that run as a site's user, in units and in transient services.
func Sandbox(site string) []string {
	return append([]string{
		"User=s_" + site,
		"Slice=bulwarkcpsite-" + site + ".slice",
		"TemporaryFileSystem=/srv/sites:ro", // other sites do not exist for this one
		"BindReadOnlyPaths=" + siteDir(site),
		"ReadWritePaths=" + AppDir(site) + " " + siteDir(site) + "/tmp",
		hiddenSettings,
	}, isolation...)
}

// hiddenSettings tell the names, domains and keys of other sites.
const hiddenSettings = "InaccessiblePaths=-/etc/bulwarkcp -/etc/tmpfiles.d"

// ReadingSandbox is the Sandbox for work that only reads files of the site, whatever they make it do.
func ReadingSandbox(site string) []string {
	return slices.DeleteFunc(Sandbox(site), func(p string) bool { return strings.HasPrefix(p, "ReadWritePaths=") })
}

// HomeDir is the home of scheduled commands and builds. The website can't write to it, only to the site's tmp: programs read their
// settings here, and these may name code to run.
func HomeDir(site string) string { return siteDir(site) + "/home" }

// JobSandbox is the Sandbox for commands that use HomeDir.
func JobSandbox(site string) []string { return append(Sandbox(site), "ReadWritePaths=-"+HomeDir(site)) }

// EnvironmentFile is optional: a site without variables has none. systemd reads it as root.
func EnvironmentFile(site string) string {
	return "EnvironmentFile=-/etc/bulwarkcp/env/" + site + ".env"
}

// nodeBin returns the folder of the newest installed Node.js, or "".
func nodeBin() string {
	found, _ := filepath.Glob(nodeRuntimes + "/*/bin")
	major := func(dir string) int {
		n, _ := strconv.Atoi(path.Base(path.Dir(dir)))
		return n
	}
	slices.SortFunc(found, func(a, b string) int { return major(b) - major(a) })
	if len(found) == 0 {
		return ""
	}
	return found[0]
}

// SearchPath is the PATH of a site's commands. first comes before everything else.
func SearchPath(first ...string) string {
	return strings.Join(slices.DeleteFunc(append(first, nodeBin(), systemPath), func(s string) bool { return s == "" }), ":")
}

// ThreadSafePHP stands for the PHP that belongs to FrankenPHP, where PHPBinary takes a version.
const ThreadSafePHP = "-zts"

// PHPBinary returns the interpreter of a PHP version, or the default one for "".
func PHPBinary(version string) string { return "/usr/bin/php" + version }

// ResolveCommand replaces the first argument by an absolute path. inApp reports that this path is in the app folder and
// still has to be checked as the site user.
func ResolveCommand(site, phpVersion string, command []string) (resolved []string, inApp bool, err error) {
	name, args := command[0], command[1:]
	if strings.HasPrefix(name, nodeRuntimes+"/") && path.Clean(name) == name {
		return command, false, executable(name)
	}
	if path.IsAbs(name) {
		rel, ok := strings.CutPrefix(name, AppDir(site)+"/")
		if !ok {
			return nil, false, proto.Errorf("invalid", "%s: use a command name or a path inside the app folder", name)
		}
		name = "./" + rel
	}
	if !strings.Contains(name, "/") {
		switch name {
		case "php":
			return append([]string{PHPBinary(phpVersion)}, args...), false, executable(PHPBinary(phpVersion))
		case "composer", "wp": // PHP scripts, which would pick the system's default version
			if script := lookup(name); script != "" {
				return append([]string{PHPBinary(phpVersion), script}, args...), false, executable(PHPBinary(phpVersion))
			}
		}
		if found := lookup(name); found != "" {
			return append([]string{found}, args...), false, nil
		}
	}
	rel := path.Clean(name)
	if err := validate.RelPath(rel); err != nil || rel == "." {
		return nil, false, proto.Errorf("invalid", "%s: use a command name or a path inside the app folder", name)
	}
	return append([]string{AppDir(site) + "/" + rel}, args...), true, nil
}

func lookup(name string) string {
	for dir := range strings.SplitSeq(SearchPath(), ":") {
		if file := dir + "/" + name; executable(file) == nil {
			return file
		}
	}
	return ""
}

func executable(file string) error {
	st, err := os.Stat(file)
	if err != nil || !st.Mode().IsRegular() || st.Mode()&0o111 == 0 {
		return proto.Errorf("not_found", "%s is not installed", path.Base(file))
	}
	return nil
}

// CheckExecutable runs as the site user, for commands in the app folder.
func CheckExecutable(root *os.Root, name string) error {
	name, err := resolve(root, name)
	if err != nil {
		return err
	}
	st, err := root.Stat(name)
	if err != nil {
		return proto.Errorf("not_found", "%s: no such command", name)
	}
	if !st.Mode().IsRegular() || st.Mode()&0o100 == 0 {
		return proto.Errorf("invalid", "%s is not executable", name)
	}
	return nil
}

//go:embed cron.tmpl
var cronTemplates string

var cronUnits = template.Must(template.New("").Funcs(template.FuncMap{"exec": execLine, "literal": literal}).Parse(cronTemplates))

type CronUnit struct {
	Site     string
	ID       int64
	Schedule string
	OnceAt   int64 // in place of Schedule
	CatchUp  bool
	Command  []string // resolved
	Path     string
	Timeout  int
	Sandbox  []string
	EnvFile  string
}

func (c CronUnit) Name() string { return fmt.Sprintf("bulwarkcp-cron-%s-%d", c.Site, c.ID) }
func (c CronUnit) App() string  { return AppDir(c.Site) }
func (c CronUnit) Home() string { return HomeDir(c.Site) }

// Calendar is when the timer runs the command.
func (c CronUnit) Calendar() string {
	if c.OnceAt > 0 {
		return time.Unix(c.OnceAt, 0).UTC().Format("2006-01-02 15:04:05") + " UTC"
	}
	return c.Schedule
}

// Render returns the service and the timer.
func (c CronUnit) Render() (service, timer []byte, err error) {
	c.Sandbox, c.EnvFile = JobSandbox(c.Site), EnvironmentFile(c.Site)
	var s, t strings.Builder
	if err := cronUnits.ExecuteTemplate(&s, "service", c); err != nil {
		return nil, nil, err
	}
	if err := cronUnits.ExecuteTemplate(&t, "timer", c); err != nil {
		return nil, nil, err
	}
	return []byte(s.String()), []byte(t.String()), nil
}

// literal keeps systemd from expanding specifiers.
func literal(s string) string { return strings.ReplaceAll(s, "%", "%%") }

// execLine quotes a command so that systemd passes every argument on unchanged: no variables, specifiers, escapes,
// or ";" as a separator.
func execLine(command []string) (string, error) {
	escape := strings.NewReplacer(`\`, `\\`, `"`, `\"`, `%`, `%%`, `$`, `$$`)
	quoted := make([]string, len(command))
	for i, arg := range command {
		if err := validate.CommandArg(arg); err != nil {
			return "", err
		}
		quoted[i] = `"` + escape.Replace(arg) + `"`
	}
	if !path.IsAbs(command[0]) || strings.ContainsAny(command[0], `$"\`) {
		return "", fmt.Errorf("%q is not a path to a command", command[0])
	}
	return strings.Join(quoted, " "), nil
}
