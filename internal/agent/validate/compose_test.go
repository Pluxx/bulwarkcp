package validate

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const goodCompose = `
services:
  app:
    image: nginx:1.29
    command: ["nginx", "-g", "daemon off;"]
    environment:
      MOTD: ${MOTD}
      EMPTY:
    env_file: .env
    ports:
      - "18080:80"
      - "127.0.0.1:18081:81/tcp"
      - "[::1]:18082:82/udp"
      - "19140-19155:19140-19155/udp"
      - {target: 90, published: "18090", protocol: udp, host_ip: 127.0.0.1}
    volumes:
      - data:/data
      - ./html:/usr/share/nginx/html:ro
      - /var/cache/nginx
      - {type: bind, source: ./conf/app.conf, target: /etc/app.conf, read_only: true}
      - {type: tmpfs, target: /run, tmpfs: {size: 1000000}}
    tmpfs: ["/tmp:size=64m,mode=1777"]
    networks: {front: {aliases: [web]}}
    depends_on: {db: {condition: service_healthy}}
    cap_drop: [ALL]
    cap_add: [CAP_NET_BIND_SERVICE, chown]
    security_opt: ["no-new-privileges:true"]
    privileged: false
    network_mode: bridge
    sysctls: {net.core.somaxconn: 1024}
    ulimits: {nofile: {soft: 1024, hard: 4096}}
    logging: {driver: local, options: {max-size: 10m}}
    healthcheck: {test: ["CMD", "true"], interval: 30s}
    deploy: {resources: {limits: {memory: 256m}}}
    restart: unless-stopped
  db:
    build: {context: ./db, dockerfile: Dockerfile.prod, args: {A: "1"}}
    network_mode: service:app
volumes: {data: , other: {driver: local}}
networks: {front: {driver: bridge, internal: true, ipam: {config: [{subnet: 10.9.0.0/24}]}}}
configs: {site: {file: ./site.conf}, inline: {content: "x ${Y}"}}
secrets: {token: {environment: TOKEN}}
`

func TestStopTimeIsLimited(t *testing.T) {
	for value, fine := range map[string]bool{
		"90s": true, "2m": true, "1m30s": true, "2m0s": true, "10m": true, "10m0.1s": false, "11m": false, "1h": false, "1d": false, "30": false, "-1s": false,
		"${GRACE}": false, "99999999999h": false, "999999999h999999999h": false, "[1s]": false, "": false,
	} {
		err := ComposeFile("services: {a: {image: x, stop_grace_period: " + value + "}}")
		if (err == nil) != fine {
			t.Errorf("%q: %v", value, err)
		}
	}
}

func TestLintComposeAccepts(t *testing.T) {
	for _, f := range LintCompose(goodCompose) {
		if f.Blocking {
			t.Errorf("%s: %s (%s)", f.Rule, f.Message, f.Service)
		}
	}
}

