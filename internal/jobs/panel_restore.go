package jobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"bulwarkcp/internal/metrics"
	"bulwarkcp/internal/panelrestore"
	"bulwarkcp/internal/secrets"
	"bulwarkcp/internal/siteconf"
	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
)

const settingPanelApplied = "panel_applied" // see AppliedPanel

// machineSettings describe the server and not what people want from the panel, so they stay those of the server.
var machineSettings = []string{
	SettingHostname, SettingHostnameWanted, SettingPanelIPs, SettingSetupIPs, settingPanelApplied, SettingServerIPs, SettingLookUpAddress, settingLookedUpIP, settingFirewallKept, settingFirewallPending, settingBlocks,
	SettingHTTP2Off, SettingHTTP3Off, settingRestartFor, settingPanelRelease, settingPanelTried, settingRolloutID, settingBenchmarks, SettingPHPWayBack,
	settingPacksChanged, settingSSHMove, settingProbePlan, settingProbeResults, metrics.TrafficPlanKey, metrics.TrafficMonthsKey,
	"feature." + vpnFeature, settingVPNPort, settingVPNInternet, settingVPNPanel, settingVPNDNS, settingVPNEndpoint, settingVPNNetwork,
}

// PanelCopy is a database of the panel with the key that opens its secrets.
type PanelCopy struct {
	*store.Store
	Box *secrets.Box
}

// Move prepares a database from a backup for this server.
type Move struct {
	From  PanelCopy // the backup, which Adapt changes
	Here  PanelCopy // the panel of this server, which it only reads
	Facts panelrestore.Facts
	q     *db.Queries // the backup, inside the transaction
	notes rebuildNotes
	at    time.Time

	// What the backup held before Adapt changed it.
	former                          rebuildNotes
	host                            string   // of its snapshots
	names                           []string // of the panel, newest first
	unfinishedThere, unfinishedHere map[string]bool
}

const movedText = "The panel came back from a backup before this was finished."

// Adapt leaves out what belongs to the other server, takes over what belongs to this one, and lists what this one lacks.
func (m *Move) Adapt(ctx context.Context) error {
	if _, err := m.Here.Setting(ctx, SettingHostname); err != nil {
		return fmt.Errorf("read the panel of this server: %w", err)
	}
	if err := m.readFormer(ctx); err != nil {
		return fmt.Errorf("read the backup: %w", err)
	}
	return m.From.Tx(ctx, func(q *db.Queries) error {
		m.q, m.at = q, time.Now()
		m.notes = rebuildNotes{Suspended: []string{}, Running: []string{}, Hosts: map[string]string{}, PHPExtensions: m.extensions()}
		for _, step := range []struct {
			what string
			run  func(context.Context) error
		}{
			{"end what was open", m.endOpenWork}, {"settings of the server", m.keepSettings}, {"firewall", m.keepFirewall},
			{"former names", m.keepNames}, {"backups", m.shareTargets},
			{"certificate of the panel", m.keepCertificate}, {"components", m.listComponents}, {"sites", m.listSites}, {"stacks", m.listStacks},
			{"workspaces", m.keepWorkspaces}, {"VPN", m.keepVPN},
			{"notes", m.saveNotes},
		} {
			if err := step.run(ctx); err != nil {
				return fmt.Errorf("%s: %w", step.what, err)
			}
		}
		return q.AddAudit(ctx, db.AddAuditParams{At: time.Now().Unix(), ActorType: "system", Actor: "command line", Action: "restore-panel", Detail: "{}", Ok: 1})
	})
}

func (m *Move) endOpenWork(ctx context.Context) error {
	now := time.Now().Unix()
	return errors.Join(
		m.q.DeleteOldSessions(ctx, db.DeleteOldSessionsParams{SeenAt: math.MaxInt64, CreatedAt: math.MaxInt64}),
		m.q.DeleteOldInvites(ctx, math.MaxInt64),
		m.q.DeleteAllTokens(ctx), // one may have been withdrawn since the backup
		m.q.DeleteAllConnections(ctx),
		m.q.DeleteAgentGrants(ctx, nil),
		m.q.RejectOpenChangeSets(ctx),
		m.q.DeleteOldLoginAttempts(ctx, math.MaxInt64),
		m.q.CancelOpenJobs(ctx, db.CancelOpenJobsParams{Error: movedText, FinishedAt: now}),
		m.q.ResolveOldAlerts(ctx, now),
		m.q.ForgetDisks(ctx),
		m.q.DeleteAllDrives(ctx),               // one may have been disconnected since the backup
		m.q.DeleteAllDNSRecords(ctx),           // or this server would pull the domains away from the other one, which may still run
		m.q.DeleteSetting(ctx, refreshSetting), // sites that are on this server get the settings of the backup
	)
}

