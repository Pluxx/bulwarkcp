package server

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"fmt"
	"strings"
	"text/template"
	"time"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/fsx"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/distro"
	"bulwarkcp/internal/lazyre"
	"bulwarkcp/internal/phpver"
)

// Keys are pinned here instead of being downloaded on the server. TestPinnedKeys compares them with the fingerprints the
// projects publish. Sources, all read on 2026-12-24:
//
//	docker.gpg      https://download.docker.com/linux/ubuntu/gpg, fingerprint in Docker's install docs (docs repository, v18.09)
//	crowdsec.gpg    https://packagecloud.io/crowdsec/crowdsec/gpgkey, key ID on https://packagecloud.io/app/crowdsec/crowdsec/gpg
//	sury-php.gpg    https://packages.sury.org/php/apt.gpg, expires on 2028-02-04;
//	                https://launchpad.net/~ondrej/+archive/ubuntu/php names this repository as the successor of the frozen PPA
//	node.gpg        https://github.com/nodejs/release-keys, fingerprints in https://github.com/nodejs/node#release-keys
//	wp-cli.gpg      https://raw.githubusercontent.com/wp-cli/builds/gh-pages/wp-cli.pgp,
//	                fingerprint on https://make.wordpress.org/cli/handbook/guides/verifying-downloads/
//	frankenphp.gpg  https://pkg.henderkes.com/api/packages/85/debian/repository.key, named in https://frankenphp.dev/docs/#debian-ubuntu;
//	                the repository of every PHP version has a key of its own
//	rclone.gpg      https://rclone.org/KEYS, fingerprint on https://rclone.org/release_signing/, read on 2026-12-25 and compared with
//	                https://github.com/rclone/rclone/blob/master/docs/content/release_signing.md, the DNS record key.rclone.org (TXT)
//	                and https://www.craig-wood.com/nick/pub/pgp-key.txt
//	claude-code.gpg https://downloads.claude.ai/keys/claude-code.asc, fingerprint on https://code.claude.com/docs/en/setup, read on 2026-12-29
//	npm.json        https://registry.npmjs.org/-/npm/v1/keys, the ones without an end, read on 2026-12-29
//	composer.pem    https://composer.github.io/releases.pub, fingerprint on https://composer.github.io/pubkeys.html
//
//go:embed keys
var pinnedKeys embed.FS

func pinnedKey(name string) []byte {
	key, err := pinnedKeys.ReadFile("keys/" + name)
	if err != nil {
		panic(err) // a typo in this package
	}
	return key
}

const (
	dockerRepo   = "https://download.docker.com/linux/" // plus the distribution
	crowdsecRepo = "https://packagecloud.io/crowdsec/crowdsec/any"
	suryRepo     = "https://packages.sury.org/php"
	frankenRepo  = "https://pkg.henderkes.com/api/packages/85/debian"
)

type aptRepo struct {
	Name, URI, Suite, Component string
	// Preferences limit what the repository may supply.
	Preferences string
	// KeyExpires is the day apt starts to refuse the pinned key. Zero: never.
	KeyExpires time.Time
}

type aptComponent struct {
	repo     *aptRepo
	packages []string
	// after are packages whose own setup needs the others to run already.
	after []string
	// files are written before the installation, so the service never runs without them. reload names what reads them.
	files  map[string]string
	reload []string
	// prepare runs right before the installation.
	prepare func() error
	// finish does what the packages leave out, and reports whether it changed something.
	finish func(context.Context) (bool, error)
	// mask lists default services that must never run, because sites and stacks get their own instances.
	mask []string
	// noRemove fails instead of taking away a package that is in the way.
	noRemove bool
}

func (a *Agent) ComponentInstall(ctx context.Context, in ops.ComponentInstallIn) (out ops.ComponentInstallOut, err error) {
	unlock, err := a.locks.lock(ctx, "component:"+in.Component)
	if err != nil {
		return out, err
	}
	defer unlock()
	if major, ok := strings.CutPrefix(in.Component, "node"); ok {
		return out, installNode(ctx, major)
	}
	switch in.Component {
	case "composer":
		return out, installComposer(ctx)
	case "wp-cli":
		return out, installWPCLI(ctx)
	case "rclone":
		return out, installRclone(ctx)
	case "ldb":
		return out, a.installLDB(ctx)
	}
	return out, a.installApt(ctx, in.Component)
}

func (a *Agent) installApt(ctx context.Context, name string) error {
	release, err := osRelease()
	if err != nil {
		return err
	}
	c, err := aptComponentFor(name, release)
	if err != nil {
		return err
	}
	if v, ok := phpver.Find(strings.TrimPrefix(name, "php")); ok && v.EndOfLife(time.Now()) {
		progress(ctx, "PHP %s is end of life: no security fixes from php.net since %s", v.Name, v.SecurityUntil.Format(time.DateOnly))
	}
	unlock, err := a.locks.lock(ctx, "apt")
	if err != nil {
		return err
	}
	defer unlock()
	if name == "crowdsec" {
		if err := a.reserveCrowdSecPort(ctx); err != nil {
			return err
		}
	}
	if err := installFromApt(ctx, c); err != nil {
		return err
	}
	if strings.HasPrefix(name, "php") {
		keepPHP(ctx)
	}
	if name == "postgresql" { // also after a cancellation: the server runs now and must not stay open
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		return closePostgres(ctx)
	}
	return nil
}

