package server

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/lazyre"
	"bulwarkcp/internal/pagecache"
	"bulwarkcp/internal/render"
	"bulwarkcp/internal/sitemail"
	"bulwarkcp/internal/siterules"
)

const systemPath = "/usr/local/bin:/usr/bin:/bin"

// planSite checks what the validators can't know, because it depends on this server and on the other sites.
func planSite(ctx context.Context, site ops.Site) (in render.SiteInput, err error) {
	if !exists("/etc/nginx/conf.d/bulwarkcp.conf") {
		return in, proto.Errorf("failed", "the server is not set up; run bulwarkcp-agent setup")
	}
	if err := checkSiteInput(site); err != nil {
		return in, err
	}
	others, err := otherSites(site.Name)
	if err != nil {
		return in, err
	}
	panel, err := panelHost()
	if err != nil {
		return in, err
	}
	if err := checkConflicts(site, others, panel); err != nil {
		return in, err
	}
	claims, err := savedClaims()
	if err != nil {
		return in, err
	}
	if err := errors.Join(claims.check(siteUser(site.Name), sitePorts(site)), checkSSHFree(ctx, sitePorts(site)), checkVPNFree(sitePorts(site))); err != nil {
		return in, err
	}
	in = render.SiteInput{Site: site}
	if err := addMail(&in); err != nil {
		return in, err
	}
	if in.Server, err = nginxServer(ctx); err != nil {
		return in, err
	}
	if in.WorkerUnits, err = planWorkers(site); err != nil {
		return in, err
	}
	in.Path, in.Exec, err = resolveCommand(site.Command, in.Root(), nodeVersions(), exists)
	if site.Mail {
		in.Path += ":" + sitemail.Folder
	}
	if err != nil && site.Kind != "app" {
		err = nil
	}
	return in, err
}

func checkSiteInput(site ops.Site) error {
	seen := map[string]bool{}
	for _, d := range slices.Concat(site.Domains, site.RedirectDomains) {
		if seen[d] {
			return proto.Errorf("invalid", "the domain %s is listed twice", d)
		}
		seen[d] = true
	}
	if err := checkRedirects(site.Redirects); err != nil {
		return err
	}
	for _, e := range site.Env {
		if render.ReservedEnv(site, e.Name) {
			return proto.Errorf("invalid", "the variable %s is reserved", e.Name)
		}
	}
	if err := siterules.Check(site); err != nil {
		return proto.Errorf("invalid", "%v", err)
	}
	if err := pagecache.Check(site); err != nil {
		return proto.Errorf("invalid", "%v", err)
	}
	switch site.Kind {
	case "php":
		if err := checkRuntime(site, frankenPHPVersion()); err != nil {
			return err
		}
		if !render.UsesFrankenPHP(site) && !slices.Contains(phpVersions(), site.PHPVersion) {
			return proto.Errorf("invalid", "PHP %s is not installed", site.PHPVersion)
		}
	case "app", "proxy":
		if _, taken := validate.ServicePortIn(site.Port, site.Port); site.Port < 1024 || taken {
			return proto.Errorf("invalid", "use a port from 1024 that no program of the server needs")
		}
		if site.Kind == "app" && len(site.Command) == 0 {
			return proto.Errorf("invalid", "an app needs a command")
		}
	}
	if site.Certificate != "" && !exists(certDir(site.Certificate)+"/key.pem") {
		return proto.Errorf("not_found", "there is no certificate %s", site.Certificate)
	}
	if site.MemcachedMB > 0 && !exists("/usr/bin/memcached") {
		return proto.Errorf("invalid", "Memcached is not installed")
	}
	if site.RedisMB > 0 && !exists("/usr/bin/redis-server") {
		return proto.Errorf("invalid", "Redis is not installed")
	}
	return nil
}

// checkRedirects compares what nginx does: "/a" and "/%61" are the same location, and with one of them twice it refuses every change.
func checkRedirects(redirects []ops.Redirect) error {
	seen := map[string]bool{}
	for _, r := range redirects {
		from, err := render.RedirectPath(r.From)
		if err != nil {
			return proto.Errorf("invalid", "redirects: %q is not a path that a browser can ask for; write a percent sign as %%25", r.From)
		}
		if seen[from] {
			return proto.Errorf("invalid", "there are two redirects for %s", r.From)
		}
		seen[from] = true
	}
	return nil
}

