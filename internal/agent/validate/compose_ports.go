package validate

import (
	"cmp"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// PublishedPort is a port of the server that a Compose project listens on.
type PublishedPort struct {
	Protocol string `json:"protocol"`
	Port     int    `json:"port"`
}

// ComposePorts lists the published ports of a project that passed ComposeFile. Docker picks the ports that the file leaves
// open, so those are missing.
func ComposePorts(s string) ([]PublishedPort, error) {
	all, _, err := composePorts(s)
	return all, err
}

// ComposeLoopbackPorts lists those of ComposePorts that the project publishes for this server alone.
func ComposeLoopbackPorts(s string) ([]PublishedPort, error) {
	_, loopback, err := composePorts(s)
	return loopback, err
}

func composePorts(s string) (all, loopback []PublishedPort, err error) {
	l := &composeLinter{count: map[bool]int{}, maxSize: maxComposeSize}
	root := l.parse(s)
	if root == nil {
		return nil, nil, errors.Join(errors.New("not a Compose file"), ComposeFile(s))
	}
	return portsOf(root)
}

func portsOf(root *yaml.Node) (all, loopback []PublishedPort, err error) {
	var errs []error
	var public []PublishedPort
	eachPair(child(root, "services"), func(name string, def *yaml.Node) {
		ports := child(def, "ports")
		if ports == nil {
			return
		}
		for _, item := range ports.Content {
			published, address, err := publishedPorts(item)
			if err != nil {
				errs = append(errs, fmt.Errorf("service %s: %w", name, err))
			}
			all = append(all, published...)
			if ip, err := netip.ParseAddr(strings.Trim(address, "[]")); err == nil && ip.Unmap().IsLoopback() {
				loopback = append(loopback, published...)
			} else {
				public = append(public, published...)
			}
		}
	})
	loopback = slices.DeleteFunc(loopback, func(p PublishedPort) bool { return slices.Contains(public, p) })
	return all, loopback, errors.Join(errs...)
}

func publishedPorts(item *yaml.Node) (out []PublishedPort, address string, err error) {
	host, protocol := "", ""
	if item.Kind == yaml.MappingNode {
		address, host, protocol = valueOf(item, "host_ip"), valueOf(item, "published"), valueOf(item, "protocol")
	} else {
		m := portMapping.FindStringSubmatch(item.Value)
		if m == nil {
			return nil, "", fmt.Errorf("%q is not a port mapping", item.Value)
		}
		address, host, protocol = m[1], m[2], m[4]
	}
	if host == "" {
		return nil, "", nil
	}
	first, last, ok := parsePorts(host)
	if !ok || strings.HasPrefix(host, "0") { // YAML reads a leading zero as octal
		return nil, "", fmt.Errorf("%q is not a port", host)
	}
	protocol = cmp.Or(protocol, "tcp")
	for port := first; port <= last; port++ {
		out = append(out, PublishedPort{protocol, port})
	}
	return out, address, nil
}
