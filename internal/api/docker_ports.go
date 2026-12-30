package api

import (
	"cmp"
	"context"
	"maps"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/recipes"
	"bulwarkcp/internal/store/db"
)

const (
	firstUserPort = 1024
	panelPort     = validate.PanelPort
)

type portKey struct {
	port     int
	protocol string
}

// inputPorts checks what the form says about ports.
func inputPorts(in []apigen.StackPort) (map[portKey]apigen.StackPort, error) {
	out := map[portKey]apigen.StackPort{}
	for _, p := range in {
		if p.Port == 0 { // Docker picks it, so there is nothing to choose
			continue
		}
		key := portKey{p.Port, string(p.Protocol)}
		if _, twice := out[key]; twice {
			return nil, badInput("ports", "Port %d is listed twice.", p.Port)
		}
		if p.Protocol != "tcp" && p.Protocol != "udp" {
			return nil, badInput("ports", "Choose TCP or UDP for port %d.", p.Port)
		}
		for _, source := range deref(p.Sources) {
			if validate.CIDR(source) != nil {
				return nil, badInput("ports", "%q is not an IP address or network such as 203.0.113.0/24.", source)
			}
		}
		out[key] = p
	}
	return out, nil
}

// storedPort joins the fixed facts of a port with the user's firewall choices. A loopback port is never opened.
func storedPort(key portKey, container int, loopback bool, choice apigen.StackPort) jobs.StackPort {
	return jobs.StackPort{
		Port: key.port, ContainerPort: container, Protocol: key.protocol, HTTP: loopback || choice.HTTP,
		Open: choice.Open && !loopback && !choice.HTTP, Sources: deref(choice.Sources),
	}
}

// recipeHostPorts maps the form's ports to the recipe's port ids by the port inside the container.
func recipeHostPorts(r recipes.Recipe, in []apigen.StackPort) (map[string]int, error) {
	ids := map[string]int{}
	for _, p := range r.Ports {
		for _, given := range in {
			if string(given.Protocol) == p.Protocol && given.ContainerPort == p.Container {
				ids[p.ID] = given.Port
			}
		}
	}
	for _, given := range in {
		known := slices.ContainsFunc(r.Ports, func(p recipes.Port) bool {
			offset := given.ContainerPort - p.Container
			first, chosen := ids[p.ID]
			if !chosen {
				first = p.Host
			}
			return string(given.Protocol) == p.Protocol && offset >= 0 && offset < max(p.Count, 1) && given.Port == first+offset
		})
		if !known {
			return nil, badInput("ports", "%s has no port %d for %d/%s.", r.Name, given.Port, given.ContainerPort, given.Protocol)
		}
	}
	return ids, nil
}

// recipePorts lists every published port of a rendered recipe.
func recipePorts(r recipes.Recipe, published []recipes.Published, in []apigen.StackPort) ([]jobs.StackPort, error) {
	choices, err := inputPorts(in)
	if err != nil {
		return nil, err
	}
	out := []jobs.StackPort{}
	for _, p := range published {
		def := r.Ports[slices.IndexFunc(r.Ports, func(d recipes.Port) bool { return d.ID == p.ID })]
		base, chosen := choices[portKey{p.Host, p.Protocol}]
		for i := range p.Count {
			key := portKey{p.Host + i, p.Protocol}
			choice, ok := choices[key]
			switch {
			case ok:
			case chosen:
				choice = base
			default:
				choice = apigen.StackPort{Open: true}
			}
			out = append(out, storedPort(key, def.Container+i, p.Loopback, choice))
		}
	}
	return out, nil
}

type composeMapping struct {
	portKey
	container int
	loopback  bool
}

