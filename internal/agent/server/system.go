package server

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/kernel"
	"bulwarkcp/internal/render"
)

func (a *Agent) SystemInfo(ctx context.Context, in ops.SystemInfoIn) (out ops.SystemInfoOut, err error) {
	out = ops.SystemInfoOut{AgentVersion: a.Version, Protocol: ops.ProtocolVersion, PHPVersions: phpVersions(), NodeVersions: nodeVersions(), Components: installedComponents()}
	release, err := osRelease()
	if err != nil {
		return out, err
	}
	out.OS = release["PRETTY_NAME"]
	if out.Hostname, err = os.Hostname(); err != nil {
		return out, err
	}
	var uts unix.Utsname
	if err := unix.Uname(&uts); err != nil {
		return out, err
	}
	out.Kernel = unix.ByteSliceToString(uts.Release[:])
	out.RebootRequired = kernel.RestartNeeded()
	plan, err := readShutdownPlan(shutdownPlan)
	if err != nil {
		return out, err
	}
	out.RebootAt = plan.rebootAt()
	out.Docker = exists("/usr/bin/docker") && exists("/usr/bin/dockerd-rootless-setuptool.sh")
	out.StacksToRestart, out.SitesToRestart = outdatedStacks(), outdatedSites()
	out.Frankenphp = frankenPHPVersion()

	text, err := exec.Run(ctx, exec.Cmd{Bin: exec.Nginx, Args: []string{"-V"}})
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	_, version, _ := strings.Cut(text, "nginx/")
	if fields := strings.Fields(version); len(fields) > 0 {
		out.NginxVersion = fields[0]
	}
	out.HTTP3 = strings.Contains(text, "--with-http_v3_module")
	return out, nil
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// installedComponents leaves out PHP and Node.js, which have lists of their own.
func installedComponents() []string {
	found := []string{}
	for _, c := range [][2]string{
		{"mariadb", "/usr/sbin/mariadbd"}, {"postgresql", "/etc/postgresql"}, {"docker", "/usr/bin/dockerd-rootless-setuptool.sh"},
		{"crowdsec", "/usr/bin/crowdsec"}, {"fail2ban", "/usr/bin/fail2ban-client"}, {"memcached", "/usr/bin/memcached"}, {"redis", "/usr/bin/redis-server"},
		{"restic", "/usr/bin/restic"}, {"rclone", exec.Rclone.String()}, {"smartmontools", exec.Smartctl.String()}, {"composer", "/usr/local/bin/composer"}, {"wp-cli", "/usr/local/bin/wp"}, {"ldb", render.LDBVhost},
	} {
		if exists(c[1]) {
			found = append(found, c[0])
		}
	}
	if version := frankenPHPVersion(); version != "" {
		found = append(found, "frankenphp"+version)
	}
	return found
}

func osRelease() (map[string]string, error) {
	data, err := os.ReadFile("/etc/os-release")
	if err != nil {
		return nil, err
	}
	values := map[string]string{}
	for line := range strings.Lines(string(data)) {
		if key, value, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
			values[key] = strings.Trim(value, `"'`)
		}
	}
	return values, nil
}

func phpVersions() []string {
	versions := []string{}
	files, _ := filepath.Glob("/usr/sbin/php-fpm[0-9]*.[0-9]*")
	for _, f := range files {
		versions = append(versions, strings.TrimPrefix(filepath.Base(f), "php-fpm"))
	}
	return versions
}

// nodeVersions lists the major versions, which name the folders below nodeDir.
func nodeVersions() []string {
	versions := []string{}
	files, _ := filepath.Glob(nodeDir + "/[0-9]*/bin/node")
	for _, f := range files {
		versions = append(versions, filepath.Base(filepath.Dir(filepath.Dir(f))))
	}
	return versions
}

