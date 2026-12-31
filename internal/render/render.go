// Package render turns typed input into config files. It is pure: nothing here reads or changes the system.
package render

import (
	"bytes"
	"embed"
	"fmt"
	"io/fs"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"text/template"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/sitemail"
	"bulwarkcp/internal/sshlogin"
)

const (
	SitesDir  = "/srv/sites/"
	ConfigDir = "/etc/bulwarkcp/"
	UnitDir   = "/etc/systemd/system/"
	RunDir    = "/run/bulwarkcp-site/"
	// FrankenDir is also the working folder of FrankenPHP: PHP reads a php.ini there, so only root may write to it.
	FrankenDir = ConfigDir + "frankenphp"
)

// Group says who besides root may read a file.
type Group int

const (
	GroupRoot Group = iota
	GroupSite
	GroupWeb // nginx's group
)

type File struct {
	Path    string
	Content string
	Mode    fs.FileMode
	Group   Group
	Secret  bool // values must be hidden before anybody sees the content
}

// Server describes the installed nginx.
type Server struct {
	User           string
	Group          string
	HTTP2Directive bool // "http2 on" instead of a listen parameter, since 1.25.1
	HTTP2Off       bool // on purpose, see the operation nginx.protocols
	HTTP3          bool
	IPv6           bool
}

// HTTP2Parameter and HTTP2Line are the two ways to switch HTTP/2 on.
func (s Server) HTTP2Parameter() bool { return !s.HTTP2Off && !s.HTTP2Directive }
func (s Server) HTTP2Line() bool      { return !s.HTTP2Off && s.HTTP2Directive }

type SiteInput struct {
	ops.Site
	Server Server
	// Exec is the command of an app with an absolute program path.
	Exec []string
	// Path is the PATH of the site's processes.
	Path string
	// MailRelay: the owner has a mail provider for the sites. UID is known once the site's user exists.
	MailRelay bool
	UID       int
	// WorkerUnits is empty while the workers have to stay off.
	WorkerUnits []WorkerUnit
}

//go:embed templates
var templateFiles embed.FS

var templates = template.Must(template.New("").Option("missingkey=error").Funcs(template.FuncMap{
	"nginx":        nginxValue,
	"nginxLiteral": nginxLiteral,
	"nginxRoot":    nginxRoot,
	"arg":          unitArg,
	"raw":          unitRaw,
	"env":          envFileValue,
	"ini":          iniValue,
	"caddy":        caddyValue,
	"redirectFrom": redirectFrom,
	"redirectTo":   redirectTo,
	"add":          func(a, b int) int { return a + b },
	"mul":          func(a, b int) int { return a * b },
}).ParseFS(templateFiles, "templates/*.tmpl"))

func execute(name string, data any) (string, error) {
	var out bytes.Buffer
	if err := templates.ExecuteTemplate(&out, name, data); err != nil {
		return "", fmt.Errorf("render %s: %w", name, err)
	}
	return out.String(), nil
}

// RedirectPath decodes the source of a redirect, because nginx compares locations with the decoded URI.
func RedirectPath(from string) (string, error) {
	decoded, err := url.PathUnescape(from)
	if err != nil {
		return "", err
	}
	return decoded, printable(decoded)
}

func redirectFrom(path string) (string, error) {
	decoded, err := RedirectPath(path)
	if err != nil {
		return "", err
	}
	return nginxLiteral(decoded)
}

// redirectTo keeps the visitor's query string unless the target brings its own.
func redirectTo(target string) (string, error) {
	quoted, err := nginxValue(target)
	if err != nil || strings.ContainsAny(target, "?#") {
		return quoted, err
	}
	return strings.TrimSuffix(quoted, `"`) + `$is_args$args"`, nil
}

// Names of a site's units.
func MainUnit(site string) string      { return "bulwarkcp-site-" + site + ".service" }
func SocketUnit(site string) string    { return "bulwarkcp-site-" + site + ".socket" }
func MemcachedUnit(site string) string { return "bulwarkcp-site-" + site + "-memcached.service" }
func RedisUnit(site string) string     { return "bulwarkcp-site-" + site + "-redis.service" }
func SliceUnit(site string) string     { return "bulwarkcpsite-" + site + ".slice" }

// FrankenPHP has units and a socket of its own, so that both runtimes can run while nginx moves from one to the other.
func FrankenUnit(site string) string       { return "bulwarkcp-site-" + site + "-frankenphp.service" }
func FrankenSocketUnit(site string) string { return "bulwarkcp-site-" + site + "-frankenphp.socket" }

