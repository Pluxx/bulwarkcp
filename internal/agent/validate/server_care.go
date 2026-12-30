package validate

import (
	"errors"
	"net/netip"
	"slices"
	"strings"
	"time"
)

var (
	PackageName   = pattern(`[a-z0-9][a-z0-9+.-]{1,127}(?::[a-z0-9]{2,12})?`, "not the name of a package")
	DiskName      = pattern(`(?:sd[a-z]{1,2}|nvme[0-9]{1,2}n[0-9]{1,2}|vd[a-z]{1,2}|xvd[a-z]{1,2})`, "not the name of a disk")
	JournalSource = pattern(`all|kernel|signin|panel|nginx|mariadb|postgresql|docker|crowdsec|fail2ban|ssh|php[78]\.[0-9]{1,2}-fpm`, "not a known source")
	zoneName      = pattern(`[A-Za-z][A-Za-z0-9_+-]{0,31}(?:/[A-Za-z0-9_+-]{1,31}){0,2}`, "not a time zone")
)

// TimeZone also has to exist: a wrong name in a configuration would stop PHP or systemd from reading the rest.
func TimeZone(s string) error {
	if err := zoneName(s); err != nil {
		return err
	}
	// "localtime" is a link to /etc/localtime, which would then point at itself. "right" counts leap seconds and is 27 seconds off.
	if folder, _, _ := strings.Cut(s, "/"); slices.Contains([]string{"Local", "localtime", "posixrules", "posix", "right"}, folder) {
		return errors.New("not a time zone")
	}
	if _, err := time.LoadLocation(s); err != nil {
		return errors.New("this time zone does not exist")
	}
	return nil
}

// DomainOrIP is what the panel can answer to. An address is written the way netip writes it, so that it is the same everywhere.
func DomainOrIP(s string) error {
	ip, err := netip.ParseAddr(s)
	if err != nil {
		if strings.HasPrefix(s, "*") {
			return errors.New("use one name, not a wildcard")
		}
		return Domain(s)
	}
	if slices.ContainsFunc(ClosedNetworks, func(n netip.Prefix) bool { return n.Contains(ip) }) {
		return errors.New("not a public IP address")
	}
	if ip.Zone() != "" || ip.String() != s || ip.Is4In6() || !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return errors.New("not a public IP address")
	}
	return nil
}
