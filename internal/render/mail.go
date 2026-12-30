package render

import (
	"encoding/json"
	"slices"

	"bulwarkcp/internal/sitemail"
)

const (
	MailDir      = ConfigDir + "mail"
	MailSitesDir = MailDir + "/sites"
	// MailRelayPath holds the password of the mail provider. Without this file no site can send.
	MailRelayPath = MailDir + "/relay.json"

	mailState = "bulwarkcp-mail"
	// MailStateParent is what systemd keeps the counts in. MailStateLinks are its names for programs outside of the unit.
	MailStateParent = "/var/lib/private/" + mailState
	MailStateLinks  = "/var/lib/" + mailState
)

func MailSocketUnit(site string) string  { return "bulwarkcp-site-" + site + "-mail.socket" }
func MailServiceUnit(site string) string { return "bulwarkcp-site-" + site + "-mail@.service" }

// MailInstances matches the service of every message.
func MailInstances(site string) string { return "bulwarkcp-site-" + site + "-mail@*.service" }
func MailSitePath(site string) string  { return MailSitesDir + "/" + site + ".json" }
func MailState(site string) string     { return MailStateParent + "/" + site }

// SendsMail decides about the socket. The settings of PHP follow Site.Mail alone, so that they stay when the owner switches the feature.
func (s SiteInput) SendsMail() bool { return s.Mail && s.MailRelay && !s.Suspended }

func (s SiteInput) MailSocket() string   { return sitemail.SocketOf(s.Name) }
func (s SiteInput) MailProgram() string  { return sitemail.Program }
func (s SiteInput) MailCommand() string  { return sitemail.Sendmail + " -t -i" }
func (s SiteInput) MailUser() string     { return "bcpm-" + s.Name }
func (s SiteInput) MailStateDir() string { return mailState + "/" + s.Name }
func (s SiteInput) MailTime() int        { return int(sitemail.UnitLimit.Seconds()) }

func (s SiteInput) MailCredentials() []string {
	return []string{MailCredential, sitemail.SiteCredential + ":" + MailSitePath(s.Name)}
}

func (s SiteInput) MailSandbox() []string { return MailSandbox() }

const MailCredential = sitemail.RelayCredential + ":" + MailRelayPath

// MailSandbox is for the process that has the password: nothing of this server but the program, certificates and what finds names.
// Which port it may connect to is its own first decision, see sitemail.
func MailSandbox() []string {
	return []string{
		"DynamicUser=yes",
		"NoNewPrivileges=yes",
		"CapabilityBoundingSet=",
		"AmbientCapabilities=",
		"TemporaryFileSystem=/boot:ro /etc:ro /media:ro /mnt:ro /opt:ro /run:ro /srv:ro /usr:ro /var:ro",
		"BindReadOnlyPaths=" + sitemail.Program + " -/etc/ssl/certs -/usr/share/ca-certificates -/usr/local/share/ca-certificates -/etc/resolv.conf -/etc/hosts -/etc/nsswitch.conf",
		"InaccessiblePaths=/sys -/etc/bulwarkcp -/var/lib/bulwarkcp -/var/log -/srv -/run/bulwarkcp -/run/bulwarkcp-api -/run/bulwarkcp-site -/run/dbus -/run/systemd/units -/run/systemd/transient -/run/systemd/io.systemd.Manager -/run/systemd/io.systemd.Login",
		"ProtectSystem=strict",
		"ProtectHome=yes",
		"PrivateTmp=yes",
		"PrivateDevices=yes",
		"PrivateIPC=yes",
		"ProtectProc=invisible",
		"ProcSubset=pid",
		"ProtectHostname=yes",
		"ProtectClock=yes",
		"ProtectKernelTunables=yes",
		"ProtectKernelModules=yes",
		"ProtectKernelLogs=yes",
		"ProtectControlGroups=yes",
		"RestrictAddressFamilies=AF_INET AF_INET6",
		"RestrictNamespaces=yes",
		"RestrictRealtime=yes",
		"RestrictSUIDSGID=yes",
		"LockPersonality=yes",
		"MemoryDenyWriteExecute=yes",
		"KeyringMode=private",
		"RemoveIPC=yes",
		"UMask=0077",
		"SystemCallArchitectures=native",
		"SystemCallFilter=@system-service landlock_create_ruleset landlock_add_rule landlock_restrict_self",
		"SystemCallFilter=~@privileged @resources @debug",
		"SystemCallErrorNumber=EPERM",
		"MemoryMax=64M",
		"MemorySwapMax=0",
		"TasksMax=32",
		"LimitNOFILE=64",
		"LimitFSIZE=1M",
		"LimitCORE=0",
		"OOMScoreAdjust=500",
		"TimeoutStopSec=5",
	}
}

// MailFiles are the units through which a site sends, and what they know about it.
func MailFiles(s SiteInput) ([]File, error) {
	if !s.SendsMail() {
		return nil, nil
	}
	names := slices.Concat(s.Domains, s.RedirectDomains)
	names = slices.DeleteFunc(names, func(name string) bool { return !slices.Contains(s.MailDomains, name) })
	about, err := json.Marshal(sitemail.Site{Name: s.Name, UID: s.UID, Domains: names})
	if err != nil {
		return nil, err
	}
	files, err := renderAll([]item{
		{true, "mail-socket.tmpl", File{Path: UnitDir + MailSocketUnit(s.Name)}},
		{true, "mail-service.tmpl", File{Path: UnitDir + MailServiceUnit(s.Name)}},
	}, s)
	return append(files, File{Path: MailSitePath(s.Name), Content: string(about) + "\n", Mode: 0o600}), err
}

// MailPaths lists the same files.
func MailPaths(site string) []string {
	return []string{UnitDir + MailSocketUnit(site), UnitDir + MailServiceUnit(site), MailSitePath(site)}
}
