package api

import (
	"strings"
	"testing"
)

// A draft that the form would refuse for its length is no draft.
func TestDraftsFitTheirForms(t *testing.T) {
	redirect := func(from string) string { return `[{"from":"` + from + `","to":"/new","code":301}]` }
	compose := "services:\n  web:\n    image: nginx:1.29\n"
	for name, c := range map[string]struct {
		err error
		ok  bool
	}{
		"redirect":     {checkRedirectsDraft(redirect("/" + strings.Repeat("a", maxRedirectFrom-1))), true},
		"long path":    {checkRedirectsDraft(redirect("/" + strings.Repeat("a", maxRedirectFrom))), false},
		"compose":      {checkComposeDraft(compose), true},
		"long compose": {checkComposeDraft(compose + "#" + strings.Repeat("a", maxCompose)), false},
	} {
		if (c.err == nil) != c.ok {
			t.Errorf("%s: %v", name, c.err)
		}
	}
}
