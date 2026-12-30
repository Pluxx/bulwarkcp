package jobs

import "testing"

func TestFoldersOverlap(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{{"shop", "shop", true}, {".", "shop", true}, {"shop", "shop/theme", true}, {"a/b/c", "a", true}, {"shop", "shop-fix", false}, {"a/b", "a/c", false}} {
		if FoldersOverlap(c.a, c.b) != c.want || FoldersOverlap(c.b, c.a) != c.want {
			t.Errorf("%s and %s", c.a, c.b)
		}
	}
}
