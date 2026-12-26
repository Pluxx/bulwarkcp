package jobs

import (
	"errors"
	"strings"
	"testing"
)

// A plugin of a site names itself and its errors, and alerts are mailed in the name of the panel.
func TestAlertsDontCarryLinksOfSites(t *testing.T) {
	got := outsideReason(errors.New("sign in at https://evil.example/x\x1b[31m or evil.example,\nplease" + strings.Repeat(" a", 500)))
	if strings.Contains(got, "evil") || strings.ContainsAny(got, "\x1b\n") || len([]rune(got)) > 300 || !strings.HasPrefix(got, "sign in at [address removed]") {
		t.Errorf("%q", got)
	}
}
