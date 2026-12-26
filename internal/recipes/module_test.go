package recipes

import (
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"gopkg.in/yaml.v3"

	"bulwarkcp/internal/agent/validate"
)

func environment(t *testing.T, compose, service string) map[string]string {
	t.Helper()
	var project struct {
		Services map[string]struct{ Environment map[string]string }
	}
	if err := yaml.Unmarshal([]byte(compose), &project); err != nil {
		t.Fatal(err)
	}
	return project.Services[service].Environment
}

func TestModuleEnv(t *testing.T) {
	r := recipe(t, "minecraft-java")
	in := r.Example()
	plain, err := r.Render(in)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(plain.Compose, "MODRINTH") {
		t.Errorf("variables that no module has set:\n%s", plain.Compose)
	}
	for _, mods := range []string{"", "P7dR8mSH:bQZpGIz0", "P7dR8mSH:bQZpGIz0,datapack:8oi3bsk5:Oa9ZDzZq", "P7dR8mSH:bQZpGIz0\n8oi3bsk5:Oa9ZDzZq"} {
		in.ModuleEnv = map[string]string{"MODRINTH_PROJECTS": mods, "MODRINTH_DOWNLOAD_DEPENDENCIES": "none"}
		p, err := r.Render(in)
		if err != nil {
			t.Fatalf("%q: %v", mods, err)
		}
		env := environment(t, p.Compose, "minecraft")
		if got, set := env["MODRINTH_PROJECTS"]; !set || got != mods || env["MODRINTH_DOWNLOAD_DEPENDENCIES"] != "none" { // empty, but there: only then the image removes mods
			t.Errorf("%q became %q (%v)", mods, got, set)
		}
		if a, b := shape(t, plain.Compose), shape(t, p.Compose); !slices.Equal(a, b) {
			t.Errorf("%q: other keys: %v", mods, b)
		}
	}
}

func TestModuleChangeIsLimited(t *testing.T) {
	r := recipe(t, "minecraft-java")
	if err := r.CheckChange(map[string]string{"version": "1.21.4"}, map[string]string{"MODRINTH_PROJECTS": ""}); err != nil {
		t.Error(err)
	}
	for _, c := range []struct{ field, value string }{
		{"motd", "x"}, {"rcon_password", "abcdefghijkl"}, {"nope", ""}, {"version", "1.21 x"}, {"version", "1.21\n"},
	} {
		if r.CheckChange(map[string]string{c.field: c.value}, nil) == nil {
			t.Errorf("field %s = %q: accepted", c.field, c.value)
		}
	}
	for _, c := range []struct{ name, value string }{
		{"EULA", "TRUE"}, {"RCON_PASSWORD", "x"}, {"JVM_OPTS", "-javaagent:/data/x.jar"}, {"MODRINTH_DOWNLOAD_DEPENDENCIES", "required"},
		{"MODRINTH_PROJECTS", "fabric-api"}, {"MODRINTH_PROJECTS", "P7dR8mSH"}, {"MODRINTH_PROJECTS", "@/data/list.txt"},
		{"MODRINTH_PROJECTS", "P7dR8mSH:bQZpGIz0\n"}, {"MODRINTH_PROJECTS", "P7dR8mSH:bQZpGIz0\n@/data/x"}, {"MODRINTH_PROJECTS", "P7dR8mSH:beta"},
		{"MODRINTH_PROJECTS", `P7dR8mSH:bQZpGIz0", X: "`}, {"MODRINTH_PROJECTS", "${RCON_PASSWORD}"},
		{"MODRINTH_PROJECTS", strings.Repeat("P7dR8mSH:bQZpGIz0,", 1000) + "P7dR8mSH:bQZpGIz0"},
	} {
		env := map[string]string{c.name: c.value}
		in := r.Example()
		in.ModuleEnv = env
		if _, err := r.Render(in); err == nil || r.CheckChange(nil, env) == nil {
			t.Errorf("%s = %.60q: accepted", c.name, c.value)
		}
	}
	other := recipe(t, "valheim")
	if other.CheckChange(nil, nil) == nil {
		t.Error("an app without the section can be changed")
	}
	if _, err := other.Render(Input{ModuleEnv: map[string]string{"X": ""}}); err == nil {
		t.Error("an app without the section takes variables")
	}
}

// Even if a pattern were too weak, a value stays one string.
func TestHostileModuleValues(t *testing.T) {
	r := recipe(t, "minecraft-java")
	for _, bad := range []string{`", X: "`, "\n      privileged: true\n", "${RCON_PASSWORD}", "$(id)", "{{.type}}", "\\", "\u2028a: b"} {
		in := r.Example()
		in.ModuleEnv = map[string]string{"MODRINTH_PROJECTS": bad}
		p, err := r.renderUnchecked(in)
		if err != nil {
			t.Fatal(err)
		}
		if got := environment(t, p.Compose, "minecraft")["MODRINTH_PROJECTS"]; got != strings.ReplaceAll(bad, "$", "$$") {
			t.Errorf("%q became %q", bad, got)
		}
		if slices.ContainsFunc(validate.LintCompose(p.Compose), func(f validate.Finding) bool { return f.Blocking }) {
			t.Errorf("%q: the linter objects", bad)
		}
	}
}

func TestLoadRefusesBadModules(t *testing.T) {
	const section = "module: {service: web, fields: [title], variables: [{name: MODS, max: 100, pattern: \"[a-z]+\"}]}\nenv: {"
	good := strings.Replace(minimal, "env: {", section, 1)
	good = strings.Replace(good, `environment: {ADMIN_PASSWORD: "${SECRET}"}`,
		"environment:\n        ADMIN_PASSWORD: ${SECRET}\n        {{- range module}}\n        {{.Name}}: {{.Value}}\n        {{- end}}", 1)
	load := func(s string) error {
		_, err := Load(fstest.MapFS{"docker/x1.yaml": {Data: []byte(s)}})
		return err
	}
	if err := load(good); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string][2]string{
		"another service":              {"service: web, fields", "service: db, fields"},
		"a password":                   {"fields: [title]", "fields: [secret]"},
		"unknown field":                {"fields: [title]", "fields: [nope]"},
		"field named twice":            {"fields: [title]", "fields: [title, title]"},
		"no pattern":                   {`, pattern: "[a-z]+"`, ""},
		"broken pattern":               {"[a-z]+", "[a-z"},
		"no maximum":                   {"max: 100, ", ""},
		"variable that is already set": {"name: MODS", "name: ADMIN"},
		"secret variable":              {"name: MODS", "name: ADMIN_PASSWORD"},
		"variable not in the template": {"{{- range module}}", "{{- range slice}}"},
		"unknown key":                  {"max: 100", "max: 100, foo: 1"},
	} {
		changed := strings.Replace(good, c[0], c[1], 1)
		if name == "variable that is already set" {
			changed = strings.Replace(changed, "ADMIN_PASSWORD:", "ADMIN: x\n        ADMIN_PASSWORD:", 1)
		}
		if changed == good {
			t.Fatalf("%s: nothing replaced", name)
		}
		if load(changed) == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	missing := strings.Replace(good, "\n        {{- range module}}\n        {{.Name}}: {{.Value}}\n        {{- end}}", "", 1)
	if missing == good || load(missing) == nil {
		t.Error("a template that ignores the variables: accepted")
	}
}
