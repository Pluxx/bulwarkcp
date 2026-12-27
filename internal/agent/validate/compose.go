package validate

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"bulwarkcp/internal/lazyre"
)

const (
	maxComposeSize     = 256 << 10
	maxReadingSize     = 4 << 20 // Compose writes one port range out as many entries
	maxComposeServices = 50
	maxFindings        = 100
)

// Finding is one result of the Compose linter. Blocking findings keep a stack from being applied.
type Finding struct {
	Rule     string `json:"rule"`
	Message  string `json:"message"`
	Service  string `json:"service,omitempty"`
	Blocking bool   `json:"blocking"`
}

// ComposeFile refuses a project with a blocking finding.
func ComposeFile(s string) error {
	for _, f := range LintCompose(s) {
		if !f.Blocking {
			continue
		}
		if f.Service != "" {
			return fmt.Errorf("service %s: %s", f.Service, f.Message)
		}
		return errors.New(f.Message)
	}
	return nil
}

// ComposeReading takes a project that passed ComposeFile and what Compose itself reads in it, as "docker compose config" shows it.
// It refuses the project if Compose sees more than the linter did.
func ComposeReading(project, reading string) error {
	r, _ := lint(reading, maxReadingSize)
	for _, f := range r.findings {
		if f.Blocking {
			return fmt.Errorf("Docker Compose reads something in it that is not allowed: %s %s", f.Service, f.Message) //nolint:staticcheck // a product name
		}
	}
	seen, err := composeEssence(project, maxComposeSize)
	if err != nil {
		return err
	}
	read, err := composeEssence(reading, maxReadingSize)
	if err != nil {
		return err
	}
	if !slices.Equal(seen, read) {
		return errors.New("Docker Compose reads other services, paths or ports in it than this check; write it more simply") //nolint:staticcheck // a product name
	}
	return nil
}

// composeEssence lists what the agent takes from a project for its own checks.
func composeEssence(s string, maxSize int) (list []string, err error) {
	l, root := lint(s, maxSize)
	if root == nil {
		return nil, errors.New("not a Compose file")
	}
	for _, service := range servicesOf(root) {
		list = append(list, "service "+service.Name+" "+service.Restart)
	}
	for _, p := range l.paths {
		list = append(list, "path "+p.path)
	}
	ports, loopback, err := portsOf(root)
	for _, p := range ports {
		list = append(list, fmt.Sprintf("port %s %d", p.Protocol, p.Port))
	}
	for _, p := range loopback {
		list = append(list, fmt.Sprintf("loopback %s %d", p.Protocol, p.Port))
	}
	slices.Sort(list)
	return slices.Compact(list), err
}

// LintCompose lists everything that is wrong with a Compose project. It knows a fixed set of keys and refuses the rest:
// Compose keeps getting keys that reach the host (provider, use_api_socket), so an unknown one is never harmless by default.
func LintCompose(s string) []Finding {
	l, _ := lint(s, maxComposeSize)
	return l.findings
}

// lint returns nil in place of the root of a file that can't be read.
func lint(s string, maxSize int) (*composeLinter, *yaml.Node) {
	l := &composeLinter{count: map[bool]int{}, maxSize: maxSize}
	root := l.parse(s)
	if root != nil {
		l.project(root)
	}
	return l, root
}

// ComposeService is what the agent needs to know to generate its override file.
type ComposeService struct {
	Name, Restart string
}

// ComposeServices lists the services of a project that passed ComposeFile.
func ComposeServices(s string) ([]ComposeService, error) {
	l := &composeLinter{count: map[bool]int{}, maxSize: maxComposeSize}
	root := l.parse(s)
	if root == nil {
		return nil, ComposeFile(s)
	}
	return servicesOf(root), nil
}

func servicesOf(root *yaml.Node) (list []ComposeService) {
	eachPair(child(root, "services"), func(name string, def *yaml.Node) {
		list = append(list, ComposeService{Name: name, Restart: valueOf(def, "restart")})
	})
	return list
}

// ComposePaths lists the files and folders that a project uses, relative to its folder. It refuses a project with a
// blocking finding.
func ComposePaths(s string) ([]string, error) {
	l, _ := lint(s, maxComposeSize)
	if l.count[true] > 0 {
		return nil, ComposeFile(s)
	}
	var paths []string
	for _, p := range l.paths {
		paths = append(paths, p.path)
	}
	slices.Sort(paths)
	return slices.Compact(paths), nil
}

type composeLinter struct {
	findings []Finding
	service  string
	count    map[bool]int
	paths    []composePath
	maxSize  int
}

