package recipes

import (
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"gopkg.in/yaml.v3"

	"bulwarkcp/internal/agent/validate"
	files "bulwarkcp/recipes"
)

func catalog(t *testing.T) []Recipe {
	t.Helper()
	list, err := Load(files.Files) // renders every recipe with its defaults and lints the result
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func recipe(t *testing.T, id string) Recipe {
	t.Helper()
	list := catalog(t)
	i := slices.IndexFunc(list, func(r Recipe) bool { return r.ID == id })
	if i < 0 {
		t.Fatalf("no recipe %s", id)
	}
	return list[i]
}

func TestCatalog(t *testing.T) {
	want := []string{
		"actual-budget", "audiobookshelf", "factorio", "forgejo", "freshrss", "grafana", "immich", "jellyfin", "matomo", "minecraft-bedrock", "minecraft-java", "n8n", "nextcloud", "palworld",
		"paperless-ngx", "plausible", "terraria", "umami", "uptime-kuma", "valheim", "vaultwarden",
	}
	var got []string
	hosts := map[int]string{}
	for _, r := range catalog(t) {
		got = append(got, r.ID)
		for _, p := range r.Ports { // so two apps can be installed without changing a port
			for n := p.Host; n < p.Host+p.Count; n++ {
				if other := hosts[n]; other != "" {
					t.Errorf("%s and %s suggest the same port %d", r.ID, other, n)
				}
				hosts[n] = r.ID
			}
		}
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("got %v", got)
	}
}

// Whoever may create accounts decides that; no app opens itself to every visitor.
func TestRegistrationIsClosedByDefault(t *testing.T) {
	for _, r := range catalog(t) {
		for _, f := range r.Fields {
			if strings.Contains(strings.ToLower(f.Label), "regist") && f.Default != "false" && f.Default != "invite_only" {
				t.Errorf("%s: %s is %q by default", r.ID, f.Name, f.Default)
			}
		}
	}
}

// Even a value that slips past its pattern must stay one string in the YAML and one line in .env.
func TestHostileValuesStayValues(t *testing.T) {
	hostile := []string{
		`", privileged: true, x: "`, `"` + "\n    privileged: true\n#", `'`, `\`, `\"`, "x: y", "{{.eula}}", "${PATH}", "$(id)", "&a", "*a",
		"!!binary x", "- a", "# c", "\u2028privileged: true", "\xff",
	}
	for _, r := range catalog(t) {
		plain, err := r.Render(r.Example())
		if err != nil {
			t.Fatal(err)
		}
		for _, bad := range hostile {
			in := r.Example()
			loose := r
			loose.Fields = slices.Clone(r.Fields)
			for i, f := range loose.Fields {
				if f.Type != "text" {
					continue
				}
				if f.Check(bad) != nil { // render it anyway, as if the pattern were too weak
					loose.Fields[i].Type = "raw"
				}
				in.Values[f.Name] = bad
			}
			p, err := loose.renderUnchecked(in)
			if err != nil {
				t.Errorf("%s with %q: %v", r.ID, bad, err)
				continue
			}
			for _, f := range validate.LintCompose(p.Compose) {
				if f.Blocking {
					t.Errorf("%s with %q: %s", r.ID, bad, f.Message)
				}
			}
			if a, b := shape(t, plain.Compose), shape(t, p.Compose); !slices.Equal(a, b) {
				t.Errorf("%s with %q: other keys: %v, want %v", r.ID, bad, b, a)
			}
		}
	}
}

func (r *Recipe) renderUnchecked(in Input) (Project, error) {
	values := map[string]string{}
	for _, f := range r.Fields {
		values[f.Name] = f.Default
		if v, ok := in.Values[f.Name]; ok {
			values[f.Name] = v
		}
	}
	ports, err := r.ports(nil)
	if err != nil {
		return Project{}, err
	}
	return r.fill(values, ports, r.Resources.MemoryMB, in.ModuleEnv)
}

// shape lists the services and their keys, without the optional environment variables.
func shape(t *testing.T, compose string) []string {
	t.Helper()
	var project struct{ Services map[string]map[string]any }
	if err := yaml.Unmarshal([]byte(compose), &project); err != nil {
		t.Fatal(err)
	}
	var keys []string
	for name, s := range project.Services {
		for key := range s {
			keys = append(keys, name+"."+key)
		}
	}
	slices.Sort(keys)
	return keys
}

func TestSecretsStayOutOfCompose(t *testing.T) {
	for _, r := range catalog(t) {
		p, err := r.Render(r.Example())
		if err != nil {
			t.Fatal(err)
		}
		again, err := r.Render(r.Example())
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range r.Fields {
			if f.Type != "password" || f.Optional {
				continue
			}
			secret := p.Values[f.Name]
			if len(secret) < 16 || secret == again.Values[f.Name] {
				t.Errorf("%s.%s: not random: %q", r.ID, f.Name, secret)
			}
			if strings.Contains(p.Compose, secret) {
				t.Errorf("%s.%s is in the Compose file", r.ID, f.Name)
			}
			if !slices.ContainsFunc(p.Env, func(e EnvVar) bool { return strings.Contains(e.Value, secret) }) {
				t.Errorf("%s.%s is not used", r.ID, f.Name)
			}
		}
		// Rendering again with the stored values must not change anything, or every edit would reset the passwords.
		same, err := r.Render(Input{Values: p.Values})
		if err != nil || same.Compose != p.Compose || !slices.Equal(same.Env, p.Env) {
			t.Errorf("%s: the second result differs (%v)", r.ID, err)
		}
	}
}

func TestRenderPortsAndMemory(t *testing.T) {
	r := recipe(t, "minecraft-bedrock")
	in := r.Example()
	in.Ports = map[string]int{"signal": 20000, "game": 21000}
	in.MemoryMB = 2192
	p, err := r.Render(in)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"20000:19132/tcp"`, `"21000-21015:19140-19155/udp"`, `"${PUBLIC_IP}:21000-21015:19140-19155"`, "mem_limit: 2000m"} {
		if !strings.Contains(p.Compose, want) {
			t.Errorf("no %s in\n%s", want, p.Compose)
		}
	}
	kuma := recipe(t, "uptime-kuma")
	if p, _ := kuma.Render(Input{}); !strings.Contains(p.Compose, `"127.0.0.1:13001:3001/tcp"`) || !p.Ports[0].Loopback {
		t.Errorf("a website must listen on loopback only:\n%s", p.Compose)
	}
}

func TestRenderRefuses(t *testing.T) {
	minecraft, valheim, forgejo := recipe(t, "minecraft-java"), recipe(t, "valheim"), recipe(t, "forgejo")
	eula := map[string]string{"eula": "true"}
	with := func(key, value string) map[string]string { return map[string]string{"eula": "true", key: value} }
	for name, c := range map[string]struct {
		r  Recipe
		in Input
	}{
		"terms not accepted": {minecraft, Input{}},
		"terms refused":      {minecraft, Input{Values: map[string]string{"eula": "false"}}},
		"unknown field":      {minecraft, Input{Values: with("nope", "1")}},
		"unknown option":     {minecraft, Input{Values: with("type", "SPIGOT")}},
		"not a number":       {minecraft, Input{Values: with("max_players", "1e3")}},
		"too large":          {minecraft, Input{Values: with("max_players", "501")}},
		"line break":         {minecraft, Input{Values: with("motd", "a\nb")}},
		"pattern":            {minecraft, Input{Values: with("version", "1.21 && id")}},
		"short password":     {minecraft, Input{Values: with("rcon_password", "abc")}},
		"system port":        {minecraft, Input{Values: eula, Ports: map[string]int{"game": 80}}},
		"unknown port":       {minecraft, Input{Values: eula, Ports: map[string]int{"rcon": 25575}}},
		"little memory":      {minecraft, Input{Values: eula, MemoryMB: 512}},
		"fixed port":         {valheim, Input{Ports: map[string]int{"game": 3000}}},
		"missing field":      {forgejo, Input{}},
		"port used twice":    {forgejo, Input{Values: map[string]string{"domain": "a.example"}, Ports: map[string]int{"web": 3000, "ssh": 3000}}},
	} {
		if _, err := c.r.Render(c.in); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

var digest = "@sha256:" + strings.Repeat("a", 64)

const minimal = `
id: x1
name: X
category: tool
description: X
docs: https://example.org
first_login: generated
image: nginx:1.29@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
fields: [{name: secret, label: S, type: password, length: 16}, {name: title, label: T, type: text}]
ports: [{id: web, label: W, container: 80, protocol: tcp, host: 18080, http: true}]
resources: {memory_mb: 256, min_memory_mb: 256, cpu_percent: 50, tasks: 64}
env: {SECRET: "{{.secret}}"}
compose: |
  services:
    web:
      image: nginx:1.29@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
      mem_limit: 64m
      environment: {ADMIN_PASSWORD: "${SECRET}"}
      healthcheck: {test: [CMD, "true"]}
      volumes: ["data:/data"]
      ports: [{{port "web"}}]
  volumes: {data: }
`

func TestLoadRefusesBadRecipes(t *testing.T) {
	load := func(s string) error {
		_, err := Load(fstest.MapFS{"docker/x1.yaml": {Data: []byte(s)}})
		return err
	}
	if err := load(minimal); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ name, old, new string }{
		{"id differs from file", "id: x1", "id: x2"},
		{"unknown key", "name: X", "name: X\nfoo: 1"},
		{"no version tag", "image: nginx:1.29", "image: nginx"},
		{"no digest", digest, ""},
		{"no digest in the Compose file", "      image: nginx:1.29" + digest, "      image: nginx:1.29"},
		{"port of a database", "host: 18080", "host: 3306"},
		{"blocked by the linter", "mem_limit: 64m", "mem_limit: 64m\n      privileged: true"},
		{"no memory limit", "mem_limit: 64m", "init: true"},
		{"secret in the Compose file", "mem_limit: 64m", "mem_limit: 64m\n      command: [{{.secret}}]"},
		{"printf loses the quoting", "mem_limit: 64m", `mem_limit: 64m` + "\n      command: [{{printf \"%s\" .title}}]"},
		{"hooks, which nothing runs", "env: {", "backup: {volumes: [data]}\nenv: {"},
		{"unknown service", "env: {", "console: {service: db, command: [x]}\nenv: {"},
		{"reserved env name", "env: {SECRET:", "env: {DOCKER_HOST:"},
		{"known default login", "first_login: generated", "first_login: default"},
		{"login not described", "first_login: generated\n", ""},
		{"login called none", "first_login: generated", "first_login: none"},
		{"generated login nobody sees", "length: 16}", "length: 16, internal: true}"},
		{"first visitor without a warning", "first_login: generated", "first_login: first_visitor"},
		{"password in the recipe", `"${SECRET}"`, "admin"},
		{"password with a default", `"${SECRET}"`, `"${SECRET:-admin}"`},
		{"password from a constant variable", `env: {SECRET: "{{.secret}}"`, `env: {OTHER: "{{.secret}}", SECRET: admin`},
		{"password in the list form", `{ADMIN_PASSWORD: "${SECRET}"}`, "[ADMIN_PASSWORD=admin]"},
		{"plain http docs", "docs: https:", "docs: http:"},
		{"two documents", "\nid: x1", "\n--- \nid: x1\n---\nid: x1"},
	} {
		changed := strings.Replace(minimal, c.old, c.new, 1)
		if changed == minimal {
			t.Fatalf("%s: nothing replaced", c.name)
		}
		if load(changed) == nil {
			t.Errorf("%s: accepted", c.name)
		}
	}
}

func TestGenerate(t *testing.T) {
	for format, want := range map[string]int{"": 24, "alnum": 24, "hex": 48, "base64": 32} {
		if got := generate(format, 24); len(got) != want {
			t.Errorf("%s: %q", format, got)
		}
	}
}