func checkConflicts(site ops.Site, others []ops.Site, panel string) error {
	own := slices.Concat(site.Domains, site.RedirectDomains)
	// A wildcard above the panel would get its visitors, and their cookies, whenever the panel's own address is off.
	if panel != "" && slices.ContainsFunc(own, func(d string) bool { return validate.DomainsOverlap(d, panel) }) {
		return proto.Errorf("conflict", "%s is the address of the panel, which no domain or wildcard of a site may cover", panel)
	}
	for _, other := range others {
		for _, taken := range slices.Concat(other.Domains, other.RedirectDomains) {
			for _, d := range own {
				if validate.DomainsOverlap(d, taken) { // the other site stays unnamed: a developer may not know it
					return proto.Errorf("conflict", "the domain %s belongs to another site, or a wildcard covers both", d)
				}
			}
		}
		if site.Kind == "app" && other.Kind == "app" && site.Port == other.Port {
			return proto.Errorf("conflict", "port %d belongs to the site %s", site.Port, other.Name)
		}
	}
	return nil
}

func otherSites(name string) ([]ops.Site, error) {
	files, err := filepath.Glob(configDir + "/sites/*.json")
	if err != nil {
		return nil, err
	}
	var out []ops.Site
	for _, f := range files {
		other := strings.TrimSuffix(filepath.Base(f), ".json")
		if other == name {
			continue
		}
		site, err := readSite(other)
		if err != nil {
			return nil, err
		}
		out = append(out, site)
	}
	return out, nil
}

func panelState() (in ops.PanelExposeIn, err error) {
	data, err := os.ReadFile(panelStatePath)
	if errors.Is(err, fs.ErrNotExist) {
		return in, nil
	}
	if err != nil {
		return in, err
	}
	return in, json.Unmarshal(data, &in)
}

func panelHost() (string, error) {
	in, err := panelState()
	return in.Hostname, err
}

// resolveCommand finds the program of an app. A program from the Node runtimes puts its own folder first in PATH.
func resolveCommand(command []string, workdir string, nodes []string, exists func(string) bool) (path string, argv []string, err error) {
	path = systemPath
	slices.SortFunc(nodes, func(a, b string) int {
		x, _ := strconv.Atoi(a)
		y, _ := strconv.Atoi(b)
		return y - x
	})
	if len(nodes) > 0 {
		path = nodeDir + "/" + nodes[0] + "/bin:" + path
	}
	if len(command) == 0 {
		return path, nil, nil
	}
	program := command[0]
	switch {
	case strings.HasPrefix(program, nodeDir+"/"):
		path = filepath.Dir(filepath.Clean(program)) + ":" + systemPath
	case filepath.IsAbs(program):
	case strings.Contains(program, "/"):
		program = filepath.Join(workdir, program)
		if !strings.HasPrefix(program, workdir+"/") {
			return path, nil, proto.Errorf("invalid", "%s is outside the site", command[0])
		}
	default:
		program = ""
		for dir := range strings.SplitSeq(path, ":") {
			if exists(dir + "/" + command[0]) {
				program = dir + "/" + command[0]
				break
			}
		}
		if program == "" {
			return path, nil, proto.Errorf("invalid", "the program %s is not installed", command[0])
		}
	}
	return path, append([]string{program}, command[1:]...), nil
}

var (
	nginxVersion = lazyre.New(`nginx version: \S+/(\d+)\.(\d+)\.(\d+)`)
	nginxUser    = lazyre.New(`(?m)^\s*user\s+([a-z_][a-z0-9_-]*)(?:\s+([a-z_][a-z0-9_-]*))?\s*;`)
	builtInUser  = lazyre.New(`--user=([a-z_][a-z0-9_-]*)`)
)

func nginxServer(ctx context.Context) (render.Server, error) {
	build, err := exec.Run(ctx, exec.Cmd{Bin: exec.Nginx, Args: []string{"-V"}})
	if err != nil {
		return render.Server{}, err
	}
	config, err := os.ReadFile("/etc/nginx/nginx.conf")
	if err != nil {
		return render.Server{}, err
	}
	s := parseNginx(build, string(config))
	s.HTTP2Off, s.HTTP3 = exists(http2Off), s.HTTP3 && !exists(http3Off)
	// The agent has a network namespace of its own; process 1 sees the server's.
	addresses, _ := os.ReadFile("/proc/1/net/if_inet6")
	s.IPv6 = len(addresses) > 0
	u, err := user.Lookup(s.User)
	if err != nil {
		return s, err
	}
	if s.Group == "" {
		group, err := user.LookupGroupId(u.Gid)
		if err != nil {
			return s, err
		}
		s.Group = group.Name
	}
	return s, nil
}

func parseNginx(build, config string) render.Server {
	s := render.Server{User: "nobody", HTTP3: strings.Contains(build, "--with-http_v3_module")}
	if m := builtInUser.FindStringSubmatch(build); m != nil {
		s.User = m[1]
	}
	if m := nginxUser.FindStringSubmatch(config); m != nil {
		s.User, s.Group = m[1], m[2]
	}
	if m := nginxVersion.FindStringSubmatch(build); m != nil {
		var v [3]int
		for i := range v {
			v[i], _ = strconv.Atoi(m[i+1])
		}
		s.HTTP2Directive = slices.Compare(v[:], []int{1, 25, 1}) >= 0
	}
	return s
}
