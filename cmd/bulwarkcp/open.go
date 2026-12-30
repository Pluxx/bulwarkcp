package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"bulwarkcp/internal/acme"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/store/db"
)

// openTime covers the certificate, for which Let's Encrypt visits this server.
const openTime = 3 * time.Minute

// sshSession is the connection somebody works through: where they are, and the address of this server they used.
type sshSession struct{ client, server netip.Addr }

// currentSSH needs root: sudo drops the variable, so the programs that started this one are asked as well.
func currentSSH() sshSession {
	if s, ok := parseSSH(os.Getenv("SSH_CONNECTION")); ok {
		return s
	}
	for pid := os.Getppid(); pid > 1; pid = parentOf(pid) {
		environment, _ := os.ReadFile(fmt.Sprintf("/proc/%d/environ", pid))
		for entry := range bytes.SplitSeq(environment, []byte{0}) {
			if value, found := strings.CutPrefix(string(entry), "SSH_CONNECTION="); found {
				s, _ := parseSSH(value)
				return s
			}
		}
	}
	return sshSession{}
}

// parentOf reads "pid (name) state parent …"; the name may hold spaces and brackets.
func parentOf(pid int) int {
	stat, _ := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	fields := strings.Fields(string(stat[bytes.LastIndexByte(stat, ')')+1:]))
	if len(fields) < 2 {
		return 0
	}
	parent, _ := strconv.Atoi(fields[1])
	return parent
}

// parseSSH reads "client port server port".
func parseSSH(text string) (s sshSession, ok bool) {
	fields := strings.Fields(text)
	if len(fields) != 4 {
		return s, false
	}
	client, clientErr := netip.ParseAddr(fields[0])
	server, serverErr := netip.ParseAddr(fields[2])
	if clientErr != nil || serverErr != nil {
		return s, false
	}
	return sshSession{client.Unmap(), server.Unmap()}, true
}

// public is false in a home or cloud network, where the address of this server leads nowhere from outside.
func (s sshSession) public() bool {
	return s.client.IsValid() && s.server.IsValid() && s.server.Zone() == "" && s.client.Zone() == "" && acme.Public(s.server) && acme.Public(s.client)
}

// source is who may open the panel. IPv6 devices change the second half of their address by themselves.
func (s sshSession) source() string {
	if s.client.Is4() {
		return s.client.String()
	}
	return netip.PrefixFrom(s.client, 64).Masked().String()
}

// openForFirstOwner makes a new panel reachable at the address of this server, only for whoever is signed in over SSH. A panel
// with accounts stays as its owners set it.
func openForFirstOwner(ctx context.Context, p *panel) error {
	users, err := p.st.CountUsers(ctx)
	if err != nil || users > 0 || !p.ssh.public() {
		return err
	}
	address, source := p.ssh.server.String(), p.ssh.source()
	now, err := jobs.AppliedPanel(ctx, p.st)
	if err != nil || (now.Hostname != "" && now.Hostname != address) {
		return err
	}
	if now.Hostname == "" {
		now.AllowIPs = nil // left from an address that was given up
	}
	if slices.Contains(now.AllowIPs, source) {
		return nil
	}
	// Asked again from another place: the earlier one may stay.
	sources := append(slices.Clone(now.AllowIPs), source)
	fmt.Fprintf(os.Stderr, "Opening the panel at %s for %s. This takes up to a minute …\n", address, source)
	fmt.Fprintln(os.Stderr, "The limit ends when your account is complete; from then on, password and second factor protect the panel.")
	if err := applyAddress(ctx, p, address, sources, true); err != nil {
		if undo := goBack(context.WithoutCancel(ctx), p, now); undo != nil {
			return errors.Join(err, undo)
		}
		fmt.Fprintf(os.Stderr, "That failed, so the panel stays as it was: %v\nPorts 80 and 443 must be open, also in the firewall of your provider.\n\n", message(err))
		return nil
	}
	return p.audit(ctx, "panel-open", address+" for "+source)
}

func applyAddress(ctx context.Context, p *panel, address string, sources []string, setup bool) error {
	ctx, cancel := context.WithTimeout(ctx, openTime)
	defer cancel()
	id, err := wantAddress(ctx, p, address, sources, setup)
	if err != nil {
		return err
	}
	for {
		job, err := p.st.GetJob(ctx, id)
		if err != nil {
			return err
		}
		if job.FinishedAt > 0 {
			if job.State != "done" {
				return errors.New(job.Error)
			}
			return nil
		}
		select {
		case <-ctx.Done():
			return errors.New("it took too long")
		case <-time.After(500 * time.Millisecond):
		}
	}
}

// goBack to a panel without an address also deletes the certificate that didn't work out, so that it isn't tried again later.
func goBack(ctx context.Context, p *panel, before jobs.PanelTarget) error {
	_, err := wantAddress(ctx, p, before.Hostname, append([]string{}, before.AllowIPs...), true)
	return err
}

// wantAddress remembers with setup that the list is only for the time until there is an account.
func wantAddress(ctx context.Context, p *panel, address string, sources []string, setup bool) (id int64, err error) {
	title := "Open the panel at " + address
	if address == "" {
		title = "Make the panel local only"
	}
	list, err := json.Marshal(sources)
	if err != nil {
		return 0, err
	}
	limit := ""
	if setup && len(sources) > 0 {
		limit = string(list)
	}
	err = p.st.Tx(ctx, func(q *db.Queries) error {
		for key, value := range map[string]string{jobs.SettingHostnameWanted: address, jobs.SettingPanelIPs: string(list), jobs.SettingSetupIPs: limit} {
			if err := q.SetSetting(ctx, db.SetSettingParams{Key: key, Value: value}); err != nil {
				return err
			}
		}
		spec := jobs.ApplyPanelSpec(title)
		spec.Actor = commandLine
		id, err = jobs.Enqueue(ctx, q, p.box, spec)
		return err
	})
	if err == nil {
		jobs.Wake()
	}
	return id, err
}
