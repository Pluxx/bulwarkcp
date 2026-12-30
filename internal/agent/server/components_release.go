package server

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/fsx"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/lazyre"
)

// Components that are a file or an archive instead of an apt package. Nothing downloaded is used before its signature,
// or its checksum from a signed list, matches a pinned key.

const nodeDir = "/opt/bulwarkcp/runtimes/node"

// download runs curl as a throwaway user without any rights. The agent writes the file.
func download(ctx context.Context, url, file string, maxMB int) error {
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	resolvers, err := nameServers()
	if err != nil {
		return errors.Join(err, f.Close())
	}
	_, err = exec.Host(ctx, exec.Cmd{
		Bin: exec.Curl,
		Args: []string{
			"--fail", "--silent", "--show-error", "--location", "--proto", "=https", "--tlsv1.2", "--connect-timeout", "20",
			"--max-time", "900", "--retry", "2", "--max-filesize", strconv.Itoa(maxMB << 20), "--", url,
		},
		Stdout: f,
	}, "DynamicUser=yes", "CapabilityBoundingSet=", "PrivateDevices=yes", "ProtectHome=yes", "MemoryMax=256M",
		// curl doesn't know the size of every answer, and a redirect could lead into the own network.
		"LimitFSIZE="+strconv.Itoa(maxMB<<20), "IPAddressDeny="+joinPlain(validate.ClosedNetworks), "IPAddressAllow="+strings.Join(resolvers, " "))
	if err := errors.Join(err, f.Close()); err != nil {
		return fmt.Errorf("download %s: %w", url, err)
	}
	return nil
}

func downloadBytes(ctx context.Context, url, file string) ([]byte, error) {
	if err := download(ctx, url, file, 16); err != nil {
		return nil, err
	}
	return os.ReadFile(file)
}

// verifySignature accepts only the keys of one pinned keyring.
func verifySignature(ctx context.Context, dir, keyring, signature, file string) error {
	ring := filepath.Join(dir, keyring)
	if err := fsx.WriteFile(ring, pinnedKey(keyring), 0o600, 0); err != nil {
		return err
	}
	if _, err := exec.Run(ctx, exec.Cmd{Bin: exec.Gpgv, Args: []string{"--homedir", dir, "--keyring", ring, "--", signature, file}}); err != nil {
		return fmt.Errorf("the signature of %s is not valid: %w", filepath.Base(file), err)
	}
	return nil
}

