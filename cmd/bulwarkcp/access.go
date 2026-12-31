package main

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"strings"

	"bulwarkcp/internal/jobs"
)

func changeAccess(ctx context.Context, p *panel, args []string) error {
	now, err := jobs.AppliedPanel(ctx, p.st)
	if err != nil {
		return err
	}
	if now.Hostname == "" {
		return errors.New("the panel has no address of its own, so it opens only through an SSH tunnel")
	}
	if len(args) > 0 {
		if now.AllowIPs, err = accessList(args); err != nil {
			return err
		}
		if inside, err := jobs.InsideVPN(ctx, p.st.Queries, now.AllowIPs); err != nil {
			return err
		} else if inside != "" {
			return fmt.Errorf("%s belongs to the VPN: its devices open the panel through the switch on the page of the VPN", inside)
		}
		if err := applyAddress(ctx, p, now.Hostname, now.AllowIPs, false); err != nil {
			return err
		}
		if err := p.audit(ctx, "panel-access", strings.Join(now.AllowIPs, " ")); err != nil {
			return err
		}
	}
	fmt.Printf("%s opens for: %s\n", jobs.PanelURL(now.Hostname), strings.Join(now.AllowIPs, ", "))
	return nil
}

func accessList(args []string) ([]string, error) {
	if len(args) == 1 && args[0] == "everyone" {
		return jobs.Everyone(), nil
	}
	var out []string
	for _, text := range args {
		if network, err := netip.ParsePrefix(text); err == nil {
			out = append(out, network.Masked().String())
		} else if address, err := netip.ParseAddr(text); err == nil && address.Zone() == "" {
			out = append(out, address.Unmap().String())
		} else {
			return nil, fmt.Errorf("%q is neither \"everyone\" nor an address or network such as 203.0.113.0/24", text)
		}
	}
	return out, nil
}
