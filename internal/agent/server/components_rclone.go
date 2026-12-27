package server

import (
	"archive/zip"
	"context"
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
	"bulwarkcp/internal/lazyre"
)

const (
	rcloneSource = "https://downloads.rclone.org/"
	// rcloneMinimum: older ones have known problems with OneDrive, and a signed old release must not replace a new one.
	rcloneMinimum = "1.76.1"
	rcloneMaxMB   = 200
)

var (
	rcloneAnswer  = lazyre.New(`\Arclone v([0-9]{1,3}\.[0-9]{1,3}\.[0-9]{1,3})\s*\z`)
	rcloneVersion = filepath.Join(filepath.Dir(exec.Rclone.String()), "version") // starting rclone just to ask would take 80 MB
)

func rcloneInstalled() string {
	data, err := os.ReadFile(rcloneVersion)
	if err != nil || !exists(exec.Rclone.String()) {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func newestRclone(ctx context.Context, dir string) (string, error) {
	answer, err := downloadBytes(ctx, rcloneSource+"version.txt", filepath.Join(dir, "version.txt"))
	if err != nil {
		return "", err
	}
	return offeredRclone(answer)
}

func offeredRclone(answer []byte) (string, error) {
	m := rcloneAnswer.FindSubmatch(answer)
	if m == nil {
		return "", errors.New("rclone.org names no version")
	}
	if version := string(m[1]); !olderVersion(version, rcloneMinimum) {
		return version, nil
	}
	return "", fmt.Errorf("rclone.org offers a version before %s, which the panel does not use", rcloneMinimum)
}

func olderVersion(a, b string) bool {
	x, y := strings.Split(a, "."), strings.Split(b, ".")
	for i := range min(len(x), len(y)) {
		m, _ := strconv.Atoi(x[i])
		n, _ := strconv.Atoi(y[i])
		if m != n {
			return m < n
		}
	}
	return false
}

// installRclone takes the official build, because the distributions ship one that is too old for OneDrive.
func installRclone(ctx context.Context) error {
	dir, err := os.MkdirTemp("", "rclone-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	version, err := newestRclone(ctx, dir)
	if err != nil || version == rcloneInstalled() {
		return err
	}
	if olderVersion(version, rcloneInstalled()) {
		return fmt.Errorf("rclone.org offers %s, which is older than the installed one", version)
	}
	name := "rclone-v" + version + "-linux-" + runtime.GOARCH
	sum, err := rcloneSum(ctx, dir, version, name+".zip")
	if err != nil {
		return err
	}
	progress(ctx, "Downloading rclone %s", version)
	archive := filepath.Join(dir, "rclone.zip")
	if err := download(ctx, rcloneSource+"v"+version+"/"+name+".zip", archive, rcloneMaxMB); err != nil {
		return err
	}
	if err := checkSHA256(archive, sum); err != nil {
		return err
	}
	program, err := zipMember(archive, name+"/rclone", rcloneMaxMB<<20)
	if err != nil {
		return err
	}
	return placeRclone(ctx, program, version)
}

// rcloneSum reads the checksum from the list that the project signs.
func rcloneSum(ctx context.Context, dir, version, file string) (string, error) {
	list := filepath.Join(dir, "SHA256SUMS")
	if err := download(ctx, rcloneSource+"v"+version+"/SHA256SUMS", list, 1); err != nil {
		return "", err
	}
	signed, err := verifyClearText(ctx, dir, "rclone.gpg", list)
	if err != nil {
		return "", err
	}
	return listedSum(signed, file)
}

func listedSum(list []byte, file string) (string, error) {
	m := regexp.MustCompile(`(?m)^([0-9a-f]{64})  ` + regexp.QuoteMeta(file) + `\r?$`).FindSubmatch(list)
	if m == nil {
		return "", fmt.Errorf("the signed checksum list has no %s", file)
	}
	return string(m[1]), nil
}

// verifyClearText returns only what the signature covers: a file can have more text around it.
func verifyClearText(ctx context.Context, dir, keyring, file string) ([]byte, error) {
	ring := filepath.Join(dir, keyring)
	if err := fsx.WriteFile(ring, pinnedKey(keyring), 0o600, 0); err != nil {
		return nil, err
	}
	signed := file + ".signed"
	if _, err := exec.Run(ctx, exec.Cmd{Bin: exec.Gpgv, Args: []string{"--homedir", dir, "--keyring", ring, "--output", signed, "--", file}}); err != nil {
		return nil, fmt.Errorf("the signature of %s is not valid: %w", filepath.Base(file), err)
	}
	return os.ReadFile(signed)
}

func zipMember(archive, name string, limit int64) ([]byte, error) {
	z, err := zip.OpenReader(archive)
	if err != nil {
		return nil, err
	}
	defer z.Close()
	f, err := z.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err == nil && int64(len(data)) > limit {
		err = fmt.Errorf("%s is larger than expected", name)
	}
	return data, err
}

func placeRclone(ctx context.Context, program []byte, version string) error {
	target := exec.Rclone.String()
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	var tx fsx.Txn
	_, err := tx.Write(target, program, 0o755, 0)
	if err == nil {
		_, err = exec.Host(ctx, exec.Cmd{Bin: exec.Rclone, Args: []string{"version"}}, "DynamicUser=yes", "PrivateNetwork=yes")
	}
	if err == nil {
		_, err = tx.Write(rcloneVersion, []byte(version+"\n"), 0o644, 0)
	}
	if err != nil {
		return errors.Join(fmt.Errorf("install rclone: %w", err), tx.Rollback())
	}
	tx.Commit()
	return nil
}
