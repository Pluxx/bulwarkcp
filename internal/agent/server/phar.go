package server

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"bulwarkcp/internal/agent/fsx"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/lazyre"
)

const (
	composerFile = "/usr/local/bin/composer"
	wpCLIFile    = "/usr/local/bin/wp"
	pharIndex    = 1 << 20 // the list of files in both archives takes less than 200 KB
	pharEntry    = 1 << 20
)

var (
	composerVersion = lazyre.New(`const VERSION = '([0-9]+\.[0-9]+\.[0-9]+)'`)
	tagVersion      = lazyre.New(`\A\s*v?([0-9]+\.[0-9]+\.[0-9]+)\s*\z`)
	errPhar         = errors.New("not a readable PHP archive")
)

type pharTool struct {
	id, file, inside string
	version          *lazyre.Regexp
}

var (
	composerPhar = pharTool{"composer", composerFile, "src/Composer/Composer.php", composerVersion}
	wpCLIPhar    = pharTool{"wp-cli", wpCLIFile, "vendor/wp-cli/wp-cli/VERSION", tagVersion}
)

func (t pharTool) versionOf(file string) (string, error) {
	content, err := pharFile(file, t.inside)
	if err != nil {
		return "", err
	}
	m := t.version.FindSubmatch(content)
	if m == nil {
		return "", errPhar
	}
	return string(m[1]), nil
}

// notOlder: old releases have valid signatures, too. An installed file that nobody can read may be replaced by anything.
func (t pharTool) notOlder(download string) error {
	installed, err := t.versionOf(t.file)
	if err != nil {
		return nil //nolint:nilerr // see above
	}
	offered, err := t.versionOf(download)
	if err != nil {
		return fmt.Errorf("the version of the new %s: %w", t.id, err)
	}
	if olderVersion(offered, installed) {
		return fmt.Errorf("the download of %s is version %s, which is older than the installed %s", t.id, offered, installed)
	}
	return nil
}

// place installs a download whose signature is valid.
func (t pharTool) place(download string) error {
	if err := t.notOlder(download); err != nil {
		return err
	}
	phar, err := os.ReadFile(download)
	if err != nil {
		return err
	}
	return fsx.WriteFile(t.file, phar, 0o755, 0)
}

// pharTools are the PHP archives that no package manager updates. Their versions are read from the files: running them just
// for that would run PHP as root.
func pharTools(ctx context.Context, refresh bool) (programs []ops.Program) {
	for _, t := range []struct {
		tool   pharTool
		newest func(context.Context, string) (string, error)
	}{{composerPhar, newestComposer}, {wpCLIPhar, newestWPCLI}} {
		tool := t.tool
		if !exists(tool.file) {
			continue
		}
		p := ops.Program{ID: tool.id}
		var err error
		if p.Version, err = tool.versionOf(tool.file); err != nil {
			progress(ctx, "The version of %s is not known: %v", tool.id, err)
			continue
		}
		if refresh {
			if p.Newest, err = inFolder(ctx, t.newest); err != nil {
				progress(ctx, "The newest version of %s is not known: %v", tool.id, err)
			}
		}
		programs = append(programs, p)
	}
	return programs
}

func inFolder(ctx context.Context, do func(context.Context, string) (string, error)) (string, error) {
	dir, err := os.MkdirTemp("", "newest-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	return do(ctx, dir)
}

// newestWPCLI is only shown. The installation checks the signature of what it downloads.
func newestWPCLI(ctx context.Context, dir string) (string, error) {
	answer, err := downloadBytes(ctx, "https://api.github.com/repos/wp-cli/wp-cli/releases/latest", filepath.Join(dir, "release"))
	if err != nil {
		return "", err
	}
	var release struct {
		Tag string `json:"tag_name"`
	}
	if err := json.Unmarshal(answer, &release); err != nil {
		return "", err
	}
	m := tagVersion.FindStringSubmatch(release.Tag)
	if m == nil {
		return "", errors.New("github.com names no version of WP-CLI")
	}
	return m[1], nil
}

// pharFile reads one uncompressed file of a PHP archive. Format: https://www.php.net/manual/en/phar.fileformat.phar.php
func pharFile(file, name string) ([]byte, error) {
	f, err := os.Open(file) //nolint:gosec // one of the two fixed paths
	if err != nil {
		return nil, err
	}
	defer f.Close()
	head := make([]byte, pharIndex)
	n, err := io.ReadFull(f, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, err
	}
	head = head[:n]
	const end = "__HALT_COMPILER();"
	at := bytes.Index(head, []byte(end))
	if at < 0 {
		return nil, errPhar
	}
	rest := head[at+len(end):]
	rest = bytes.TrimPrefix(bytes.TrimPrefix(rest, []byte(" ?>")), []byte("\r"))
	rest = bytes.TrimPrefix(rest, []byte("\n"))
	r := pharReader{rest: rest}
	contents := int64(len(head)-len(rest)) + 4 + int64(r.number())
	files := r.number()
	r.take(2 + 4)              // version and flags
	r.take(uint64(r.number())) // alias
	r.take(uint64(r.number())) // metadata
	for range files {
		found := string(r.take(uint64(r.number()))) == name
		size := r.number()
		r.take(4) // time
		stored := r.number()
		r.take(4 + 4)              // checksum and flags
		r.take(uint64(r.number())) // metadata
		if r.failed {
			return nil, errPhar
		}
		if !found {
			contents += int64(stored)
			continue
		}
		if size != stored || size > pharEntry {
			return nil, errPhar
		}
		content := make([]byte, size)
		_, err := f.ReadAt(content, contents)
		return content, err
	}
	return nil, errPhar
}

type pharReader struct {
	rest   []byte
	failed bool
}

func (r *pharReader) take(n uint64) []byte {
	if n > uint64(len(r.rest)) {
		r.rest, r.failed = nil, true
		return nil
	}
	out := r.rest[:n]
	r.rest = r.rest[n:]
	return out
}

func (r *pharReader) number() uint32 {
	raw := r.take(4)
	if raw == nil {
		return 0
	}
	return binary.LittleEndian.Uint32(raw)
}

// newestComposer is only shown, too.
func newestComposer(ctx context.Context, dir string) (string, error) {
	path, err := composerRelease(ctx, dir)
	return strings.Split(path+"///", "/")[2], err
}
