package server

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/lazyre"
)

// programPackages are the packages whose version stands for a service or language, by its id.
var programPackages = map[string]string{
	"nginx": "nginx", "mariadb-server": "mariadb", "docker-ce": "docker", "redis-server": "redis", "memcached": "memcached",
	"crowdsec": "crowdsec", "fail2ban": "fail2ban", "openssh-server": "ssh", "restic": "restic", "git": "git", "frankenphp": "frankenphp",
}

var versionedPackage = lazyre.New(`\A(?:(php[78]\.[0-9]{1,2})-fpm|(postgresql)-[0-9]{2})\z`)

func (a *Agent) SoftwareVersions(ctx context.Context, in ops.SoftwareVersionsIn) (out ops.SoftwareVersionsOut, err error) {
	args := []string{"--show", "--showformat=${db:Status-Status} ${Package} ${Version}\n", "php[78].*-fpm", "postgresql-[0-9]*"}
	for name := range programPackages {
		args = append(args, name)
	}
	var stdout strings.Builder
	// 1: some of them aren't there
	if _, err := exec.Run(ctx, exec.Cmd{Bin: exec.DpkgQuery, Args: args, Stdout: &stdout, OKExit: map[int]bool{1: true}}); err != nil {
		return out, err
	}
	out.Programs = parsePrograms(stdout.String())
	for _, major := range nodeVersions() {
		version, err := os.Readlink(filepath.Join(nodeDir, major))
		if err != nil {
			return out, err
		}
		p := ops.Program{ID: "node" + major, Version: strings.TrimPrefix(version, "v")}
		if in.Refresh {
			if p.Newest, err = newestNode(ctx, major); err != nil {
				progress(ctx, "The newest Node.js %s is not known: %v", major, err)
			}
		}
		out.Programs = append(out.Programs, p)
	}
	out.Programs = append(out.Programs, pharTools(ctx, in.Refresh)...)
	if version := rcloneInstalled(); version != "" {
		p := ops.Program{ID: "rclone", Version: version}
		if in.Refresh {
			if p.Newest, err = inFolder(ctx, newestRclone); err != nil {
				progress(ctx, "The newest version of rclone is not known: %v", err)
			}
		}
		out.Programs = append(out.Programs, p)
	}
	return out, nil
}

func parsePrograms(text string) []ops.Program {
	programs := []ops.Program{}
	for line := range strings.Lines(text) {
		fields := strings.Fields(line)
		if len(fields) != 3 || fields[0] != "installed" {
			continue
		}
		id := programPackages[fields[1]]
		if m := versionedPackage.FindStringSubmatch(fields[1]); m != nil {
			id = m[1] + m[2]
		}
		if id != "" {
			programs = append(programs, ops.Program{ID: id, Package: fields[1], Version: fields[2]})
		}
	}
	return programs
}

// newestNode is only shown. The installation checks the signature of the same list.
func newestNode(ctx context.Context, major string) (string, error) {
	dir, err := os.MkdirTemp("", "node-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	list, err := downloadBytes(ctx, "https://nodejs.org/dist/latest-v"+major+".x/SHASUMS256.txt", filepath.Join(dir, "list"))
	if err != nil {
		return "", err
	}
	arch := "x64"
	if runtime.GOARCH == "arm64" {
		arch = "arm64"
	}
	version, _, _, err := nodeArchive(list, major, arch)
	return strings.TrimPrefix(version, "v"), err
}