var codenamePattern = lazyre.New(`\A[a-z]{3,20}\z`)

func aptComponentFor(name string, release map[string]string) (aptComponent, error) {
	codename := release["VERSION_CODENAME"]
	system := release["ID"]
	if system != "ubuntu" && system != "debian" || !codenamePattern.MatchString(codename) {
		return aptComponent{}, proto.Errorf("failed", "only Ubuntu and Debian are supported")
	}
	if version, ok := strings.CutPrefix(name, "php"); ok {
		return phpComponent(version, distro.Release{ID: system, Version: release["VERSION_ID"], Codename: codename}), nil
	}
	switch name {
	// The database servers come from the distribution for now; the vendors' repositories with newer versions come later.
	case "mariadb":
		return aptComponent{packages: []string{"mariadb-server", "mariadb-client"}}, nil
	case "postgresql":
		return aptComponent{packages: []string{"postgresql", "postgresql-contrib"}}, nil
	case "memcached":
		return aptComponent{packages: []string{"memcached"}, mask: []string{"memcached.service"}}, nil
	case "redis":
		return aptComponent{packages: []string{"redis-server"}, mask: []string{"redis-server.service"}}, nil
	case "tmux":
		return aptComponent{packages: []string{"tmux"}}, nil
	case "wireguard": // wg-quick comes along, but no unit of it is switched on
		return aptComponent{packages: []string{"wireguard-tools"}}, nil
	case "claude-code":
		return aptComponent{
			repo: &aptRepo{
				Name: "claude-code", URI: "https://downloads.claude.ai/claude-code/apt/stable", Suite: "stable", Component: "main",
				Preferences: onlyPackages("downloads.claude.ai", "claude-code"),
			},
			packages: []string{"claude-code"},
		}, nil
	case "restic":
		return aptComponent{packages: []string{"restic"}}, nil
	case "smartmontools":
		c := aptComponent{packages: []string{"smartmontools"}}
		if !exists(exec.Smartctl.String()) { // where somebody uses its daemon already, it stays as it is
			c.mask = []string{"smartmontools.service"}
		}
		return c, nil
	case "crowdsec":
		return aptComponent{
			repo: &aptRepo{
				Name: "crowdsec", URI: crowdsecRepo, Suite: "any", Component: "main",
				Preferences: onlyPackages("packagecloud.io", "crowdsec", "crowdsec-firewall-bouncer-nftables"),
			},
			packages: []string{"crowdsec"},
			files:    crowdsecFiles(), reload: []string{"crowdsec.service", crowdsecBouncerUnit}, finish: installCrowdSecRules,
			// CrowdSec only decides; this blocks, in nftables tables of its own. Its setup asks CrowdSec for an API key.
			after: []string{"crowdsec-firewall-bouncer-nftables"},
		}, nil
	case "fail2ban":
		return aptComponent{packages: []string{"fail2ban", "python3-systemd", "nftables"}, files: fail2banFiles(wantsProbes()), reload: []string{"fail2ban.service"}, finish: finishFail2ban}, nil
	case "frankenphp" + frankenVersion:
		return frankenComponent(), nil
	case "docker":
		own := []string{"docker-ce", "docker-ce-cli", "containerd.io", "docker-buildx-plugin", "docker-compose-plugin", "docker-ce-rootless-extras"}
		return aptComponent{
			repo: &aptRepo{
				Name: "docker", URI: dockerRepo + system, Suite: codename, Component: "stable",
				Preferences: onlyPackages("download.docker.com", own...),
			},
			packages: append(own, "uidmap", "slirp4netns", "passt", "dbus-user-session", "iptables"),
			// Only rootless daemons run; each stack user starts its own, containerd included.
			mask: []string{"docker.socket", "docker.service", "containerd.service"},
		}, nil
	}
	return aptComponent{}, proto.Errorf("invalid", "unknown component %s", name)
}

func phpComponent(version string, release distro.Release) aptComponent {
	c := aptComponent{mask: []string{"php" + version + "-fpm.service"}}
	extensions := []string{
		"cli", "fpm", "mysql", "pgsql", "sqlite3", "mbstring", "xml", "curl", "zip", "gd", "intl", "bcmath", "apcu", "redis", "imagick", "soap",
	}
	if version < "8.5" { // part of PHP itself since 8.5
		extensions = append(extensions, "opcache")
	}
	for _, e := range extensions {
		c.packages = append(c.packages, "php"+version+"-"+e)
	}
	if release.PHP() != version {
		c.repo = &aptRepo{
			Name: "sury-php", URI: suryRepo, Suite: release.Codename, Component: "main",
			Preferences: suryPreferences, KeyExpires: time.Date(2028, time.February, 4, 0, 0, 0, 0, time.UTC),
		}
	}
	return c
}

