package validate

import (
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"bulwarkcp/internal/lazyre"
)

const maxComposePorts = 512

// HostPorts refuses ports that stacks must not use on the server.
func HostPorts(first, last int) error {
	if first < 1024 || last > 65535 {
		return errors.New("use ports between 1024 and 65535, the lower ones belong to the server")
	}
	if s, ok := ServicePortIn(first, last); ok {
		return fmt.Errorf("port %d belongs to %s", s.Port, s.Owner)
	}
	return nil
}

var (
	allowedCapabilities = []string{"NET_BIND_SERVICE", "CHOWN", "SETUID", "SETGID", "DAC_OVERRIDE", "FOWNER"}

	composeServiceName = lazyre.New(`\A[a-zA-Z0-9][a-zA-Z0-9_-]{0,62}\z`)
	restartPolicy      = lazyre.New(`\A(?:no|always|unless-stopped|on-failure(?::[0-9]{1,4})?)\z`)
	namespaceOfService = lazyre.New(`\Aservice:[a-zA-Z0-9][a-zA-Z0-9_-]{0,62}\z`)
	netSysctl          = lazyre.New(`\Anet\.[a-z0-9_.-]{1,100}\z`)
	tmpfsOptions       = lazyre.New(`\A[a-z0-9=,%]{0,200}\z`)
	portMapping        = lazyre.New(`\A(?:(?:(\[[0-9a-fA-F:.]+\]|[0-9.]+):)?([0-9]{1,5}(?:-[0-9]{1,5})?)?:)?([0-9]{1,5}(?:-[0-9]{1,5})?)(?:/(tcp|udp))?\z`)
	portRange          = lazyre.New(`\A([1-9][0-9]{0,4})(?:-([1-9][0-9]{0,4}))?\z`) // YAML reads a leading zero as octal
)

type serviceCheck func(l *composeLinter, where string, n *yaml.Node)

func asText(l *composeLinter, where string, n *yaml.Node)  { l.text(where, n) }
func asTexts(l *composeLinter, where string, n *yaml.Node) { l.texts(where, n) }
func asBool(l *composeLinter, where string, n *yaml.Node)  { l.boolean(where, n) }

func never(rule, message string) serviceCheck {
	return func(l *composeLinter, where string, _ *yaml.Node) { l.block(rule, "%s: %s", where, message) }
}

// serviceKeys is the complete list of what a service may contain.
var serviceKeys map[string]serviceCheck

func init() {
	serviceKeys = map[string]serviceCheck{
		"image": (*composeLinter).image, "build": (*composeLinter).build,
		"command": asTexts, "entrypoint": asTexts, "environment": asTexts, "expose": asTexts, "labels": asTexts,
		"extra_hosts": asTexts, "dns": asTexts, "dns_search": asTexts, "dns_opt": asTexts, "group_add": asTexts,
		"profiles": asTexts, "cap_drop": asTexts, "links": asTexts,
		"container_name": asText, "hostname": asText, "domainname": asText, "user": asText, "working_dir": asText,
		"stop_signal": asText, "stop_grace_period": (*composeLinter).stopTime, "pull_policy": asText, "platform": asText, "scale": asText,
		"mem_limit": asText, "mem_reservation": asText, "memswap_limit": asText, "cpus": asText, "cpu_shares": asText,
		"pids_limit": asText, "shm_size": asText,
		"init": asBool, "tty": asBool, "stdin_open": asBool, "read_only": asBool,
		"env_file": (*composeLinter).envFile, "ports": (*composeLinter).ports, "volumes": (*composeLinter).volumes,
		"tmpfs": (*composeLinter).tmpfs, "networks": (*composeLinter).serviceNetworks, "depends_on": (*composeLinter).dependsOn,
		"healthcheck": (*composeLinter).healthcheck, "restart": (*composeLinter).restart, "ulimits": (*composeLinter).ulimits,
		"logging": (*composeLinter).logging, "deploy": (*composeLinter).deploy, "sysctls": (*composeLinter).sysctls,
		"configs": (*composeLinter).fileMounts, "secrets": (*composeLinter).fileMounts,
		"cap_add": (*composeLinter).capAdd, "security_opt": (*composeLinter).securityOpt, "privileged": (*composeLinter).privileged,
		"network_mode": (*composeLinter).networkMode,
		"ipc": func(l *composeLinter, where string, n *yaml.Node) {
			l.namespace("host-namespace", where, n, "private", "shareable", "none")
		},
		"cgroup": func(l *composeLinter, where string, n *yaml.Node) { l.oneOf("host-namespace", where, n, "private") },
		"pid":    func(l *composeLinter, where string, n *yaml.Node) { l.namespace("host-namespace", where, n) },

		"userns_mode":         never("host-namespace", "the user namespace can't be changed"),
		"uts":                 never("host-namespace", "sharing the host name with the server is not allowed"),
		"cgroup_parent":       never("cgroup-parent", "it would escape the limits of the stack"),
		"devices":             never("devices", "access to devices is not allowed"),
		"device_cgroup_rules": never("devices", "access to devices is not allowed"),
		"gpus":                never("devices", "access to devices is not allowed"),
		"runtime":             never("runtime", "another container runtime is not allowed"),
		"use_api_socket":      never("docker-socket", "access to the Docker socket is not allowed"),
		"provider":            never("provider", "it runs a program on the server"),
		"extends":             never("extends", "the whole project must be in this file"),
		"volumes_from":        never("volumes-from", "name the volumes instead"),
	}
}