func VhostPath(site string) string    { return ConfigDir + "nginx/sites/" + site + ".conf" }
func AuthPath(site string) string     { return ConfigDir + "nginx/auth/" + site }
func PHPPath(site string) string      { return ConfigDir + "php/" + site + ".conf" }
func FrankenPath(site string) string  { return FrankenDir + "/" + site + ".Caddyfile" }
func EnvPath(site string) string      { return ConfigDir + "env/" + site + ".env" }
func TmpfilesPath(site string) string { return "/etc/tmpfiles.d/bulwarkcp-site-" + site + ".conf" }

// SitePaths lists every file a site can have, so that leftovers of an earlier configuration can be removed. Units of workers have names
// that people choose, see WorkerFiles.
func SitePaths(site string) []string {
	return append(MailPaths(site), []string{
		VhostPath(site), AuthPath(site), PHPPath(site), EnvPath(site), TmpfilesPath(site),
		UnitDir + SliceUnit(site), UnitDir + SocketUnit(site), UnitDir + MainUnit(site),
		UnitDir + MemcachedUnit(site), UnitDir + RedisUnit(site),
		FrankenPath(site), UnitDir + FrankenSocketUnit(site), UnitDir + FrankenUnit(site),
		UnitDir + PageCacheSocketUnit(site), UnitDir + PageCacheUnit(site),
	}...)
}

// The methods below are used by the templates.

func (s SiteInput) Home() string    { return SitesDir + s.Name }
func (s SiteInput) User() string    { return "s_" + s.Name }
func (s SiteInput) App() string     { return s.Home() + "/app" }
func (s SiteInput) Run() string     { return RunDir + s.Name }
func (s SiteInput) Slice() string   { return SliceUnit(s.Name) }
func (s SiteInput) CertDir() string { return ConfigDir + "certs/" + s.Certificate }
func (s SiteInput) TLS() bool       { return s.Certificate != "" }
func (s SiteInput) Offline() bool   { return s.Suspended || s.Maintenance }
func (s SiteInput) Served() bool    { return s.Kind == "static" || s.Kind == "php" }

// FrankenPHP reports whether that runs the site's PHP instead of PHP-FPM.
func (s SiteInput) FrankenPHP() bool { return UsesFrankenPHP(s.Site) }

func UsesFrankenPHP(s ops.Site) bool { return s.Kind == "php" && s.PHP.Runtime == "frankenphp" }

// Socket is where nginx reaches the site's PHP. The two runtimes speak different protocols, so they never share one.
func (s SiteInput) Socket() string {
	if s.FrankenPHP() {
		return s.Run() + "/frankenphp.sock"
	}
	return s.Run() + "/php.sock"
}

func (s SiteInput) SocketUnit() string { return PHPSocketUnit(s.Site) }

// ProcessUnit runs the site's PHP or app.
func ProcessUnit(s ops.Site) string {
	if UsesFrankenPHP(s) {
		return FrankenUnit(s.Name)
	}
	return MainUnit(s.Name)
}

func PHPSocketUnit(s ops.Site) string {
	if UsesFrankenPHP(s) {
		return FrankenSocketUnit(s.Name)
	}
	return SocketUnit(s.Name)
}

// Worker is the path of the script that FrankenPHP keeps loaded, as visitors see it, or "".
func (s SiteInput) Worker() string {
	if !s.FrankenPHP() || s.PHP.WorkerScript == "" {
		return ""
	}
	return "/" + s.PHP.WorkerScript
}

// Threads limits FrankenPHP. The one thread for scripts besides the worker comes on top of the workers.
func (s SiteInput) Threads() int { return max(s.PHP.MaxChildren, s.PHP.Workers+1) }

// Root is the document root, and the working folder of an app.
func (s SiteInput) Root() string { return below(s.App(), s.Docroot) }

func below(dir, rel string) string {
	if rel == "." {
		return dir
	}
	return dir + "/" + rel
}

// MainDomain is where the redirect domains lead: the first one that isn't a wildcard.
func (s SiteInput) MainDomain() (string, error) {
	for _, d := range s.Domains {
		if !strings.HasPrefix(d, "*") {
			return d, nil
		}
	}
	return "", fmt.Errorf("redirecting other domains needs a domain without *")
}

// MaxUpload is the largest request in MB that a proxy or an app gets.
func (s SiteInput) MaxUpload() int {
	if s.UploadMB == 0 {
		return 256
	}
	return s.UploadMB
}

