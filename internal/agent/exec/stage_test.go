package exec

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestStageFailureKeepsItsKind(t *testing.T) {
	sent := (&stageError{"fork/exec", "/opt/a b", syscall.ENOENT}).report()
	err := parseFailure(sent)
	if !errors.Is(err, fs.ErrNotExist) || err.Error() != "fork/exec /opt/a b: no such file or directory" {
		t.Errorf("%q became %v", sent, err)
	}
	if err := parseFailure((&stageError{"chdir", "/x", syscall.EACCES}).report()); !errors.Is(err, fs.ErrPermission) {
		t.Error(err)
	}
	for _, text := range []string{"0 x y", "-1", "x", " "} {
		if parseFailure(text) == nil {
			t.Errorf("%q is no failure", text)
		}
	}
}

func TestStageRefusesNonsense(t *testing.T) {
	for _, args := range [][]string{nil, {"1", "2", "3", "/"}, {"1", "0", "5", "/", "/bin/true"}, {"1", "5", "0", "/", "/bin/true"}, {"1", "-1", "5", "/", "/bin/true"}, {"x", "5", "5", "/", "/bin/true"}, {"1", "4294967295", "5", "/", "/bin/true"}, {"1", "5", "4294967296", "/", "/bin/true"}} {
		if err := becomeUser(args); err == nil || !errors.Is(err.err, syscall.EINVAL) {
			t.Errorf("%q: %v", args, err)
		}
	}
}

func asNobody(t *testing.T, c Cmd) (string, error) {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("needs root; test/vm/hostile_site.sh has the same for a real site")
	}
	c.User = "nobody"
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	return run(ctx, c, nil)
}

func TestAsAnotherUser(t *testing.T) {
	out, err := asNobody(t, Cmd{Bin: Bin{"/bin/sh"}, Dir: "/tmp", Env: []string{"A=b c"}, Stdin: strings.NewReader("from stdin\n"), Args: []string{"-c", `
		cat; echo "$A|$HOME|$USER|$(pwd)|$(id -u):$(id -g):$(id -G)"; ls /proc/self/fd | wc -l; grep -E '^(Cap|Sig(Blk|Ign))' /proc/self/status | tr -d '\t\n'; echo to stderr >&2; exit 7`}})
	var failed *Error
	if !errors.As(err, &failed) || failed.Code != 7 || failed.Name != "sh" {
		t.Fatalf("%v: %s", err, out)
	}
	t.Log(out)
	mark := "0000000800000000"
	for _, want := range []string{
		"from stdin\n", "b c|/nonexistent|nobody|/tmp|65534:65534:65534\n", "\n4\n", // three and the folder itself
		"SigBlk:0000000000000000", "SigIgn:0000000000000000", "CapInh:" + mark, "CapPrm:" + mark, "CapEff:" + mark, "CapAmb:" + mark, "to stderr",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in %s", want, out)
		}
	}
}

func TestAsAnotherUserFailures(t *testing.T) {
	closed := t.TempDir() // of root, mode 0700
	link := filepath.Join(os.TempDir(), "to-a-closed-folder")
	_ = os.Remove(link)
	if err := os.Symlink(closed, link); err != nil {
		t.Fatal(err)
	}
	defer os.Remove(link)
	for name, c := range map[string]struct {
		cmd  Cmd
		want error
	}{
		"no such program":    {Cmd{Bin: Bin{"/usr/bin/not-there"}}, fs.ErrNotExist},
		"no program":         {Cmd{Bin: Bin{"/etc/passwd"}}, fs.ErrPermission},
		"no such folder":     {Cmd{Bin: Bin{"/bin/true"}, Dir: "/not-there"}, fs.ErrNotExist},
		"a folder of root":   {Cmd{Bin: Bin{"/bin/true"}, Dir: closed}, fs.ErrPermission},
		"a link to this one": {Cmd{Bin: Bin{"/bin/true"}, Dir: link}, fs.ErrPermission},
	} {
		if out, err := asNobody(t, c.cmd); !errors.Is(err, c.want) {
			t.Errorf("%s: %v %s", name, err, out)
		}
	}
}
