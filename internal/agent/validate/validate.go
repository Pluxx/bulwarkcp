// Package validate holds the input rules of the agent operations. Every rule fails closed: it describes what is allowed.
package validate

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/crypto/ssh"
	"golang.org/x/net/idna"

	"bulwarkcp/internal/coding"
	"bulwarkcp/internal/lazyre"
)

func Errorf(field, format string, args ...any) error {
	return fmt.Errorf("%s: %s", field, fmt.Sprintf(format, args...))
}

func Wrap(field string, err error) error { return fmt.Errorf("%s: %w", field, err) }

// pattern compiles on first use: together the expressions take over 1 MB in each of the three programs.
func pattern(expr, message string) func(string) error {
	re := sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`\A(?:` + expr + `)\z`) })
	return func(s string) error {
		if !re().MatchString(s) {
			return errors.New(message)
		}
		return nil
	}
}

// TrialDatabase and its user exist only while a check of backups loads a dump. The name is fixed, so that the next check finds what a
// crash left, and nobody else may take it.
const TrialDatabase = "bulwarkcp_backup_trial"

var (
	SiteName          = pattern(`[a-z][a-z0-9]{0,23}`, "use 1 to 24 lowercase letters and digits, starting with a letter")
	StackName         = SiteName
	WorkerName        = pattern(`[a-z][a-z0-9]{0,29}`, "use 1 to 30 lowercase letters and digits, starting with a letter")
	WordPressSlug     = pattern(`[A-Za-z0-9_][A-Za-z0-9._-]{0,199}`, "not a plugin or theme")
	ServiceName       = pattern(`[a-zA-Z0-9][a-zA-Z0-9_-]{0,62}`, "not a service name")
	CertName          = pattern(`[a-z0-9][a-z0-9.-]{0,99}`, "not a certificate name")
	PHPExtension      = pattern(`[a-z0-9][a-z0-9-]{0,39}`, "not a PHP extension")
	PHPVersion        = pattern(`[78]\.[0-9]{1,2}`, "not a PHP version")
	EnvName           = pattern(`[A-Za-z_][A-Za-z0-9_]{0,127}`, "not a variable name")
	LoginName         = pattern(`[A-Za-z0-9._@-]{1,64}`, "not a user name")
	BcryptHash        = pattern(`\$2[aby]\$[0-9]{2}\$[./A-Za-z0-9]{53}`, "not a bcrypt hash")
	DBName            = pattern(`[a-z][a-z0-9_]{0,31}`, "use 1 to 32 lowercase letters, digits and underscores, starting with a letter")
	GeneratedPassword = pattern(`[A-Za-z0-9_-]{16,128}`, "use 16 to 128 letters, digits, - and _")
	TrashID           = pattern(`[0-9]{8}-[a-z0-9]{8}`, "not a trash id")
	ReleaseID         = pattern(`[0-9]{14}`, "not a release id")
	SnapshotID        = pattern(`[0-9a-f]{8,64}`, "not a snapshot id")
	CommandSocket     = pattern(`[A-Z2-7]{26}`, "not a name of a socket")
	TrashEntry        = pattern(`[0-9]{10}-[0-9]{1,3}-[A-Z2-7]{12}`, "not an entry of the trash") // time, depth of the path, random
	SHA256            = pattern(`[0-9a-f]{64}`, "not a SHA-256 checksum")
	ZipName           = pattern(`[a-z][a-z0-9]{0,23}-[0-9]{8}T[0-9]{6}Z\.zip`, "not a ZIP file of the panel")
	TenantID          = pattern(`[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}`, "use the directory (tenant) ID, such as 12345678-90ab-cdef-1234-567890abcdef")
	DriveID           = pattern(`[A-Za-z0-9!_-]{1,200}`, "not a drive")
	Token             = pattern(`[A-Za-z0-9_-]{16,64}`, "not a token")
	ETag              = pattern(`[0-9a-f]{16,64}`, "not an etag")
	FileMode          = pattern(`0?[0-7]{3}`, "use three octal digits, such as 644")
	Comment           = pattern(`[A-Za-z0-9 ._:/()-]{0,80}`, "use up to 80 plain characters")
	GitRef            = pattern(`[A-Za-z0-9][A-Za-z0-9._/-]{0,199}`, "not a branch, tag or commit")
	ImageRef          = pattern(`(?:[a-z0-9](?:[a-z0-9.-]{0,120}[a-z0-9])?(?::[0-9]{1,5})?/)?[a-z0-9]+(?:(?:[._]|__|-+)[a-z0-9]+)*(?:/[a-z0-9]+(?:(?:[._]|__|-+)[a-z0-9]+)*){0,7}(?::[A-Za-z0-9_][A-Za-z0-9._-]{0,127}(?:@sha256:[0-9a-f]{64})?|@sha256:[0-9a-f]{64})`, "use an image with a tag or a digest, such as ghcr.io/me/app:1.4")
	RegistryUser      = pattern(`[A-Za-z0-9._@+$-]{1,128}`, "not a user name of a registry")
	GoPackage         = pattern(`\.(?:/[A-Za-z0-9_][A-Za-z0-9._-]{0,99}){0,10}`, "use the folder of the program, such as ./cmd/server")
	URLPath           = pattern(`/[A-Za-z0-9._~/%+@-]{0,500}`, "use a path such as /old-page")
	ManagedService    = pattern(`nginx|mariadb|postgresql|docker|crowdsec|fail2ban|ssh|php[78]\.[0-9]{1,2}-fpm`, "not a managed service")
	// ProjectKeyName is a part of a file name and of a command that people copy.
	ProjectKeyName = pattern(`[A-Za-z0-9][A-Za-z0-9_-]{0,39}`, "use 1 to 40 letters, digits, - and _, not - or _ first")
	// WorkspaceName is also a part of the name of a systemd slice, see siteops.WorkspaceSlice.
	WorkspaceName  = pattern(`[a-z](?:[a-z0-9_-]{0,22}[a-z0-9])?`, "use 1 to 24 small letters, digits, - and _, a letter first and no - or _ at the end")
	Component      = pattern(`mariadb|postgresql|docker|crowdsec|fail2ban|memcached|redis|restic|rclone|tmux|smartmontools|wireguard|composer|wp-cli|ldb|php7\.4|php8\.[0-9]|frankenphp8\.5|node(?:20|22|24|26)`, "not a known component")
	PanelVersion   = pattern(`[0-9][0-9A-Za-z.+~]{0,63}`, "not a version of BulwarkCP")
	WordPressUser  = pattern(`[A-Za-z0-9._@-]{1,60}`, "use 1 to 60 letters, digits and . _ @ -")
	mailbox        = pattern(`[A-Za-z0-9._%+'-]{1,64}`, "not an email address")
	hostLabel      = lazyre.New(`\A[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\z`)
	repositoryPath = lazyre.New(`\A[A-Za-z0-9._~/-]{1,200}\z`)
	calendarChars  = lazyre.New(`\A[A-Za-z0-9*:,./ -]{1,100}\z`)
)