// Defines reports whether the site's own snippet already sets a directive.
func (s SiteInput) Defines(directive string) bool {
	return validate.TopLevelDirectives(s.Snippet)[directive]
}

// Fast keeps PHP and its compiled code ready: it starts with the server, and bulwarkcp-idle leaves it alone. The number of
// processes still follows the visitors, because pm = dynamic starts more of them only once a second.
func (s SiteInput) Fast() bool { return KeepsPHP(s.Site) }

func KeepsPHP(s ops.Site) bool { return s.Kind == "php" && s.Performance == "fast" }

// Opcache is the size in MB of the shared code cache. Its pages cost memory only once they are used.
func (s SiteInput) Opcache() int { return min(128, max(32, s.Limits.MemoryMB/8)) }

// Interned is the part of Opcache for strings.
func (s SiteInput) Interned() int { return max(4, s.Opcache()/8) }

// OpcacheOff has PHP compile every script anew for each request. The cache is then never touched, so it takes no memory.
func (s SiteInput) OpcacheOff() bool { return s.PHP.Opcache == "off" }

// SessionDivisor: one of that many requests with a session deletes the old ones. More of them do if the site wants a certain lifetime.
func (s SiteInput) SessionDivisor() int {
	if s.PHP.SessionMinutes > 0 {
		return 100
	}
	return 1000
}

// Writable lists the folders the site's process may change.
func (s SiteInput) Writable() []string {
	out := []string{s.Home() + "/tmp"}
	if !s.LockCode {
		return append(out, s.App())
	}
	for _, p := range outermost(s.WritablePaths) {
		out = append(out, below(s.App(), p))
	}
	return out
}

// outermost drops paths inside others: systemd makes no mount for those, and mount-guard expects one for each.
func outermost(paths []string) []string {
	var out []string
	for i, p := range paths {
		covered := slices.ContainsFunc(paths, func(q string) bool { return q == "." && p != "." || strings.HasPrefix(p, q+"/") })
		if !covered && !slices.Contains(paths[:i], p) {
			out = append(out, p)
		}
	}
	return out
}

// Guarded: systemd follows a link that the site puts in place of a writable folder, so the process starts only after
// "mount-guard" has seen in the finished sandbox that exactly these folders are writable. All other folders have a parent
// that only root can change.
func (s SiteInput) Guarded() bool { return s.LockCode && len(s.WritablePaths) > 0 }

// reservedEnv holds names that would confuse systemd or PHP-FPM.
var reservedEnv = map[string]bool{
	"FPM_SOCKETS": true, "LISTEN_FDS": true, "LISTEN_PID": true, "LISTEN_FDNAMES": true, "NOTIFY_SOCKET": true,
}

// reservedFrankenEnv would replace the settings of FrankenPHP: its php.ini, its admin API, its folders and the Go runtime.
var reservedFrankenEnv = map[string]bool{
	"PHPRC": true, "PHP_INI_SCAN_DIR": true, "CADDY_ADMIN": true, "XDG_CONFIG_HOME": true, "XDG_DATA_HOME": true, "GODEBUG": true,
}

// ReservedEnv reports whether a site may not set a variable.
func ReservedEnv(s ops.Site, name string) bool {
	return reservedEnv[name] || UsesFrankenPHP(s) && reservedFrankenEnv[name]
}

// Variables is the environment of the site; a later entry wins.
func (s SiteInput) Variables() []ops.Env {
	var out []ops.Env
	if s.MemcachedMB > 0 {
		out = append(out, ops.Env{Name: "MEMCACHED_SOCKET", Value: s.Run() + "/memcached.sock"})
	}
	if s.RedisMB > 0 {
		out = append(out, ops.Env{Name: "REDIS_SOCKET", Value: s.Run() + "/redis.sock"})
	}
	if s.PageCache() {
		out = append(out, ops.Env{Name: "PAGE_CACHE_SOCKET", Value: s.PageCacheSocket()})
	}
	if s.Mail {
		out = append(out, ops.Env{Name: "SENDMAIL_PATH", Value: sitemail.Sendmail},
			ops.Env{Name: "PHP_INI_SCAN_DIR", Value: ":" + sitemail.INIFolder}) // for PHP on the command line, after its own folder
	}
	switch s.Kind {
	case "app":
		out = append(out, ops.Env{Name: "HOST", Value: "127.0.0.1"})
	case "php": // for the list of trusted hosts that many applications keep
		out = append(out, ops.Env{Name: "SITE_DOMAINS", Value: strings.Join(s.Domains, " ")})
	}
	out = append(out, s.Env...)
	if s.Kind == "app" {
		out = append(out, ops.Env{Name: "PORT", Value: fmt.Sprint(s.Port)})
	}
	return out
}

