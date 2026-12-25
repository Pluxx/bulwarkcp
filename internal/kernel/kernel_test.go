package kernel

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRestartNeeded(t *testing.T) {
	const running = "6.12.122+deb13-amd64"
	for name, c := range map[string]struct {
		link, target string
		file, want   bool
	}{
		"no kernel of its own": {},
		"the file":             {file: true, want: true},
		"Debian, same":         {link: "vmlinuz", target: "boot/vmlinuz-" + running},
		"Debian, newer":        {link: "vmlinuz", target: "boot/vmlinuz-6.12.130+deb13-amd64", want: true},
		"Ubuntu, newer":        {link: "boot/vmlinuz", target: "vmlinuz-6.8.0-156-generic", want: true},
		"unknown name":         {link: "vmlinuz", target: "boot/custom"},
	} {
		root := t.TempDir()
		for _, dir := range []string{"run", "boot"} {
			if err := os.Mkdir(filepath.Join(root, dir), 0o700); err != nil {
				t.Fatal(err)
			}
		}
		if c.link != "" {
			if err := os.Symlink(c.target, filepath.Join(root, c.link)); err != nil {
				t.Fatal(err)
			}
		}
		if c.file {
			if err := os.WriteFile(filepath.Join(root, "run/reboot-required"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if got := waiting(root, running) != ""; got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}