func installFromApt(ctx context.Context, c aptComponent) (err error) {
	if err := maskUnits(ctx, c.mask); err != nil {
		return err
	}
	var repo, tx fsx.Txn
	defer func() {
		if errors.Is(err, exec.ErrLeft) { // apt still needs the repository
			repo.Commit()
			tx.Commit()
			return
		}
		err = errors.Join(err, tx.Rollback(), repo.Rollback())
	}()
	if c.repo != nil {
		if err := writeRepo(&repo, *c.repo); err != nil {
			return err
		}
	}
	changed, err := writeFiles(&tx, c.files)
	if err != nil {
		return err
	}
	if err := packagesReady(ctx); err != nil {
		return err
	}
	if err := aptGet(ctx, "update"); err != nil {
		return err
	}
	if c.prepare != nil {
		if err := c.prepare(); err != nil {
			return err
		}
	}
	for _, packages := range [][]string{c.packages, c.after} {
		if len(packages) == 0 {
			continue
		}
		install := []string{"install", "--"}
		if c.noRemove {
			install = []string{"--no-remove", "install", "--"}
		}
		if err := aptGet(ctx, append(install, packages...)...); err != nil {
			return err
		}
		repo.Commit() // from now on it supplies the security fixes, whatever fails later
	}
	if c.finish != nil {
		done, err := c.finish(ctx)
		if err != nil {
			return err
		}
		changed = changed || done
	}
	if changed && len(c.reload) > 0 {
		if err := systemctl(ctx, append([]string{"restart", "--"}, c.reload...)...); err != nil {
			return err
		}
	}
	tx.Commit()
	return nil
}

// maskUnits runs before the installation, so the packages never start their default services. A unit that already runs was
// set up by someone else and may be in use: it isn't stopped.
func maskUnits(ctx context.Context, units []string) error {
	if len(units) == 0 {
		return nil
	}
	for _, unit := range units {
		state, err := exec.Run(ctx, exec.Cmd{Bin: exec.Systemctl, Args: []string{"show", "--property=ActiveState", "--value", "--", unit}})
		if err != nil {
			return err
		}
		if s := strings.TrimSpace(state); s != "inactive" && s != "failed" {
			return proto.Errorf("conflict", "%s is running already. BulwarkCP doesn't use it and would switch it off; stop it first if nothing needs it", unit)
		}
	}
	if _, err := exec.Run(ctx, exec.Cmd{Bin: exec.Systemctl, Args: append([]string{"mask", "--"}, units...)}); err != nil {
		return fmt.Errorf("mask default services: %w", err)
	}
	return nil
}

var sourcesFile = template.Must(template.New("sources").Parse(`# Managed by BulwarkCP
Types: deb
URIs: {{.URI}}
Suites: {{.Suite}}
Components: {{.Component}}
Signed-By: /etc/apt/keyrings/bulwarkcp-{{.Name}}.gpg
`))

// suryPreferences let the repository supply PHP and nothing else. 100 is also the priority of an installed version: updates
// arrive, but the distribution's own PHP is never replaced. Two shared packages have to come from there: Ubuntu's php-common refuses
// PHP before 8.3, and its libpcre2-8-0, which nginx and Git use too, is older than these builds need.
const suryPreferences = `# Managed by BulwarkCP
Package: php-common libpcre2-8-0
Pin: origin packages.sury.org
Pin-Priority: 600

Package: php7.* php8.*
Pin: origin packages.sury.org
Pin-Priority: 100

Package: *
Pin: origin packages.sury.org
Pin-Priority: -1
`

// onlyPackages lets a repository supply these packages, at the normal priority, and nothing else. It names the host: what a repository
// says about itself can change.
func onlyPackages(host string, names ...string) string {
	return fmt.Sprintf(`# Managed by BulwarkCP
Package: %s
Pin: origin %s
Pin-Priority: 500

Package: *
Pin: origin %[2]s
Pin-Priority: -1
`, strings.Join(names, " "), host)
}

// repoFiles are the key, the preferences and the source.
func repoFiles(name string) [3]string {
	return [3]string{"/etc/apt/keyrings/bulwarkcp-" + name + ".gpg", "/etc/apt/preferences.d/bulwarkcp-" + name, "/etc/apt/sources.list.d/bulwarkcp-" + name + ".sources"}
}

func writeRepo(tx *fsx.Txn, r aptRepo) error {
	if !r.KeyExpires.IsZero() && !time.Now().Before(r.KeyExpires) {
		return expiredKey(r.URI)
	}
	var sources bytes.Buffer
	if err := sourcesFile.Execute(&sources, r); err != nil {
		return err
	}
	files := repoFiles(r.Name)
	_, err := tx.Write(files[0], pinnedKey(r.Name+".gpg"), 0o644, 0)
	if err == nil && r.Preferences != "" {
		_, err = tx.Write(files[1], []byte(r.Preferences), 0o644, 0)
	}
	if err == nil {
		_, err = tx.Write(files[2], sources.Bytes(), 0o644, 0)
	}
	return err
}