func (l *composeLinter) block(rule, format string, args ...any) { l.add(true, rule, format, args...) }

func (l *composeLinter) warn(rule, format string, args ...any) { l.add(false, rule, format, args...) }

// add keeps the result small for a hostile file. Warnings and errors count separately, so one can't hide the other.
func (l *composeLinter) add(blocking bool, rule, format string, args ...any) {
	if l.count[blocking]++; l.count[blocking] > maxFindings {
		return
	}
	message := fmt.Sprintf(format, args...)
	if len(message) > 400 {
		message = strings.ToValidUTF8(message[:400], "") + "…"
	}
	l.findings = append(l.findings, Finding{Rule: rule, Message: message, Service: l.service, Blocking: blocking})
}

// parse accepts one plain YAML document. Anchors, tags and duplicate keys are refused: they are where two YAML readers
// (this one and Compose's) can disagree, and aliases can also expand to gigabytes.
func (l *composeLinter) parse(s string) *yaml.Node {
	if len(s) > l.maxSize {
		l.block("too-large", "the file is larger than %d KB", l.maxSize>>10)
		return nil
	}
	if !utf8.ValidString(s) || strings.ContainsFunc(s, badComposeRune) {
		l.block("syntax", "contains control characters or is not UTF-8")
		return nil
	}
	dec := yaml.NewDecoder(bytes.NewReader([]byte(s)))
	var doc yaml.Node
	if err := dec.Decode(&doc); err != nil {
		if errors.Is(err, io.EOF) {
			l.block("syntax", "the file is empty")
		} else {
			l.block("syntax", "%s", printable(err.Error()))
		}
		return nil
	}
	if err := dec.Decode(new(yaml.Node)); !errors.Is(err, io.EOF) {
		l.block("multiple-documents", "use a single YAML document")
		return nil
	}
	if len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		l.block("syntax", "not a Compose file: the top level must be a map")
		return nil
	}
	if !l.plain(doc.Content[0], 0) {
		return nil
	}
	return doc.Content[0]
}

func badComposeRune(r rune) bool {
	return r < ' ' && r != '\n' && r != '\r' && r != '\t' || r >= 0x7f && r <= 0x9f || r == 0x2028 || r == 0x2029 || r == 0xfeff
}

func (l *composeLinter) plain(n *yaml.Node, depth int) bool {
	switch {
	case depth > 20:
		l.block("syntax", "line %d: nested too deeply", n.Line)
		return false
	case n.Kind == yaml.AliasNode || n.Anchor != "":
		l.block("anchor", "line %d: YAML anchors and aliases are not supported; write the values out", n.Line)
		return false
	case n.Style&yaml.TaggedStyle != 0:
		l.block("tag", "line %d: YAML tags are not supported", n.Line)
		return false
	}
	seen := map[string]bool{}
	for i, c := range n.Content {
		if n.Kind == yaml.MappingNode && i%2 == 0 {
			switch {
			case c.Kind != yaml.ScalarNode || c.Value == "" || len(c.Value) > 200 || strings.ContainsAny(c.Value, "\n\r"):
				l.block("syntax", "line %d: not a valid key", c.Line)
				return false
			case c.ShortTag() == "!!merge":
				l.block("anchor", "line %d: YAML merge keys are not supported; write the values out", c.Line)
				return false
			case seen[c.Value]:
				l.block("syntax", "line %d: the key %q appears twice", c.Line, c.Value)
				return false
			}
			seen[c.Value] = true
		}
		if !l.plain(c, depth+1) {
			return false
		}
	}
	return true
}

func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if r < ' ' {
			return ' '
		}
		return r
	}, s)
}

func child(n *yaml.Node, key string) *yaml.Node {
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i+1]
		}
	}
	return nil
}

// valueOf is empty for a key that is missing.
func valueOf(n *yaml.Node, key string) string {
	if c := child(n, key); c != nil {
		return c.Value
	}
	return ""
}

func eachPair(n *yaml.Node, fn func(key string, value *yaml.Node)) {
	if n == nil || n.Kind != yaml.MappingNode {
		return
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		fn(n.Content[i].Value, n.Content[i+1])
	}
}

func isNull(n *yaml.Node) bool { return n.Kind == yaml.ScalarNode && n.ShortTag() == "!!null" }

var (
	composeName  = lazyre.New(`\A[a-zA-Z0-9][a-zA-Z0-9_.-]{0,62}\z`)
	composeImage = lazyre.New(`\A[a-zA-Z0-9][a-zA-Z0-9_./:@-]{0,300}\z`)
	imageDigest  = lazyre.New(`@sha256:[0-9a-f]{64}\z`)
)

