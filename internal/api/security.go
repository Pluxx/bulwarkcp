package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/costs"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/store/db"
)

// serverFacts keeps what the agent said for a minute, because asking takes seconds. Everything else is read each time.
type serverFacts struct {
	mu       sync.Mutex
	at       time.Time
	info     *ops.SystemInfoOut
	services []ops.ServiceState
	packages *ops.PackageListOut
	firewall *ops.FirewallShowOut
}

func (s *Server) refreshFacts(ctx context.Context) {
	f := &s.facts
	if time.Since(f.at) < factsAge {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), factsTimeout)
	defer cancel()
	f.info, f.services, f.packages, f.firewall = nil, nil, nil, nil
	info, err1 := s.Agent.SystemInfo(ctx, ops.SystemInfoIn{})
	if err1 == nil {
		f.info = &info
	}
	services, err2 := s.Agent.ServiceList(ctx, ops.ServiceListIn{})
	if err2 == nil {
		f.services = services.Services
	}
	firewall, err3 := s.Agent.FirewallShow(ctx, ops.FirewallShowIn{})
	if err3 == nil {
		f.firewall = &firewall
	}
	packages, err4 := s.Agent.PackageList(ctx, ops.PackageListIn{})
	if err4 == nil {
		f.packages = &packages
	}
	if err := errors.Join(err1, err2, err3, err4); err != nil {
		s.Log.Warn("security report is incomplete", "error", err)
	}
	f.at = time.Now()
}

const (
	stateOK       = apigen.SecurityCheckState("ok")
	stateWarning  = apigen.SecurityCheckState("warning")
	stateCritical = apigen.SecurityCheckState("critical")
	stateUnknown  = apigen.SecurityCheckState("unknown")
)

// securityCheck is a finding with the job that repairs it, if the agent has an operation for that.
type securityCheck struct {
	apigen.SecurityCheck
	repair *jobs.Spec
}

func newCheck(id, title, why string) securityCheck {
	return securityCheck{SecurityCheck: apigen.SecurityCheck{ID: id, Title: title, Why: why, State: stateUnknown, Detail: "The server didn't answer. Try again in a minute."}}
}

func (c securityCheck) is(state apigen.SecurityCheckState, format string, args ...any) securityCheck {
	c.State, c.Detail = state, fmt.Sprintf(format, args...)
	return c
}

func (c securityCheck) fixedBy(label string, spec jobs.Spec) securityCheck {
	c.Fix, c.repair = &label, &spec
	return c
}

func (s *Server) serverChecks(ctx context.Context) []securityCheck {
	s.facts.mu.Lock()
	defer s.facts.mu.Unlock()
	s.refreshFacts(ctx)
	f := &s.facts

	updates := newCheck("updates", "Security updates", "Most break-ins use holes that an update has closed already.")
	if f.packages != nil {
		n := 0
		for _, p := range f.packages.Packages {
			if p.Security {
				n++
			}
		}
		if updates = updates.is(stateOK, "No security updates are waiting."); n > 0 {
			updates = updates.is(stateCritical, "%d security updates are waiting.", n).fixedBy("Install security updates", jobs.UpgradeSpec(true))
		}
	}
	reboot := newCheck("reboot", "Restart", "Updates of the kernel and of core libraries take effect only after a restart.")
	if f.info != nil {
		if reboot = reboot.is(stateOK, "No restart is needed."); f.info.RebootRequired {
			reboot = reboot.is(stateWarning, "The server needs a restart to finish an update. Plan one with: sudo reboot")
		}
	}
	firewall := newCheck("firewall", "Firewall", "It closes every port you didn't open on purpose, such as a database that listens to the world by mistake.")
	switch {
	case f.firewall == nil:
	case f.firewall.Ruleset == "":
		firewall = firewall.is(stateCritical, "The firewall is off. Switch it on under Firewall.")
	case f.firewall.Pending:
		firewall = firewall.is(stateWarning, "A change waits for your confirmation under Firewall.")
	default:
		firewall = firewall.is(stateOK, "The firewall is on.")
	}
	nginx := newCheck("nginx", "Web server", "Without nginx no site is reachable, and certificates can't renew.")
	for _, u := range f.services {
		switch {
		case u.Name == "nginx" && u.Active == "active":
			nginx = nginx.is(stateOK, "nginx is running.")
		case u.Name == "nginx":
			nginx = nginx.is(stateCritical, "nginx isn't running.").fixedBy("Start nginx", jobs.ServiceSpec("nginx", "start"))
		}
	}
	return []securityCheck{updates, reboot, firewall, nginx, attackerCheck(f.services)}
}