func hasControl(s string) bool {
	return !utf8.ValidString(s) || strings.ContainsFunc(s, unicode.IsControl)
}

// Domain accepts lowercase ASCII (punycode) names with at least two labels; the first may be "*".
func Domain(s string) error {
	bad := errors.New("not a valid domain name")
	labels := strings.Split(strings.TrimPrefix(s, "*."), ".")
	if len(s) > 253 || len(labels) < 2 {
		return bad
	}
	for _, l := range labels {
		if !hostLabel.MatchString(l) {
			return bad
		}
	}
	if strings.Trim(labels[len(labels)-1], "0123456789") == "" {
		return errors.New("use a domain name, not an IP address")
	}
	if _, err := idna.Lookup.ToASCII(strings.TrimPrefix(s, "*.")); err != nil {
		return bad
	}
	return nil
}

// SavePath is a place in a volume, from a recipe. Its last part may be "*".
func SavePath(s string) error {
	if err := FilePath(s); err != nil || s == "." || strings.Contains(strings.TrimSuffix(s, "/*"), "*") {
		return errors.New("not a place in the volume")
	}
	return nil
}

var (
	saveMarker = lazyre.New(`\A[A-Za-z0-9_][A-Za-z0-9._*-]{0,60}\z`)
	saveEnding = lazyre.New(`\A_[a-z_]{1,30}\z`)
	saveVolume = lazyre.New(`\A[a-z0-9][a-z0-9_-]{0,60}\z`)
)

func SaveMarker(s string) error {
	if s != "" && !saveMarker.MatchString(s) {
		return errors.New("not a file name")
	}
	return nil
}

