package siteops

import (
	"archive/tar"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/netip"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/crypto/ssh"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/lazyre"
)

// KnownHosts are the published host keys of github.com, gitlab.com and bitbucket.org.
//
//go:embed known_hosts
var KnownHosts string

// GitSSHConfig is a root-owned file for the service that fetches code.
//
//go:embed git_ssh_config
var GitSSHConfig string

const (
	KnownHostsFile   = "/etc/bulwarkcp/ssh/known_hosts"
	GitSSHConfigFile = "/etc/bulwarkcp/ssh/git_ssh_config"
	// Credentials of the fetch service. The second one has the hosts this site has met before.
	DeployCredential = "deploy_key"
	HostsCredential  = "known_hosts"

	ReportPrefix = "report: "
	maxHostLines = 20
)

// repoLimits bound what a repository may unpack to: a small one can describe endless files.
var repoLimits = treeLimits{files: 200_000, bytes: 4 << 30}

type treeLimits struct {
	files int
	bytes int64
}

var commitHash = lazyre.New(`\A[0-9a-f]{40}(?:[0-9a-f]{24})?\z`)

// fetchGroup marks services whose addresses strangers choose, for local-ports.tmpl: of this server itself they reach only what is public
// anyway, although systemd can't filter ports. The group owns nothing.
const fetchGroup = "nogroup"

// closedNetworks is for IPAddressDeny.
func closedNetworks() string {
	out := make([]string, 0, len(validate.ClosedNetworks))
	for _, n := range validate.ClosedNetworks {
		out = append(out, n.String())
	}
	return strings.Join(out, " ")
}

// FetchSandbox lists the systemd properties of the service that fetches code. It runs as a user that exists only for
// this one service: neither the site nor any other user can read the deploy key or touch git's files. The working
// folder is its private /var/tmp, which systemd removes with the service.
func FetchSandbox(resolvers []string) []string {
	return append([]string{
		"DynamicUser=yes",
		"Group=" + fetchGroup,
		"TemporaryFileSystem=/srv:ro",
		"IPAddressDeny=" + closedNetworks(),
		"IPAddressAllow=" + strings.Join(resolvers, " "),
		"RuntimeMaxSec=1200",
		"MemoryMax=512M",
		"MemorySwapMax=0",
		"TasksMax=64",
		"LimitFSIZE=2G",
	}, isolation...)
}

// Resolvers reads the DNS servers from resolv.conf, the only private addresses a fetch may talk to.
func Resolvers(resolvConf string) (out []string) {
	for line := range strings.Lines(resolvConf) {
		if f := strings.Fields(line); len(f) >= 2 && f[0] == "nameserver" {
			if addr, err := netip.ParseAddr(f[1]); err == nil {
				out = append(out, addr.WithZone("").String())
			}
		}
	}
	return out
}

type FetchIn struct {
	Repository string `json:"repository"`
	Ref        string `json:"ref"`
}

// FetchReport goes to stderr as one line of JSON after ReportPrefix. stdout carries the files.
type FetchReport struct {
	Commit string `json:"commit,omitempty"`
	// Subject and Author come with the commit. Both are text of the repository, see CommitText.
	Subject string `json:"subject,omitempty"`
	Author  string `json:"author,omitempty"`
	// KnownHosts is set when ssh met a new host.
	KnownHosts string       `json:"known_hosts,omitempty"`
	Error      *proto.Error `json:"error,omitempty"`
}

