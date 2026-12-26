package jobs

import (
	"cmp"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/url"
	"path"
	"slices"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/netguard"
	"bulwarkcp/internal/store/db"
)

// Kinds of checks, and what their address is.
const (
	UptimeHTTP        = "http"        // a web address
	UptimeTCP         = "tcp"         // host:port
	UptimeCertificate = "certificate" // host:port
	UptimeFile        = "file"        // a path in the app folder of the site
)

// UptimeOptions belong to one kind each. 0 is off.
type UptimeOptions struct {
	WarnDays      int   `json:"warn_days,omitempty"`
	MaxAgeMinutes int   `json:"max_age_minutes,omitempty"`
	MaxBytes      int64 `json:"max_bytes,omitempty"`
	MinBytes      int64 `json:"min_bytes,omitempty"`
	OwnPorts      bool  `json:"own_ports,omitempty"` // an administrator saved the check, see netguard.Dialer
}

// The errors below are sentences for the user, as those of fetch.

// endsSoon is a problem that nobody notices yet.
type endsSoon struct{ error }

func uptimeAlert(c db.UptimeCheck, failure error) Alert {
	a := Alert{Key: UptimeKey(c.ID), Severity: "critical", Title: c.Url + " doesn't answer", Detail: failure.Error() + " Checked: " + c.Url, SiteID: c.SiteID}
	switch c.Kind {
	case UptimeCertificate:
		a.Title = "The certificate of " + c.Url + " has a problem"
		if errors.As(failure, new(endsSoon)) {
			a.Severity, a.Title = "warning", "The certificate of "+c.Url+" ends soon"
		}
	case UptimeFile:
		a.Severity, a.Title = "warning", "The file "+path.Base(c.Url)+" isn't as expected"
	case UptimeHTTP:
		u, err := url.Parse(c.Url)
		if err != nil {
			u = &url.URL{Host: "A site"}
		}
		a.Title, a.Detail = u.Host+" is down", failure.Error()+" Checked: "+u.Scheme+"://"+u.Host+u.EscapedPath()
	}
	return a
}

func explainDial(err error) error {
	if errors.Is(err, netguard.ErrBlocked) {
		return errors.New("The address is private, or it is a port of this server that only an administrator may check.") //nolint:staticcheck,revive // shown to the user
	}
	return errors.New(netguard.Explain(err))
}

func checkPort(ctx context.Context, dialer netguard.Dialer, address string) error {
	conn, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		return explainDial(err)
	}
	_ = conn.Close()
	return nil
}

func checkCertificate(ctx context.Context, dialer netguard.Dialer, address string, warnDays int) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return errors.New("The address isn't valid.") //nolint:staticcheck // shown to the user
	}
	raw, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		return explainDial(err)
	}
	defer raw.Close()
	return certificateProblem(ctx, raw, &tls.Config{ServerName: host}, warnDays) //nolint:gosec // the default is TLS 1.2
}

func certificateProblem(ctx context.Context, raw net.Conn, config *tls.Config, warnDays int) error {
	conn := tls.Client(raw, config)
	if err := conn.HandshakeContext(ctx); err != nil {
		return explainTLS(err, config.ServerName)
	}
	ends := conn.ConnectionState().PeerCertificates[0].NotAfter
	left := time.Until(ends)
	if left >= time.Duration(warnDays)*24*time.Hour {
		return nil
	}
	return endsSoon{fmt.Errorf("The certificate ends on %s, in %d days. Renew it.", day(ends.Unix()), int(left.Hours()/24))} //nolint:staticcheck,revive // shown to the user
}

func explainTLS(err error, host string) error {
	var name x509.HostnameError
	var authority x509.UnknownAuthorityError
	var invalid x509.CertificateInvalidError
	var noTLS tls.RecordHeaderError
	text := netguard.Explain(err)
	switch {
	case errors.As(err, &invalid) && invalid.Reason == x509.Expired && invalid.Cert != nil && time.Now().After(invalid.Cert.NotAfter):
		text = "The certificate ended on " + day(invalid.Cert.NotAfter.Unix()) + "."
	case errors.As(err, &invalid) && invalid.Reason == x509.Expired:
		text = "The certificate isn't valid yet. Check the clock of the server."
	case errors.As(err, &name):
		text = "The certificate belongs to another name than " + host + "."
	case errors.As(err, &authority):
		text = "The certificate isn't trusted. It is self-signed, from an unknown authority, or the server doesn't send the certificate in between."
	case errors.As(err, &noTLS):
		text = "The server answers, but without TLS on this port."
	}
	return errors.New(text)
}