func SaveEnding(s string) error {
	if !saveEnding.MatchString(s) {
		return errors.New("not the ending of a folder")
	}
	return nil
}

func SaveVolume(s string) error {
	if !saveVolume.MatchString(s) {
		return errors.New("not the name of a volume")
	}
	return nil
}

// FilePath accepts a clean path below a site's folder; "." is the folder itself. It is for paths that only reach the file system, where
// every name people use must work.
func FilePath(s string) error {
	if s == "" || len(s) > 1024 || !utf8.ValidString(s) || hasControl(s) || path.IsAbs(s) || path.Clean(s) != s || s == ".." || strings.HasPrefix(s, "../") {
		return errors.New("not a path inside the site")
	}
	return nil
}

// WorkspaceMark goes before the name of a workspace where a site could be meant as well. No name of a site can begin like that.
const WorkspaceMark = "@"

// FilePlace is a site, or a workspace with its mark.
func FilePlace(s string) error {
	if name, ok := strings.CutPrefix(s, WorkspaceMark); ok {
		return WorkspaceName(name)
	}
	return SiteName(s)
}

// FileName is one entry of a folder.
func FileName(s string) error {
	if s == "" || s == "." || s == ".." || len(s) > 255 || strings.Contains(s, "/") || !utf8.ValidString(s) || hasControl(s) {
		return errors.New("not a file name")
	}
	return nil
}

// RelPath is for paths that also end up in a config file.
func RelPath(s string) error {
	if err := FilePath(s); err != nil {
		return err
	}
	if strings.ContainsAny(s, "\"'\\$%;{}`*?") {
		return errors.New("contains characters that are not supported here")
	}
	return nil
}

// LongText is what a person writes to an agent or into a commit.
func LongText(s string) error {
	if strings.TrimSpace(s) == "" || len(s) > 20_000 || !utf8.ValidString(s) {
		return errors.New("use 1 to 20000 bytes of text")
	}
	if strings.ContainsFunc(s, func(r rune) bool { return r != '\n' && r != '\t' && unicode.IsControl(r) }) {
		return errors.New("contains control characters")
	}
	return nil
}

// OptionalText is a LongText that may be empty.
func OptionalText(s string) error {
	if s == "" {
		return nil
	}
	return LongText(s)
}

var consoleVariable = pattern(`[A-Z_][A-Z0-9_]{0,63}`, "use 1 to 64 capital letters, digits and _, no digit first")

// ConsoleVariable leaves out the names that the console itself needs. In small letters they could replace a variable of its script.
func ConsoleVariable(s string) error {
	if err := consoleVariable(s); err != nil {
		return err
	}
	if slices.Contains([]string{"PATH", "HOME", "SHELL", "TERM", "PWD", "IFS", "ENV", "OPTIND", "OPTARG", "LINENO"}, s) || strings.HasPrefix(s, "BCP_") || strings.HasPrefix(s, "LD_") || strings.HasPrefix(s, "TMUX") {
		return errors.New("the console needs this name for itself")
	}
	return nil
}

func OptionalProjectKey(s string) error {
	if s == "" {
		return nil
	}
	return ProjectKeyName(s)
}

// CodingTool is a program that a console can run.
func CodingTool(s string) error {
	if _, found := coding.Find(s); !found {
		return errors.New("not a known coding agent")
	}
	return nil
}

// WorkerScript is a PHP file below the document root that visitors can reach, because nginx has to find it.
func WorkerScript(s string) error {
	if err := RelPath(s); err != nil {
		return err
	}
	if !strings.HasSuffix(s, ".php") || strings.Contains(s, ".php/") {
		return errors.New("use a file that ends in .php")
	}
	if strings.HasPrefix(s, ".") || strings.Contains(s, "/.") || strings.Contains(s, "#") {
		return errors.New("hidden files and names with # can't be used")
	}
	return nil
}

// PHPWorkers checks the fields of the PHP settings that depend on each other.
func PHPWorkers(runtime, script string, workers, maxChildren int) error {
	switch {
	case runtime != "frankenphp" && (script != "" || workers != 0):
		return Errorf("runtime", "only FrankenPHP has workers")
	case script == "" && workers != 0:
		return Errorf("worker_script", "workers need a script")
	case script != "" && (workers < 1 || workers > maxChildren):
		return Errorf("workers", "use 1 to %d, the number of requests at the same time", maxChildren)
	}
	return nil
}