// Fetch gets one commit without its history and writes its files to w as a tar stream. git works in a bare repository:
// nothing is checked out, so no hook, filter or other code from the repository can run.
func Fetch(ctx context.Context, in FetchIn, w io.Writer, report func(FetchReport)) error {
	stage, err := os.MkdirTemp("/var/tmp", "fetch-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	credentials := os.Getenv("CREDENTIALS_DIRECTORY")
	hosts, err := os.ReadFile(credentials + "/" + HostsCredential) //nolint:gosec // systemd sets the folder
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.WriteFile(stage+"/known_hosts", hosts, 0o600); err != nil { //nolint:gosec // our own new folder
		return err
	}
	git := func(out io.Writer, args ...string) (string, error) {
		c := exec.Cmd{Bin: exec.Git, Args: append(slices.Clone(gitOptions), args...), Dir: stage, Stdout: out, Env: []string{
			"HOME=" + stage, "GIT_DIR=" + stage + "/git", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null",
			"GIT_TERMINAL_PROMPT=0", "GIT_ALLOW_PROTOCOL=https:ssh", "GIT_SSH_COMMAND=ssh -F " + GitSSHConfigFile,
			"CREDENTIALS_DIRECTORY=" + credentials,
		}}
		return exec.Run(ctx, c)
	}
	if _, err := git(nil, "init", "--quiet", "--bare", "--template="); err != nil {
		return err
	}
	err = fetchRef(git, stage+"/git", in.Repository, in.Ref)
	if now, readErr := os.ReadFile(stage + "/known_hosts"); readErr == nil && len(now) > len(hosts) {
		report(FetchReport{KnownHosts: string(now)})
	}
	if err != nil {
		return err
	}
	out, err := git(nil, "rev-parse", "--verify", "FETCH_HEAD^{commit}")
	if err != nil {
		return err
	}
	commit := strings.TrimSpace(out)
	if !commitHash.MatchString(commit) {
		return errors.New("git returned no commit id")
	}
	found := FetchReport{Commit: commit}
	found.Author, found.Subject = commitAbout(git, commit)
	report(found)
	return copyArchive(w, func(out io.Writer) error {
		// --worktree-attributes: a bare repository has none, so export-ignore and the like do not change the files.
		_, err := git(out, "archive", "--worktree-attributes", "--format=tar", commit)
		return err
	})
}

// commitAbout returns the author's name and the first line of the message. Without them a deploy works all the same.
func commitAbout(git gitCommand, commit string) (author, subject string) {
	out := &head{max: 64 << 10} // a message can be as large as the repository wants
	if _, err := git(out, "log", "-1", "--no-show-signature", "--format=%an%x00%B", commit, "--"); err != nil {
		return "", ""
	}
	author, message, _ := strings.Cut(string(out.data), "\x00")
	subject, _, _ = strings.Cut(strings.TrimLeft(message, "\r\n"), "\n")
	return CommitText(author), CommitText(subject)
}

// head keeps the start of what is written to it.
type head struct {
	data []byte
	max  int
}

func (h *head) Write(p []byte) (int, error) {
	h.data = append(h.data, p[:min(len(p), h.max-len(h.data))]...)
	return len(p), nil
}

const maxCommitText = 200 // characters

// CommitText makes text of a repository fit to be shown: one line of at most 200 characters without control characters.
func CommitText(s string) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		switch {
		case r == '\t':
			return ' '
		case unicode.IsControl(r), unicode.In(r, unicode.Bidi_Control, unicode.Zl, unicode.Zp):
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, "")))
	if r := []rune(s); len(r) > maxCommitText {
		return string(r[:maxCommitText])
	}
	return s
}

type gitCommand func(out io.Writer, args ...string) (string, error)

const noSuchRef = 2 // exit code of ls-remote

var errNoSuchRef = errors.New("the repository has no such branch or tag")

// fetchRef takes the branch when a tag has the same name, unlike git itself: whoever may not push to the branch of a live site can often
// push a tag. It leaves the commit in FETCH_HEAD of gitDir.
func fetchRef(git gitCommand, gitDir, repository, ref string) error {
	fetch := func(full string) error {
		if _, err := git(nil, "fetch", "--quiet", "--depth=1", "--no-tags", "--end-of-options", repository, full); err != nil {
			return err
		}
		return checkFetched(gitDir, full)
	}
	switch {
	case strings.HasPrefix(ref, "refs/"), ref == "HEAD", commitHash.MatchString(strings.ToLower(ref)):
		return fetch(ref)
	case strings.HasPrefix(ref, "heads/"), strings.HasPrefix(ref, "tags/"): // what git understands by them
		return fetch("refs/" + ref)
	}
	err := fetch("refs/heads/" + ref)
	if err == nil {
		return nil
	}
	if !errors.Is(err, errNoSuchRef) {
		// The tag counts only if the server says that there is no such branch, not after a broken connection.
		_, lookErr := git(nil, "ls-remote", "--quiet", "--heads", "--exit-code", "--end-of-options", repository, "refs/heads/"+ref)
		if answer, ok := errors.AsType[*exec.Error](lookErr); !ok || answer.Code != noSuchRef {
			return err
		}
	}
	if err := fetch("refs/tags/" + ref); err != nil {
		return fmt.Errorf("there is no branch %s, and no tag either: %w", ref, err)
	}
	return nil
}

