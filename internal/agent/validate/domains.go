package validate

import "strings"

// DomainsOverlap reports whether two names may not belong to different sites. A wildcard also counts for the name it hangs
// on, although nginx doesn't match that one: whoever holds "*.example.com" speaks for all of example.com.
func DomainsOverlap(a, b string) bool { return a == b || covers(a, b) || covers(b, a) }

func covers(wildcard, name string) bool {
	base, ok := strings.CutPrefix(wildcard, "*.")
	name = strings.TrimPrefix(name, "*.")
	return ok && (name == base || strings.HasSuffix(name, "."+base))
}