func EnvValue(s string) error {
	if len(s) > 32768 || hasControl(s) {
		return errors.New("too long, or contains line breaks or control characters")
	}
	return nil
}

func Secret(s string) error {
	if len(s) < 8 || len(s) > 512 || hasControl(s) {
		return errors.New("use 8 to 512 characters without line breaks")
	}
	return nil
}

// WordPressPassword has no spaces around it, because WordPress cuts them off before it stores a password.
func WordPressPassword(s string) error {
	if utf8.RuneCountInString(s) < 12 || len(s) > 512 || hasControl(s) {
		return errors.New("use 12 to 512 characters without line breaks")
	}
	if strings.TrimSpace(s) != s {
		return errors.New("must not start or end with a space")
	}
	return nil
}

func SiteTitle(s string) error {
	if strings.TrimSpace(s) == "" || utf8.RuneCountInString(s) > 100 || hasControl(s) {
		return errors.New("use 1 to 100 characters")
	}
	return nil
}

// Email accepts what WordPress does, too: ASCII only, and as long as its database column.
func Email(s string) error {
	local, domain, _ := strings.Cut(s, "@")
	if len(s) > 100 || mailbox(local) != nil || strings.HasPrefix(domain, "*") || Domain(strings.ToLower(domain)) != nil {
		return errors.New("not an email address")
	}
	return nil
}

func SearchText(s string) error {
	if s == "" || len(s) > 200 || hasControl(s) {
		return errors.New("use 1 to 200 characters")
	}
	return nil
}

// CommandArg is one argument; no shell ever sees it.
func CommandArg(s string) error {
	if s == "" || len(s) > 4096 || hasControl(s) {
		return errors.New("empty, too long, or contains control characters")
	}
	return nil
}

// ModelName is that of a language model, such as "gemini-4-carbon-high" or "vendor/model:free". It becomes an argument and part of a config.
var ModelName = pattern(`[A-Za-z0-9][A-Za-z0-9._:/@-]{0,99}`, "not the name of a model")

// HelperName becomes the word after bcp-ask.
var HelperName = pattern(`[a-z][a-z0-9-]{0,29}`, "use up to 30 small letters, digits and dashes")

// HelperNote stands in a text for agents, in one line.
var HelperNote = pattern(`[^\pC\p{Zl}\p{Zp}]{1,300}`, "use up to 300 characters in one line")

// WireGuardKey is 32 bytes in base64.
var WireGuardKey = pattern(`[A-Za-z0-9+/]{42}[AEIMQUYcgkosw048]=`, "not a WireGuard key")

// VPNNetwork is a private IPv4 network of 256 addresses.
func VPNNetwork(s string) error {
	p, err := netip.ParsePrefix(s)
	if err != nil || p.Bits() != 24 || !p.Addr().Is4() || !p.Addr().IsPrivate() || p != p.Masked() {
		return errors.New("use a private network such as 10.77.0.0/24")
	}
	return nil
}

// Country takes codes such as DE. Whether networks belong to it shows only the list of the registries.
var Country = pattern(`[A-Z]{2}`, "not a country code")

func IP(s string) error {
	if a, err := netip.ParseAddr(s); err == nil && a.Zone() == "" {
		return nil
	}
	return errors.New("not an IP address")
}

// OwnServerIP is one address in the LAN, on this server or in public. Link-local ones are left out, because the metadata of cloud
// servers is there, and so are the ways to write an IPv4 address in IPv6.
func OwnServerIP(s string) error {
	a, err := netip.ParseAddr(s)
	switch {
	case err != nil, a.Zone() != "", a.Is4In6(), a.IsUnspecified(), a.IsMulticast(), a.IsLinkLocalUnicast(), slices.Contains(metadataAddresses, a),
		a.Is4() && a.As4()[0] == 0, a.Is4() && a.As4()[0] >= 240,
		a != netip.IPv6Loopback() && slices.ContainsFunc(embeddingNetworks, func(n netip.Prefix) bool { return n.Contains(a) }):
		return errors.New("not the IP address of a server")
	}
	return nil
}

