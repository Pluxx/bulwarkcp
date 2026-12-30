package jobs

import (
	"context"
	"errors"
	"strings"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/events"
)

// Keys of the settings table. The hostname is what the panel answers to now; the wanted one replaces it once it works.
const (
	SettingHostname       = "hostname"
	SettingHostnameWanted = "hostname_wanted"
	SettingPanelIPs       = "panel_ips"
	// SettingSetupIPs is the list that setup-link made, only until the first account is complete.
	SettingSetupIPs    = "panel_ips_setup"
	SettingACMEEmail   = "acme_email"
	SettingACMEStaging = "acme_staging"
	// SettingCertificatesOff is "1" while sites get no certificate by themselves. Those that work are still renewed.
	SettingCertificatesOff = "certificates_off"
	SettingAutoUpdates     = "auto_security_updates"
	SettingReport          = "report"
	SettingOptional2FA     = "second_factor_optional"
	SettingConfirmActions  = "confirm_actions" // "0": off
	SettingServerIPs       = "server_ips"
	// SettingBackUpFirst is "1" when deploys, rollbacks and pushes of staging sites save a backup before they change a site.
	SettingBackUpFirst  = "back_up_first"
	SettingSignInAlerts = "sign_in_alerts" // "0": off
	SystemLock          = "system"
)

const updatesFailed = "updates:failed"

type UpgradeArgs struct {
	SecurityOnly bool `json:"security_only"`
}

func UpgradeSpec(securityOnly bool) Spec {
	title := "Install updates"
	if securityOnly {
		title = "Install security updates"
	}
	return Spec{Kind: "system.upgrade", Title: title, Lock: SystemLock, Args: UpgradeArgs{SecurityOnly: securityOnly}}
}

func ComponentSpec(name string) Spec {
	return Spec{Kind: "component.install", Title: "Install " + name, Lock: SystemLock, Args: ops.ComponentInstallIn{Component: name}}
}

func PHPExtensionSpec(in ops.PHPExtensionIn) Spec {
	title := "Install the extension " + in.Name + " for PHP " + in.PHP
	if !in.Installed {
		title = "Remove the extension " + in.Name + " from PHP " + in.PHP
	}
	return Spec{Kind: "php.extension", Title: title, Lock: SystemLock, Args: in}
}

func ServiceSpec(service, action string) Spec {
	return Spec{Kind: "service.control", Title: action + " " + service, Lock: SystemLock, Args: ops.ServiceControlIn{Service: service, Action: action}}
}

func systemChanged(ctx context.Context, r *Run) error {
	return events.Publish(ctx, r.Store, events.Event{Type: "system", Data: map[string]any{}})
}

// autoUpdate follows each look for updates. It starts a job only when there is something to install, or when a site still runs
// the PHP that another program, such as the system's own unattended-upgrades, has replaced.
func autoUpdate(ctx context.Context, d *Deps, u Updates) error {
	on, err := d.Store.Setting(ctx, SettingAutoUpdates)
	if err != nil || on != "1" {
		return err
	}
	if u.Security == 0 {
		info, err := d.Agent.SystemInfo(ops.WithActor(ctx, "system"), ops.SystemInfoIn{})
		if err != nil || len(info.SitesToRestart) == 0 {
			return err
		}
	}
	spec := UpgradeSpec(true)
	spec.Actor = "system"
	return enqueueAndWake(ctx, d, spec)
}

func upgrade(ctx context.Context, r *Run, a UpgradeArgs) error {
	res, err := r.Agent.PackageUpgrade(ctx, ops.PackageUpgradeIn{SecurityOnly: a.SecurityOnly})
	if err != nil {
		if ctx.Err() != nil {
			return err
		}
		return errors.Join(err, RaiseAlert(ctx, r.Deps, Alert{Key: updatesFailed, Severity: "critical", Title: "Updates could not be installed",
			Detail: "The server may still have holes that are known. The log of the job says more. Reason: " + outsideReason(err)}))
	}
	broken := len(res.SitesFailed) > 0
	if broken {
		err = RaiseAlert(ctx, r.Deps, Alert{Key: updatesFailed, Severity: "critical", Title: "PHP did not start again after an update",
			Detail: "Sites: " + strings.Join(res.SitesFailed, ", ") + ". The log of the job says more."})
	} else {
		err = ClearAlert(ctx, r.Deps, updatesFailed)
	}
	for _, u := range res.PHP {
		r.Printf("PHP %s: %s to %s", u.PHP, shortVersion(u, u.From), shortVersion(u, u.To))
		err = errors.Join(err, watchPHP(ctx, r.Deps, u, time.Now(), broken))
	}
	if _, countErr := countUpdates(ctx, r, false); countErr != nil {
		return errors.Join(err, countErr)
	}
	return errors.Join(err, systemChanged(ctx, r))
}

func init() {
	Handle("system.upgrade", upgrade)
	Handle("component.install", func(ctx context.Context, r *Run, a ops.ComponentInstallIn) error {
		if _, err := r.Agent.ComponentInstall(ctx, a); err != nil {
			return err
		}
		return systemChanged(ctx, r)
	})
	Handle("php.extension", func(ctx context.Context, r *Run, a ops.PHPExtensionIn) error {
		_, err := r.Agent.PHPExtension(ctx, a)
		return errors.Join(err, systemChanged(ctx, r))
	})
	Handle("service.control", func(ctx context.Context, r *Run, a ops.ServiceControlIn) error {
		if _, err := r.Agent.ServiceControl(ctx, a); err != nil {
			return err
		}
		return systemChanged(ctx, r)
	})
}
