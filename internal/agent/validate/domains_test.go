package validate

import "testing"

func TestDomainsOverlap(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"a.test", "a.test", true},
		{"a.test", "b.test", false},
		{"a.test", "www.a.test", false},
		{"*.a.test", "a.test", true},
		{"*.a.test", "www.a.test", true},
		{"*.a.test", "x.y.a.test", true},
		{"*.a.test", "*.a.test", true},
		{"*.a.test", "*.b.a.test", true},
		{"*.b.a.test", "a.test", false},
		{"*.b.a.test", "c.a.test", false},
		{"*.a.test", "ba.test", false},
		{"*.a.test", "a.test.evil.test", false},
		{"*.a.test", "*.b.test", false},
	} {
		if DomainsOverlap(c.a, c.b) != c.want || DomainsOverlap(c.b, c.a) != c.want {
			t.Errorf("%s and %s: want %v both ways", c.a, c.b, c.want)
		}
	}
}