func installWPCLI(ctx context.Context) error {
	dir, err := os.MkdirTemp("", "wp-cli-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	const source = "https://raw.githubusercontent.com/wp-cli/builds/gh-pages/phar/wp-cli.phar"
	file := filepath.Join(dir, "wp-cli.phar")
	if err := download(ctx, source, file, 16); err != nil {
		return err
	}
	if err := download(ctx, source+".asc", file+".asc", 1); err != nil {
		return err
	}
	if err := verifySignature(ctx, dir, "wp-cli.gpg", file+".asc", file); err != nil {
		return err
	}
	return wpCLIPhar.place(file)
}

var composerPath = lazyre.New(`\A/download/[0-9]+\.[0-9]+\.[0-9]+/composer\.phar\z`)

// installComposer checks the same signature as "composer self-update".
func installComposer(ctx context.Context) error {
	dir, err := os.MkdirTemp("", "composer-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	path, err := composerRelease(ctx, dir)
	if err != nil {
		return err
	}
	source := "https://getcomposer.org" + path
	file := filepath.Join(dir, "composer.phar")
	phar, err := downloadBytes(ctx, source, file)
	if err != nil {
		return err
	}
	signature, err := downloadBytes(ctx, source+".sig", filepath.Join(dir, "composer.phar.sig"))
	if err != nil {
		return err
	}
	if err := verifyComposer(phar, signature); err != nil {
		return err
	}
	return composerPhar.place(file)
}

// composerRelease returns the path of the newest stable version.
func composerRelease(ctx context.Context, dir string) (string, error) {
	list, err := downloadBytes(ctx, "https://getcomposer.org/versions", filepath.Join(dir, "versions"))
	if err != nil {
		return "", err
	}
	var versions struct {
		Stable []struct {
			Path string `json:"path"`
		} `json:"stable"`
	}
	if err := json.Unmarshal(list, &versions); err != nil {
		return "", fmt.Errorf("composer versions: %w", err)
	}
	if len(versions.Stable) == 0 || !composerPath.MatchString(versions.Stable[0].Path) {
		return "", errors.New("getcomposer.org names no stable version")
	}
	return versions.Stable[0].Path, nil
}

func verifyComposer(phar, signature []byte) error {
	block, _ := pem.Decode(pinnedKey("composer.pem"))
	parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return err
	}
	key, ok := parsed.(*rsa.PublicKey)
	if !ok {
		return errors.New("the pinned Composer key is not an RSA key")
	}
	var sig struct {
		SHA384 []byte `json:"sha384"`
	}
	if err := json.Unmarshal(signature, &sig); err != nil {
		return fmt.Errorf("composer signature: %w", err)
	}
	sum := sha512.Sum384(phar)
	if err := rsa.VerifyPKCS1v15(key, crypto.SHA384, sum[:], sig.SHA384); err != nil {
		return fmt.Errorf("the signature of composer.phar is not valid: %w", err)
	}
	return nil
}

// installNode puts the newest release of a major version into <version>/ and points the link <major> to it, so running
// apps never see a half-written folder.
func installNode(ctx context.Context, major string) error {
	arch, ok := map[string]string{"amd64": "x64", "arm64": "arm64"}[runtime.GOARCH]
	if !ok {
		return fmt.Errorf("no Node.js builds for %s", runtime.GOARCH)
	}
	dir, err := os.MkdirTemp("", "node-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	source := "https://nodejs.org/dist/latest-v" + major + ".x/"
	sums := filepath.Join(dir, "SHASUMS256.txt")
	list, err := downloadBytes(ctx, source+"SHASUMS256.txt", sums)
	if err != nil {
		return err
	}
	if err := download(ctx, source+"SHASUMS256.txt.sig", sums+".sig", 1); err != nil {
		return err
	}
	if err := verifySignature(ctx, dir, "node.gpg", sums+".sig", sums); err != nil {
		return err
	}
	version, archive, sum, err := nodeArchive(list, major, arch)
	if err != nil {
		return err
	}
	if current, err := os.Readlink(filepath.Join(nodeDir, major)); err == nil && olderVersion(version[1:], strings.TrimPrefix(current, "v")) {
		return fmt.Errorf("nodejs.org offers %s, which is older than the installed %s", version, current)
	}
	target := filepath.Join(nodeDir, version)
	if !exists(target) {
		progress(ctx, "Downloading Node.js %s", version)
		file := filepath.Join(dir, archive)
		if err := download(ctx, source+archive, file, 200); err != nil {
			return err
		}
		if err := checkSHA256(file, sum); err != nil {
			return err
		}
		if err := unpackNode(ctx, file, target); err != nil {
			return err
		}
	}
	return switchNode(major, version)
}

// nodeArchive finds the archive in a signed checksum list. The major version is compared, because a valid list of
// another release could be served instead.
func nodeArchive(list []byte, major, arch string) (version, file, sum string, err error) {
	line := regexp.MustCompile(`(?m)^([0-9a-f]{64})  (node-(v` + regexp.QuoteMeta(major) + `\.[0-9]+\.[0-9]+)-linux-` + arch + `\.tar\.gz)$`)
	m := line.FindSubmatch(list)
	if m == nil {
		return "", "", "", fmt.Errorf("the signed checksum list has no Node.js %s for %s", major, arch)
	}
	return string(m[3]), string(m[2]), string(m[1]), nil
}

func checkSHA256(file, want string) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	if hex.EncodeToString(h.Sum(nil)) != want {
		return fmt.Errorf("the checksum of %s does not match", filepath.Base(file))
	}
	return nil
}

// unpackRelease unpacks a .tar.gz whose checksum was right into an empty folder. In a unit of its own: the agent's RestrictSUIDSGID=
// refuses openat2, which the tar of Ubuntu 26.04 needs. Without rights beyond those of the owner, tar writes no set-user-ID files here.
func unpackRelease(ctx context.Context, archive, target string, strip int) error {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = exec.Host(ctx, exec.Cmd{Bin: exec.Tar, Stdin: f, Args: []string{
		"--extract", "--gzip", "--no-same-owner", "--no-same-permissions", fmt.Sprintf("--strip-components=%d", strip), "--directory", target, "--file=-",
	}},
		"PrivateNetwork=yes", "RestrictAddressFamilies=AF_UNIX", "CapabilityBoundingSet=", "NoNewPrivileges=yes", "UMask=0022", "ProtectSystem=strict",
		"ReadWritePaths="+target, "ProtectHome=yes", "PrivateTmp=yes", "PrivateDevices=yes", "MemoryMax=512M")
	return err
}

func unpackNode(ctx context.Context, archive, target string) error {
	if err := os.MkdirAll(nodeDir, 0o755); err != nil {
		return err
	}
	major, _, _ := strings.Cut(filepath.Base(target), ".")
	mine := ".new-" + major + "-" // another major version may be on its way at the same time
	if err := dropUnfinished(nodeDir, mine); err != nil {
		return err
	}
	unpacked, err := os.MkdirTemp(nodeDir, mine)
	if err != nil {
		return err
	}
	defer os.RemoveAll(unpacked) // no effect after the rename
	if err := unpackRelease(ctx, archive, unpacked, 1); err != nil {
		return err
	}
	if err := os.Chmod(unpacked, 0o755); err != nil { //nolint:forbidigo // a folder; only root can change nodeDir
		return err
	}
	// Outside the sandbox, because V8 needs memory that is writable and executable.
	node := filepath.Join(unpacked, "bin/node")
	if _, err := exec.Host(ctx, exec.Cmd{Bin: exec.Env, Args: []string{node, "--version"}}, "DynamicUser=yes", "PrivateNetwork=yes"); err != nil {
		return fmt.Errorf("the new Node.js does not start: %w", err)
	}
	return os.Rename(unpacked, target) //nolint:forbidigo // see above
}

func switchNode(major, version string) error {
	link := filepath.Join(nodeDir, major)
	if current, err := os.Readlink(link); err == nil && current == version {
		return nil
	}
	next := filepath.Join(nodeDir, ".link-"+major)
	_ = os.Remove(next)
	if err := os.Symlink(version, next); err != nil {
		return err
	}
	if err := os.Rename(next, link); err != nil { //nolint:forbidigo // a link; only root can change nodeDir
		return err
	}
	old, err := filepath.Glob(filepath.Join(nodeDir, "v"+major+".*"))
	for _, dir := range old {
		if filepath.Base(dir) != version {
			err = errors.Join(err, os.RemoveAll(dir))
		}
	}
	return err
}