// attackerCheck keeps the ID of the time when CrowdSec was the only choice. One of the two programs is enough.
func attackerCheck(services []ops.ServiceState) securityCheck {
	c := newCheck("crowdsec", "Protection from attackers", "Whoever keeps guessing passwords over SSH gets blocked. fail2ban does that with "+costs.Fail2ban+
		". CrowdSec also shares blocked addresses with other servers and takes "+costs.CrowdSec+".")
	names := map[string]string{"fail2ban": "fail2ban", "crowdsec": "CrowdSec"}
	stopped := ""
	for _, u := range services {
		name := names[u.Name]
		switch {
		case name == "" || !u.Installed:
		case u.Active == "active":
			return c.is(stateOK, "%s is running.", name)
		default:
			stopped = u.Name
		}
	}
	if stopped != "" {
		return c.is(stateWarning, "%s is installed but not running.", names[stopped]).fixedBy("Start "+names[stopped], jobs.ServiceSpec(stopped, "start"))
	}
	if len(services) == 0 {
		return c
	}
	return c.is(stateWarning, "Neither fail2ban nor CrowdSec is installed.").fixedBy("Install fail2ban", jobs.ComponentSpec("fail2ban"))
}

// siteChecks speak only about sites the caller may see.
func (s *Server) siteChecks(ctx context.Context) ([]securityCheck, error) {
	sites, err := s.Store.ListSites(ctx)
	if err != nil {
		return nil, err
	}
	certs, err := s.Store.ListCertificates(ctx)
	if err != nil {
		return nil, err
	}
	byID := map[int64]*db.Certificate{}
	for i := range certs {
		byID[certs[i].ID] = &certs[i]
	}
	var open, broken []string
	for _, site := range sites {
		if site.State == "trashed" || !who(ctx).CanSite(site.ID) {
			continue
		}
		var cert *db.Certificate
		if site.CertificateID != nil {
			cert = byID[*site.CertificateID]
		}
		switch siteTLS(site, cert) {
		case "none", "pending":
			open = append(open, site.Name)
		case "failed", "expired", "expiring":
			broken = append(broken, site.Name)
		}
	}
	https := newCheck("https", "HTTPS", "Without a valid certificate, others can read and change what visitors send, passwords included.")
	switch {
	case len(broken) > 0:
		https = https.is(stateCritical, "The certificate failed or runs out: %s. See Certificates for the reason.", shortList(broken))
	case len(open) > 0:
		https = https.is(stateWarning, "Sites without HTTPS: %s.", shortList(open))
	default:
		https = https.is(stateOK, "Every site has a valid certificate.")
	}

	rows, err := s.Store.SitesWithoutBackup(ctx)
	if err != nil {
		return nil, err
	}
	var bare []string
	for _, row := range rows {
		if who(ctx).CanSite(row.ID) {
			bare = append(bare, row.Name)
		}
	}
	backups := newCheck("backups", "Backups", "A backup outside this server is the only way back after an attack, a broken disk or a wrong click.")
	if backups = backups.is(stateOK, "Every site has a backup plan."); len(bare) > 0 {
		backups = backups.is(stateWarning, "Sites without a backup plan: %s.", shortList(bare))
	}
	return []securityCheck{https, backups}, nil
}

func shortList(all []string) string {
	const shown = 5
	if len(all) > shown {
		return fmt.Sprintf("%s and %d more", strings.Join(all[:shown], ", "), len(all)-shown)
	}
	return strings.Join(all, ", ")
}

