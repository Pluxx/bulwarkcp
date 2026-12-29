package siteops

import (
	"bytes"
	"fmt"
	"os"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/crypto/ssh"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
)

func TestProjectKeys(t *testing.T) {
	home := t.TempDir()
	root, err := os.OpenRoot(home)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	list := func() []ops.ProjectKey {
		t.Helper()
		out, err := ListKeys(t.Context(), root, ops.CodingKeyListIn{})
		if err != nil {
			t.Fatal(err)
		}
		return out.Keys
	}
	if len(list()) != 0 {
		t.Error("keys without a folder")
	}
	in := ops.CodingKeyCreateIn{Workspace: "demo", Name: "shop"}
	made, err := CreateKey(t.Context(), root, in)
	if err != nil {
		t.Fatal(err)
	}
	private, err := os.ReadFile(home + "/.ssh/project_shop")
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.ParsePrivateKey(private)
	if err != nil || !strings.HasPrefix(made.Public, strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey())))) {
		t.Errorf("the halves don't belong together: %v", err)
	}
	if st, err := os.Stat(home + "/.ssh/project_shop"); err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("%v %v", st, err)
	}
	if _, err := CreateKey(t.Context(), root, in); err == nil || err.(*proto.Error).Code != "conflict" { //nolint:errorlint,forcetypeassert // a test
		t.Errorf("replaced a key: %v", err)
	}
	if err := syscall.Mkfifo(home+"/.ssh/project_trap.pub", 0o600); err != nil {
		t.Fatal(err)
	}
	for i := range maxKeys + 5 {
		if err := os.WriteFile(fmt.Sprintf("%s/.ssh/project_a%d.pub", home, i), bytes.Repeat([]byte{1}, maxKeyBytes), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("/etc/passwd", home+"/.ssh/project_link.pub"); err != nil {
		t.Fatal(err)
	}
	if keys := list(); len(keys) != 1 || keys[0].Name != "shop" {
		t.Errorf("%+v", keys)
	}
	if _, err := DeleteKey(t.Context(), root, ops.CodingKeyDeleteIn{Workspace: "demo", Name: "shop"}); err != nil || len(list()) != 0 {
		t.Errorf("%v", err)
	}
}

func TestPlacesOfFiles(t *testing.T) {
	for place, want := range map[string][2]string{"shop": {"/srv/sites/shop/app", "/srv/sites/shop/" + TrashName}, "@my-shop": {"/srv/agents/my-shop/work", "/srv/agents/my-shop/" + TrashName}} {
		if AppDir(place) != want[0] || TrashDir(place) != want[1] {
			t.Errorf("%s: %s %s", place, AppDir(place), TrashDir(place))
		}
	}
}
