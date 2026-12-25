package languages

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestPacks(t *testing.T) {
	files, err := filepath.Glob("../../web/src/lib/i18n/locales/*.json")
	if err != nil {
		t.Fatal(err)
	}
	var codes []string
	for _, file := range files {
		codes = append(codes, strings.TrimSuffix(filepath.Base(file), ".json"))
	}
	if !slices.Equal(codes, Packs) {
		t.Errorf("packs %v, files %v", Packs, codes)
	}
	if got := clean([]string{"fr", "xx", "de", "fr", ""}); !slices.Equal(got, []string{"de", "fr"}) {
		t.Errorf("clean: %v", got)
	}
}
