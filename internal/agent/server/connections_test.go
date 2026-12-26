package server

import "testing"

func TestConnectionsFollowTheMemory(t *testing.T) {
	for mb, want := range map[int]int{0: 32768, 964: 61696, 4096: 262144, 65536: 1 << 20} {
		if got := connectionsFor(mb); got != want {
			t.Errorf("%d MB: %d", mb, got)
		}
	}
}
