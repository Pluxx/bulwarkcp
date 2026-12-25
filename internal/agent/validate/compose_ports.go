package validate

import (
	"errors"
	"fmt"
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
	l := &composeLinter{count: map[bool]int{}}
	root := l.parse(s)
	if root == nil {
		return nil, errors.Join(errors.New("not a Compose file"), ComposeFile(s))
	}
	return portsOf(root)
}

func portsOf(root *yaml.Node) (out []PublishedPort, err error) {
	var errs []error
	eachPair(child(root, "services"), func(name string, def *yaml.Node) {
		ports := child(def, "ports")
		if ports == nil {
			return
		}
		for _, item := range ports.Content {
			published, err := publishedPorts(item)
			if err != nil {
				errs = append(errs, fmt.Errorf("service %s: %w", name, err))
			}
			out = append(out, published...)
		}
	})
	return out, errors.Join(errs...)
}

func publishedPorts(item *yaml.Node) ([]PublishedPort, error) {
	host, protocol := "", ""
	if item.Kind == yaml.MappingNode {
		if n := child(item, "published"); n != nil {
			host = n.Value
		}
		if n := child(item, "protocol"); n != nil {
			protocol = n.Value
		}
	} else {
		m := portMapping.FindStringSubmatch(item.Value)
		if m == nil {
			return nil, fmt.Errorf("%q is not a port mapping", item.Value)
		}
		host, protocol = m[2], m[4]
	}
	if host == "" {
		return nil, nil
	}
	first, last, ok := parsePorts(host)
	if !ok || strings.HasPrefix(host, "0") { // YAML reads a leading zero as octal
		return nil, fmt.Errorf("%q is not a port", host)
	}
	if protocol == "" {
		protocol = "tcp"
	}
	var out []PublishedPort
	for port := first; port <= last; port++ {
		out = append(out, PublishedPort{protocol, port})
	}
	return out, nil
}
