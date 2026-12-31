package api

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/mail"
	"net/netip"
	"os"
	"slices"
	"strings"
	"time"

	"bulwarkcp/internal/acme"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/costs"
	"bulwarkcp/internal/distro"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/kernel"
	"bulwarkcp/internal/languages"
	"bulwarkcp/internal/phpver"
	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
)

func (s *Server) ListAudit(ctx context.Context, in apigen.ListAuditRequestObject) (apigen.ListAuditResponseObject, error) {
	rows, err := s.Store.ListAudit(ctx, db.ListAuditParams{Before: in.Params.Before, SiteID: in.Params.SiteID, Q: strings.ToLower(strings.TrimSpace(deref(in.Params.Q)))})
	countries := s.auditCountries(ctx, rows)
	return apigen.ListAudit200JSONResponse(mapAll(rows, func(a db.Audit) apigen.AuditEntry {
		detail := fromJSON[map[string]any](a.Detail)
		if detail == nil {
			detail = map[string]any{}
		}
		return apigen.AuditEntry{ID: a.ID, At: a.At, ActorType: a.ActorType, Actor: a.Actor, Action: a.Action, Target: a.Target, Detail: detail, IP: a.Ip, Country: some(countries[a.Ip]), Ok: a.Ok != 0}
	})), err
}

const maxHits = 20

// may reports whether the caller could use another operation, so that search shows nothing beyond the pages.
func (s *Server) may(ctx context.Context, operation string) bool {
	p, ok := permissions[operation]
	return ok && p.openTo(who(ctx)) && (p.Feature == "" || features.Enabled(ctx, s.Store, p.Feature))
}

// hearsOf hides features about the whole server from people who only look after sites, whether they are on or off.
func hearsOf(p *auth.Principal, feature string) bool {
	operation := map[string]string{"logcheck": "GetLogCheck", "diskhealth": "ListDiskHealth", "attackmap": "GetAttacks"}[feature]
	return operation == "" || permissions[operation].openTo(p)
}

func (s *Server) Search(ctx context.Context, in apigen.SearchRequestObject) (apigen.SearchResponseObject, error) {
	q := strings.ToLower(strings.TrimSpace(in.Params.Q))
	hits := apigen.Search200JSONResponse{}
	if q == "" {
		return hits, nil
	}
	for _, area := range []struct {
		operation string
		find      func(context.Context, string) ([]apigen.SearchHit, error)
	}{
		{"ListSites", s.findSites}, {"ListStacks", s.findStacks}, {"ListDatabases", s.findDatabases}, {"ListCertificates", s.findCertificates}, {"ListUsers", s.findUsers},
	} {
		if !s.may(ctx, area.operation) {
			continue
		}
		found, err := area.find(ctx, q)
		if err != nil {
			return nil, err
		}
		if hits = append(hits, found...); len(hits) >= maxHits {
			return hits[:maxHits], nil
		}
	}
	return hits, nil
}

func (s *Server) findSites(ctx context.Context, q string) ([]apigen.SearchHit, error) {
	rows, err := s.Store.SearchSites(ctx, q)
	rows = slices.DeleteFunc(rows, func(r db.SearchSitesRow) bool { return r.State == "trashed" || !who(ctx).CanSite(r.ID) })
	return mapAll(rows, func(r db.SearchSitesRow) apigen.SearchHit {
		return apigen.SearchHit{Type: "site", Title: r.Name, Detail: r.Domain, Href: "/sites/" + itoa(int(r.ID))}
	}), err
}

func (s *Server) findStacks(ctx context.Context, q string) ([]apigen.SearchHit, error) {
	rows, err := s.Store.SearchStacks(ctx, q)
	return mapAll(rows, func(r db.SearchStacksRow) apigen.SearchHit {
		return apigen.SearchHit{Type: "stack", Title: r.Name, Detail: r.Recipe, Href: "/docker/" + itoa(int(r.ID))}
	}), err
}

func (s *Server) findDatabases(ctx context.Context, q string) ([]apigen.SearchHit, error) {
	rows, err := s.Store.SearchDatabases(ctx, q)
	rows = slices.DeleteFunc(rows, func(r db.SearchDatabasesRow) bool {
		return !who(ctx).AllSites() && (r.SiteID == nil || !who(ctx).CanSite(*r.SiteID))
	})
	return mapAll(rows, func(r db.SearchDatabasesRow) apigen.SearchHit {
		return apigen.SearchHit{Type: "database", Title: r.Name, Detail: r.Engine, Href: "/databases?tab=" + r.Engine}
	}), err
}

