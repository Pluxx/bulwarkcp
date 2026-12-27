package validate

import (
	"path"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"bulwarkcp/internal/lazyre"
)

// Helpers for single values. "Fixed" values must not contain a variable: Compose fills those in later, from a file this
// linter doesn't see.

func (l *composeLinter) isMap(where string, n *yaml.Node) bool {
	if n.Kind != yaml.MappingNode {
		l.block("syntax", "%s must be a map", where)
		return false
	}
	return true
}

func (l *composeLinter) isScalar(where string, n *yaml.Node) bool {
	if n.Kind != yaml.ScalarNode {
		l.block("syntax", "%s must be a single value", where)
		return false
	}
	return true
}

// text is a value with no effect on the host; variables are fine.
func (l *composeLinter) text(where string, n *yaml.Node) { l.isScalar(where, n) }

func (l *composeLinter) isFixed(where string, n *yaml.Node) bool {
	if !l.isScalar(where, n) {
		return false
	}
	if strings.Contains(n.Value, "$") {
		l.block("variable", "%s: write the value out, variables are not allowed here", where)
		return false
	}
	return true
}

func (l *composeLinter) fixed(where string, n *yaml.Node) { l.isFixed(where, n) }

func (l *composeLinter) boolean(where string, n *yaml.Node) {
	if l.isFixed(where, n) && n.Value != "true" && n.Value != "false" {
		l.block("syntax", "%s must be true or false", where)
	}
}

func (l *composeLinter) name(where string, n *yaml.Node) {
	if l.isFixed(where, n) && !composeName.MatchString(n.Value) {
		l.block("name", "%s: %q is not a valid name", where, n.Value)
	}
}

func (l *composeLinter) oneOf(rule, where string, n *yaml.Node, allowed ...string) {
	if l.isFixed(where, n) && !slices.Contains(allowed, n.Value) {
		l.block(rule, "%s: %q is not allowed, use %s", where, n.Value, strings.Join(allowed, " or "))
	}
}

func (l *composeLinter) list(where string, n *yaml.Node, item func(*yaml.Node)) {
	if n.Kind != yaml.SequenceNode {
		l.block("syntax", "%s must be a list", where)
		return
	}
	for _, c := range n.Content {
		item(c)
	}
}

// texts accepts a value, a list of values or a map of values.
func (l *composeLinter) texts(where string, n *yaml.Node) {
	switch n.Kind {
	case yaml.ScalarNode:
	case yaml.SequenceNode:
		l.list(where, n, func(c *yaml.Node) { l.text(where, c) })
	case yaml.MappingNode:
		eachPair(n, func(key string, v *yaml.Node) { l.text(where+"."+key, v) })
	default:
		l.block("syntax", "%s has an unexpected form", where)
	}
}

// fields checks a map with a fixed set of keys.
func (l *composeLinter) fields(where string, n *yaml.Node, known map[string]func(string, *yaml.Node)) {
	if !l.isMap(where, n) {
		return
	}
	eachPair(n, func(key string, v *yaml.Node) {
		if check, ok := known[key]; ok {
			check(where+"."+key, v)
		} else {
			l.block("unknown-key", "%s: the key %q is not supported", where, key)
		}
	})
}

var projectPathChars = lazyre.New(`\A[A-Za-z0-9 ._/@+-]{1,500}\z`)

// projectPath accepts a file or folder below the project. Hidden names and compose.yaml are the panel's own: a container
// that can write them could start programs outside its container.
func (l *composeLinter) projectPath(where string, n *yaml.Node, bareName, mounted bool) {
	if p, ok := l.pathInProject(where, n, bareName); ok {
		l.paths = append(l.paths, composePath{where: where, service: l.service, path: p, mounted: mounted})
	}
}

func (l *composeLinter) pathInProject(where string, n *yaml.Node, bareName bool) (string, bool) {
	if !l.isFixed(where, n) {
		return "", false
	}
	if strings.Contains(n.Value, "docker.sock") || strings.Contains(n.Value, "podman.sock") || strings.Contains(n.Value, "containerd.sock") {
		l.block("docker-socket", "%s: access to the Docker socket is not allowed", where)
		return "", false
	}
	rel, relative := strings.CutPrefix(n.Value, "./")
	if !relative && !bareName || path.IsAbs(n.Value) || strings.HasPrefix(n.Value, "~") {
		l.block("host-path", "%s: %q is outside the project folder, use a path that starts with ./", where, n.Value)
		return "", false
	}
	rel = strings.TrimSuffix(rel, "/")
	if !projectPathChars.MatchString(rel) || path.Clean(rel) != rel || path.IsAbs(rel) || rel == ".." || strings.HasPrefix(rel, "../") {
		l.block("host-path", "%s: %q is not a plain path inside the project folder", where, n.Value)
		return "", false
	}
	first, _, _ := strings.Cut(rel, "/")
	if strings.HasPrefix(first, ".") || first == "compose.yaml" {
		l.block("host-path", "%s: use a subfolder such as ./data; the project folder itself and its hidden files belong to the panel", where)
		return "", false
	}
	return rel, true
}

// composePath is a file or folder of the project. A container can change what is mounted.
type composePath struct {
	where, service, path string
	mounted              bool
}

// separatePaths keeps every path out of the folders that a container can write to. Otherwise the container could replace
// a part of the path with a link, and Docker would follow it on the server the next time it mounts or reads the path.
func (l *composeLinter) separatePaths() {
	mounted, used := map[string]bool{}, map[string]bool{}
	for _, p := range l.paths {
		used[p.path] = true
		mounted[p.path] = mounted[p.path] || p.mounted
	}
	for _, p := range l.paths {
		l.service = p.service
		if !p.mounted && mounted[p.path] {
			l.block("nested-path", "%s: ./%s is also mounted into a container, which could change it", p.where, p.path)
		}
		for parent := path.Dir(p.path); parent != "." && parent != "/"; parent = path.Dir(parent) {
			if mounted[parent] || used[parent] && p.mounted {
				l.block("nested-path", "%s: ./%s lies inside ./%s, which the project uses too; use separate folders", p.where, p.path, parent)
				break
			}
		}
	}
	l.service = ""
}

func (l *composeLinter) containerPath(where, p string) bool {
	if !path.IsAbs(p) || path.Clean(p) != strings.TrimSuffix(p, "/") && p != "/" || strings.ContainsAny(p, "$\n\r") {
		l.block("syntax", "%s: %q must be an absolute path inside the container", where, p)
		return false
	}
	return true
}