func (l *composeLinter) checkService(name string, def *yaml.Node) {
	l.service = ""
	if !composeServiceName.MatchString(name) {
		l.block("name", "%q is not a valid service name", name)
		return
	}
	l.service = name
	if !l.isMap("the service", def) {
		return
	}
	eachPair(def, func(key string, n *yaml.Node) {
		if check, ok := serviceKeys[key]; ok {
			check(l, key, n)
		} else {
			l.block("unknown-key", "the key %q is not supported", key)
		}
	})
	if child(def, "image") == nil && child(def, "build") == nil {
		l.block("syntax", "needs an image or a build folder")
	}
	if child(def, "mem_limit") == nil && child(child(child(child(def, "deploy"), "resources"), "limits"), "memory") == nil {
		l.warn("no-memory-limit", "has no memory limit of its own, so it can use everything the stack may use")
	}
	if child(def, "healthcheck") == nil {
		l.warn("no-healthcheck", "has no health check, so a hung app isn't noticed")
	}
}

// maxStopTime is shorter than what a backup waits for the containers.
const maxStopTime = 10 * time.Minute

var composeDuration = lazyre.New(`\A(?:[0-9]{1,9}(?:h|m|s|ms|us))+\z`)

func (l *composeLinter) stopTime(where string, n *yaml.Node) {
	if !l.isFixed(where, n) {
		return
	}
	if !composeDuration.MatchString(n.Value) {
		l.block("syntax", "%s: %q is not a time such as 90s or 1m30s", where, n.Value)
		return
	}
	if limit, err := time.ParseDuration(n.Value); err != nil || limit > maxStopTime {
		l.block("stop-time", "%s: use at most %d minutes", where, int(maxStopTime.Minutes()))
	}
}

func (l *composeLinter) image(where string, n *yaml.Node) {
	if !l.isScalar(where, n) {
		return
	}
	if strings.Contains(n.Value, "$") {
		l.warn("image-not-pinned", "the image comes from a variable, so its version can't be checked")
		return
	}
	if !composeImage.MatchString(n.Value) {
		l.block("syntax", "image: %q is not an image name", n.Value)
		return
	}
	if imageDigest.MatchString(n.Value) {
		return
	}
	l.warn("image-not-pinned", "%s has no digest, so its content can change without notice", n.Value)
	last := n.Value[strings.LastIndexByte(n.Value, '/')+1:]
	if _, tag, ok := strings.Cut(last, ":"); !ok || tag == "latest" {
		l.warn("image-latest", "%s has no fixed version", n.Value)
	}
}

func (l *composeLinter) build(where string, n *yaml.Node) {
	if n.Kind == yaml.ScalarNode {
		l.projectPath(where, n, false, false)
		return
	}
	if child(n, "context") == nil {
		l.block("syntax", "build.context is missing")
	}
	l.fields(where, n, map[string]func(string, *yaml.Node){
		"context":    func(at string, n *yaml.Node) { l.projectPath(at, n, false, false) },
		"dockerfile": func(at string, n *yaml.Node) { l.pathInProject(at, n, true) }, // relative to the context
		"target":     l.fixed,
		"args":       l.texts, "labels": l.texts, "shm_size": l.text,
		"no_cache": l.boolean, "pull": l.boolean,
	})
}