func (s *Server) findCertificates(ctx context.Context, q string) ([]apigen.SearchHit, error) {
	certs, err := s.Store.ListCertificates(ctx)
	if err != nil {
		return nil, err
	}
	hits := []apigen.SearchHit{}
	for _, c := range certs {
		if !strings.Contains(strings.ToLower(c.Name), q) && !slices.ContainsFunc(certificateDomains(c), func(d string) bool { return strings.Contains(d, q) }) {
			continue
		}
		sites, err := s.Store.SitesOfCertificate(ctx, &c.ID)
		if err != nil {
			return nil, err
		}
		ok, err := s.canCertificate(ctx, c, sites)
		if err != nil {
			return nil, err
		}
		if ok {
			hits = append(hits, apigen.SearchHit{Type: "certificate", Title: c.Name, Detail: strings.Join(certificateDomains(c), ", "), Href: "/certificates"})
		}
		if len(hits) == maxHits {
			break
		}
	}
	return hits, nil
}

func (s *Server) findUsers(ctx context.Context, q string) ([]apigen.SearchHit, error) {
	rows, err := s.Store.SearchUsers(ctx, q)
	return mapAll(rows, func(r db.SearchUsersRow) apigen.SearchHit {
		return apigen.SearchHit{Type: "user", Title: r.Name, Detail: r.Email, Href: "/users"}
	}), err
}

func (s *Server) settings(ctx context.Context) (out apigen.PanelSettings, err error) {
	panel, err := jobs.WantedPanel(ctx, s.Store)
	if err != nil {
		return out, err
	}
	var failed error
	value := func(key string) string {
		v, err := s.Store.Setting(ctx, key)
		failed = errors.Join(failed, err)
		return v
	}
	out = apigen.PanelSettings{
		Require2Fa: value(jobs.SettingOptional2FA) != "1", AcmeEmail: value(jobs.SettingACMEEmail), AcmeStaging: value(jobs.SettingACMEStaging) == "1",
		ConfirmActions:      new(value(jobs.SettingConfirmActions) != "0"),
		PhpWayBack:          new(value(jobs.SettingPHPWayBack) != "0"),
		BackUpFirst:         new(value(jobs.SettingBackUpFirst) == "1"),
		SignInAlerts:        new(value(jobs.SettingSignInAlerts) != "0"),
		AutoRestartHour:     new(jobs.RestartHour(value(jobs.SettingRestartHour))),
		AutoCertificates:    new(value(jobs.SettingCertificatesOff) != "1"),
		Http2:               new(value(jobs.SettingHTTP2Off) != "1"),
		Http3:               new(value(jobs.SettingHTTP3Off) != "1"),
		SaveMemory:          kernel.SavesMemory(),
		AutoSecurityUpdates: value(jobs.SettingAutoUpdates) == "1", Report: apigen.PanelSettingsReport(value(jobs.SettingReport)),
		Hostname: panel.Hostname, PanelIps: append([]string{}, panel.AllowIPs...),
	}
	entered := append([]string{}, fromJSON[[]string](value(jobs.SettingServerIPs))...)
	if failed != nil {
		return out, fmt.Errorf("read the settings: %w", failed)
	}
	out.ServerIps = &entered
	out.Languages = new(languages.Enabled(ctx, s.Store))
	if !out.Report.Valid() {
		out.Report = "off"
	}
	return out, nil
}

func (s *Server) GetSettings(ctx context.Context, _ apigen.GetSettingsRequestObject) (apigen.GetSettingsResponseObject, error) {
	out, err := s.settings(ctx)
	return apigen.GetSettings200JSONResponse(out), err
}