// checkFile sees the file as the site's user does. What the site answers is only compared, never trusted.
func checkFile(ctx context.Context, d *Deps, c db.UptimeCheck, want UptimeOptions) error {
	if c.SiteID == nil {
		return errors.New("This check has no site.") //nolint:staticcheck // shown to the user
	}
	site, err := d.Store.GetSite(ctx, *c.SiteID)
	if err != nil {
		return fmt.Errorf("The site of this check can't be found.") //nolint:staticcheck,revive // shown to the user
	}
	file, err := d.Agent.FileRead(ctx, ops.FileReadIn{Site: site.Name, Path: c.Url, Length: 1})
	if err != nil {
		return explainFile(err)
	}
	switch {
	case want.MaxBytes > 0 && file.Size > want.MaxBytes:
		return fmt.Errorf("The file has %s. The most expected is %s.", bytesText(file.Size), bytesText(want.MaxBytes)) //nolint:staticcheck,revive // shown to the user
	case file.Size < want.MinBytes:
		return fmt.Errorf("The file has only %s. The least expected is %s.", bytesText(file.Size), bytesText(want.MinBytes)) //nolint:staticcheck,revive // shown to the user
	case want.MaxAgeMinutes == 0:
		return nil
	}
	return checkAge(ctx, d, site.Name, cmp.Or(file.Path, c.Url), want.MaxAgeMinutes)
}

func explainFile(err error) error {
	switch ops.ErrorCode(err) {
	case "not_found":
		return errors.New("The file is missing.") //nolint:staticcheck // shown to the user
	case "invalid", "conflict", "denied":
		return errors.New("The site can't read this as a file. Check its rights, and that it isn't a folder.") //nolint:staticcheck // shown to the user
	}
	return errors.New("The panel couldn't look at the file.") //nolint:staticcheck // shown to the user
}

// checkAge asks for the folder, because only a listing tells when a file was changed. file is the path behind all links.
func checkAge(ctx context.Context, d *Deps, site, file string, minutes int) error {
	list, err := d.Agent.FileList(ctx, ops.FileListIn{Site: site, Path: path.Dir(file)})
	if err != nil {
		return explainFile(err)
	}
	i := slices.IndexFunc(list.Entries, func(e ops.FileEntry) bool { return e.Name == path.Base(file) })
	switch {
	case i < 0 && list.Truncated:
		return errors.New("The folder holds too many files to see how old this one is. Move it to a folder of its own.") //nolint:staticcheck // shown to the user
	case i < 0:
		return errors.New("The file is missing.") //nolint:staticcheck // shown to the user
	}
	changed := time.Unix(list.Entries[i].Modified, 0)
	if time.Since(changed) <= time.Duration(minutes)*time.Minute {
		return nil
	}
	return fmt.Errorf("The file was last changed on %s UTC. The longest expected is %s.", changed.UTC().Format("2006-01-02 15:04"), minutesText(minutes)) //nolint:staticcheck,revive // shown to the user
}

func minutesText(n int) string {
	switch {
	case n%1440 == 0:
		return fmt.Sprintf("%d days", n/1440)
	case n%60 == 0:
		return fmt.Sprintf("%d hours", n/60)
	}
	return fmt.Sprintf("%d minutes", n)
}

func bytesText(n int64) string {
	if n < 1<<10 {
		return fmt.Sprintf("%d bytes", n)
	}
	size, unit := float64(n), 0
	for size >= 1024 && unit < 4 {
		size, unit = size/1024, unit+1
	}
	return fmt.Sprintf("%.1f %s", size, []string{"", "KB", "MB", "GB", "TB"}[unit])
}