// Each entry is what a hostile or careless author could add to a service.
func TestLintComposeBlocksInService(t *testing.T) {
	for _, c := range []struct{ rule, yaml string }{
		{"privileged", "privileged: true"},
		{"privileged", "privileged: yes"},
		{"variable", "privileged: ${P}"},
		{"host-namespace", "network_mode: host"},
		{"host-namespace", "network_mode: container:other"},
		{"variable", "network_mode: ${N:-host}"},
		{"host-namespace", "pid: host"},
		{"host-namespace", "ipc: host"},
		{"host-namespace", "userns_mode: host"},
		{"host-namespace", "uts: host"},
		{"host-namespace", "cgroup: host"},
		{"cgroup-parent", "cgroup_parent: /system.slice"},
		{"devices", "devices: [/dev/kvm]"},
		{"devices", "device_cgroup_rules: ['c 1:3 mr']"},
		{"devices", "gpus: all"},
		{"devices", "deploy: {resources: {reservations: {devices: [{capabilities: [gpu]}]}}}"},
		{"runtime", "runtime: sysbox"},
		{"docker-socket", "use_api_socket: true"},
		{"provider", "provider: {type: /bin/sh}"},
		{"extends", "extends: {file: ../other.yaml, service: x}"},
		{"volumes-from", "volumes_from: [other]"},
		{"unknown-key", "Privileged: true"},
		{"unknown-key", "post_start: [{command: id, privileged: true}]"},
		{"unknown-key", "label_file: /etc/passwd"},
		{"unknown-key", "credential_spec: {file: x}"},
		{"unknown-key", "develop: {watch: []}"},
		{"unknown-key", "x-foo: 1"},
		{"capability", "cap_add: [SYS_ADMIN]"},
		{"capability", "cap_add: [cap_net_admin]"},
		{"capability", "cap_add: [ALL]"},
		{"variable", "cap_add: ['${CAP}']"},
		{"syntax", "cap_add: SYS_ADMIN"},
		{"security-opt", "security_opt: [seccomp=unconfined]"},
		{"security-opt", "security_opt: ['seccomp:./profile.json']"},
		{"security-opt", "security_opt: ['apparmor:unconfined']"},
		{"security-opt", "security_opt: ['no-new-privileges:false']"},
		{"security-opt", "security_opt: [systempaths=unconfined]"},
		{"sysctl", "sysctls: {kernel.msgmax: 1}"},
		{"sysctl", "sysctls: [kernel.shm_rmid_forced=1]"},
		{"docker-socket", "volumes: ['/var/run/docker.sock:/var/run/docker.sock']"},
		{"docker-socket", "volumes: ['/run/user/1001/podman/podman.sock:/s']"},
		{"docker-socket", "volumes: [{type: bind, source: /run/docker.sock, target: /s}]"},
		{"host-path", "volumes: ['/:/host']"},
		{"host-path", "volumes: ['/etc/shadow:/x:ro']"},
		{"host-path", "volumes: ['../other:/x']"},
		{"host-path", "volumes: ['.//d:/x']"}, // "/d" has no parent ".", which once was an endless loop
		{"host-path", "env_file: .///"},
		{"host-path", "volumes: ['./../other:/x']"},
		{"host-path", "volumes: ['./a/../../other:/x']"},
		{"host-path", "volumes: ['~/x:/x']"},
		{"host-path", "volumes: ['.:/x']"},
		{"host-path", "volumes: ['./:/x']"},
		{"host-path", "volumes: ['./.config/systemd:/x']"},
		{"host-path", "volumes: ['./.env:/x']"},
		{"host-path", "volumes: ['./compose.yaml:/x']"},
		{"host-path", "volumes: ['a/b:/x']"},
		{"host-path", "volumes: [{type: bind, source: /etc, target: /x}]"},
		{"host-path", "volumes: [{type: bind, source: ../x, target: /x}]"},
		{"variable", "volumes: ['${HOME}:/x']"},
		{"variable", "volumes: ['$HOME:/x']"},
		{"variable", "volumes: [{type: bind, source: '${X}', target: /x}]"},
		{"volume-type", "volumes: [{type: npipe, source: x, target: /x}]"},
		{"volume-type", "volumes: [{type: image, source: x, target: /x}]"},
		{"unknown-key", "volumes: [{type: bind, source: ./x, target: /x, bind: {propagation: shared}}]"},
		{"volume-option", "volumes: ['./x:/x:rshared']"},
		{"syntax", "volumes: ['data:relative']"},
		{"syntax", "volumes: ['data:/a/../b']"},
		{"volume-option", "tmpfs: ['/tmp:size=1;x']"},
		{"privileged-port", "ports: ['80:80']"},
		{"privileged-port", "ports: ['127.0.0.1:443:443']"},
		{"privileged-port", "ports: ['1000-1100:1000-1100']"},
		{"privileged-port", "ports: [{target: 22, published: 22}]"},
		{"reserved-port", "ports: ['8443:80']"},
		{"reserved-port", "ports: ['3306:3306']"},
		{"reserved-port", "ports: ['127.0.0.1:5432:5432']"},
		{"reserved-port", "ports: [{target: 80, published: 8443}]"},
		{"reserved-port", "ports: ['8000-9000:8000-9000/udp']"},
		{"variable", "ports: ['${PORT}:80']"},
		{"variable", "ports: [{target: 22, published: '${PORT}'}]"},
		{"ports", "ports: ['70000:80']"},
		{"ports", "ports: ['010000:80']"},
		{"ports", "ports: [{target: 80, published: 010000}]"},
		{"ports", "ports: ['8080-8090:80-81']"},
		{"ports", "ports: ['9000-8000:9000-8000']"},
		{"ports", "ports: ['0x1F90:80']"},
		{"ports", "ports: ['8080:80/sctp']"},
		{"ports", "ports: ['1.2.3.4.5:8080:80']"},
		{"ports", "ports: ['10000-20000:10000-20000/udp']"},
		{"host-path", "env_file: /etc/passwd"},
		{"host-path", "env_file: [{path: ../secrets.env}]"},
		{"variable", "env_file: ['${X}']"},
		{"host-path", "build: ."},
		{"host-path", "build: /srv"},
		{"host-path", "build: https://github.com/x/y.git"},
		{"host-path", "build: {context: ../x}"},
		{"host-path", "build: {context: ./x, dockerfile: ../../Dockerfile}"},
		{"unknown-key", "build: {context: ./x, network: host}"},
		{"unknown-key", "build: {context: ./x, entitlements: [security.insecure]}"},
		{"unknown-key", "build: {context: ./x, ssh: [default]}"},
		{"unknown-key", "build: {context: ./x, additional_contexts: {h: /}}"},
		{"unknown-key", "build: {context: ./x, secrets: [a]}"},
		{"log-driver", "logging: {driver: syslog}"},
		{"log-driver", "logging: {driver: json-file}"},
		{"restart-policy", "deploy: {restart_policy: {condition: any}}"},
		{"nested-path", "volumes: ['./d:/d', './d/x:/x']"},
		{"nested-path", "volumes: ['./d/x/y:/x', {type: bind, source: ./d, target: /d}]"},
		{"nested-path", "volumes: ['./d:/d']\n    env_file: ./d/app.env"},
		{"nested-path", "volumes: ['./app.env:/e']\n    env_file: app.env"},
		{"nested-path", "volumes: ['./d:/d']\n    build: ./d"},
		{"nested-path", "volumes: ['./d:/d']\n    build: {context: ./d/src}"},
		{"nested-path", "volumes: ['./src/data:/d']\n    build: {context: ./src}"},
		{"unknown-key", "logging: {driver: local, options: {syslog-address: 'tcp://x'}}"},
		{"syntax", "restart: sometimes"},
		{"syntax", "image: '--privileged'"},
		{"syntax", "privileged: false\n    privileged: true"},
		{"anchor", "labels: &a {b: c}"},
		{"anchor", "<<: {privileged: true}"},
		{"tag", "privileged: !!str false"},
		{"tag", "ports: !override []"},
	} {
		doc := "services:\n  app:\n    " + c.yaml + "\n"
		if !strings.HasPrefix(c.yaml, "image:") {
			doc += "    image: nginx:1\n"
		}
		if !hasBlocking(LintCompose(doc), c.rule) {
			t.Errorf("%s: want %s, got %+v", c.yaml, c.rule, LintCompose(doc))
		}
		if ComposeFile(doc) == nil {
			t.Errorf("%s passed", c.yaml)
		}
	}
}

