package server

import (
	"slices"
	"testing"

	"bulwarkcp/internal/agent/ops"
)

func TestYabsFlags(t *testing.T) {
	if _, err := yabsFlags(ops.SystemBenchmarkIn{}); err == nil {
		t.Error("a benchmark without a test was accepted")
	}
	got, err := yabsFlags(ops.SystemBenchmarkIn{Disk: true})
	if want := []string{"-j", "-n", "-i", "-g"}; err != nil || !slices.Equal(got, want) {
		t.Errorf("got %v, %v, want %v", got, err, want)
	}
}

func TestYabsLine(t *testing.T) {
	for in, want := range map[string]string{
		"Generating fio test file...\r\x1b[0KRunning 4k...\r\x1b[0Kfio Disk Speed Tests:\n": "fio Disk Speed Tests:",
		"Clouvider       | London, UK (10G)  | 9.1 Gbits/sec  \r\n":                         "Clouvider       | London, UK (10G)  | 9.1 Gbits/sec",
		"\r\x1b[0K\n":               "",
		`{"version":"v2026-12-24"}`: "",
	} {
		if got := yabsLine(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}