func (l *composeLinter) envFile(where string, n *yaml.Node) {
	check := func(at string, n *yaml.Node) {
		if n.Kind == yaml.ScalarNode && (n.Value == ".env" || n.Value == "./.env") {
			return
		}
		l.projectPath(at, n, true, false)
	}
	if n.Kind == yaml.ScalarNode {
		check(where, n)
		return
	}
	l.list(where, n, func(item *yaml.Node) {
		if item.Kind == yaml.ScalarNode {
			check(where, item)
			return
		}
		l.fields(where, item, map[string]func(string, *yaml.Node){"path": check, "required": l.boolean, "format": l.fixed})
	})
}

func (l *composeLinter) ports(where string, n *yaml.Node) {
	total := 0
	l.list(where, n, func(item *yaml.Node) {
		if item.Kind == yaml.MappingNode {
			total += l.longPort(where, item)
		} else if l.isFixed(where, item) {
			total += l.shortPort(where, item.Value)
		}
	})
	if total > maxComposePorts {
		l.block("ports", "publishes more than %d ports", maxComposePorts)
	}
}

func (l *composeLinter) shortPort(where, value string) int {
	m := portMapping.FindStringSubmatch(value)
	if m == nil {
		l.block("ports", "%s: %q is not a port mapping such as 8080:80", where, value)
		return 0
	}
	return l.publish(value, m[1], m[2], m[3])
}

func (l *composeLinter) longPort(where string, n *yaml.Node) int {
	before := l.count[true]
	l.fields(where, n, map[string]func(string, *yaml.Node){
		"target": l.fixed, "published": l.fixed, "host_ip": l.fixed, "name": l.fixed, "app_protocol": l.fixed,
		"protocol": func(at string, n *yaml.Node) { l.oneOf("ports", at, n, "tcp", "udp") },
		"mode":     func(at string, n *yaml.Node) { l.oneOf("ports", at, n, "host", "ingress") },
	})
	if l.count[true] > before {
		return 0
	}
	return l.publish(valueOf(n, "target"), valueOf(n, "host_ip"), valueOf(n, "published"), valueOf(n, "target"))
}

// publish checks one mapping and returns the number of ports.
func (l *composeLinter) publish(shown, ip, host, target string) int {
	first, last, ok := parsePorts(target)
	if !ok {
		l.block("ports", "%q: the container port must be between 1 and 65535", shown)
		return 0
	}
	count := last - first + 1
	loopback := false
	if ip != "" {
		addr, err := netip.ParseAddr(strings.Trim(ip, "[]"))
		if err != nil || addr.Zone() != "" {
			l.block("ports", "%q: %q is not an IP address", shown, ip)
			return 0
		}
		loopback = addr.IsLoopback()
	}
	if host == "" && ip != "" { // nobody would know which port to close for others
		l.block("port-random", "%q: name a port of the server after the address, such as %s:8080:%s", shown, ip, target)
		return 0
	}
	if host == "" {
		l.warn("port-random", "port %s gets a random port on the server; set one, such as 8080:%s", target, target)
		return count
	}
	from, to, ok := parsePorts(host)
	switch {
	case !ok || (to-from+1 != count && count != 1):
		l.block("ports", "%q is not a valid port mapping", shown)
		return 0
	case from < 1024:
		l.block("privileged-port", "%q: ports below 1024 belong to the server, use a higher one", shown)
	case HostPorts(from, to) != nil:
		l.block("reserved-port", "%q: %s", shown, HostPorts(from, to))
	case !loopback:
		l.warn("port-public", "port %s is reachable from other machines", host)
	}
	return max(count, to-from+1)
}

func parsePorts(s string) (first, last int, ok bool) {
	m := portRange.FindStringSubmatch(s)
	if m == nil {
		return 0, 0, false
	}
	first, _ = strconv.Atoi(m[1])
	last = first
	if m[2] != "" {
		last, _ = strconv.Atoi(m[2])
	}
	return first, last, first >= 1 && last >= first && last <= 65535
}

func (l *composeLinter) volumes(where string, n *yaml.Node) {
	l.list(where, n, func(item *yaml.Node) {
		if item.Kind == yaml.MappingNode {
			l.longVolume(where, item)
		} else if l.isFixed(where, item) {
			l.shortVolume(where, item.Value)
		}
	})
}

func (l *composeLinter) shortVolume(where, value string) {
	parts := strings.Split(value, ":")
	if len(parts) > 3 {
		l.block("syntax", "%s: %q is not a volume", where, value)
		return
	}
	if len(parts) == 1 {
		l.containerPath(where, value)
		return
	}
	l.volumeSource(where, parts[0])
	l.containerPath(where, parts[1])
	if len(parts) == 3 {
		for option := range strings.SplitSeq(parts[2], ",") {
			if !slices.Contains([]string{"ro", "rw", "z", "Z", "nocopy", "cached", "delegated", "consistent"}, option) {
				l.block("volume-option", "%s: the option %q is not allowed", where, option)
			}
		}
	}
}