func (m *Move) keepSettings(ctx context.Context) error {
	for _, key := range machineSettings {
		value, err := m.Here.GetSetting(ctx, key)
		if errors.Is(err, sql.ErrNoRows) {
			err = m.q.DeleteSetting(ctx, key)
		} else if err == nil {
			err = m.q.SetSetting(ctx, db.SetSettingParams{Key: key, Value: value})
		}
		if err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}
	}
	return nil
}

func (m *Move) keepFirewall(ctx context.Context) error {
	if err := m.q.DeleteOwnFirewallRules(ctx); err != nil {
		return err
	}
	rows, err := m.Here.ListFirewallRules(ctx)
	if err != nil {
		return err
	}
	for _, row := range rows {
		rule := row.FirewallRule
		if rule.StackID != nil {
			continue
		}
		_, err := m.q.CreateFirewallRule(ctx, db.CreateFirewallRuleParams{
			Port: rule.Port, PortEnd: rule.PortEnd, Protocol: rule.Protocol, Sources: rule.Sources, RatePerMinute: rule.RatePerMinute, Comment: rule.Comment, Enabled: rule.Enabled,
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// keepWorkspaces: backups don't hold those of coding agents, so the list is that of the files on this server.
func (m *Move) keepWorkspaces(ctx context.Context) error {
	if err := m.q.DeleteAllWorkspaces(ctx); err != nil {
		return err
	}
	workspaces, err := m.Here.ListWorkspaces(ctx)
	if err != nil {
		return err
	}
	for _, w := range workspaces {
		if err := m.q.KeepWorkspace(ctx, db.KeepWorkspaceParams(w)); err != nil {
			return err
		}
	}
	if err := errors.Join(m.keepReviewers(ctx), m.keepBoards(ctx)); err != nil {
		return err
	}
	consoles, err := m.Here.ListConsoles(ctx)
	if err != nil {
		return err
	}
	for _, c := range consoles {
		if err := m.q.KeepConsole(ctx, db.KeepConsoleParams(c)); err != nil {
			return err
		}
	}
	plans, err := m.Here.ListCodingPlans(ctx)
	if err != nil {
		return err
	}
	for _, p := range plans {
		p.DoneAt = max(p.DoneAt, time.Now().Unix()) // what is due before the copy takes over still starts here, not twice
		if err := m.q.KeepCodingPlan(ctx, db.KeepCodingPlanParams(p)); err != nil {
			return err
		}
	}
	return nil
}

// keepReviewers: backups don't have them either. Their keys are sealed anew.
func (m *Move) keepReviewers(ctx context.Context) error {
	reviewers, err := m.Here.ListReviewers(ctx)
	if err != nil {
		return err
	}
	for _, r := range reviewers {
		key, err := m.Here.Box.Open(ReviewerLabel(r.WorkspaceID), r.KeyEnc)
		if err != nil {
			return err
		}
		if err := m.q.SetReviewer(ctx, db.SetReviewerParams{
			WorkspaceID: r.WorkspaceID, Tool: r.Tool, Provider: r.Provider, Model: r.Model, KeyEnc: m.From.Box.Seal(ReviewerLabel(r.WorkspaceID), key), Focus: r.Focus,
			Minutes: r.Minutes, BudgetUsd: r.BudgetUsd, Daily: r.Daily,
		}); err != nil {
			return err
		}
	}
	return nil
}

// keepCertificate takes the one that the panel answers with here, so that it is renewed.
func (m *Move) keepCertificate(ctx context.Context) error {
	panel, err := AppliedPanel(ctx, m.Here.Store)
	if err != nil || panel.Certificate == "" {
		return err
	}
	cert, err := m.Here.GetCertificateByName(ctx, panel.Certificate)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	key, err := m.Here.Box.Open(CertificateKeyLabel(cert.Name), cert.KeyEnc)
	if err != nil {
		return err
	}
	sealed := m.From.Box.Seal(CertificateKeyLabel(cert.Name), key)
	there, err := m.q.GetCertificateByName(ctx, cert.Name)
	if errors.Is(err, sql.ErrNoRows) {
		there, err = m.q.CreateCertificate(ctx, db.CreateCertificateParams{
			Name: cert.Name, Domains: cert.Domains, Kind: cert.Kind, Challenge: cert.Challenge, RenewAt: cert.RenewAt, ChainPem: cert.ChainPem, KeyEnc: sealed, CreatedAt: cert.CreatedAt,
		})
	} else if err == nil {
		err = m.q.SetCertificateFiles(ctx, db.SetCertificateFilesParams{ChainPem: cert.ChainPem, KeyEnc: sealed, ID: there.ID})
	}
	if err != nil {
		return err
	}
	return m.q.SetCertificateInstalled(ctx, db.SetCertificateInstalledParams{
		Domains: cert.Domains, Issuer: cert.Issuer, NotBefore: cert.NotBefore, NotAfter: cert.NotAfter, RenewAt: cert.RenewAt, ID: there.ID,
	})
}

// notRebuilt are parts of the server's own protection, which stays as it is here.
var notRebuilt = []string{"fail2ban", "crowdsec"}

// listComponents adds to those of the other server what the sites and databases need, in case it had lost something.
func (m *Move) listComponents(ctx context.Context) error {
	names := slices.Clone(m.Facts.Backup.Components)
	for item := range m.unfinishedThere { // of a server that wasn't completely set up either
		if name, ok := strings.CutPrefix(item, rebuildComponent+" "); ok {
			names = append(names, name)
		}
	}
	if err := m.q.DeleteRebuildItems(ctx); err != nil {
		return err
	}
	needed, err := m.neededComponents(ctx)
	if err != nil {
		return err
	}
	names = append(names, needed...)
	slices.SortStableFunc(names, func(a, b string) int {
		if a == "ldb" != (b == "ldb") { // it needs a database server
			return map[bool]int{true: 1, false: -1}[a == "ldb"]
		}
		return strings.Compare(a, b)
	})
	for _, name := range slices.Compact(names) {
		if slices.Contains(notRebuilt, name) || slices.Contains(m.Facts.Components, name) {
			continue
		}
		if err := m.q.AddRebuildItem(ctx, db.AddRebuildItemParams{Kind: rebuildComponent, Name: name}); err != nil {
			return err
		}
	}
	return nil
}

func (m *Move) neededComponents(ctx context.Context) (names []string, err error) {
	sites, err := m.q.ListSites(ctx)
	if err != nil {
		return nil, err
	}
	for _, s := range sites {
		if s.State == "trashed" {
			continue
		}
		c, err := siteconf.Parse(s)
		if err != nil {
			return nil, fmt.Errorf("settings of %s: %w", s.Name, err)
		}
		if c.Kind == "php" && c.PhpVersion != "" {
			names = append(names, "php"+c.PhpVersion)
		}
	}
	databases, err := m.q.ListDatabases(ctx)
	if err != nil {
		return nil, err
	}
	for _, d := range databases {
		names = append(names, d.Engine)
	}
	stacks, err := m.q.ListStacks(ctx)
	if err == nil && len(stacks) > 0 {
		names = append(names, "docker")
	}
	return names, err
}

func (m *Move) listSites(ctx context.Context) error {
	sites, err := m.q.ListSites(ctx)
	if err != nil {
		return err
	}
	for _, s := range sites {
		if s.State == "trashed" || m.isHere(rebuildSite, s.Name, m.Facts.Sites) {
			continue
		}
		m.noteHost(rebuildSite, s.Name)
		suspended := s.State == "suspended"
		if m.unfinishedThere[rebuildSite+" "+s.Name] { // its state says nothing yet
			suspended = slices.Contains(m.former.Suspended, s.Name)
		}
		if suspended {
			m.notes.Suspended = append(m.notes.Suspended, s.Name)
		}
		if err := m.parkSite(ctx, s); err != nil {
			return fmt.Errorf("%s: %w", s.Name, err)
		}
	}
	return nil
}

// parkSite gives the site and its databases the state of something that was never on a server.
func (m *Move) parkSite(ctx context.Context, s db.Site) error {
	err := errors.Join(
		m.q.SetSiteState(ctx, db.SetSiteStateParams{State: "pending", ID: s.ID}),
		m.q.SetTrashID(ctx, db.SetTrashIDParams{ID: s.ID}),
		m.q.AddRebuildItem(ctx, db.AddRebuildItemParams{Kind: rebuildSite, Name: s.Name}),
	)
	if err != nil {
		return err
	}
	databases, err := m.q.DatabasesOfSite(ctx, &s.ID)
	if err != nil {
		return err
	}
	for _, d := range databases {
		if err := m.q.SetDatabaseState(ctx, db.SetDatabaseStateParams{State: DatabasePending, ID: d.ID}); err != nil {
			return err
		}
	}
	return nil
}

func (m *Move) listStacks(ctx context.Context) error {
	stacks, err := m.q.ListStacks(ctx)
	if err != nil {
		return err
	}
	for _, s := range stacks {
		if s.State == StackDeleting || m.isHere(rebuildStack, s.Name, m.Facts.Stacks) {
			continue
		}
		m.noteHost(rebuildStack, s.Name)
		running := s.State != StackStopped
		if m.unfinishedThere[rebuildStack+" "+s.Name] {
			running = slices.Contains(m.former.Running, s.Name)
		}
		if running {
			m.notes.Running = append(m.notes.Running, s.Name)
		}
		err := errors.Join(
			m.q.SetStackState(ctx, db.SetStackStateParams{State: StackPending, ID: s.ID}),
			m.q.EnableStackRules(ctx, db.EnableStackRulesParams{Enabled: 0, StackID: &s.ID}), // no open port before something answers there
			m.q.AddRebuildItem(ctx, db.AddRebuildItemParams{Kind: rebuildStack, Name: s.Name}),
		)
		if err != nil {
			return fmt.Errorf("%s: %w", s.Name, err)
		}
	}
	return nil
}

// extensions of PHP versions that an earlier return didn't get to are only in its notes.
func (m *Move) extensions() map[string][]string {
	all := map[string][]string{}
	for _, some := range []map[string][]string{m.former.PHPExtensions, m.Facts.Backup.PHPExtensions} {
		for version, names := range some {
			merged := append(all[version], names...)
			slices.Sort(merged)
			all[version] = slices.Compact(merged)
		}
	}
	return all
}

func (m *Move) saveNotes(ctx context.Context) error {
	raw, err := json.Marshal(m.notes)
	if err != nil {
		return err
	}
	return m.q.SetSetting(ctx, db.SetSettingParams{Key: settingRebuild, Value: string(raw)})
}

// Prepared says what people should know before the exchange and after it.
func (m *Move) Prepared(ctx context.Context) (p panelrestore.Prepared, err error) {
	if p.Taken, err = m.takenOver(ctx); err != nil {
		return p, err
	}
	p.Advice, err = m.advice(ctx)
	return p, err
}

// advice names what the panel can't do by itself, one sentence each.
func (m *Move) advice(ctx context.Context) (lines []string, err error) {
	lines = []string{"This panel lists the older backups of the other server but never deletes them. Delete them at the targets when nobody needs them any more."}
	databases, err := m.From.ListDatabases(ctx)
	if err != nil {
		return nil, err
	}
	for _, d := range databases {
		if d.SiteID == nil {
			lines = append(lines, fmt.Sprintf("The database %s belongs to no site, so no backup has it.", d.Name))
		}
	}
	targets, err := m.From.ListBackupTargets(ctx)
	if err != nil {
		return nil, err
	}
	for _, t := range targets {
		if name, ok := strings.CutPrefix(t.Repository, "local:"); ok && !strings.Contains(name, "/") {
			lines = append(lines, fmt.Sprintf("The backup target %s was a folder on the old server. If this server lacks it, copy it to /var/lib/bulwarkcp-backups/%s first.", t.Name, name))
		}
	}
	old, err := m.From.ListSites(ctx)
	if err != nil {
		return nil, err
	}
	for _, name := range m.Facts.Sites {
		if !slices.ContainsFunc(old, func(s db.Site) bool { return s.Name == name }) {
			lines = append(lines, fmt.Sprintf("The site %s is on this server, but the backup doesn't know it. It goes on without the panel.", name))
		}
	}
	return lines, nil
}

// CheckKey fails unless the key belongs to the database. A panel that made a backup has at least the password of its repository.
func (c PanelCopy) CheckKey(ctx context.Context) error {
	plan, err := c.GetPanelBackupPlan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return errors.New("this is not the database of a panel with backups")
	}
	if err != nil {
		return err
	}
	if _, err := c.Box.Open(panelPasswordLabel, plan.PasswordEnc); err != nil {
		return fmt.Errorf("the key in this backup doesn't open its database: %w", err)
	}
	targets, err := c.ListBackupTargets(ctx)
	if err != nil {
		return err
	}
	for _, t := range targets {
		if _, err := OpenTarget(c.Box, t); err != nil {
			return fmt.Errorf("the key in this backup doesn't open its database (target %s): %w", t.Name, err)
		}
	}
	return nil
}