// checkFetched refuses the tag named "refs/heads/main" that git takes for a branch that is missing.
func checkFetched(gitDir, full string) error {
	kind, name := "branch", strings.TrimPrefix(full, "refs/heads/")
	if name == full {
		kind, name = "tag", strings.TrimPrefix(full, "refs/tags/")
	}
	if name == full {
		return nil
	}
	note, err := os.ReadFile(gitDir + "/FETCH_HEAD") //nolint:gosec // our own folder
	if err != nil {
		return err
	}
	if !strings.Contains(string(note), "\t"+kind+" '"+name+"' of ") {
		return errNoSuchRef
	}
	return nil
}

var gitOptions = []string{
	"-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false", "-c", "gc.auto=0", "-c", "maintenance.auto=false",
	// Low memory: one thread, and large files are passed through instead of loaded.
	"-c", "pack.threads=1", "-c", "core.bigFileThreshold=8m", "-c", "fetch.unpackLimit=1", "-c", "tar.umask=0022",
}

func copyArchive(w io.Writer, archive func(io.Writer) error) error {
	r, pw := io.Pipe()
	done := make(chan error, 1)
	go func() {
		err := archive(pw)
		pw.CloseWithError(err)
		done <- err
	}()
	err := filterTree(tar.NewReader(r), tar.NewWriter(w), repoLimits)
	if err == nil { // git pads the end of the archive, which the tar reader leaves unread
		_, err = io.Copy(io.Discard, io.LimitReader(r, 1<<20))
	}
	r.CloseWithError(errors.New("stopped")) // ends git when the filter gave up
	if archiveErr := <-done; err == nil {
		err = archiveErr
	}
	return err
}

// filterTree copies files, folders and links and stops at the limits.
func filterTree(r *tar.Reader, w *tar.Writer, limits treeLimits) error {
	for {
		h, err := r.Next()
		if errors.Is(err, io.EOF) {
			return w.Close()
		}
		if err != nil {
			return err
		}
		if h.Typeflag == tar.TypeXGlobalHeader { // git's note of the commit id
			continue
		}
		name := strings.TrimSuffix(h.Name, "/")
		if !filepath.IsLocal(name) || path.Clean(name) != name || hasGitFolder(name) {
			return proto.Errorf("invalid", "the repository has a refused path: %q", h.Name)
		}
		limits.files--
		limits.bytes -= h.Size
		if limits.files < 0 || limits.bytes < 0 {
			return proto.Errorf("invalid", "the repository is larger than %d files or %d GB", repoLimits.files, repoLimits.bytes>>30)
		}
		out := &tar.Header{
			Typeflag: h.Typeflag, Name: name, Linkname: h.Linkname, Size: h.Size, Mode: h.Mode, ModTime: h.ModTime, Format: tar.FormatGNU,
		}
		if err := w.WriteHeader(out); err != nil {
			return err
		}
		if _, err := io.Copy(w, r); err != nil {
			return err
		}
	}
}

func hasGitFolder(name string) bool {
	return slices.ContainsFunc(strings.Split(name, "/"), func(part string) bool { return strings.EqualFold(part, ".git") })
}

// RepositoryHost returns the host of an address that validate.GitURL accepted. overSSH: it needs the deploy key.
func RepositoryHost(repository string) (host string, overSSH bool) {
	if rest, ok := strings.CutPrefix(repository, "git@"); ok {
		host, _, _ = strings.Cut(rest, ":")
		return host, true
	}
	u, err := url.Parse(repository)
	if err != nil {
		return "", false
	}
	return u.Hostname(), false
}

// CheckPublic gives a clear error for what FetchSandbox blocks anyway.
func CheckPublic(host string, addresses []netip.Addr) error {
	for _, a := range addresses {
		a = a.Unmap()
		if slices.ContainsFunc(validate.ClosedNetworks, func(n netip.Prefix) bool { return n.Contains(a) }) {
			return proto.Errorf("invalid", "%s has a private address (%s); Git servers in private networks are not supported yet", host, a)
		}
	}
	return nil
}

// FirstContact keeps the plain key lines of one host from a known_hosts file that ssh extended.
func FirstContact(text, host string) (string, error) {
	var out strings.Builder
	rest := []byte(text)
	for range maxHostLines {
		marker, names, key, _, next, err := ssh.ParseKnownHosts(rest)
		if errors.Is(err, io.EOF) {
			return out.String(), nil
		}
		if err != nil {
			return "", fmt.Errorf("known hosts: %w", err)
		}
		if rest = next; marker == "" && slices.Equal(names, []string{host}) {
			out.WriteString(host + " " + string(ssh.MarshalAuthorizedKey(key)))
		}
	}
	return "", errors.New("known hosts: too many lines")
}