func (a *Agent) ServiceList(ctx context.Context, in ops.ServiceListIn) (out ops.ServiceListOut, err error) {
	names := []string{"nginx", "mariadb", "postgresql", "docker", "crowdsec", "fail2ban", "ssh"}
	for _, v := range phpVersions() {
		names = append(names, "php"+v+"-fpm")
	}
	out.Services, err = showUnits(ctx, names)
	if err != nil {
		return out, err
	}
	if err := showSSHSocket(ctx, out.Services); err != nil {
		return out, err
	}
	// postgresql.service only starts the clusters; they hold the memory.
	clusters, err := showUnits(ctx, []string{"postgresql@*"})
	for i := range out.Services {
		for _, c := range clusters {
			if out.Services[i].Name == "postgresql" {
				out.Services[i].Memory += c.Memory
			}
		}
	}
	return out, err
}

// showSSHSocket reports SSH as active while only its socket waits for connections, the default in Ubuntu 24.04.
func showSSHSocket(ctx context.Context, services []ops.ServiceState) error {
	i := slices.IndexFunc(services, func(s ops.ServiceState) bool { return s.Name == "ssh" && s.Active != "active" })
	if i < 0 {
		return nil
	}
	state, err := exec.Run(ctx, exec.Cmd{Bin: exec.Systemctl, Args: []string{"show", "--property=ActiveState", "--value", "ssh.socket"}})
	if strings.TrimSpace(state) == "active" {
		services[i].Active, services[i].Sub = "active", "listening"
	}
	return err
}

func showUnits(ctx context.Context, names []string) ([]ops.ServiceState, error) {
	args := []string{"show", "--property=Id,LoadState,ActiveState,SubState,MemoryCurrent", "--"}
	for _, n := range names {
		args = append(args, n+".service")
	}
	text, err := exec.Run(ctx, exec.Cmd{Bin: exec.Systemctl, Args: args})
	if err != nil {
		return nil, err
	}
	return parseUnits(text), nil
}

func parseUnits(text string) []ops.ServiceState {
	units := []ops.ServiceState{}
	for block := range strings.SplitSeq(strings.TrimSpace(text), "\n\n") {
		values := map[string]string{}
		for line := range strings.SplitSeq(block, "\n") {
			key, value, _ := strings.Cut(line, "=")
			values[key] = value
		}
		if values["Id"] == "" {
			continue
		}
		memory, err := strconv.ParseInt(values["MemoryCurrent"], 10, 64)
		if err != nil { // "[not set]", or the maximum of an unsigned number
			memory = 0
		}
		units = append(units, ops.ServiceState{
			Name: strings.TrimSuffix(values["Id"], ".service"), Active: values["ActiveState"], Sub: values["SubState"],
			Installed: values["LoadState"] != "not-found", Memory: memory,
		})
	}
	return units
}

func (a *Agent) ServiceControl(ctx context.Context, in ops.ServiceControlIn) (out ops.ServiceControlOut, err error) {
	if in.Service == "ssh" && in.Action == "stop" {
		return out, proto.Errorf("denied", "SSH can't be stopped from the panel, because it is the way back into the server")
	}
	unlock, err := a.locks.lock(ctx, "service:"+in.Service)
	if err != nil {
		return out, err
	}
	defer unlock()
	units, err := showUnits(ctx, []string{in.Service})
	if err != nil {
		return out, err
	}
	if len(units) != 1 || !units[0].Installed {
		return out, proto.Errorf("not_found", "%s is not installed", in.Service)
	}
	if slices.Contains([]string{"restart", "reload"}, in.Action) {
		if err := testServiceConfig(ctx, in.Service); err != nil {
			return out, err
		}
	}
	_, err = exec.Run(ctx, exec.Cmd{Bin: exec.Systemctl, Args: []string{in.Action, "--", in.Service + ".service"}})
	if in.Action != "stop" {
		err = errors.Join(portTaken(in.Service), err)
	}
	return out, err
}

// testServiceConfig keeps a running service up when its config is broken.
func testServiceConfig(ctx context.Context, service string) error {
	var err error
	switch service {
	case "nginx":
		err = testNginx(ctx, "")
	case "ssh":
		_, err = exec.Run(ctx, exec.Cmd{Bin: exec.Sshd, Args: []string{"-t"}})
		err = sshdError(err)
	}
	return err
}