// cleanSettings validates new settings. The hostname part also protects the caller's own way into the panel.
func (s *Server) cleanSettings(ctx context.Context, in *apigen.PanelSettings) error {
	in.AcmeEmail = strings.TrimSpace(in.AcmeEmail)
	if in.AcmeEmail != "" {
		if a, err := mail.ParseAddress(in.AcmeEmail); err != nil || a.Address != in.AcmeEmail {
			return badInput("acme_email", "Enter a plain email address, or nothing.")
		}
	}
	if !in.Report.Valid() {
		return badInput("report", "Choose off, daily or weekly.")
	}
	if hour := in.AutoRestartHour; hour != nil && (*hour < -1 || *hour > 23) {
		return badInput("auto_restart_hour", "Choose an hour from 0 to 23, or -1 for never.")
	}
	if in.ServerIps != nil {
		addresses, err := cleanServerIPs(*in.ServerIps)
		if err != nil {
			return err
		}
		in.ServerIps = &addresses
	}
	if in.Languages != nil && slices.ContainsFunc(*in.Languages, func(code string) bool { return !languages.Known(code) }) {
		return badInput("languages", "Choose from the languages of the panel.")
	}
	networks := []string{}
	for _, text := range in.PanelIps {
		network, err := cleanNetwork(text)
		if err != nil {
			return badInput("panel_ips", "%q is not an IP address or network such as 203.0.113.0/24.", text)
		}
		if !slices.Contains(networks, network) {
			networks = append(networks, network)
		}
	}
	if len(networks) > 200 {
		return badInput("panel_ips", "Use at most 200 addresses.")
	}
	if inside, err := jobs.InsideVPN(ctx, s.Store.Queries, networks); err != nil {
		return err
	} else if inside != "" {
		return badInput("panel_ips", "%s belongs to the VPN. Its devices open the panel through the switch on the page of the VPN, not through this list.", inside)
	}
	in.PanelIps = networks
	if strings.TrimSpace(in.Hostname) == "" {
		in.Hostname = ""
		return s.keepWayIn(ctx, in)
	}
	if address, err := netip.ParseAddr(strings.Trim(strings.TrimSpace(in.Hostname), "[]")); err == nil {
		in.Hostname = address.Unmap().String()
		if err := s.checkPanelAddress(ctx, in); err != nil {
			return err
		}
	} else {
		names, err := cleanDomains([]string{in.Hostname})
		if err != nil || strings.HasPrefix(names[0], "*.") {
			return badInput("hostname", "%q is not a valid host name, such as panel.example.com, or a public IP address of this server.", in.Hostname)
		}
		in.Hostname = names[0]
	}
	if len(networks) == 0 {
		return badInput("panel_ips", "Enter at least one address that may open the panel. 0.0.0.0/0 and ::/0 allow everyone, which is not recommended.")
	}
	if _, err := s.Store.SiteOfDomain(ctx, in.Hostname); err == nil {
		return badInput("hostname", "%s belongs to a site. Choose another name for the panel.", in.Hostname)
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	return s.keepWayIn(ctx, in)
}

// checkPanelAddress: the certificate needs an address that leads here, and passkeys don't work with one. An address that is in use
// already may stay, so that the other settings can still be saved after the server has moved.
func (s *Server) checkPanelAddress(ctx context.Context, in *apigen.PanelSettings) error {
	address, err := netip.ParseAddr(in.Hostname)
	if err != nil || address.Zone() != "" || !acme.Public(address) || validate.DomainOrIP(in.Hostname) != nil {
		return badInput("hostname", "%s is not a public IP address. Let's Encrypt gives certificates only for those.", in.Hostname)
	}
	reachable := func(text string) bool {
		network, err := netip.ParsePrefix(text)
		if err != nil {
			single, err := netip.ParseAddr(text)
			return err == nil && single.Is4() == address.Is4()
		}
		return network.Addr().Is4() == address.Is4()
	}
	if len(in.PanelIps) > 0 && !slices.ContainsFunc(in.PanelIps, reachable) {
		return badInput("panel_ips", "Nobody in this list could open %s: IPv4 and IPv6 addresses don't reach each other.", in.Hostname)
	}
	current, err := jobs.WantedPanel(ctx, s.Store)
	if err != nil || current.Hostname == in.Hostname {
		return err
	}
	dns, err := jobs.ServerDNS(ctx, s.Store)
	if err != nil {
		return err
	}
	if in.ServerIps != nil {
		dns.Configured = mapAll(*in.ServerIps, netip.MustParseAddr) // checked by cleanServerIPs
	}
	mine, err := dns.Addresses()
	if err != nil {
		return err
	}
	if !slices.Contains(mine, address) {
		return badInput("hostname", "%s is not a public address of this server. If the server is behind a router or a cloud network, enter its public address under Addresses of this server first.", in.Hostname)
	}
	return s.passkeysNotNeeded(ctx)
}

// passkeysNotNeeded refuses an IP address for the panel while somebody has nothing but passkeys: browsers use them only with names.
func (s *Server) passkeysNotNeeded(ctx context.Context) error {
	names, err := s.Store.UsersWithPasskeysOnly(ctx)
	if err != nil || len(names) == 0 {
		return err
	}
	return badInput("hostname", "Passkeys don't work at an IP address, and these accounts have no authenticator app yet: %s. Without one they couldn't sign in there.", shortList(names))
}

func cleanServerIPs(texts []string) ([]string, error) {
	out := []string{}
	for _, text := range texts {
		address, err := netip.ParseAddr(strings.TrimSpace(text))
		if address = address.Unmap(); err != nil || address.Zone() != "" || !acme.Public(address) {
			return nil, badInput("server_ips", "%q is not a public IP address such as 203.0.113.5.", text)
		}
		if !slices.Contains(out, address.String()) {
			out = append(out, address.String())
		}
	}
	if len(out) > 10 {
		return nil, badInput("server_ips", "Use at most 10 addresses.")
	}
	return out, nil
}

// keepWayIn refuses changes that would cut off the connection they come from. Localhost always works.
func (s *Server) keepWayIn(ctx context.Context, in *apigen.PanelSettings) error {
	req := from(ctx)
	if isLocal(req.host) {
		return nil
	}
	if in.Hostname == "" {
		return badInput("hostname", "You are using this name right now. Open the panel through an SSH tunnel at http://localhost:8443 first, then remove it.")
	}
	device, open, err := s.panelThroughVPN(ctx)
	if err != nil {
		return err
	}
	address, err := netip.ParseAddr(req.client.IP)
	if err == nil && !device { // a larger network in the list never opens the panel for a device
		open = slices.ContainsFunc(in.PanelIps, func(n string) bool { return sourceContains(n, address) })
	}
	if err != nil || !open {
		return badInput("panel_ips", "Your own address %s isn't in this list, so you would lock yourself out. Add it first.", req.client.IP)
	}
	if target, err := netip.ParseAddr(in.Hostname); err == nil && target.Is4() != address.Unmap().Is4() {
		return badInput("hostname", "Your own address is %s, and IPv4 and IPv6 addresses don't reach each other, so you may lock yourself out. Use the other kind of address, or do this through an SSH tunnel at http://localhost:8443.", req.client.IP)
	}
	return nil
}

func isLocal(host string) bool {
	ip, err := netip.ParseAddr(host)
	return host == "localhost" || (err == nil && ip.IsLoopback())
}

func (s *Server) UpdateSettings(ctx context.Context, in apigen.UpdateSettingsRequestObject) (apigen.UpdateSettingsResponseObject, error) {
	next := *in.Body
	if err := s.cleanSettings(ctx, &next); err != nil {
		return nil, err
	}
	old, err := s.settings(ctx)
	if err != nil {
		return nil, err
	}
	if err := stillBase(ctx, old); err != nil {
		return nil, err
	}
	applied, err := jobs.AppliedPanel(ctx, s.Store)
	if err != nil {
		return nil, err
	}
	// A client that doesn't know them yet leaves them out.
	next.ServerIps = cmp.Or(next.ServerIps, old.ServerIps)
	next.Languages = cmp.Or(next.Languages, old.Languages)
	next.ConfirmActions = cmp.Or(next.ConfirmActions, old.ConfirmActions)
	next.PhpWayBack = cmp.Or(next.PhpWayBack, old.PhpWayBack)
	next.BackUpFirst = cmp.Or(next.BackUpFirst, old.BackUpFirst)
	next.SignInAlerts = cmp.Or(next.SignInAlerts, old.SignInAlerts)
	next.AutoRestartHour = cmp.Or(next.AutoRestartHour, old.AutoRestartHour)
	next.AutoCertificates = cmp.Or(next.AutoCertificates, old.AutoCertificates)
	next.Http2 = cmp.Or(next.Http2, old.Http2)
	next.Http3 = cmp.Or(next.Http3, old.Http3)
	if next.SaveMemory == nil || old.SaveMemory == nil {
		next.SaveMemory = old.SaveMemory
	}
	// Who gets in, and how, is never decided by an open browser alone.
	opens := next.Hostname != old.Hostname || !slices.Equal(next.PanelIps, old.PanelIps) || (old.Require2Fa && !next.Require2Fa) ||
		(*old.SignInAlerts && !*next.SignInAlerts)
	if opens && !s.Auth.RecentlyConfirmed(who(ctx).Session) {
		return nil, errReauth
	}
	note(ctx, "before", old)
	note(ctx, "after", next)
	if next.SaveMemory != nil && *next.SaveMemory != *old.SaveMemory {
		if _, err := s.Agent.SystemHugePages(ctx, ops.SystemHugePagesIn{SaveMemory: *next.SaveMemory}); err != nil {
			return nil, err
		}
	}
	var jobID, protocols, forVPN int64
	err = s.Store.Tx(ctx, func(q *db.Queries) error {
		if err := languages.Save(ctx, q, *next.Languages); err != nil {
			return err
		}
		next.Languages = new(languages.Enabled(ctx, &store.Store{Queries: q}))
		if err := jobs.RecordSettings(ctx, q, s.Box, old, next); err != nil {
			return err
		}
		for key, value := range map[string]string{
			jobs.SettingOptional2FA: itoa(int(flag(!next.Require2Fa))), jobs.SettingACMEEmail: next.AcmeEmail, jobs.SettingACMEStaging: itoa(int(flag(next.AcmeStaging))),
			jobs.SettingRestartHour: itoa(*next.AutoRestartHour), jobs.SettingHTTP2Off: itoa(int(flag(!*next.Http2))), jobs.SettingHTTP3Off: itoa(int(flag(!*next.Http3))),
			jobs.SettingCertificatesOff: itoa(int(flag(!*next.AutoCertificates))),
			jobs.SettingPHPWayBack:      itoa(int(flag(*next.PhpWayBack))),
			jobs.SettingBackUpFirst:     itoa(int(flag(*next.BackUpFirst))),
			jobs.SettingSignInAlerts:    itoa(int(flag(*next.SignInAlerts))),
			jobs.SettingConfirmActions:  itoa(int(flag(*next.ConfirmActions))),
			jobs.SettingAutoUpdates:     itoa(int(flag(next.AutoSecurityUpdates))), jobs.SettingReport: string(next.Report),
			jobs.SettingHostnameWanted: next.Hostname, jobs.SettingPanelIPs: toJSON(next.PanelIps), jobs.SettingServerIPs: toJSON(next.ServerIps),
		} {
			if err := q.SetSetting(ctx, db.SetSettingParams{Key: key, Value: value}); err != nil {
				return err
			}
		}
		if next.ServerIps != nil && len(*next.ServerIps) > 0 { // those count, so nobody has to be asked
			if err := q.SetSetting(ctx, db.SetSettingParams{Key: jobs.SettingLookUpAddress, Value: "0"}); err != nil {
				return err
			}
		}
		if *next.Http2 != *old.Http2 || *next.Http3 != *old.Http3 {
			protocols, err = s.enqueueIn(ctx, q, jobs.ProtocolsSpec(jobs.ProtocolsArgs{HTTP2: *next.Http2, HTTP3: *next.Http3, PreviousHTTP2: *old.Http2, PreviousHTTP3: *old.Http3}))
			if err != nil {
				return err
			}
		}
		// Devices reach the server at these addresses, see jobs.VPNAddresses.
		if features.EnabledIn(ctx, q, "vpn") && !slices.Equal(jobs.MappedForVPN(*old.ServerIps), jobs.MappedForVPN(*next.ServerIps)) {
			forVPN, err = s.enqueueIn(ctx, q, jobs.VPNSpec("Change the VPN", jobs.VPNArgs{}))
			if err != nil {
				return err
			}
		}
		// Compared with what works now, so saving again repeats a failed attempt.
		if next.Hostname == applied.Hostname && (next.Hostname == "" || slices.Equal(next.PanelIps, applied.AllowIPs)) {
			return nil
		}
		title := "Open the panel at " + next.Hostname
		if next.Hostname == "" {
			title = "Make the panel local only"
		}
		jobID, err = s.enqueueIn(ctx, q, jobs.ApplyPanelSpec(title))
		return err
	})
	if err != nil {
		return nil, err
	}
	// The change is stored already, so a lost event is no reason to report a failure.
	_ = s.tellPages(ctx)
	for _, id := range []int64{protocols, forVPN, jobID} {
		if id != 0 {
			s.announce(ctx, id)
		}
	}
	if jobID = cmp.Or(jobID, protocols, forVPN); jobID != 0 {
		return apigen.UpdateSettings200JSONResponse{JobID: &jobID}, nil
	}
	return apigen.UpdateSettings200JSONResponse{}, nil
}

type component struct{ id, name, source, file string }

var (
	release          = distro.Current()
	fromDistribution = release.Name()
)

// components are what the agent can install. Those without a service or version are found by a file.
var components = []component{
	{"mariadb", "MariaDB", fromDistribution, ""}, {"postgresql", "PostgreSQL", fromDistribution, ""},
	{"ldb", "LDB", "Part of BulwarkCP", "/etc/bulwarkcp/nginx/ldb.conf"},
	{"frankenphp8.5", "FrankenPHP (PHP 8.5)", "pkg.henderkes.com", ""},
	{"docker", "Docker", "Docker", ""}, {"crowdsec", "CrowdSec", "CrowdSec", ""}, {"fail2ban", "fail2ban", fromDistribution, ""},
	{"memcached", "Memcached", fromDistribution, "/usr/bin/memcached"}, {"redis", "Redis", fromDistribution, "/usr/bin/redis-server"},
	// The package of the panel needs these three, so they are always there.
	{"nginx", "nginx", fromDistribution, ""}, {"ssh", "OpenSSH", fromDistribution, ""}, {"git", "Git", fromDistribution, "/usr/bin/git"},
	{"restic", "restic", fromDistribution, "/usr/bin/restic"}, {"rclone", "rclone", "rclone.org", "/opt/bulwarkcp/rclone/rclone"},
	{"tmux", "tmux", fromDistribution, "/usr/bin/tmux"}, {"wireguard", "WireGuard", fromDistribution, "/usr/bin/wg"}, {"smartmontools", "smartmontools", fromDistribution, "/usr/sbin/smartctl"}, {"composer", "Composer", "getcomposer.org", "/usr/local/bin/composer"},
	{"wp-cli", "WP-CLI", "wp-cli.org", "/usr/local/bin/wp"},
	{"node20", "Node.js 20", "nodejs.org", ""}, {"node22", "Node.js 22", "nodejs.org", ""}, {"node24", "Node.js 24", "nodejs.org", ""}, {"node26", "Node.js 26", "nodejs.org", ""},
}

// phpComponents lists the installable PHP versions, oldest first. Versions without security fixes say so in their name.
func phpComponents(now time.Time) []component {
	supported := phpver.Supported(now)
	out := []component{}
	for _, v := range slices.Backward(phpver.All) {
		c := component{id: "php" + v.Name, name: "PHP " + v.Name, source: "ondrej/php"}
		if v.Name == release.PHP() {
			c.source = fromDistribution
		}
		if !slices.Contains(supported, v.Name) {
			c.name += " (end of life)"
		}
		out = append(out, c)
	}
	return out
}

func componentInfo(info ops.SystemInfoOut, services []ops.ServiceState) []apigen.ComponentInfo {
	out := []apigen.ComponentInfo{}
	for _, c := range append(phpComponents(time.Now()), components...) {
		installed := c.id == "docker" && info.Docker
		if version, ok := strings.CutPrefix(c.id, "php"); ok {
			installed = slices.Contains(info.PHPVersions, version)
		} else if version, ok := strings.CutPrefix(c.id, "node"); ok {
			installed = slices.Contains(info.NodeVersions, version)
		} else if version, ok := strings.CutPrefix(c.id, "frankenphp"); ok {
			installed = info.Frankenphp == version
		} else if c.file != "" {
			_, err := os.Stat(c.file)
			installed = err == nil
		} else if c.id != "docker" {
			installed = slices.ContainsFunc(services, func(u ops.ServiceState) bool { return u.Name == c.id && u.Installed })
		}
		out = append(out, apigen.ComponentInfo{ID: c.id, Name: c.name, Source: c.source, Cost: costs.Component(c.id), Installed: installed})
	}
	return out
}

func (s *Server) GetSystem(ctx context.Context, _ apigen.GetSystemRequestObject) (apigen.GetSystemResponseObject, error) {
	info, err := s.Agent.SystemInfo(ctx, ops.SystemInfoIn{})
	if err != nil {
		return nil, err
	}
	list, err := s.Agent.ServiceList(ctx, ops.ServiceListIn{})
	if err != nil {
		return nil, err
	}
	if who(ctx).Customer != nil {
		return s.systemForCustomer(ctx, info, list.Services)
	}
	stale, err := s.ownSites(ctx, info.SitesToRestart)
	if err != nil {
		return nil, err
	}
	if !who(ctx).AllSites() {
		info.StacksToRestart = nil
	}
	addresses, source, err := s.serverAddresses(ctx)
	if err != nil {
		return nil, err
	}
	return apigen.GetSystem200JSONResponse{
		Hostname: info.Hostname, Os: info.OS, Kernel: info.Kernel, PanelVersion: s.Version, AgentVersion: info.AgentVersion, NginxVersion: info.NginxVersion,
		Http3: info.HTTP3, Docker: info.Docker, RebootRequired: info.RebootRequired,
		PhpVersions: append([]string{}, info.PHPVersions...), NodeVersions: append([]string{}, info.NodeVersions...),
		Services:   mapAll(list.Services, unitOut),
		Components: componentInfo(info, list.Services), StacksToRestart: new(append([]string{}, info.StacksToRestart...)),
		SitesToRestart: &stale, Frankenphp: some(info.Frankenphp), RebootAt: some(info.RebootAt), Addresses: &addresses, AddressesSource: &source,
		SuggestedLimits: s.suggested(),
	}, nil
}

// serverAddresses says where domains have to point to, as the check before a certificate sees it.
func (s *Server) serverAddresses(ctx context.Context) ([]string, apigen.SystemAddressesSource, error) {
	dns, err := jobs.ServerDNS(ctx, s.Store)
	if err != nil {
		return nil, "", err
	}
	found, err := dns.Addresses()
	switch {
	case err != nil:
		s.Log.Warn("addresses of the server", "error", err) // the rest of the page works without them
		return []string{}, apigen.SystemAddressesSourceUnknown, nil
	case len(found) == 0:
		return []string{}, apigen.SystemAddressesSourceUnknown, nil
	case len(dns.Configured) > 0:
		return mapAll(found, netip.Addr.String), apigen.SystemAddressesSourceSettings, nil
	}
	return mapAll(found, netip.Addr.String), apigen.SystemAddressesSourceServer, nil
}

// ownSites leaves out the sites that the user may not open.
func (s *Server) ownSites(ctx context.Context, names []string) ([]string, error) {
	out := []string{}
	if len(names) == 0 {
		return out, nil
	}
	sites, err := s.Store.ListSites(ctx)
	if err != nil {
		return nil, err
	}
	for _, site := range sites {
		if slices.Contains(names, site.Name) && site.State != "trashed" && who(ctx).CanSite(site.ID) {
			out = append(out, site.Name)
		}
	}
	return out, nil
}

// serverFeature keeps the promise that nothing of a feature runs while it is off: these programs start with their installation.
func (s *Server) serverFeature(ctx context.Context, name string) error {
	if name == "rclone" && !features.Enabled(ctx, s.Store, "cloud") && !features.Enabled(ctx, s.Store, "drives") {
		return errCloudOff
	}
	if name == "docker" && !features.Enabled(ctx, s.Store, "docker") {
		return problem(http.StatusConflict, "feature_off", "Docker is switched off. An owner can switch it on under Settings, Features, which installs this.")
	}
	if name == "tmux" && !features.Enabled(ctx, s.Store, "coding") {
		return problem(http.StatusConflict, "feature_off", "Coding agents are switched off. An owner can switch them on under Settings, Features, which installs this.")
	}
	if name == "wireguard" && !features.Enabled(ctx, s.Store, "vpn") {
		return problem(http.StatusConflict, "feature_off", "The VPN is switched off. An owner can switch it on under Settings, Features, which installs this.")
	}
	if name == "smartmontools" && !features.Enabled(ctx, s.Store, "diskhealth") {
		return problem(http.StatusConflict, "feature_off", "Disk health is switched off. An owner can switch it on under Settings, Features, which installs this.")
	}
	if !slices.Contains([]string{"mariadb", "postgresql", "ldb"}, name) || features.Enabled(ctx, s.Store, "databases") {
		return nil
	}
	return problem(http.StatusConflict, "feature_off", "Databases are switched off. An owner can switch them on under Settings, Features.")
}

func (s *Server) InstallComponent(ctx context.Context, in apigen.InstallComponentRequestObject) (apigen.InstallComponentResponseObject, error) {
	name := in.Body.Component
	if validate.Component(name) != nil {
		return nil, badInput("component", "This component isn't offered.")
	}
	if err := s.serverFeature(ctx, name); err != nil {
		return nil, err
	}
	note(ctx, "component", name)
	ref, err := s.enqueue(ctx, jobs.ComponentSpec(name))
	return apigen.InstallComponent202JSONResponse(ref), err
}

func (s *Server) ListPackages(ctx context.Context, _ apigen.ListPackagesRequestObject) (apigen.ListPackagesResponseObject, error) {
	res, err := s.Agent.PackageList(ctx, ops.PackageListIn{})
	return apigen.ListPackages200JSONResponse(mapAll(res.Packages, func(p ops.Package) apigen.Package {
		return apigen.Package{Name: p.Name, Current: p.Current, Candidate: p.Candidate, Security: p.Security, Held: &p.Held}
	})), err
}

func (s *Server) UpgradePackages(ctx context.Context, in apigen.UpgradePackagesRequestObject) (apigen.UpgradePackagesResponseObject, error) {
	note(ctx, "security_only", in.Body.SecurityOnly)
	ref, err := s.enqueue(ctx, jobs.UpgradeSpec(in.Body.SecurityOnly))
	return apigen.UpgradePackages202JSONResponse(ref), err
}

func (s *Server) ListBenchmarks(ctx context.Context, _ apigen.ListBenchmarksRequestObject) (apigen.ListBenchmarksResponseObject, error) {
	list, err := jobs.Benchmarks(ctx, s.Store)
	return apigen.ListBenchmarks200JSONResponse(mapAll(list, benchmarkOut)), err
}

func benchmarkOut(b jobs.Benchmark) apigen.Benchmark {
	out := apigen.Benchmark{
		At:      b.At,
		Disk:    mapAll(b.Disk, func(d jobs.BenchmarkDisk) apigen.BenchmarkDisk { return apigen.BenchmarkDisk(d) }),
		Network: mapAll(b.Network, func(n jobs.BenchmarkNetwork) apigen.BenchmarkNetwork { return apigen.BenchmarkNetwork(n) }),
	}
	if p := b.Processor; p != nil {
		out.Processor = &apigen.BenchmarkScore{Single: p.Single, Multi: p.Multi, URL: p.URL}
	}
	return out
}

func (s *Server) RunBenchmark(ctx context.Context, in apigen.RunBenchmarkRequestObject) (apigen.RunBenchmarkResponseObject, error) {
	if !in.Body.Disk && !in.Body.Network && !in.Body.Processor {
		return nil, badInput("disk", "Choose at least one test.")
	}
	note(ctx, "processor", in.Body.Processor)
	ref, err := s.enqueue(ctx, jobs.BenchmarkSpec(ops.SystemBenchmarkIn{Disk: in.Body.Disk, Network: in.Body.Network, Processor: in.Body.Processor}))
	return apigen.RunBenchmark202JSONResponse(ref), err
}

func (s *Server) GetProbe(ctx context.Context, _ apigen.GetProbeRequestObject) (apigen.GetProbeResponseObject, error) {
	plan, results, err := jobs.LoadProbe(ctx, s.Store.Queries)
	if err != nil {
		return nil, err
	}
	out := apigen.GetProbe200JSONResponse{Results: mapAll(results, probeOut)}
	if plan != nil {
		out.Plan = &apigen.ProbePlan{
			EveryHours: plan.EveryHours, Days: plan.Days, Disk: plan.Disk, Network: plan.Network, StartedAt: plan.StartedAt, EndsAt: plan.EndsAt, NextAt: plan.NextAt,
		}
	}
	return out, nil
}

func probeOut(r jobs.ProbeResult) apigen.ProbeResult {
	out := apigen.ProbeResult{At: r.At, Busy: r.Busy, Steal: r.Steal, DiskProblem: some(apigen.ProbeResultDiskProblem(r.DiskProblem))}
	if d := r.Disk; d != nil {
		out.Disk = &apigen.ProbeDisk{ReadMs: d.ReadMS, WriteMs: d.WriteMS, SlowReadMs: d.SlowReadMS, SlowWriteMs: d.SlowWriteMS, ReadSpeed: d.ReadSpeed, WriteSpeed: d.WriteSpeed}
	}
	if n := r.Network; n != nil {
		out.Network = &apigen.ProbeNetwork{LatencyMs: n.LatencyMS, Lost: n.Lost, Download: n.Download}
	}
	return out
}

func (s *Server) StartProbe(ctx context.Context, in apigen.StartProbeRequestObject) (apigen.StartProbeResponseObject, error) {
	plan := jobs.ProbePlan{EveryHours: in.Body.EveryHours, Days: in.Body.Days, Disk: in.Body.Disk, Network: in.Body.Network}
	switch {
	case !jobs.ValidProbeHours(plan.EveryHours):
		return nil, badInput("every_hours", "Choose 1, 3, 6 or 24 hours.")
	case plan.Days < 1 || plan.Days > jobs.ProbeDays:
		return nil, badInput("days", "Choose 1 to 30 days.")
	case !plan.Disk && !plan.Network:
		return nil, badInput("disk", "Choose at least one test.")
	}
	note(ctx, "every_hours", plan.EveryHours)
	note(ctx, "days", plan.Days)
	return apigen.StartProbe204Response{}, s.Store.Tx(ctx, func(q *db.Queries) error { return jobs.StartProbe(ctx, q, plan, time.Now()) })
}

func (s *Server) StopProbe(ctx context.Context, _ apigen.StopProbeRequestObject) (apigen.StopProbeResponseObject, error) {
	return apigen.StopProbe204Response{}, s.Store.Tx(ctx, func(q *db.Queries) error { return jobs.StopProbe(ctx, q, time.Now()) })
}

func (s *Server) ControlService(ctx context.Context, in apigen.ControlServiceRequestObject) (apigen.ControlServiceResponseObject, error) {
	service, action := in.Body.Service, in.Body.Action
	switch {
	case validate.ManagedService(service) != nil:
		return nil, badInput("service", "The panel doesn't manage this service.")
	case !action.Valid():
		return nil, badInput("action", "Choose start, stop, restart or reload.")
	case service == "ssh" && action == "stop":
		return nil, problem(http.StatusConflict, "locks_out", "SSH can't be stopped here, because it is the way back into the server.")
	case service == "nginx" && action == "stop" && !isLocal(from(ctx).host):
		return nil, problem(http.StatusConflict, "locks_out", "You reach the panel through nginx, so stopping it would lock you out. Open the panel through an SSH tunnel at http://localhost:8443 first.")
	}
	if action != "stop" {
		if err := s.serverFeature(ctx, service); err != nil {
			return nil, err
		}
	}
	note(ctx, "service", service)
	note(ctx, "action", action)
	ref, err := s.enqueue(ctx, jobs.ServiceSpec(service, string(action)))
	return apigen.ControlService202JSONResponse(ref), err
}

const (
	factsAge     = time.Minute
	factsTimeout = 20 * time.Second
)