type item struct {
	when bool
	tmpl string
	file File
}

func renderAll(items []item, data any) ([]File, error) {
	var out []File
	for _, it := range items {
		if !it.when {
			continue
		}
		content, err := execute(it.tmpl, data)
		if err != nil {
			return nil, err
		}
		it.file.Content = content
		if it.file.Mode == 0 {
			it.file.Mode = 0o644
		}
		out = append(out, it.file)
	}
	return out, nil
}

// SiteFiles renders everything root owns for a site.
func SiteFiles(s SiteInput) ([]File, error) {
	php, app, franken := s.Kind == "php", s.Kind == "app", s.FrankenPHP()
	files, err := renderAll([]item{
		{true, "vhost.tmpl", File{Path: VhostPath(s.Name), Mode: 0o600}},
		{len(s.BasicAuth) > 0, "auth.tmpl", File{Path: AuthPath(s.Name), Mode: 0o640, Group: GroupWeb, Secret: true}},
		{php && !franken, "fpm.tmpl", File{Path: PHPPath(s.Name), Mode: 0o640, Group: GroupSite}},
		{franken, "frankenphp.tmpl", File{Path: FrankenPath(s.Name), Mode: 0o640, Group: GroupSite}},
		{true, "env.tmpl", File{Path: EnvPath(s.Name), Mode: 0o600, Secret: true}},
		{true, "tmpfiles.tmpl", File{Path: TmpfilesPath(s.Name)}},
		{true, "slice.tmpl", File{Path: UnitDir + SliceUnit(s.Name)}},
		{php, "socket.tmpl", File{Path: UnitDir + s.SocketUnit()}},
		{php || app, "service.tmpl", File{Path: UnitDir + ProcessUnit(s.Site)}},
		{s.MemcachedMB > 0, "memcached.tmpl", File{Path: UnitDir + MemcachedUnit(s.Name)}},
		{s.RedisMB > 0, "redis.tmpl", File{Path: UnitDir + RedisUnit(s.Name)}},
		{s.PageCache(), "page-cache-socket.tmpl", File{Path: UnitDir + PageCacheSocketUnit(s.Name)}},
		{s.PageCache(), "page-cache-service.tmpl", File{Path: UnitDir + PageCacheUnit(s.Name)}},
	}, s)
	if err != nil {
		return nil, err
	}
	workers, err := workerFiles(s)
	if err != nil {
		return nil, err
	}
	mail, err := MailFiles(s)
	return slices.Concat(files, workers, mail), err
}

// Vhost renders only the nginx config of a site.
func Vhost(s SiteInput) (File, error) {
	content, err := execute("vhost.tmpl", s)
	return File{Path: VhostPath(s.Name), Content: content, Mode: 0o600}, err
}

// Redact hides the values of a secret file and keeps its names.
func Redact(f File) string {
	if !f.Secret {
		return f.Content
	}
	lines := strings.Split(f.Content, "\n")
	for i, line := range lines {
		if at := strings.IndexAny(line, "=:"); at >= 0 && !strings.HasPrefix(line, "#") {
			lines[i] = line[:at+1] + "•••"
		}
	}
	return strings.Join(lines, "\n")
}

// SetupFiles renders the shared nginx config, the offline pages, log rotation and the shared units.
func SetupFiles(s Server) ([]File, error) {
	return renderAll([]item{
		{true, "shared.tmpl", File{Path: "/etc/nginx/conf.d/bulwarkcp.conf"}},
		{true, "paths.tmpl", File{Path: "/etc/nginx/conf.d/bulwarkcp-paths.conf"}},
		{true, "limits.tmpl", File{Path: "/etc/nginx/conf.d/bulwarkcp-limits.conf"}},
		{true, "server-common.tmpl", File{Path: ConfigDir + "nginx/server.conf"}},
		{true, "tls.tmpl", File{Path: ConfigDir + "nginx/tls.conf"}},
		{true, "acme.tmpl", File{Path: ConfigDir + "nginx/acme.conf"}},
		{true, "maintenance.tmpl", File{Path: ConfigDir + "nginx/pages/maintenance.html"}},
		{true, "suspended.tmpl", File{Path: ConfigDir + "nginx/pages/suspended.html"}},
		{true, "logrotate.tmpl", File{Path: "/etc/logrotate.d/bulwarkcp"}},
		{true, "idle-service.tmpl", File{Path: UnitDir + "bulwarkcp-idle.service"}},
		{true, "idle-timer.tmpl", File{Path: UnitDir + IdleTimer}},
		{true, "local-ports-service.tmpl", File{Path: UnitDir + LocalPortsUnit}},
		{true, "local-ports-nftables.tmpl", File{Path: NftablesDropInDir + "/50-bulwarkcp.conf"}},
	}, map[string]any{"Server": s})
}

