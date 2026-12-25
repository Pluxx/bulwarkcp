package server

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func archive(files [][2]string) []byte {
	number := func(b []byte, n int) []byte { return binary.LittleEndian.AppendUint32(b, uint32(n)) } //nolint:gosec // small
	index := append(number(nil, len(files)), 0x11, 0, 0, 0, 1, 0)
	index = number(append(number(index, 4), "tool"...), 0)
	contents := ""
	for _, f := range files {
		index = append(number(index, len(f[0])), f[0]...)
		for _, n := range []int{len(f[1]), 0, len(f[1]), 0, 0, 0} {
			index = number(index, n)
		}
		contents += f[1]
	}
	return append(append(number([]byte("#!/usr/bin/env php\n<?php __HALT_COMPILER(); ?>\r\n"), len(index)), index...), contents...)
}

func TestPharFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "tool.phar")
	whole := archive([][2]string{{"a.php", "<?php"}, {"VERSION", "2.12.0\n"}, {"b.php", "x"}})
	if err := os.WriteFile(file, whole, 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := pharFile(file, "VERSION"); err != nil || string(got) != "2.12.0\n" {
		t.Errorf("%q, %v", got, err)
	}
	if _, err := pharFile(file, "missing"); err == nil {
		t.Error("found a missing file")
	}
	for n := range len(whole) - 8 { // cut off anywhere: an error, never a panic
		if err := os.WriteFile(file, whole[:n], 0o600); err != nil {
			t.Fatal(err)
		}
		if got, err := pharFile(file, "VERSION"); err == nil {
			t.Fatalf("cut at %d: %q", n, got)
		}
	}
}
