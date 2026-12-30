package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/coding"
)

// Programs from PyPI, installed by a pinned uv with a Python of their own. PyPI signs nothing that uv could check: HTTPS is the proof of
// where the files are from. No package may run code to be built, and none is newer than npmAge.
const (
	pypi       = "https://pypi.org/pypi/"
	uvReleases = "https://github.com/astral-sh/uv/releases/download/0.14.0/uv-"
	uvMB       = 64
	nobodyID   = 65534 // on Debian and Ubuntu, also of its group
)

// uvBuilds are the builds without a need for libraries, and their SHA-256, for each architecture of Go.
var uvBuilds = map[string][2]string{
	"amd64": {"x86_64-unknown-linux-musl.tar.gz", "faea6f7a44be208b108a0356a889cad02491e558920276c8622cf8c9d2caca08"},
	"arm64": {"aarch64-unknown-linux-musl.tar.gz", "b2e6fd5c9810c7a510850c23d53b673c46c38cbdf88c20c20a4e2f2fcc6c699c"},
}

func newestPython(ctx context.Context, tool coding.Tool, dir, arch string) (toolRelease, error) {
	uv, ok := uvBuilds[arch]
	if !ok {
		return toolRelease{}, noBuild(tool)
	}
	before := time.Now().Add(-npmAge)
	data, err := downloadBytes(ctx, pypi+url.PathEscape(tool.Python.Package)+"/json", filepath.Join(dir, "versions.json"))
	if err != nil {
		return toolRelease{}, err
	}
	version, err := pypiNewest(data, before)
	if err != nil {
		return toolRelease{}, fmt.Errorf("%s: %w", tool.Name, err)
	}
	return toolRelease{version, func(target string) error {
		archive, programs := filepath.Join(dir, "uv.tgz"), filepath.Join(dir, "uv")
		if err := download(ctx, uvReleases+uv[0], archive, uvMB); err != nil {
			return err
		}
		if err := checkSHA256(archive, uv[1]); err != nil {
			return err
		}
		if err := os.Mkdir(programs, 0o755); err != nil {
			return err
		}
		if err := unpackRelease(ctx, archive, programs, 1); err != nil {
			return err
		}
		return installPython(ctx, tool, version, programs+"/uv", target, before)
	}}, nil
}

// pypiNewest finds the highest finished version whose files all have been out for long enough and were not taken back.
func pypiNewest(data []byte, before time.Time) (newest string, err error) {
	var list struct {
		Releases map[string][]struct {
			At     time.Time `json:"upload_time_iso_8601"`
			Yanked bool      `json:"yanked"`
		} `json:"releases"`
	}
	if err := json.Unmarshal(data, &list); err != nil {
		return "", err
	}
	for version, files := range list.Releases {
		good := len(files) > 0 && finishedVersion.MatchString(version)
		for _, f := range files {
			good = good && !f.Yanked && !f.At.IsZero() && f.At.Before(before)
		}
		if good && (newest == "" || olderVersion(newest, version)) {
			newest = version
		}
	}
	if newest == "" {
		return "", errors.New("PyPI has no version that has been out for 3 days")
	}
	return newest, nil
}

// installPython lets a user without rights do the work in target, and then gives the files to root.
func installPython(ctx context.Context, tool coding.Tool, version, uv, target string, before time.Time) error {
	root, err := os.OpenRoot(target)
	if err != nil {
		return err
	}
	defer root.Close()
	if err := root.Lchown(".", nobodyID, nobodyID); err != nil {
		return err
	}
	args := []string{
		"HOME=/tmp", "UV_NO_CONFIG=1", "UV_NO_PROGRESS=1", "UV_CACHE_DIR=" + target + "/.cache", "UV_PYTHON_INSTALL_DIR=" + target + "/python",
		"UV_TOOL_DIR=" + target + "/tools", "UV_TOOL_BIN_DIR=" + target + "/.bin", uv, "tool", "install", "--no-build", "--compile-bytecode",
		"--managed-python", "--python", tool.Python.Version, "--exclude-newer", before.UTC().Format(time.RFC3339), tool.Python.Package + "==" + version,
	}
	resolvers, err := nameServers()
	if err != nil {
		return err
	}
	if _, err := exec.Host(ctx, exec.Cmd{Bin: exec.Env, Args: args, User: "nobody"},
		"IPAddressDeny="+joinPlain(validate.ClosedNetworks), "IPAddressAllow="+strings.Join(resolvers, " "),
		"NoNewPrivileges=yes", "CapabilityBoundingSet=", "RestrictSUIDSGID=yes", "UMask=0022", "ProtectSystem=strict", "ReadWritePaths="+target,
		"ProtectHome=yes", "PrivateTmp=yes", "PrivateDevices=yes", "ProtectProc=invisible", "MemoryMax=1G", "RuntimeMaxSec=900"); err != nil {
		return fmt.Errorf("install %s: %w", tool.Name, err)
	}
	return errors.Join(root.RemoveAll(".cache"), root.RemoveAll(".bin"), giveToRoot(root))
}

// giveToRoot takes each folder before it looks into it, so that nobody can change what follows. Afterwards only root can write.
func giveToRoot(root *os.Root) error {
	return fs.WalkDir(root.FS(), ".", func(name string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := root.Lchown(name, 0, 0); err != nil || e.Type()&fs.ModeSymlink != 0 {
			return err
		}
		st, err := root.Lstat(name)
		if err != nil {
			return err
		}
		return root.Chmod(name, st.Mode().Perm()&^0o022)
	})
}
