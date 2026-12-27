package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bulwarkcp/internal/agent/ops"
)

func TestBorrowedDeployKey(t *testing.T) {
	dir := t.TempDir()
	const host = "git.example.com"
	put := func(name string, text ...string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(dir+name), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dir+name, []byte(strings.Join(text, "\n")), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	put("/deploy/shopfix") // a key of its own never stands in for the missing one
	if _, _, err := borrowedKey(dir, "shopfix", "shop", host); ops.ErrorCode(err) != "not_found" || !strings.Contains(err.Error(), "no deploy key") {
		t.Fatalf("parent without key: %v", err)
	}
	if _, err := os.Lstat(dir + "/deploy/shop"); err == nil {
		t.Fatal("a key was created for the parent")
	}
	put("/deploy/shop")
	key, hosts, err := borrowedKey(dir, "shopfix", "shop", host)
	if err != nil || key != dir+"/deploy/shop" || hosts != dir+"/hosts/shopfix" {
		t.Fatalf("parent without hosts: %q %q %v", key, hosts, err)
	}
	put("/hosts/shop", "other.example.com ssh-ed25519 A", "x.git.example.com ssh-ed25519 A")
	put("/hosts/shopfix", host+" ssh-ed25519 B")
	if _, hosts, err = borrowedKey(dir, "shopfix", "shop", host); err != nil || hosts != dir+"/hosts/shopfix" {
		t.Fatalf("what the preview remembered is lost: %q %v", hosts, err)
	}
	put("/hosts/shop", "other.example.com ssh-ed25519 A", host+" ssh-ed25519 A")
	if _, hosts, err = borrowedKey(dir, "shopfix", "shop", host); err != nil || hosts != dir+"/hosts/shop" {
		t.Fatalf("hosts of the parent: %q %v", hosts, err)
	}
}

func TestDeployKeyOfAMissingSite(t *testing.T) {
	if _, _, err := deployIdentity("shopfix", "nosuchsite", "example.com"); ops.ErrorCode(err) != "not_found" {
		t.Fatalf("%v", err)
	}
	if props, err := fetchProperties("shopfix", "nosuchsite", "git@example.com:a/b"); ops.ErrorCode(err) != "not_found" || props != nil {
		t.Fatalf("%v %v", props, err)
	}
}