func TestLintComposeBlocksInProject(t *testing.T) {
	const app = "services: {app: {image: 'nginx:1'}}\n"
	for _, c := range []struct{ rule, yaml string }{
		{"syntax", ""},
		{"syntax", "# nothing"},
		{"syntax", "- a"},
		{"syntax", "services: {}"},
		{"syntax", "services: [a]"},
		{"syntax", "services: {app: nginx}"},
		{"syntax", "services: {app: {}}"},
		{"syntax", "services: {app: {image: x\x00}}"},
		{"syntax", "\ufeff" + app},
		{"syntax", "a: [1, 2"},
		{"syntax", app + app},
		{"multiple-documents", app + "---\n" + app},
		{"multiple-documents", app + "---\n{ bad"},
		{"include", app + "include: [../other.yaml]"},
		{"unknown-key", app + "x-shared: 1"},
		{"unknown-key", app + "models: {}"},
		{"name", "services: {'../x': {image: a}}"},
		{"volume-driver", app + "volumes: {d: {driver_opts: {type: none, o: bind, device: /etc}}}"},
		{"volume-driver", app + "volumes: {d: {driver: nfs}}"},
		{"external-network", app + "networks: {h: {external: true, name: host}}"},
		{"external-network", app + "networks: {h: {name: host}}"},
		{"variable", app + "networks: {h: {name: '${N}'}}"},
		{"network-driver", app + "networks: {h: {driver: macvlan}}"},
		{"network-driver", app + "networks: {h: {driver_opts: {parent: eth0}}}"},
		{"nested-path", "services: {a: {image: x, volumes: ['./d:/d']}, b: {image: x, volumes: ['./d/x:/x']}}"},
		{"nested-path", "services: {a: {image: x, volumes: ['./d:/d']}}\nsecrets: {s: {file: ./d/s}}"},
		{"nested-path", "configs: {s: {file: ./d/s}}\nservices: {a: {image: x, volumes: ['./d/:/d']}}"},
		{"host-path", app + "configs: {c: {file: /etc/passwd}}"},
		{"host-path", app + "secrets: {c: {file: ../x}}"},
		{"host-path", app + "secrets: {c: {file: .env}}"},
		{"unknown-key", app + "secrets: {c: {external: true}}"},
		{"unknown-key", app + "configs: {c: {template_driver: x}}"},
		{"too-large", "services:\n" + strings.Repeat("  a: {image: x}\n", maxComposeSize/16+1)},
		{"syntax", "a: " + strings.Repeat("[", 60) + strings.Repeat("]", 60)},
		{"anchor", "a: &a [x]\nb: &b [*a, *a]\nservices: {app: {image: x, labels: *b}}"},
	} {
		if !hasBlocking(LintCompose(c.yaml), c.rule) {
			t.Errorf("%.60q: want %s, got %+v", c.yaml, c.rule, LintCompose(c.yaml))
		}
	}
}