const (
	FirewallUnit = "bulwarkcp-firewall.service"
	BlocksUnit   = "bulwarkcp-blocks.service"
)

// FirewallUnits load the firewall and the blocked networks at boot.
func FirewallUnits() ([]File, error) {
	return renderAll([]item{
		{true, "firewall-service.tmpl", File{Path: UnitDir + FirewallUnit}},
		{true, "blocks-service.tmpl", File{Path: UnitDir + BlocksUnit}},
	}, nil)
}

const (
	IdleTimer  = "bulwarkcp-idle.timer"
	LDBService = "bulwarkcp-ldb.service"
	LDBSocket  = "bulwarkcp-ldb.socket"
	LDBVhost   = ConfigDir + "nginx/ldb.conf"
	PanelPath  = ConfigDir + "nginx/panel.conf"
	// placeholderDir holds a certificate that says nothing about this server.
	placeholderDir = ConfigDir + "nginx/placeholder"
)

// LDBPaths are the files of the optional database tool.
var LDBPaths = []string{LDBVhost, ConfigDir + "nginx/ldb-app.conf", ConfigDir + "ldb/fpm.conf", UnitDir + LDBSocket, UnitDir + LDBService, ConfigDir + "ldb/cookies.php"}

func LDBFiles(s Server, phpVersion string) ([]File, error) {
	return renderAll([]item{
		{true, "ldb.tmpl", File{Path: LDBPaths[0]}},
		{true, "ldb-app.tmpl", File{Path: LDBPaths[1]}},
		{true, "ldb-fpm.tmpl", File{Path: LDBPaths[2]}},
		{true, "ldb-socket.tmpl", File{Path: LDBPaths[3]}},
		{true, "ldb-service.tmpl", File{Path: LDBPaths[4]}},
		{true, "ldb-cookies.tmpl", File{Path: LDBPaths[5]}},
	}, map[string]any{"Server": s, "PHPVersion": phpVersion})
}

// SFTPPath comes after most other files, but its Match blocks win over what they say in general.
const SFTPPath = "/etc/ssh/sshd_config.d/50-bulwarkcp.conf"

// SSHD is the drop-in that locks SFTP users into their site and, with shell, lets the shared account open shells in sites.
func SSHD(shell bool) (File, error) {
	content, err := execute("sshd.tmpl", map[string]any{"Shell": shell, "Account": sshlogin.Account, "Program": sshlogin.Program})
	return File{Path: SFTPPath, Content: content, Mode: 0o644}, err
}

// DefaultTLS is the certificate for visitors who name no host. in is empty when the panel isn't exposed.
func DefaultTLS(in ops.PanelExposeIn) (File, error) {
	dir := placeholderDir
	if _, err := netip.ParseAddr(in.Hostname); err == nil {
		dir = ConfigDir + "certs/" + in.Certificate
	}
	content, err := execute("default-tls.tmpl", map[string]any{"CertDir": dir})
	return File{Path: ConfigDir + "nginx/default-tls.conf", Content: content, Mode: 0o644}, err
}

// PanelVPN: the devices come before the network that is closed, and that before the list, which can have a larger network around both.
type PanelVPN struct {
	Network netip.Prefix // invalid: there is no VPN
	Devices []string     // that may open the panel
}

// Panel exposes the panel, and LDB if it is set up, on a hostname or an IP address.
func Panel(in ops.PanelExposeIn, devices PanelVPN, s Server, ldb bool) (File, error) {
	name := in.Hostname
	if ip, err := netip.ParseAddr(name); err == nil && ip.Is6() {
		name = "[" + name + "]" // as in the Host header
	}
	s.HTTP3 = false // who may open the panel goes by address, and a connection of QUIC may change its address later
	content, err := execute("panel.tmpl", map[string]any{
		"Server": s, "Name": name, "CertDir": ConfigDir + "certs/" + in.Certificate, "AllowIPs": in.AllowIPs, "VPN": devices, "LDB": ldb,
	})
	return File{Path: PanelPath, Content: content, Mode: 0o600}, err
}
