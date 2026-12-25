package dbmemory

import (
	"slices"
	"testing"
)

func TestOptions(t *testing.T) {
	for server, want := range map[int][]Option{
		0:       {{Small, 128}},
		900:     {{Small, 128}},
		1900:    {{Small, 128}, {"large", 384}},
		2900:    {{Small, 128}, {"medium", 256}, {"large", 640}},
		16000:   {{Small, 128}, {"medium", 1920}, {"large", 3968}},
		1 << 20: {{Small, 128}, {"medium", 4096}, {"large", 16384}},
	} {
		if got := Options(server); !slices.Equal(got, want) {
			t.Errorf("%d MB: got %v, want %v", server, got, want)
		}
	}
	if _, ok := Find(900, "large"); ok {
		t.Error("a small server got a large profile")
	}
	if mb, err := ServerMB(); err != nil || mb < 64 {
		t.Errorf("this server has %d MB: %v", mb, err)
	}
}