func TestLintComposeWarns(t *testing.T) {
	doc := "services: {app: {image: nginx, ports: ['8082:80', '81', '127.0.0.1:8081:81']}}"
	got := map[string]int{}
	for _, f := range LintCompose(doc) {
		if f.Blocking || f.Service != "app" {
			t.Errorf("unexpected: %+v", f)
		}
		got[f.Rule]++
	}
	for _, rule := range []string{"image-not-pinned", "image-latest", "no-memory-limit", "no-healthcheck", "port-public", "port-random"} {
		if got[rule] != 1 {
			t.Errorf("%s: %d findings, want 1", rule, got[rule])
		}
	}
	pinned := "services: {app: {image: 'nginx:1@sha256:" + strings.Repeat("a", 64) + "', mem_limit: 1g, healthcheck: {disable: true}}}"
	if f := LintCompose(pinned); len(f) != 0 {
		t.Errorf("pinned: %+v", f)
	}
}

// Many warnings must not push out the one error.
func TestLintComposeKeepsErrors(t *testing.T) {
	doc := "services:\n  a:\n    image: x\n    ports:\n" + strings.Repeat("      - '8082:80'\n", 300) + "    privileged: true\n"
	findings := LintCompose(doc)
	if !hasBlocking(findings, "privileged") || len(findings) > 2*maxFindings {
		t.Errorf("%d findings", len(findings))
	}
}

func TestComposeServices(t *testing.T) {
	doc := `services:
  a: {image: x, restart: always}
  b: {image: x}
  c: {image: x, restart: on-failure}`
	got, err := ComposeServices(doc)
	want := []ComposeService{{"a", "always"}, {"b", ""}, {"c", "on-failure"}}
	if err != nil || len(got) != len(want) {
		t.Fatalf("%v %v", got, err)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("%v, want %v", got[i], want[i])
		}
	}
}

func TestComposePaths(t *testing.T) {
	got, err := ComposePaths(goodCompose)
	if want := []string{"conf/app.conf", "db", "html", "site.conf"}; err != nil || !slices.Equal(got, want) {
		t.Errorf("%v %v", got, err)
	}
	shared := "services: {a: {image: x, volumes: ['./d:/d']}, b: {image: x, volumes: ['./d:/d', './dx:/x']}}"
	if got, err := ComposePaths(shared); err != nil || len(got) != 2 {
		t.Errorf("one folder for two services: %v %v", got, err)
	}
	if _, err := ComposePaths("services: {a: {image: x, volumes: ['/:/d']}}"); err == nil {
		t.Error("a refused project has paths")
	}
}

