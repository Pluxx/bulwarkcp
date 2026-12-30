package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/store/db"
)

// alertPages finds the page where the cause of an alert is fixed. It works from the key, so alerts of older versions have one, too.
type alertPages struct {
	s      *Server
	sites  map[string]int64 // by name, loaded when needed
	stacks map[string]int64
}

// of returns "" when the caller can't open the page.
func (p *alertPages) of(ctx context.Context, a db.Alert) (string, error) {
	topic := jobs.TopicOfAlert(a.Key)
	switch topic.Kind {
	case "metric":
		return p.metric(ctx, topic.Object)
	case jobs.ServerTrafficTopic:
		return p.allowed(ctx, "GetMetrics", "/monitoring"), nil
	case "service":
		return p.allowed(ctx, "ControlService", "/system?service="+topic.Object), nil
	case "reboot":
		return p.allowed(ctx, "GetSystem", "/system"), nil
	case "updates", "php-update":
		return p.allowed(ctx, "UpgradePackages", "/system/updates"), nil
	case "panel-update":
		return p.allowed(ctx, "GetPanelUpdate", "/system/updates"), nil
	case "backup-login":
		return p.allowed(ctx, "StartCloudSignIn", "/backups"), nil
	case "backup-check":
		return p.allowed(ctx, "RunBackupCheck", "/backups/targets"), nil
	case "backup", "backup-second":
		return p.allowed(ctx, "ListBackupTargets", fmt.Sprintf("/backups?site=%d", topic.ID())), nil
	case "stack-update":
		return p.allowed(ctx, "UpdateStackApp", fmt.Sprintf("/docker/%d", topic.ID())), nil
	case "stack-backup":
		return p.allowed(ctx, "GetStackBackupPlan", fmt.Sprintf("/docker/%d?tab=backups", topic.ID())), nil
	case "certificate":
		if a.SiteID == nil {
			return "/certificates", nil
		}
		return fmt.Sprintf("/certificates?site=%d", *a.SiteID), nil
	case "uptime":
		if a.SiteID == nil {
			return "/monitoring/uptime", nil
		}
		return fmt.Sprintf("/sites/%d/logs?log=error", *a.SiteID), nil
	case "wordpress", "wordpress-failed":
		return fmt.Sprintf("/sites/%d", topic.ID()), nil
	case jobs.KnownHolesTopic:
		return p.allowed(ctx, "GetKnownHoles", "/security"), nil
	case "deploy":
		return p.allowed(ctx, "DeploySite", fmt.Sprintf("/sites/%d/deploy", topic.ID())), nil
	case "wordpress-holes":
		return p.allowed(ctx, "GetWordPressHoles", "/security#wordpress-holes"), nil
	case jobs.SiteErrorsTopic:
		return p.allowed(ctx, "ListSiteErrors", fmt.Sprintf("/sites/%d/logs?tab=errors", topic.ID())), nil
	case "cron":
		if a.SiteID == nil {
			return "", nil
		}
		return p.allowed(ctx, "ListCron", fmt.Sprintf("/sites/%d/cron", *a.SiteID)), nil
	case "stack-health":
		return p.allowed(ctx, "ListStacks", fmt.Sprintf("/docker/%d", topic.ID())), nil
	case "disk-forecast":
		return p.allowed(ctx, "GetMetrics", "/monitoring"), nil
	case "domain-expiry":
		return p.allowed(ctx, "GetDomainExpiry", "/certificates"), nil
	case "customer-storage":
		return p.allowed(ctx, "ListUsers", "/users"), nil
	case "sign-in", jobs.NewBrowserTopic:
		if topic.ID() == who(ctx).User.ID {
			return "/account", nil
		}
		return p.allowed(ctx, "ListUsers", "/users"), nil
	case "pack":
		return p.allowed(ctx, "ListPacks", "/system/components"), nil
	case "disk":
		return p.allowed(ctx, "ListDiskHealth", "/monitoring/disks"), nil
	case "mail", "mail-limit":
		return p.allowed(ctx, "GetMail", "/system/mail"), nil
	case "quota":
		return p.allowed(ctx, "GetQuota", "/system/storage-limits"), nil
	case "logcheck":
		return p.allowed(ctx, "GetLogCheck", "/monitoring/log-check"), nil
	case "changeset":
		return p.change(ctx, topic.ID())
	}
	return "", nil
}

func (p *alertPages) allowed(ctx context.Context, operation, page string) string {
	if !p.s.may(ctx, operation) {
		return ""
	}
	return page
}

// change opens the set that runs out first.
func (p *alertPages) change(ctx context.Context, userID int64) (string, error) {
	page := p.allowed(ctx, "ListChangeSets", "/agents")
	if page == "" {
		return "", nil
	}
	id, err := p.s.Store.NextChangeSet(ctx, db.NextChangeSetParams{UserID: userID, ExpiresAt: time.Now().Unix()})
	if errors.Is(err, sql.ErrNoRows) {
		return page, nil
	}
	if err != nil {
		return "", err
	}
	row, err := p.s.Store.GetChangeSet(ctx, id)
	if err != nil || !maySeeChange(who(ctx), row.ChangeSet) {
		return page, err
	}
	return fmt.Sprintf("%s?change=%d", page, id), err
}

// busyMetrics are those whose cause is a program.
var busyMetrics = []string{"memory.used", "memory.oom_kills", "swap.", "cpu.used", "pressure."}

func (p *alertPages) metric(ctx context.Context, id string) (string, error) {
	if name, ok := metricOwner(id, "site."); ok {
		siteID, err := p.siteID(ctx, name)
		if err != nil || siteID == 0 {
			return "", err
		}
		return p.allowed(ctx, "GetSite", fmt.Sprintf("/sites/%d/settings", siteID)), nil
	}
	if name, ok := metricOwner(id, "stack."); ok {
		stackID, err := p.stackID(ctx, name)
		if err != nil || stackID == 0 {
			return "", err
		}
		return p.allowed(ctx, "ListStacks", fmt.Sprintf("/docker/%d", stackID)), nil
	}
	if strings.HasPrefix(id, "service.") {
		return p.allowed(ctx, "ControlService", "/system"), nil
	}
	for _, prefix := range busyMetrics {
		if strings.HasPrefix(id, prefix) {
			return p.allowed(ctx, "ListProcesses", "/system/processes"), nil
		}
	}
	return p.allowed(ctx, "GetMetrics", "/monitoring"), nil
}

// metricOwner takes "shop" out of "site.shop.oom_kills". Names have no dots.
func metricOwner(id, group string) (string, bool) {
	rest, ok := strings.CutPrefix(id, group)
	if !ok {
		return "", false
	}
	name, _, ok := strings.Cut(rest, ".")
	return name, ok
}

func (p *alertPages) siteID(ctx context.Context, name string) (int64, error) {
	if p.sites == nil {
		rows, err := p.s.Store.ListSites(ctx)
		if err != nil {
			return 0, err
		}
		p.sites = map[string]int64{}
		for _, site := range rows {
			if site.State != "trashed" && who(ctx).CanSite(site.ID) {
				p.sites[site.Name] = site.ID
			}
		}
	}
	return p.sites[name], nil
}

func (p *alertPages) stackID(ctx context.Context, name string) (int64, error) {
	if p.stacks == nil {
		rows, err := p.s.Store.ListStacks(ctx)
		if err != nil {
			return 0, err
		}
		p.stacks = map[string]int64{}
		for _, stack := range rows {
			p.stacks[stack.Name] = stack.ID
		}
	}
	return p.stacks[name], nil
}
