package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"slices"
	"strings"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/siteops"
)

func init() { Helpers["own-addresses"] = printOwnAddresses }

const maxOwnAddresses = 256

// ownAddresses lists the addresses of this server that others can reach. The agent has no network of its own and so can't see them.
func ownAddresses(ctx context.Context, props ...string) (out []netip.Addr, err error) {
	stdout := limitedBuffer{max: 64 << 10}
	props = append([]string{"DynamicUser=yes", "ProtectSystem=strict", "ProtectHome=yes", "NoNewPrivileges=yes", "CapabilityBoundingSet=",
		"RestrictAddressFamilies=AF_NETLINK"}, props...)
	if _, err := exec.Host(ctx, exec.Cmd{Bin: exec.Self, Args: []string{"own-addresses"}, Stdout: &stdout}, props...); err != nil {
		return nil, fmt.Errorf("list the addresses of this server: %w", err)
	}
	if out, err = parseOwnAddresses(stdout.Bytes()); err != nil {
		return nil, fmt.Errorf("list the addresses of this server: %w", err)
	}
	return out, nil
}

// parseOwnAddresses refuses zones, which are free text: the addresses go into the settings of other programs.
func parseOwnAddresses(answer []byte) (out []netip.Addr, err error) {
	if err := json.Unmarshal(answer, &out); err != nil {
		return nil, err
	}
	for _, a := range out {
		if !a.IsValid() || a.Zone() != "" {
			return nil, fmt.Errorf("%q is not a plain address", a)
		}
	}
	return out, nil
}

// whenOnline makes a unit wait until the network is up, which at the start of the server is later than the agent.
var whenOnline = []string{"Wants=network-online.target", "After=network-online.target"}

func printOwnAddresses([]string) error {
	found, err := net.InterfaceAddrs()
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(reachableAddresses(found))
}

// reachableAddresses leaves out what never leaves a network interface. The order is fixed, so that files made of it don't change.
func reachableAddresses(found []net.Addr) []netip.Addr {
	out := []netip.Addr{}
	for _, f := range found {
		n, ok := f.(*net.IPNet)
		if !ok {
			continue
		}
		if a, ok := netip.AddrFromSlice(n.IP); ok && a.Unmap().IsGlobalUnicast() {
			out = append(out, a.Unmap())
		}
	}
	slices.SortFunc(out, netip.Addr.Compare)
	out = slices.Compact(out)
	return out[:min(len(out), maxOwnAddresses)]
}

// nameServers are the DNS servers in resolv.conf.
func nameServers() ([]string, error) {
	text, err := os.ReadFile("/etc/resolv.conf")
	return siteops.Resolvers(string(text)), err
}

func resolverAddresses() ([]netip.Addr, error) {
	servers, err := nameServers()
	if err != nil {
		return nil, err
	}
	var out []netip.Addr
	for _, r := range servers {
		if a, err := netip.ParseAddr(r); err == nil && !a.IsUnspecified() {
			out = append(out, a)
		}
	}
	return out, nil
}

// RefreshAddresses runs when the agent starts: the server may have other addresses or DNS servers than before.
func (a *Agent) RefreshAddresses(ctx context.Context) error {
	packs, crowdsec, fail2ban := slices.ContainsFunc(packNames, needsPackStart), exists(crowdsecSource), exists(fail2banMain)
	if !packs && !crowdsec && !fail2ban {
		return nil
	}
	own, err := ownAddresses(ctx, whenOnline...)
	if err != nil {
		return err
	}
	var errs []error
	if crowdsec {
		errs = append(errs, a.refreshTrust(ctx, "crowdsec", crowdsecOwn, crowdsecTrust(own)))
	}
	if fail2ban {
		errs = append(errs, a.refreshTrust(ctx, "fail2ban", fail2banOwn, fail2banTrust(own)))
	}
	return errors.Join(append(errs, a.startWithPacks(ctx, own))...)
}

func (a *Agent) refreshTrust(ctx context.Context, component, path, text string) error {
	unlock, err := a.locks.lock(ctx, "component:"+component)
	if err != nil {
		return err
	}
	defer unlock()
	changed, err := trustOwnAddresses(path, text)
	if err != nil || !changed {
		return err
	}
	return systemctl(ctx, "try-restart", "--", component+".service")
}

func joinAddresses(list []netip.Addr, before, after string) string {
	var out strings.Builder
	for _, a := range list {
		out.WriteString(before + a.String() + after)
	}
	return out.String()
}
