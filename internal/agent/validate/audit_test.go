package validate

import (
	"net/netip"
	"testing"
)

func TestNoWildcardsAndHiddenAddresses(t *testing.T) {
	for _, s := range []string{"git@*.example.com:a/b.git", "https://*.example.com/a/b.git"} {
		if GitURL(s) == nil {
			t.Error(s)
		}
	}
	for _, s := range []string{"*.example.com", "100.64.0.1", "168.63.129.16", "64:ff9b::7f00:1", "2002:7f00:1::"} {
		if DomainOrIP(s) == nil {
			t.Error(s)
		}
	}
	if DomainOrIP("panel.example.com") != nil || DomainOrIP("8.8.8.8") != nil {
		t.Error("a good one is refused")
	}
	for _, s := range []string{"64:ff9b::a9fe:a9fe", "2002:7f00:1::", "::1", "::"} {
		if !IsClosedToStorage(netip.MustParseAddr(s)) {
			t.Error(s)
		}
	}
}