func (l *composeLinter) volumeSource(where, source string) {
	if strings.HasPrefix(source, ".") || strings.ContainsAny(source, "/~\\") {
		l.projectPath(where, &yaml.Node{Kind: yaml.ScalarNode, Value: source}, false, true)
	} else if !composeName.MatchString(source) {
		l.block("name", "%s: %q is not a volume name", where, source)
	}
}

func (l *composeLinter) longVolume(where string, n *yaml.Node) {
	kind := valueOf(n, "type")
	l.fields(where, n, map[string]func(string, *yaml.Node){
		"type": func(at string, n *yaml.Node) { l.oneOf("volume-type", at, n, "volume", "bind", "tmpfs") },
		"source": func(at string, n *yaml.Node) {
			if kind == "bind" {
				l.projectPath(at, n, false, true)
			} else {
				l.name(at, n)
			}
		},
		"target": func(at string, n *yaml.Node) {
			if l.isFixed(at, n) {
				l.containerPath(at, n.Value)
			}
		},
		"read_only": l.boolean, "consistency": l.fixed,
		"volume": func(at string, n *yaml.Node) {
			l.fields(at, n, map[string]func(string, *yaml.Node){"nocopy": l.boolean})
		},
		"bind": func(at string, n *yaml.Node) {
			l.fields(at, n, map[string]func(string, *yaml.Node){
				"create_host_path": l.boolean,
				"selinux":          func(at string, n *yaml.Node) { l.oneOf("volume-option", at, n, "z", "Z") }, // z in the short form
			})
		},
		"tmpfs": func(at string, n *yaml.Node) {
			l.fields(at, n, map[string]func(string, *yaml.Node){"size": l.fixed, "mode": l.fixed})
		},
	})
	if kind == "" || child(n, "target") == nil || kind == "bind" && child(n, "source") == nil {
		l.block("syntax", "%s: type, source and target are needed", where)
	}
}

func (l *composeLinter) tmpfs(where string, n *yaml.Node) {
	check := func(item *yaml.Node) {
		if !l.isFixed(where, item) {
			return
		}
		target, options, _ := strings.Cut(item.Value, ":")
		if l.containerPath(where, target) && !tmpfsOptions.MatchString(options) {
			l.block("volume-option", "%s: the options %q are not allowed", where, options)
		}
	}
	if n.Kind == yaml.ScalarNode {
		check(n)
		return
	}
	l.list(where, n, check)
}

func (l *composeLinter) serviceNetworks(where string, n *yaml.Node) {
	if n.Kind == yaml.SequenceNode {
		l.list(where, n, func(item *yaml.Node) { l.name(where, item) })
		return
	}
	if !l.isMap(where, n) {
		return
	}
	eachPair(n, func(name string, def *yaml.Node) {
		if !composeName.MatchString(name) {
			l.block("name", "%s: %q is not a valid name", where, name)
		} else if !isNull(def) {
			l.fields(where+"."+name, def, map[string]func(string, *yaml.Node){
				"aliases": l.texts, "ipv4_address": l.fixed, "ipv6_address": l.fixed, "priority": l.fixed,
			})
		}
	})
}

func (l *composeLinter) dependsOn(where string, n *yaml.Node) {
	if n.Kind == yaml.SequenceNode {
		l.list(where, n, func(item *yaml.Node) { l.name(where, item) })
		return
	}
	if !l.isMap(where, n) {
		return
	}
	eachPair(n, func(name string, def *yaml.Node) {
		l.fields(where+"."+name, def, map[string]func(string, *yaml.Node){
			"condition": l.fixed, "restart": l.boolean, "required": l.boolean,
		})
	})
}

func (l *composeLinter) healthcheck(where string, n *yaml.Node) {
	l.fields(where, n, map[string]func(string, *yaml.Node){
		"test": l.texts, "interval": l.text, "timeout": l.text, "retries": l.text,
		"start_period": l.text, "start_interval": l.text, "disable": l.boolean,
	})
}

func (l *composeLinter) restart(where string, n *yaml.Node) {
	if l.isFixed(where, n) && !restartPolicy.MatchString(n.Value) {
		l.block("syntax", "%s: %q is not a restart policy", where, n.Value)
	}
}