// project checks the top level.
func (l *composeLinter) project(root *yaml.Node) {
	services := 0
	eachPair(root, func(key string, n *yaml.Node) {
		switch key {
		case "version", "name":
			l.text(key, n)
		case "services":
			if !l.isMap("services", n) {
				return
			}
			services = len(n.Content) / 2
			eachPair(n, l.checkService)
			l.service = ""
		case "volumes":
			l.section(key, n, l.topVolume)
		case "networks":
			l.section(key, n, l.topNetwork)
		case "configs", "secrets":
			l.section(key, n, func(name string, def *yaml.Node) { l.topFile(key, name, def) })
		case "include":
			l.block("include", "include is not supported: the whole project must be in this file")
		default:
			l.block("unknown-key", "the top-level key %q is not supported", key)
		}
	})
	l.separatePaths()
	if services == 0 {
		l.block("syntax", "the project has no services")
	} else if services > maxComposeServices {
		l.block("too-large", "more than %d services", maxComposeServices)
	}
}

// section walks the named entries of a top-level block. An entry without a definition is fine.
func (l *composeLinter) section(kind string, n *yaml.Node, check func(string, *yaml.Node)) {
	if isNull(n) || !l.isMap(kind, n) {
		return
	}
	eachPair(n, func(name string, def *yaml.Node) {
		if !composeName.MatchString(name) {
			l.block("name", "%s: %q is not a valid name", kind, name)
			return
		}
		if !isNull(def) && l.isMap(kind+"."+name, def) {
			check(name, def)
		}
	})
}

func (l *composeLinter) topVolume(name string, def *yaml.Node) {
	where := "volumes." + name
	eachPair(def, func(key string, n *yaml.Node) {
		switch key {
		case "driver":
			l.oneOf("volume-driver", where+".driver", n, "local")
		case "driver_opts":
			l.block("volume-driver", "%s: driver_opts can mount host folders and is not allowed", where)
		case "name":
			l.name(where+".name", n)
		case "external":
			l.boolean(where+".external", n)
		case "labels":
			l.texts(where+".labels", n)
		default:
			l.block("unknown-key", "%s: the key %q is not supported", where, key)
		}
	})
}

func (l *composeLinter) topNetwork(name string, def *yaml.Node) {
	where := "networks." + name
	eachPair(def, func(key string, n *yaml.Node) {
		switch key {
		case "driver":
			l.oneOf("network-driver", where+".driver", n, "bridge")
		case "driver_opts":
			l.block("network-driver", "%s: driver_opts is not allowed", where)
		case "external":
			// An external network named "host" is the same as network_mode: host.
			if n.Value != "false" {
				l.block("external-network", "%s: external networks are not supported, a stack has only its own", where)
			}
		case "name":
			l.name(where+".name", n)
			if slices.Contains([]string{"host", "none", "bridge", "default"}, strings.ToLower(n.Value)) {
				l.block("external-network", "%s: the name %q is reserved by Docker", where, n.Value)
			}
		case "internal", "attachable", "enable_ipv4", "enable_ipv6":
			l.boolean(where+"."+key, n)
		case "labels":
			l.texts(where+".labels", n)
		case "ipam":
			l.ipam(where, n)
		default:
			l.block("unknown-key", "%s: the key %q is not supported", where, key)
		}
	})
}

func (l *composeLinter) ipam(where string, n *yaml.Node) {
	l.fields(where+".ipam", n, map[string]func(string, *yaml.Node){
		"driver": func(at string, n *yaml.Node) { l.oneOf("network-driver", at, n, "default") },
		"config": func(at string, n *yaml.Node) {
			l.list(at, n, func(item *yaml.Node) {
				l.fields(at, item, map[string]func(string, *yaml.Node){"subnet": l.fixed, "gateway": l.fixed, "ip_range": l.fixed})
			})
		},
	})
}

// topFile checks a config or secret, which Compose mounts from the host.
func (l *composeLinter) topFile(kind, name string, def *yaml.Node) {
	where := kind + "." + name
	eachPair(def, func(key string, n *yaml.Node) {
		switch key {
		case "file":
			l.projectPath(where+".file", n, true, false)
		case "content", "environment":
			l.text(where+"."+key, n)
		case "name":
			l.name(where+".name", n)
		case "labels":
			l.texts(where+".labels", n)
		default:
			l.block("unknown-key", "%s: the key %q is not supported", where, key)
		}
	})
}