// composePorts reserves what a Compose file that passed the linter publishes. Firewall choices come from the form;
// a port without one stays closed.
func composePorts(compose string, in []apigen.StackPort) ([]jobs.StackPort, error) {
	choices, err := inputPorts(in)
	if err != nil {
		return nil, err
	}
	var project struct {
		Services map[string]struct {
			Ports []yaml.Node `yaml:"ports"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal([]byte(compose), &project); err != nil {
		return nil, badInput("compose", "The Compose file could not be read.")
	}
	found := map[portKey]composeMapping{}
	out := []jobs.StackPort{}
	for _, service := range project.Services {
		for _, node := range service.Ports {
			for _, m := range composeMappings(node) {
				if m.port == 0 {
					out = append(out, storedPort(m.portKey, m.container, m.loopback, apigen.StackPort{}))
				} else {
					if before, twice := found[m.portKey]; !twice || before.loopback { // open on one address is open
						found[m.portKey] = m
					}
				}
			}
		}
	}
	for key := range choices {
		if _, ok := found[key]; !ok {
			return nil, badInput("ports", "The Compose file doesn't publish port %d/%s.", key.port, key.protocol)
		}
	}
	for key, m := range found {
		out = append(out, storedPort(key, m.container, m.loopback, choices[key]))
	}
	slices.SortFunc(out, func(a, b jobs.StackPort) int {
		if a.Port != b.Port {
			return a.Port - b.Port
		}
		return cmp.Or(strings.Compare(a.Protocol, b.Protocol), a.ContainerPort-b.ContainerPort)
	})
	return out, nil
}

// composeMappings reads "[ip:]host:container[/protocol]" or the long form. Port is 0 when Docker picks it.
func composeMappings(node yaml.Node) []composeMapping {
	var ip, host, target, protocol string
	if node.Kind == yaml.MappingNode {
		var long struct {
			Target    string `yaml:"target"`
			Published string `yaml:"published"`
			HostIP    string `yaml:"host_ip"`
			Protocol  string `yaml:"protocol"`
		}
		if node.Decode(&long) != nil {
			return nil
		}
		ip, host, target, protocol = long.HostIP, long.Published, long.Target, long.Protocol
	} else {
		value := node.Value
		value, protocol, _ = strings.Cut(value, "/")
		parts := strings.Split(value, ":")
		target = parts[len(parts)-1]
		if len(parts) > 1 {
			host, ip = parts[len(parts)-2], strings.Join(parts[:len(parts)-2], ":")
		}
	}
	first, last := portSpan(host)
	container, _ := portSpan(target)
	if protocol == "" {
		protocol = "tcp"
	}
	ip = strings.Trim(ip, "[]")
	address, err := netip.ParseAddr(ip)
	loopback := err == nil && address.Unmap().IsLoopback()
	out := []composeMapping{}
	for port := first; port <= last; port++ {
		m := composeMapping{portKey{port, protocol}, container, loopback}
		if targetFirst, targetLast := portSpan(target); targetLast > targetFirst {
			m.container = targetFirst + port - first
		}
		out = append(out, m)
	}
	return out
}

func portSpan(s string) (first, last int) {
	from, to, ranged := strings.Cut(s, "-")
	first, _ = strconv.Atoi(from)
	last = first
	if ranged {
		last, _ = strconv.Atoi(to)
	}
	return first, last
}

// composeVolumes lists the names below the top-level "volumes" of a stored Compose file.
func composeVolumes(compose string) []string {
	var project struct {
		Volumes map[string]yaml.Node `yaml:"volumes"`
	}
	if yaml.Unmarshal([]byte(compose), &project) != nil {
		return []string{}
	}
	return append([]string{}, slices.Sorted(maps.Keys(project.Volumes))...)
}

// reservePorts refuses ports that the panel, another stack or a site's app already uses. Call it in the transaction
// that stores the ports.
func reservePorts(ctx context.Context, q *db.Queries, stackID int64, ports []jobs.StackPort) error {
	for _, p := range ports {
		if p.Port == 0 {
			continue
		}
		if err := validate.HostPorts(p.Port, p.Port); err != nil {
			return badInput("ports", "%s", sentence(err))
		}
	}
	p, owner, err := jobs.PortOwner(ctx, q, stackID, ports)
	if err != nil {
		return err
	}
	if owner != "" {
		return badInput("ports", "Port %d/%s is already used by %s. Choose another one.", p.Port, p.Protocol, owner)
	}
	return nil
}