func (l *composeLinter) ulimits(where string, n *yaml.Node) {
	if !l.isMap(where, n) {
		return
	}
	eachPair(n, func(name string, def *yaml.Node) {
		if def.Kind == yaml.MappingNode {
			l.fields(where+"."+name, def, map[string]func(string, *yaml.Node){"soft": l.fixed, "hard": l.fixed})
		} else {
			l.fixed(where+"."+name, def)
		}
	})
}

// logging keeps logs on this server: other drivers send them elsewhere, and "docker compose logs" can't read them.
func (l *composeLinter) logging(where string, n *yaml.Node) {
	l.fields(where, n, map[string]func(string, *yaml.Node){
		// json-file has no size limit by default.
		"driver": func(at string, n *yaml.Node) { l.oneOf("log-driver", at, n, "local", "none") },
		"options": func(at string, n *yaml.Node) {
			l.fields(at, n, map[string]func(string, *yaml.Node){"max-size": l.fixed, "max-file": l.fixed, "compress": l.fixed})
		},
	})
}

func (l *composeLinter) deploy(where string, n *yaml.Node) {
	amounts := map[string]func(string, *yaml.Node){
		"cpus": l.text, "memory": l.text, "pids": l.text,
		"devices": func(at string, _ *yaml.Node) { l.block("devices", "%s: access to devices is not allowed", at) },
	}
	l.fields(where, n, map[string]func(string, *yaml.Node){
		"replicas": l.text, "labels": l.texts,
		"resources": func(at string, n *yaml.Node) {
			set := func(at string, n *yaml.Node) { l.fields(at, n, amounts) }
			l.fields(at, n, map[string]func(string, *yaml.Node){"limits": set, "reservations": set})
		},
		// It wins over restart, also over the one in our override, and would start a stopped stack again.
		"restart_policy": func(at string, _ *yaml.Node) { l.block("restart-policy", "%s: use restart instead", at) },
	})
}

func (l *composeLinter) sysctls(where string, n *yaml.Node) {
	check := func(key string) {
		if !netSysctl.MatchString(key) {
			l.block("sysctl", "%s: %q is not allowed, only net.* settings of the container are", where, key)
		}
	}
	if n.Kind == yaml.MappingNode {
		eachPair(n, func(key string, v *yaml.Node) {
			check(key)
			l.fixed(where, v)
		})
		return
	}
	l.list(where, n, func(item *yaml.Node) {
		if l.isFixed(where, item) {
			key, _, _ := strings.Cut(item.Value, "=")
			check(key)
		}
	})
}

func (l *composeLinter) fileMounts(where string, n *yaml.Node) {
	l.list(where, n, func(item *yaml.Node) {
		if item.Kind == yaml.ScalarNode {
			l.name(where, item)
			return
		}
		l.fields(where, item, map[string]func(string, *yaml.Node){
			"source": l.name, "target": l.fixed, "uid": l.fixed, "gid": l.fixed, "mode": l.fixed,
		})
	})
}

func (l *composeLinter) capAdd(where string, n *yaml.Node) {
	l.list(where, n, func(item *yaml.Node) {
		if !l.isFixed(where, item) {
			return
		}
		name := strings.TrimPrefix(strings.ToUpper(item.Value), "CAP_")
		if !slices.Contains(allowedCapabilities, name) {
			l.block("capability", "%s: %q is not allowed, only %s are", where, item.Value, strings.Join(allowedCapabilities, ", "))
		}
	})
}

func (l *composeLinter) securityOpt(where string, n *yaml.Node) {
	l.list(where, n, func(item *yaml.Node) {
		if !l.isFixed(where, item) {
			return
		}
		if !slices.Contains([]string{"no-new-privileges", "no-new-privileges:true", "no-new-privileges=true"}, item.Value) {
			l.block("security-opt", "%s: %q is not allowed, seccomp and no-new-privileges stay on", where, item.Value)
		}
	})
}

func (l *composeLinter) privileged(where string, n *yaml.Node) {
	if l.isFixed(where, n) && n.Value != "false" {
		l.block("privileged", "privileged containers are not allowed")
	}
}

func (l *composeLinter) networkMode(where string, n *yaml.Node) {
	l.namespace("host-namespace", where, n, "none", "bridge")
}

// namespace accepts the given values and "service:<name>", which stays inside the stack.
func (l *composeLinter) namespace(rule, where string, n *yaml.Node, allowed ...string) {
	if l.isFixed(where, n) && !slices.Contains(allowed, n.Value) && !namespaceOfService.MatchString(n.Value) {
		l.block(rule, "%s: %q is not allowed, containers must not share namespaces with the server", where, n.Value)
	}
}
