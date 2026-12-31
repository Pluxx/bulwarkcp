package logcount

import (
	"net/netip"
	"regexp"
	"strings"
)

// MaxKeys bounds how many addresses the caller of these functions keeps.
const MaxKeys = maxKeys

// PanelEntries selects what the API of the panel writes. journald records the unit itself.
var PanelEntries = []string{"_SYSTEMD_UNIT=bulwarkcp-api.service"}

// The name that was tried is not in this line, see Login. In other messages the logger quotes text of others, so none looks like it.
var panelFailed = regexp.MustCompile(`\Atime=\S+ level=INFO msg="sign-in failed" address=(\S+)\z`)

// PanelFailure returns who failed to sign in to the panel.
func PanelFailure(line []byte) (source netip.Addr, ok bool) {
	e, _ := parseEntry(line)
	m := panelFailed.FindStringSubmatch(text(e.Message))
	if m == nil {
		return source, false
	}
	return address(m[1])
}

// Probe returns who searched for holes. The message is nothing but the address, see render.ProbeTag.
func Probe(line []byte) (source netip.Addr, ok bool) {
	e, _ := parseEntry(line)
	return address(strings.TrimSpace(text(e.Message)))
}

func address(s string) (netip.Addr, bool) {
	a, err := netip.ParseAddr(s)
	return a, err == nil && a.Zone() == ""
}

// Network counts a /64 as one source, as everywhere in this package.
func Network(a netip.Addr) netip.Addr { return network(a) }
