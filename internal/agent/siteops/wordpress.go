package siteops

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // see FetchWordPress
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"text/template"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/proto"
)

const (
	wordPressURL = "https://wordpress.org/latest.tar.gz"
	// wordPressStage is in the document root, so that new files get its default access list. nginx serves no hidden folders.
	wordPressStage = ".bcp-wordpress"
	maxWordPress   = 150 << 20 // packed; 42 MB in 2026
)

var wordPressLimits = treeLimits{files: 40_000, bytes: 1 << 30}

//go:embed wordpress.php
var wordPressInstaller string

//go:embed wp-config.tmpl
var wordPressConfig string

var wordPressConfigTemplate = template.Must(template.New("").Parse(wordPressConfig))

// FetchWordPress downloads the current release and writes it to w once it is complete and its checksum fits.
// wordpress.org has no signatures, only MD5 and SHA-1 on the same server. That finds a damaged download; against a forged
// one there is only HTTPS.
func FetchWordPress(ctx context.Context, w io.Writer) error {
	stage, err := os.MkdirTemp("/var/tmp", "wordpress-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	var sum strings.Builder
	if err := curl(ctx, wordPressURL+".sha1", 1<<10, &sum); err != nil {
		return err
	}
	f, err := os.Create(stage + "/latest.tar.gz")
	if err != nil {
		return err
	}
	defer f.Close()
	if err := curl(ctx, wordPressURL, maxWordPress, f); err != nil {
		return err
	}
	return copyChecked(w, f, sum.String())
}

func copyChecked(w io.Writer, f io.ReadSeeker, sum string) error {
	h := sha1.New() //nolint:gosec // see FetchWordPress
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	if hex.EncodeToString(h.Sum(nil)) != strings.TrimSpace(sum) {
		return proto.Errorf("failed", "the download from wordpress.org is damaged; try again")
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	_, err := io.Copy(w, f)
	return err
}

func curl(ctx context.Context, url string, limit int, w io.Writer) error {
	_, err := exec.Run(ctx, exec.Cmd{Bin: exec.Curl, Stdout: w, Args: []string{
		"--disable", "--fail", "--silent", "--show-error", "--location", "--max-redirs", "3", "--proto", "=https", "--tlsv1.2",
		"--connect-timeout", "20", "--max-time", "600", "--max-filesize", strconv.Itoa(limit), "--", url,
	}})
	if err != nil {
		return fmt.Errorf("download %s: %w", url, err)
	}
	return nil
}

// PrepareWordPress clears what an interrupted installation left and refuses a document root that is in use.
func PrepareWordPress(root *os.Root, docroot string) error {
	if err := DiscardWordPress(root, docroot); err != nil {
		return err
	}
	dir, err := resolve(root, docroot)
	if err != nil {
		return err
	}
	entries, err := readDir(root, dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if !isOwnFile(e.Name()) {
			return proto.Errorf("conflict", "the public folder is not empty: it contains %s. Move its content away first", printable(e.Name()))
		}
	}
	return nil
}

func DiscardWordPress(root *os.Root, docroot string) error {
	dir, err := resolve(root, docroot)
	if err != nil {
		return err
	}
	return removeTree(root, path.Join(dir, wordPressStage))
}

// ReceiveWordPress unpacks the release next to its final place and adds the config file.
func ReceiveWordPress(ctx context.Context, root *os.Root, docroot string, r io.Reader) error {
	dir, err := resolve(root, docroot)
	if err != nil {
		return err
	}
	stage := path.Join(dir, wordPressStage)
	if err := root.Mkdir(stage, dirMode); err != nil {
		return err
	}
	into, err := root.OpenRoot(stage)
	if err != nil {
		return err
	}
	defer into.Close()
	if err := unpackWordPress(ctx, into, r, wordPressLimits); err != nil {
		return fmt.Errorf("unpack WordPress: %w", err)
	}
	return writeWordPressConfig(into)
}

// unpackWordPress takes plain files and folders below "wordpress/" and nothing else.
func unpackWordPress(ctx context.Context, into *os.Root, r io.Reader, limits treeLimits) error {
	z, err := gzip.NewReader(ctxReader{ctx, r})
	if err != nil {
		return err
	}
	t := tar.NewReader(z)
	for {
		h, err := t.Next()
		if errors.Is(err, io.EOF) {
			_, err = io.Copy(io.Discard, io.LimitReader(z, 1<<20)) // padding, and gzip's checksum
			return err
		}
		if err != nil {
			return err
		}
		limits.files--
		limits.bytes -= h.Size
		if limits.files < 0 || limits.bytes < 0 {
			return proto.Errorf("invalid", "the archive is larger than expected")
		}
		if err := unpackEntry(into, h, t); err != nil {
			return err
		}
	}
}

func unpackEntry(into *os.Root, h *tar.Header, r io.Reader) error {
	name, inside := strings.CutPrefix(strings.TrimSuffix(h.Name, "/"), "wordpress/")
	if !inside && name == "wordpress" && h.Typeflag == tar.TypeDir {
		return nil
	}
	if !inside || !filepath.IsLocal(name) || path.Clean(name) != name {
		return proto.Errorf("invalid", "refused path in the archive: %q", h.Name)
	}
	switch h.Typeflag {
	case tar.TypeDir:
		return into.MkdirAll(name, dirMode)
	case tar.TypeReg:
		if err := into.MkdirAll(path.Dir(name), dirMode); err != nil {
			return err
		}
		return receiveFile(into, name, fileMode, h.ModTime, r)
	}
	return proto.Errorf("invalid", "refused link or special file in the archive: %q", h.Name)
}

func writeWordPressConfig(into *os.Root) error {
	type secret struct{ Name, Value string }
	var secrets []secret
	for _, kind := range []string{"KEY", "SALT"} {
		for _, use := range []string{"AUTH", "SECURE_AUTH", "LOGGED_IN", "NONCE"} {
			secrets = append(secrets, secret{use + "_" + kind, rand.Text() + rand.Text()})
		}
	}
	var text bytes.Buffer
	if err := wordPressConfigTemplate.Execute(&text, secrets); err != nil {
		return err
	}
	f, err := into.OpenFile("wp-config.php", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(text.Bytes())
	return errors.Join(err, f.Close())
}

// WordPressIn goes to a service that runs as the site user.
type WordPressIn struct {
	Site     string `json:"site"`
	Docroot  string `json:"docroot"`
	PHP      string `json:"php"`
	URL      string `json:"url"`
	Pretty   bool   `json:"pretty"` // the web server passes unknown addresses to index.php
	Title    string `json:"title"`
	User     string `json:"user"`
	Email    string `json:"email"`
	Password string `json:"password"`
	// Database has the DatabaseVariables of the site.
	Database map[string]string `json:"database"`
}

// InstallWordPress sets up the database and puts the files in place.
func InstallWordPress(ctx context.Context, root *os.Root, in WordPressIn) error {
	dir, err := resolve(root, in.Docroot)
	if err != nil {
		return err
	}
	if err := executable(PHPBinary(in.PHP)); err != nil {
		return err
	}
	stage := path.Join(root.Name(), dir, wordPressStage)
	if err := runInstaller(ctx, in, stage, true); err != nil {
		return err
	}
	return runInstaller(ctx, in, stage, false)
}

// runInstaller runs the script. With clear it only removes the tables of an interrupted installation.
func runInstaller(ctx context.Context, in WordPressIn, stage string, clear bool) error {
	input, err := json.Marshal(struct { //nolint:gosec // the password goes to stdin
		WordPressIn
		Stage string `json:"stage"`
		Clear bool   `json:"clear"`
	}{in, stage, clear})
	if err != nil {
		return err
	}
	out, err := exec.Run(ctx, exec.Cmd{
		Bin: exec.Env, Env: append(databaseEnv(in.Database), "HOME="+SiteDir(in.Site)+"/tmp"), Stdin: bytes.NewReader(input),
		Args: []string{
			PHPBinary(in.PHP), "-d", "display_errors=0", "-d", "log_errors=0", "-d", "zend.exception_ignore_args=1", "-d", "memory_limit=256M",
			"-r", wordPressInstaller,
		},
	})
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err == nil && strings.HasSuffix(out, "\ndone\n") {
		return nil
	}
	return proto.Errorf("failed", "%s", strings.ReplaceAll(installerError(out), in.Password, "•••"))
}

// installerError finds the message of the script, or takes what PHP or WordPress printed last.
func installerError(out string) string {
	if _, message, ok := strings.Cut(out, "\nerror: "); ok {
		message, _, _ = strings.Cut(message, "\n")
		return printable(strings.TrimRight(message, ". "))
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if last := lines[len(lines)-1]; last != "" {
		return "the installer stopped: " + printable(last)
	}
	return "the installer stopped without a message"
}
