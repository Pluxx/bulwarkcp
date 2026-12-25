package server

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/siteops"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/render"
)

const (
	frankenVersion      = "8.5" // the PHP of the only package repository whose key is pinned
	frankenStartTimeout = 30 * time.Second
	frankenProbeTimeout = 2 * time.Second
	unixSockets         = "/proc/1/net/unix" // the agent's own network namespace is empty
	caddyAuthority      = "/var/lib/frankenphp/.local/share/caddy/pki/authorities/local"
	caddyCertificates   = "/usr/local/share/ca-certificates/Caddy_Local_Authority*"
)

// frankenPHPVersion is the PHP version of the installed FrankenPHP, or "".
func frankenPHPVersion() string {
	for _, file := range []string{"/usr/bin/frankenphp", siteops.PHPBinary(siteops.ThreadSafePHP), "/usr/lib/php-zts/lib/libphp-zts-85.so"} {
		if !exists(file) {
			return ""
		}
	}
	return frankenVersion
}

// checkRuntime refuses what FrankenPHP can't run here. installed is its PHP version.
func checkRuntime(site ops.Site, installed string) error {
	php := site.PHP
	if err := validate.PHPWorkers(php.Runtime, php.WorkerScript, php.Workers, php.MaxChildren); err != nil {
		return proto.Errorf("invalid", "%v", err)
	}
	switch {
	case !render.UsesFrankenPHP(site):
		return nil
	case installed == "":
		return proto.Errorf("invalid", "FrankenPHP is not installed. An administrator can add it under System, Components")
	case site.PHPVersion != installed:
		return proto.Errorf("invalid", "FrankenPHP runs PHP %s only", installed)
	}
	return nil
}

// phpProgram names the interpreter for the commands of a site, see siteops.PHPBinary.
func phpProgram(site ops.Site) string {
	if render.UsesFrankenPHP(site) {
		return siteops.ThreadSafePHP
	}
	return site.PHPVersion
}

// otherPHP lists the units and files of the runtime that the site doesn't use.
func otherPHP(site ops.Site) (units, files []string) {
	units, config := []string{render.FrankenSocketUnit(site.Name), render.FrankenUnit(site.Name)}, render.FrankenPath(site.Name)
	if render.UsesFrankenPHP(site) {
		units, config = []string{render.SocketUnit(site.Name), render.MainUnit(site.Name)}, render.PHPPath(site.Name)
	}
	return units, []string{render.UnitDir + units[0], render.UnitDir + units[1], config}
}

// retire ends the previous runtime once nginx sends its requests to the new one.
func (c *siteChange) retire(ctx context.Context) error {
	if !c.retiring {
		return nil
	}
	units, files := otherPHP(c.site.Site)
	c.tx.Dirty = true
	if err := systemctl(ctx, append([]string{"disable", "--now"}, units...)...); err != nil {
		return err
	}
	for _, file := range files {
		if _, err := c.tx.Remove(file); err != nil {
			return err
		}
	}
	return systemctl(ctx, "daemon-reload")
}

// answersHTTP reports whether a server reads from the socket. systemd accepts connections on it even while nothing runs.
// The site's program writes the answer, so only its first bytes count.
func answersHTTP(ctx context.Context, socket string) bool {
	ctx, cancel := context.WithTimeout(ctx, frankenProbeTimeout)
	defer cancel()
	conn, err := new(net.Dialer).DialContext(ctx, "unix", socket)
	if err != nil {
		return false
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	if conn.SetDeadline(deadline) != nil {
		return false
	}
	// nginx only asks for paths that end in .php, and the config answers all others without running PHP.
	if _, err := conn.Write([]byte("HEAD / HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\n\r\n")); err != nil {
		return false
	}
	start := make([]byte, len("HTTP/"))
	n, _ := conn.Read(start)
	return string(start[:n]) == "HTTP/"
}

// socketInUse reports whether a request is open. One line of the table is the listening socket itself.
func socketInUse(table, socket string) bool {
	lines := 0
	for line := range strings.Lines(table) {
		if strings.HasSuffix(strings.TrimSpace(line), " "+socket) {
			lines++
		}
	}
	return lines != 1
}

// frankenPreferences let the repository supply FrankenPHP and its own PHP builds, and nothing else. They name the host: what a
// repository says about itself can change.
const frankenPreferences = `# Managed by BulwarkCP
Package: frankenphp php-zts php-zts-*
Pin: origin pkg.henderkes.com
Pin-Priority: 500

Package: *
Pin: origin pkg.henderkes.com
Pin-Priority: -1
`

func frankenComponent() aptComponent {
	c := aptComponent{
		repo:     &aptRepo{Name: "frankenphp", URI: frankenRepo, Suite: "php-zts", Component: "main", Preferences: frankenPreferences},
		packages: []string{"frankenphp"},
		mask:     []string{"frankenphp.service"}, // every site gets a process of its own
	}
	for _, e := range []string{
		"cli", "mysqli", "mysqlnd", "pdo-mysql", "pgsql", "pdo-pgsql", "sqlite3", "pdo-sqlite", "curl", "zip", "gd", "intl", "bcmath", "apcu", "redis",
		"imagick", "soap", "fileinfo",
	} {
		c.packages = append(c.packages, "php-zts-"+e)
	}
	var before []string
	c.prepare = func() (err error) {
		if before, err = filepath.Glob(caddyCertificates); err != nil {
			return err
		}
		return refuseCaddyAuthority()
	}
	c.finish = func(context.Context) (bool, error) { return false, noNewAuthority(before) }
	return c
}

// refuseCaddyAuthority creates the folder in which the package looks for its certificate authority. As long as it is there, also
// during updates, the package makes none; otherwise the whole server would trust one whose key lies on its disk.
func refuseCaddyAuthority() error { return os.MkdirAll(caddyAuthority, 0o755) }

func noNewAuthority(before []string) error {
	now, err := filepath.Glob(caddyCertificates)
	if err != nil {
		return err
	}
	for _, file := range now {
		if !slices.Contains(before, file) {
			return proto.Errorf("failed", "FrankenPHP made the server trust a certificate authority of its own. Delete %s and run update-ca-certificates --fresh", file)
		}
	}
	return nil
}