// panelChecks are for admins: they tell how to get at the panel itself.
func (s *Server) panelChecks(ctx context.Context) ([]securityCheck, error) {
	set, err := s.settings(ctx)
	if err != nil {
		return nil, err
	}
	without, err := s.Store.CountUsersWithoutSecondFactor(ctx)
	if err != nil {
		return nil, err
	}
	factor := newCheck("second_factor", "Second factor", "A stolen password alone must not open the whole server.")
	switch {
	case !set.Require2Fa:
		factor = factor.is(stateCritical, "The panel doesn't require a second factor. Accounts without one: %d. An owner can change this under Settings.", without)
	case without > 0:
		factor = factor.is(stateWarning, "Accounts without a second factor: %d. They have to set one up at their next sign-in.", without)
	default:
		factor = factor.is(stateOK, "Every account has a second factor.")
	}

	exposure := newCheck("panel", "Access to the panel", "The fewer addresses can open the sign-in page, the fewer can attack it.")
	everyone := slices.ContainsFunc(set.PanelIps, func(n string) bool { return strings.HasSuffix(n, "/0") })
	switch {
	case set.Hostname == "":
		exposure = exposure.is(stateOK, "The panel is reachable only through an SSH tunnel.")
	case everyone:
		exposure = exposure.is(stateWarning, "Everyone can open the panel at %s. Limit it to your own networks under Settings.", set.Hostname)
	default:
		exposure = exposure.is(stateOK, "Only the networks from the settings can open the panel at %s.", set.Hostname)
	}

	auto := newCheck("auto_updates", "Automatic security updates", "Attacks often start hours after a hole becomes known.")
	if auto = auto.is(stateOK, "Security updates are installed within about six hours."); !set.AutoSecurityUpdates {
		auto = auto.is(stateWarning, "Security updates wait until someone installs them. An owner can change this under Settings.")
	}
	return []securityCheck{factor, exposure, auto}, nil
}

func (s *Server) securityChecks(ctx context.Context) ([]securityCheck, error) {
	out := s.serverChecks(ctx)
	sites, err := s.siteChecks(ctx)
	if err != nil {
		return nil, err
	}
	out = append(out, sites...)
	if !who(ctx).Role().Has(auth.RoleAdmin) {
		return out, nil
	}
	panel, err := s.panelChecks(ctx)
	return append(out, panel...), err
}

// securityScore starts at 100. Unknown checks count like warnings, so that a broken agent never looks safe.
func securityScore(checks []securityCheck) int {
	score := 100
	for _, c := range checks {
		switch c.State {
		case stateCritical:
			score -= 25
		case stateWarning, stateUnknown:
			score -= 8
		}
	}
	return max(score, 0)
}

func (s *Server) GetSecurityReport(ctx context.Context, _ apigen.GetSecurityReportRequestObject) (apigen.GetSecurityReportResponseObject, error) {
	checks, err := s.securityChecks(ctx)
	return apigen.GetSecurityReport200JSONResponse{
		Score: securityScore(checks), Checks: mapAll(checks, func(c securityCheck) apigen.SecurityCheck { return c.SecurityCheck }),
	}, err
}

func (s *Server) FixSecurityCheck(ctx context.Context, in apigen.FixSecurityCheckRequestObject) (apigen.FixSecurityCheckResponseObject, error) {
	checks, err := s.securityChecks(ctx)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(checks, func(c securityCheck) bool { return c.ID == in.Check })
	if i < 0 {
		return nil, errNotFound
	}
	if checks[i].repair == nil {
		return nil, problem(http.StatusConflict, "no_fix", "There is nothing the panel can repair by itself here. %s", checks[i].Detail)
	}
	ref, err := s.enqueue(ctx, *checks[i].repair)
	s.facts.mu.Lock()
	s.facts.at = time.Time{} // the next report asks the server again
	s.facts.mu.Unlock()
	return apigen.FixSecurityCheck202JSONResponse(ref), err
}