// embeddingNetworks hold IPv4 addresses, for NAT64 and 6to4.
var embeddingNetworks = []netip.Prefix{
	netip.MustParsePrefix("::/96"), netip.MustParsePrefix("64:ff9b::/96"), netip.MustParsePrefix("64:ff9b:1::/48"), netip.MustParsePrefix("2002::/16"),
}

// metadataAddresses of cloud servers outside the link-local networks.
var metadataAddresses = []netip.Addr{
	netip.MustParseAddr("100.100.100.200"), netip.MustParseAddr("168.63.129.16"), netip.MustParseAddr("fd00:ec2::254"), netip.MustParseAddr("fd20:ce::254"),
	netip.MustParseAddr("fd00:42::42"), netip.MustParseAddr("fd00:a9fe:a9fe::1"),
}

// ClosedNetworks are closed to every program that may use only the internet: this server, its network, the
// metadata of cloud servers and every way to write such an address in IPv6.
var ClosedNetworks = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("127.0.0.0/8"), netip.MustParsePrefix("168.63.129.16/32"), netip.MustParsePrefix("169.254.0.0/16"),
	netip.MustParsePrefix("172.16.0.0/12"), netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("224.0.0.0/4"), netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("::/96"), netip.MustParsePrefix("::ffff:0:0/96"), netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"), netip.MustParsePrefix("2002::/16"), netip.MustParsePrefix("fc00::/7"),
	netip.MustParsePrefix("fe80::/10"), netip.MustParsePrefix("fec0::/10"), netip.MustParsePrefix("ff00::/8"),
}

// ClosedToStorage are the addresses that no backup may go to: the server itself, link-local ones and the metadata of clouds. The LAN
// stays open on purpose, because a storage of one's own is often there.
var ClosedToStorage = func() []netip.Prefix {
	closed := []netip.Prefix{
		netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("127.0.0.0/8"), netip.MustParsePrefix("169.254.0.0/16"),
		netip.MustParsePrefix("fe80::/10"),
	}
	closed = append(closed, embeddingNetworks...) // "::/96" has the addresses of the server itself, too
	for _, a := range metadataAddresses {
		closed = append(closed, netip.PrefixFrom(a, a.BitLen()))
	}
	return closed
}()

// ErrStorageIsHere is also for names, whose addresses only the connection shows.
var ErrStorageIsHere = errors.New("the storage can't be on the server itself; an address in the local network is fine")

func CIDR(s string) error {
	if p, err := netip.ParsePrefix(s); err == nil && p.Masked() == p && p.Addr().Zone() == "" {
		return nil
	}
	if a, err := netip.ParseAddr(s); err == nil && a.Zone() == "" {
		return nil
	}
	return errors.New("not an IP address or network such as 203.0.113.0/24")
}

// cleanURL parses an absolute URL that is safe to place in a config file.
func cleanURL(s string, schemes ...string) (*url.URL, error) {
	bad := errors.New("not a valid address")
	if len(s) > 1000 || strings.ContainsAny(s, " \"'\\;{}$`<>|^") || hasControl(s) {
		return nil, bad
	}
	u, err := url.Parse(s)
	if err != nil || !slices.Contains(schemes, u.Scheme) || u.Hostname() == "" {
		return nil, bad
	}
	return u, nil
}

func RedirectTarget(s string) error {
	if strings.HasPrefix(s, "/") && !strings.HasPrefix(s, "//") {
		return URLPath(s)
	}
	_, err := cleanURL(s, "http", "https")
	return err
}

// EscapedPaths checks what the pattern of URLPath can't: the codes in a path must be right, and none may hide a control character.
func EscapedPaths(paths []string) error {
	for _, path := range paths {
		if decoded, err := url.PathUnescape(path); err != nil || hasControl(decoded) {
			return fmt.Errorf("%s: a %% must start a code such as %%20", path)
		}
	}
	return nil
}

// GitURL accepts https://host/path and git@host:path.
func GitURL(s string) error {
	host, repo, ok := strings.Cut(strings.TrimPrefix(s, "git@"), ":")
	if strings.HasPrefix(s, "git@") && ok {
		if strings.HasPrefix(host, "*") || Domain(host) != nil || !repositoryPath.MatchString(repo) || strings.HasPrefix(repo, "-") {
			return errors.New("not a Git address")
		}
		return nil
	}
	u, err := cleanURL(s, "https")
	if err != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.HasPrefix(u.Hostname(), "*") || Domain(u.Hostname()) != nil {
		return errors.New("use https://host/path or git@host:path")
	}
	return nil
}

