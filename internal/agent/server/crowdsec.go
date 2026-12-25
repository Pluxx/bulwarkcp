package server

import (
	"context"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strings"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/fsx"
	"bulwarkcp/internal/agent/logcount"
	"bulwarkcp/internal/agent/validate"
)

const (
	crowdsecSource      = "/etc/crowdsec/bulwarkcp/ssh.yaml"
	crowdsecBouncerUnit = "crowdsec-firewall-bouncer.service"
)

// crowdsecFiles are read on top of the package's own files, which an update may write again.
//
// The log sources replace those of CrowdSec's setup: files in which others can choose the text. Every local user can write to
// syslog under the name of sshd, and the client names itself in the logs of nginx, MariaDB and PostgreSQL, whose parsers aren't
// strict enough. A forged line gets any address banned. See logcount.SSHEntries for what counts instead.
//
// The API moves to a port that no site or stack can answer from: a false one would receive the keys and could hand out bans.
// Nothing needs its metrics and its profiler, which would listen for every local user.
func crowdsecFiles() map[string]string {
	api := fmt.Sprintf("127.0.0.1:%d", validate.CrowdSecPort)
	const head = "# Managed by BulwarkCP\n"
	return map[string]string{
		"/etc/crowdsec/config.yaml.local": head + `crowdsec_service:
  acquisition_path: ""
  acquisition_dir: /etc/crowdsec/bulwarkcp
api:
  server:
    listen_uri: ` + api + `
prometheus:
  enabled: false
pprof:
  enabled: false
`,
		"/etc/crowdsec/local_api_credentials.yaml.local":              head + "url: http://" + api + "/\n",
		"/etc/crowdsec/bouncers/crowdsec-firewall-bouncer.yaml.local": head + "api_url: http://" + api + "/\n",
		crowdsecSource: head + `source: journalctl
journalctl_filter:
  - ` + strings.Join(logcount.SSHEntries, "\n  - ") + `
labels:
  type: syslog
`,
	}
}

// crowdsecOwn is an exception next to the one for private networks, see installCrowdSecRules.
const crowdsecOwn = "/etc/crowdsec/parsers/s02-enrich/bulwarkcp-own-addresses.yaml"

func crowdsecTrust(own []netip.Addr) string {
	return `# Managed by BulwarkCP
name: bulwarkcp/own-addresses
description: "Addresses of this server"
whitelist:
  reason: "address of this server"
  ip:
    - "127.0.0.1"
    - "::1"
` + joinAddresses(own, `    - "`, "\"\n")
}

// installCrowdSecRules adds what recognizes attacks on SSH, and the exception for private networks. CrowdSec's own setup leaves
// that out as soon as it finds a log source of somebody else, and without a rule CrowdSec runs but sees nothing.
func installCrowdSecRules(ctx context.Context) (installed bool, err error) {
	for _, item := range []struct{ kind, name, file string }{
		{"collections", "crowdsecurity/linux", "/etc/crowdsec/collections/linux.yaml"}, // with those for sshd
		{"parsers", "crowdsecurity/whitelists", "/etc/crowdsec/parsers/s02-enrich/whitelists.yaml"},
	} {
		if exists(item.file) {
			continue
		}
		if _, err := exec.Host(ctx, exec.Cmd{Bin: exec.Cscli, Args: []string{item.kind, "install", item.name}, Log: logLines(ctx)}); err != nil {
			return installed, fmt.Errorf("install the rules %s: %w", item.name, err)
		}
		if !exists(item.file) {
			return installed, fmt.Errorf("the rules %s are missing after their installation", item.name)
		}
		installed = true
	}
	own, err := ownAddresses(ctx)
	if err != nil {
		return installed, err
	}
	changed, err := trustOwnAddresses(crowdsecOwn, crowdsecTrust(own))
	return installed || changed, err
}

// writeFiles reports whether one of them changed.
func writeFiles(tx *fsx.Txn, files map[string]string) (changed bool, err error) {
	for path, text := range files {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return changed, err
		}
		written, err := tx.Write(path, []byte(text), 0o600, 0)
		if err != nil {
			return changed, err
		}
		changed = changed || written
	}
	return changed, nil
}

// reserveCrowdSecPort loads the rules for local ports before CrowdSec starts for the first time, so there is no moment in
// which a site could answer in its place.
func (a *Agent) reserveCrowdSecPort(ctx context.Context) error {
	unlock, err := a.lockLocalPorts(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	if err := syncLocalPorts(ctx, ""); err != nil {
		return err
	}
	return portTaken("crowdsec")
}

// setupCrowdSec brings the settings of a CrowdSec that the panel installed up to date after an upgrade.
func setupCrowdSec(ctx context.Context) error {
	if !exists(crowdsecSource) {
		return nil
	}
	var tx fsx.Txn
	changed, err := writeFiles(&tx, crowdsecFiles())
	if err != nil {
		return fmt.Errorf("%w (undo: %w)", err, tx.Rollback())
	}
	tx.Commit()
	installed, err := installCrowdSecRules(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "CrowdSec recognizes no attacks yet; install it again in the panel: %v\n", err)
	}
	if !changed && !installed {
		return nil
	}
	// Neither a site that sits on the port nor a missing network may stop the upgrade of the panel.
	if err := systemctl(ctx, "try-restart", "--", "crowdsec.service", crowdsecBouncerUnit); err != nil {
		fmt.Fprintf(os.Stderr, "CrowdSec did not start with its new settings: %v\n", err)
		if err := portTaken("crowdsec"); err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
	}
	return nil
}
