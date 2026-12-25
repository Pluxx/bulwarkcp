package server

import (
	"slices"
	"strings"
	"testing"
)

func TestModulesToBlock(t *testing.T) {
	block, unload := modulesToBlock("tls 155648 2 mlx5_core,bonding, Live 0x0\nrxrpc 90112 0 - Live 0x0\nesp4 28672 1 - Live 0x0\next4 1 0 - Live 0x0\n")
	if slices.Contains(block, "tls") || slices.Contains(block, "esp4") || !slices.Contains(block, "rxrpc") || !slices.Contains(block, "algif_aead") {
		t.Errorf("block %v", block)
	}
	if !slices.Equal(unload, []string{"rxrpc"}) {
		t.Errorf("unload %v", unload)
	}
	if text := modprobeConfig(block); !strings.HasPrefix(text, modprobeHeader) || !strings.Contains(text, "\ninstall rxrpc /bin/false\n") {
		t.Error(text)
	}
}
