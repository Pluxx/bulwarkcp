package siteops

import (
	"archive/tar"
	"bytes"
	"io"
	"net/netip"
	"os"
	"slices"
	"strings"
	"testing"

	"bulwarkcp/internal/agent/exec"
)

func TestFilterTree(t *testing.T) {
	run := func(limits treeLimits, headers ...tar.Header) (names []string, err error) {
		var in, out bytes.Buffer
		w := tar.NewWriter(&in)
		for _, h := range headers {
			if err := w.WriteHeader(&h); err != nil {
				t.Fatal(err)
			}
			_, _ = io.CopyN(w, zeros{}, h.Size)
		}
		_ = w.Close()
		if err := filterTree(tar.NewReader(&in), tar.NewWriter(&out), limits); err != nil {
			return nil, err
		}
		r := tar.NewReader(&out)
		for h, err := r.Next(); err == nil; h, err = r.Next() {
			names = append(names, h.Name)
		}
		return names, nil
	}
	limits := treeLimits{files: 3, bytes: 100}
	names, err := run(limits,
		tar.Header{Typeflag: tar.TypeXGlobalHeader, PAXRecords: map[string]string{"comment": "commit"}},
		tar.Header{Typeflag: tar.TypeDir, Name: "a/"}, tar.Header{Typeflag: tar.TypeReg, Name: "a/.gitignore", Size: 100})
	if err != nil || !slices.Equal(names, []string{"a", "a/.gitignore"}) {
		t.Errorf("%q %v", names, err)
	}
	file := func(name string, size int64) tar.Header {
		return tar.Header{Typeflag: tar.TypeReg, Name: name, Size: size}
	}
	for name, headers := range map[string][]tar.Header{
		"size":       {file("a", 60), file("b", 60)},
		"count":      {file("a", 0), file("b", 0), file("c", 0), file("d", 0)},
		"git folder": {file("a/.GIT/config", 1)},
		"parent":     {file("../a", 1)},
	} {
		if _, err := run(limits, headers...); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestCopyArchive(t *testing.T) {
	archive := func(w io.Writer) error {
		if err := tar.NewWriter(w).Close(); err != nil {
			return err
		}
		_, err := w.Write(make([]byte, 10240)) // padding
		return err
	}
	if err := copyArchive(io.Discard, archive); err != nil {
		t.Error(err)
	}
	if err := copyArchive(io.Discard, func(w io.Writer) error { _ = archive(w); return io.ErrClosedPipe }); err == nil {
		t.Error("a failure of git got lost")
	}
}

func TestCheckPublic(t *testing.T) {
	for _, private := range []string{"127.0.0.1", "10.1.2.3", "169.254.169.254", "::1", "::ffff:192.168.1.1", "fd00:ec2::254", "fe80::1"} {
		wantCode(t, CheckPublic("git.example.com", []netip.Addr{netip.MustParseAddr("140.82.121.4"), netip.MustParseAddr(private)}), "invalid")
	}
	if err := CheckPublic("github.com", []netip.Addr{netip.MustParseAddr("140.82.121.4"), netip.MustParseAddr("2606:50c0::1")}); err != nil {
		t.Error(err)
	}
}

func TestRepositoryHost(t *testing.T) {
	for in, want := range map[string]string{"git@a.example:x/y": "a.example", "https://b.example:8443/x": "b.example"} {
		if host, overSSH := RepositoryHost(in); host != want || overSSH != strings.HasPrefix(in, "git@") {
			t.Errorf("%s: %s %v", in, host, overSSH)
		}
	}
}

func TestResolvers(t *testing.T) {
	got := Resolvers("# x\nnameserver 127.0.0.53\nnameserver fe80::1%eth0\nnameserver evil\noptions edns0\nnameserver")
	if !slices.Equal(got, []string{"127.0.0.53", "fe80::1"}) {
		t.Errorf("%q", got)
	}
}

func TestFirstContact(t *testing.T) {
	const key = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl"
	got, err := FirstContact("other.example "+key+"\n@cert-authority git.example "+key+"\n* "+key+"\ngit.example,x "+key+"\ngit.example "+key+"\n", "git.example")
	if err != nil || got != "git.example "+key+"\n" {
		t.Errorf("%q %v", got, err)
	}
	if _, err := FirstContact(strings.Repeat("git.example "+key+"\n", maxHostLines+1), "git.example"); err == nil {
		t.Error("accepted too many lines")
	}
}

func TestPrintable(t *testing.T) {
	if got := printable("a\u202egnp.php\n\u2066x\u0085\xff"); got != "agnp.php?x??" {
		t.Errorf("%q", got)
	}
}

func TestFetchPrefersTheBranch(t *testing.T) {
	const repository = "/repository"
	run := func(dir string, env ...string) gitCommand {
		return func(out io.Writer, args ...string) (string, error) {
			return exec.Run(t.Context(), exec.Cmd{Bin: exec.Git, Args: args, Dir: dir, Stdout: out, Env: append([]string{"HOME=" + dir, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null"}, env...)})
		}
	}
	from, to := t.TempDir(), t.TempDir()
	source, target := run(from), run(to)
	must := func(git gitCommand, args ...string) string {
		t.Helper()
		out, err := git(nil, args...)
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(out)
	}
	must(source, "init", "--quiet", "-b", "main")
	commit := func(name string) string {
		must(source, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "--quiet", "--allow-empty", "-m", name)
		return must(source, "rev-parse", "HEAD")
	}
	branch := commit("branch")
	must(source, "checkout", "--quiet", "--detach")
	evil := commit("evil")
	for _, tag := range []string{"main", "v1", "refs/heads/v1", "refs/heads/gone"} {
		must(source, "tag", tag)
	}
	if author, subject := commitAbout(source, branch); author != "t" || subject != "branch" {
		t.Errorf("about: %q %q", author, subject)
	}
	must(target, "init", "--quiet", "--bare")
	local := func(git gitCommand) gitCommand { // the address in the messages stays the same
		return func(out io.Writer, args ...string) (string, error) {
			args = slices.Clone(args)
			for i := range args {
				args[i] = strings.Replace(args[i], repository, from, 1)
			}
			return git(out, args...)
		}
	}
	for ref, want := range map[string]string{
		"main": branch, "refs/heads/main": branch, "heads/main": branch, "v1": evil, "tags/main": evil, "refs/tags/main": evil, evil: evil, branch: branch, "HEAD": evil,
		"missing": "", "refs/heads/v1": "", "gone": "",
	} {
		_ = os.Remove(to + "/FETCH_HEAD")
		err := fetchRef(local(target), to, repository, ref)
		if want == "" {
			if err == nil {
				t.Errorf("%s: fetched something", ref)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", ref, err)
		} else if got := must(target, "rev-parse", "FETCH_HEAD^{commit}"); got != want {
			t.Errorf("%s: %s, want %s", ref, got, want)
		}
	}
	// A connection that breaks says nothing about the branch.
	calls := 0
	err := fetchRef(func(_ io.Writer, args ...string) (string, error) {
		calls++
		if args[0] == "fetch" && strings.HasPrefix(args[len(args)-1], "refs/tags/") {
			t.Error("took the tag")
		}
		return "", &exec.Error{Name: "git", Code: 128, Output: "connection reset"}
	}, to, repository, "main")
	if err == nil || calls != 2 {
		t.Errorf("%d calls, %v", calls, err)
	}
}

func TestCommitText(t *testing.T) {
	if got := CommitText(" a\tb\x1b[31m\r\u202ec\xff "); got != "a b[31mc" {
		t.Errorf("%q", got)
	}
	if got := CommitText(strings.Repeat("ü", 300)); got != strings.Repeat("ü", 200) {
		t.Errorf("%d", len(got))
	}
}

func TestCommitAbout(t *testing.T) {
	git := func(out io.Writer, args ...string) (string, error) {
		if args[0] != "log" || args[len(args)-1] != "--" {
			t.Fatal(args)
		}
		_, err := io.WriteString(out, "Ada Lovelace\x00\n\nFirst line\x07\nand a body that "+strings.Repeat("goes on ", 20_000))
		return "", err
	}
	if author, subject := commitAbout(git, "abc"); author != "Ada Lovelace" || subject != "First line" {
		t.Errorf("%q %q", author, subject)
	}
}
