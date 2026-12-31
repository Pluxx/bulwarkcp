package jobs

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"bulwarkcp/internal/siteconf"
	"bulwarkcp/internal/sshports"
	"bulwarkcp/internal/store/db"
	"bulwarkcp/internal/vpn"
)

// PortOwner finds the first of these ports that another stack or a site's app uses. The owner is "" when all are free.
func PortOwner(ctx context.Context, q *db.Queries, stackID int64, ports []StackPort) (taken StackPort, owner string, err error) {
	type key struct {
		port     int
		protocol string
	}
	used := map[key]string{}
	for _, port := range sshports.Read() {
		used[key{port, "tcp"}], used[key{port, "udp"}] = sshports.Owner, sshports.Owner
	}
	if port, err := VPNPort(ctx, q); err != nil {
		return taken, "", err
	} else if port != 0 {
		used[key{port, "tcp"}], used[key{port, "udp"}] = vpn.Owner, vpn.Owner
	}
	stacks, err := q.ListStacks(ctx)
	if err != nil {
		return taken, "", err
	}
	for _, other := range stacks {
		if other.ID == stackID {
			continue
		}
		var reserved []StackPort // with those that an update is about to give up
		if err := json.Unmarshal([]byte(other.Ports), &reserved); err != nil {
			return taken, "", fmt.Errorf("stored ports of %s: %w", other.Name, err)
		}
		for _, p := range reserved {
			used[key{p.Port, p.Protocol}] = "the stack " + other.Name
		}
	}
	sites, err := q.ListSites(ctx)
	if err != nil {
		return taken, "", err
	}
	for _, site := range sites {
		c, err := siteconf.Parse(site)
		if err != nil {
			return taken, "", err
		}
		if c.Port > 0 && c.Kind == "app" { // a proxy only points at a port, often that of a stack
			used[key{c.Port, "tcp"}] = "the site " + site.Name
		}
	}
	for _, p := range ports {
		if owner := used[key{p.Port, p.Protocol}]; owner != "" && p.Port != 0 { // 0: Docker picks it
			return p, owner, nil
		}
	}
	return taken, "", nil
}

// WithReleasing adds the ports of another version of the stack to its own, so that nobody takes them before it is clear which stays.
func WithReleasing(own, others []StackPort) []StackPort {
	all := slices.Clone(own)
	for _, p := range others {
		if !slices.ContainsFunc(own, func(o StackPort) bool { return o.Port == p.Port && o.Protocol == p.Protocol }) {
			p.Releasing, p.Open = true, false
			all = append(all, p)
		}
	}
	return all
}
