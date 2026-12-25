package server

import (
	"errors"
	"io"
	"strings"
	"testing"

	"bulwarkcp/internal/agent/ops"
)

func TestRestoreBound(t *testing.T) {
	for limit, ok := range map[int64]bool{0: false, 99: false, 100: true, 101: true} {
		b := &restoreBound{Reader: strings.NewReader(strings.Repeat("a", 100)), folder: t.TempDir(), limit: limit, next: roomStep}
		n, err := io.Copy(io.Discard, b)
		if ok != (err == nil && n == 100) || !ok && (ops.ErrorCode(b.reached) != "failed" || !errors.Is(err, b.reached)) {
			t.Errorf("limit %d: %d bytes, %v, %v", limit, n, err, b.reached)
		}
	}
}

func TestRestoreStopsBeforeTheDiskIsFull(t *testing.T) {
	b := &restoreBound{Reader: strings.NewReader(strings.Repeat("a", 100)), folder: t.TempDir(), limit: 1000, next: 50, floor: 1 << 62}
	if _, err := io.Copy(io.Discard, b); err == nil || b.reached == nil {
		t.Error("it goes on", err)
	}
}