func hasBlocking(findings []Finding, rule string) bool {
	for _, f := range findings {
		if f.Rule == rule && f.Blocking {
			return true
		}
	}
	return false
}

// Whatever passes is read again the ordinary way and must not reach the host.
func FuzzLintCompose(f *testing.F) {
	f.Add(goodCompose)
	f.Add("services: {a: {image: x, volumes: ['/etc:/x']}}")
	f.Add("services: {a: &a {image: x}, b: *a}")
	f.Add("services: {a: {image: x, network_mode: host, privileged: true, pid: host}}")
	f.Add("services: {a: {image: x, ports: ['80:80'], cap_add: [SYS_ADMIN]}}")
	f.Fuzz(func(t *testing.T, s string) {
		if ComposeFile(s) != nil {
			return
		}
		var project struct {
			Services map[string]map[string]any
			Include  any
		}
		if err := yaml.Unmarshal([]byte(s), &project); err != nil {
			t.Fatalf("passed but does not parse: %v", err)
		}
		if len(project.Services) == 0 || project.Include != nil {
			t.Fatal("passed without services or with include")
		}
		for name, svc := range project.Services {
			if p := svc["privileged"]; p != nil && p != false {
				t.Errorf("%s: privileged is %v", name, p)
			}
			for _, key := range []string{"network_mode", "pid", "ipc", "cgroup"} {
				if v := fmt.Sprint(svc[key]); v == "host" || strings.HasPrefix(v, "container:") {
					t.Errorf("%s: %s is %s", name, key, v)
				}
			}
			volumes, _ := svc["volumes"].([]any)
			for _, v := range volumes {
				if v, ok := v.(string); ok && strings.Contains(v, ":") && strings.HasPrefix(v, "/") {
					t.Errorf("%s: mounts %s", name, v)
				}
			}
			for _, key := range []string{"devices", "cgroup_parent", "userns_mode", "extends", "provider", "use_api_socket"} {
				if _, ok := svc[key]; ok {
					t.Errorf("%s: has %s", name, key)
				}
			}
		}
	})
}

// The reading has the form that "docker compose config" prints; test/vm/stacks.sh asks the real one.
func TestComposeReading(t *testing.T) {
	const project = `services:
  app:
    image: nginx:1.29
    ports: ["18080:80", "19140-19141:19140-19141/udp"]
    volumes: ["./html:/html:ro", "data:/data"]
    env_file: .env
    restart: "no"
volumes: {data: }
`
	const reading = `services:
  app:
    env_file:
      - path: .env
        required: true
    image: nginx:1.29
    ports:
      - {mode: ingress, protocol: tcp, published: "18080", target: 80}
      - {mode: ingress, protocol: udp, published: "19140", target: 19140}
      - {mode: ingress, protocol: udp, published: "19141", target: 19141}
    restart: "no"
    volumes:
      - bind:
          create_host_path: true
        read_only: true
        source: ./html
        target: /html
        type: bind
      - {source: data, target: /data, type: volume, volume: {}}
volumes:
  data: null
`
	if err := ComposeReading(project, reading); err != nil {
		t.Error(err)
	}
	for name, c := range map[string][2]string{
		"include":           {"services:\n", "include: [other.yaml]\nservices:\n"},
		"a program":         {"    image", "    provider: {type: /bin/sh}\n    image"},
		"privileged":        {"    image", "    privileged: true\n    image"},
		"a path outside":    {"./html", "/etc"},
		"another path":      {"./html", "./other"},
		"another port":      {`"18080"`, `"18081"`},
		"another protocol":  {"protocol: tcp", "protocol: udp"},
		"another service":   {"  app:", "  other: {image: x}\n  app:"},
		"another restart":   {`restart: "no"`, "restart: always"},
		"nothing":           {reading, ""},
		"no project":        {reading, "[]"},
		"a second document": {"services:\n", "x: y\n---\nservices:\n"},
	} {
		if err := ComposeReading(project, strings.Replace(reading, c[0], c[1], 1)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
