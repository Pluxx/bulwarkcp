package server

import (
	"os"
	"testing"
)

func TestHasLargeLog(t *testing.T) {
	sites := t.TempDir() + "/"
	if err := os.MkdirAll(sites+"shop/logs", 0o700); err != nil {
		t.Fatal(err)
	}
	log := sites + "shop/logs/access.log"
	for size, want := range map[int64]bool{largeLog: false, largeLog + 1: true} {
		if err := os.WriteFile(log, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Truncate(log, size); err != nil {
			t.Fatal(err)
		}
		if hasLargeLog(sites) != want {
			t.Errorf("%d bytes: %v", size, !want)
		}
	}
}