// BuildStep names a fixed build command.
func BuildStep(s string) error {
	if _, ok := BuildSteps[s]; !ok {
		return errors.New("not a known build step")
	}
	return nil
}

// BuildSteps are the commands a deploy may run as the site user.
var BuildSteps = map[string][]string{
	"composer-install":  {"composer", "install", "--no-dev", "--no-interaction", "--optimize-autoloader", "--no-progress"},
	"npm-ci":            {"npm", "ci"},
	"npm-build":         {"npm", "run", "build"},
	"artisan-migrate":   {"php", "artisan", "migrate", "--force"},
	"artisan-optimize":  {"php", "artisan", "optimize"},
	"doctrine-migrate":  {"php", "bin/console", "doctrine:migrations:migrate", "--no-interaction", "--allow-no-migration"},
	"symfony-cache":     {"php", "bin/console", "cache:clear", "--env=prod"},
	"typo3-setup":       {"php", "vendor/bin/typo3", "extension:setup"},
	"django-migrate":    {"python3", "manage.py", "migrate", "--noinput"},
	"django-static":     {"python3", "manage.py", "collectstatic", "--noinput"},
	"asset-map-compile": {"php", "bin/console", "asset-map:compile"},
}

// plainForRclone allows what may stand in the configuration of rclone. Missing on purpose: spaces, line breaks, quotes, "%", "#", ";"
// and "\", which mean something there.
func plainForRclone(s string, longest int) bool {
	return s != "" && len(s) <= longest && !strings.ContainsFunc(s, func(r rune) bool { return r <= ' ' || r > '~' || strings.ContainsRune("\"'`%#;\\[]", r) })
}

// CloudCredential is also for keys of S3 and B2 that rclone gets.
func CloudCredential(s string) error {
	if !plainForRclone(s, 512) {
		return errors.New("use up to 512 letters, digits and plain signs without spaces")
	}
	return nil
}

var (
	cloudFolder = pattern(`(?:gdrive|onedrive):[A-Za-z0-9](?:[A-Za-z0-9 ._-]{0,58}[A-Za-z0-9])?`, "use a folder name with up to 60 letters, digits, spaces and . _ -")
	zipPassword = pattern(`[ -~]{12,64}`, "use 12 to 64 letters, digits and signs, without accents: programs for ZIP files disagree about others")
)

// CloudToken accepts what the panel makes of the answer of Google or Microsoft, in the form rclone stores.
func CloudToken(s string) error {
	var token struct {
		Access  string    `json:"access_token"`
		Type    string    `json:"token_type"`
		Refresh string    `json:"refresh_token"`
		Expiry  time.Time `json:"expiry"`
		Seconds int64     `json:"expires_in,omitempty"` // rclone adds it
	}
	d := json.NewDecoder(strings.NewReader(s))
	d.DisallowUnknownFields()
	if len(s) > 40000 || hasControl(s) || d.Decode(&token) != nil || d.More() || !plainForRclone(token.Access, 16384) || !plainForRclone(token.Refresh, 16384) || token.Type != "Bearer" {
		return errors.New("not a token")
	}
	return nil
}

// ZipPassword: 7-Zip takes up to 99 characters, others fewer.
func ZipPassword(s string) error {
	if err := zipPassword(s); err != nil {
		return err
	}
	if strings.TrimSpace(s) != s {
		return errors.New("the password can't start or end with a space")
	}
	return nil
}

// RepositoryKind is the part before the colon. BackupRepository knows them all.
func RepositoryKind(repository string) string {
	kind, _, _ := strings.Cut(repository, ":")
	return kind
}

// BackupRepository never holds credentials; they travel separately.
func BackupRepository(s string) error {
	switch {
	case strings.HasPrefix(s, "gdrive:"), strings.HasPrefix(s, "onedrive:"):
		return cloudFolder(s)
	case strings.HasPrefix(s, "s3:"):
		return repositoryURL(strings.TrimPrefix(s, "s3:"))
	case strings.HasPrefix(s, "rest:"):
		return repositoryURL(strings.TrimPrefix(s, "rest:"))
	case strings.HasPrefix(s, "b2:"):
		if repositoryPath.MatchString(strings.Replace(strings.TrimPrefix(s, "b2:"), ":", "/", 1)) {
			return nil
		}
	case strings.HasPrefix(s, "sftp:"):
		return sftpAddress(s)
	case strings.HasPrefix(s, "local:"):
		return pattern(`local:[a-z0-9-]{1,40}`, "not a local repository name")(s)
	}
	return errors.New("use s3:https://…, rest:https://…, b2:bucket:path, sftp://user@host/folder, local:name, gdrive:folder or onedrive:folder")
}

