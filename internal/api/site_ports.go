package api

import (
	"context"
	"net/http"
	"slices"

	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/siteconf"
	"bulwarkcp/internal/sshports"
	"bulwarkcp/internal/store/db"
	"bulwarkcp/internal/vpn"
)

// takenPorts lists the TCP ports that other sites' apps, stacks and the panel listen on, with their owners.
func takenPorts(ctx context.Context, q *db.Queries, exceptSite int64) (map[int]string, error) {
	taken := map[int]string{}
	for _, s := range validate.ServicePorts {
		taken[s.Port] = s.Owner
	}
	for _, port := range sshports.Read() {
		taken[port] = sshports.Owner
	}
	if port, err := jobs.VPNPort(ctx, q); err != nil {
		return nil, err
	} else if port != 0 {
		taken[port] = vpn.Owner
	}
	stacks, err := q.ListStacks(ctx)
	if err != nil {
		return nil, err
	}
	for _, stack := range stacks {
		for _, p := range fromJSON[[]jobs.StackPort](stack.Ports) {
			if p.Protocol == "tcp" {
				taken[p.Port] = "the stack " + stack.Name
			}
		}
	}
	sites, err := q.ListSites(ctx)
	if err != nil {
		return nil, err
	}
	for _, site := range sites {
		c, err := siteconf.Parse(site)
		if err != nil {
			return nil, err
		}
		if site.ID != exceptSite && c.Kind == "app" && c.Port > 0 {
			taken[c.Port] = "the site " + site.Name
		}
	}
	return taken, nil
}

// checkSitePort keeps an app off ports in use, and a proxy off the programs of the server, which must never become public.
func checkSitePort(ctx context.Context, q *db.Queries, siteID int64, c apigen.SiteConfig) error {
	if s, ok := validate.ServicePortIn(c.Port, c.Port); ok && c.Kind == "proxy" {
		if s.Port == panelPort {
			return badInput("port", "Port %d belongs to the panel. Publish the panel under Settings, Access instead.", c.Port)
		}
		return badInput("port", "Port %d belongs to %s, which must not become a public site.", c.Port, s.Owner)
	}
	if c.Kind == "proxy" && slices.Contains(sshports.Read(), c.Port) {
		return badInput("port", "Port %d belongs to %s, which must not become a public site.", c.Port, sshports.Owner)
	}
	if c.Kind != "app" {
		return nil
	}
	taken, err := takenPorts(ctx, q, siteID)
	if err != nil {
		return err
	}
	if owner, ok := taken[c.Port]; ok {
		return badInput("port", "Port %d is already used by %s. Choose another one.", c.Port, owner)
	}
	return nil
}

// unrestricted is true for admins themselves, not for an agent or an approval that acts with a part of their rights.
func unrestricted(ctx context.Context) bool { return who(ctx).AllSites() && !who(ctx).Restricted() }

// checkProxyTarget: any program on the server may listen on the port, also an app of a site the person has no access to.
func checkProxyTarget(ctx context.Context, site db.Site, next apigen.SiteConfig) error {
	if next.Kind != "proxy" || unrestricted(ctx) {
		return nil
	}
	old, err := siteconf.Parse(site)
	if err != nil {
		return err
	}
	if old.Kind != "proxy" || old.Port != next.Port {
		return problem(http.StatusForbidden, "forbidden", "Only an administrator can choose where a proxy leads.")
	}
	return nil
}

// freeSitePort finds a port for a copy of an app, starting after the original's.
func freeSitePort(ctx context.Context, q *db.Queries, after int) (int, error) {
	taken, err := takenPorts(ctx, q, 0)
	if err != nil {
		return 0, err
	}
	for port := max(after, firstUserPort) + 1; port <= 65535; port++ {
		if _, used := taken[port]; !used {
			return port, nil
		}
	}
	return 0, badInput("port", "There is no free port left.")
}