// repositoryURL refuses a password in the address, which would show up in logs and lists. It has a field of its own.
func repositoryURL(s string) error {
	u, err := cleanURL(s, "https")
	switch {
	case err != nil:
		return err
	case u.User != nil:
		return errors.New("leave the name and password out of the address")
	case closedHost(u.Hostname()):
		return ErrStorageIsHere
	}
	return nil
}

var (
	sftpUser   = pattern(`[A-Za-z0-9_][A-Za-z0-9._-]{0,63}`, "use a user name with up to 64 letters, digits and . _ -")
	sftpFolder = pattern(`//?[A-Za-z0-9_][A-Za-z0-9._-]*(?:/[A-Za-z0-9_][A-Za-z0-9._-]*)*/?`, "enter a folder with letters, digits and . _ - in its name")
)

// sftpAddress: as in restic, a path with one slash starts in the user's home, one with two at the root of the server.
func sftpAddress(s string) error {
	u, err := cleanURL(s, "sftp")
	switch {
	case err != nil:
		return errors.New("use an address like sftp://user@host:22/folder")
	case u.User == nil || sftpUser(u.User.Username()) != nil:
		return errors.New("the address needs the user name before the host, as in sftp://user@host/folder")
	case u.RawQuery != "" || u.Fragment != "" || u.RawPath != "":
		return errors.New("use an address like sftp://user@host:22/folder")
	case closedHost(u.Hostname()):
		return ErrStorageIsHere
	}
	if _, set := u.User.Password(); set {
		return errors.New("leave the password out of the address")
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			return errors.New("the port in the address isn't valid")
		}
	}
	return sftpFolder(u.Path)
}

func closedHost(host string) bool {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	a, err := netip.ParseAddr(host)
	return err == nil && IsClosedToStorage(a)
}

func IsClosedToStorage(a netip.Addr) bool {
	a = a.Unmap().WithZone("")
	return slices.ContainsFunc(ClosedToStorage, func(n netip.Prefix) bool { return n.Contains(a) })
}

// SSHPublicKey accepts one key without options.
func SSHPublicKey(s string) error {
	if len(s) > 8192 || hasControl(s) {
		return errors.New("not a public key")
	}
	key, _, options, rest, err := ssh.ParseAuthorizedKey([]byte(s))
	if err != nil || len(options) > 0 || len(rest) > 0 || !strings.HasPrefix(s, key.Type()+" ") {
		return errors.New("not a plain public key")
	}
	if key.Type() == "ssh-dss" {
		return errors.New("DSA keys are not secure; use an Ed25519 key")
	}
	return nil
}

func CertificatePEM(s string) error {
	rest := []byte(s)
	for n := 0; ; n++ {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			if n == 0 || strings.TrimSpace(string(rest)) != "" {
				return errors.New("not a PEM certificate chain")
			}
			return nil
		}
		if _, err := x509.ParseCertificate(block.Bytes); err != nil || block.Type != "CERTIFICATE" || n > 10 {
			return errors.New("not a PEM certificate chain")
		}
	}
}

func PrivateKeyPEM(s string) error {
	block, rest := pem.Decode([]byte(s))
	if block == nil || !strings.HasSuffix(block.Type, "PRIVATE KEY") || strings.TrimSpace(string(rest)) != "" {
		return errors.New("not a single PEM private key")
	}
	return nil
}

// KeyPair checks that a key belongs to a certificate.
func KeyPair(cert, key string) error {
	if _, err := tls.X509KeyPair([]byte(cert), []byte(key)); err != nil {
		return errors.New("certificate and private key do not match")
	}
	return nil
}

// CalendarSpec is a first filter; the agent asks systemd-analyze for the verdict.
func CalendarSpec(s string) error {
	if !calendarChars.MatchString(s) || strings.HasPrefix(s, "-") {
		return errors.New("not a schedule")
	}
	return nil
}
