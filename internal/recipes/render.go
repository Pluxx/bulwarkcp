package recipes

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"text/template"
)

// Input is a filled-in form. Missing values, ports and limits get their defaults, missing passwords are generated.
type Input struct {
	Values   map[string]string
	Ports    map[string]int // port on the server by port id
	MemoryMB int
	// ModuleEnv are the variables that a module has set. One that is there but empty reaches the app as an empty variable,
	// which is not the same as leaving it out.
	ModuleEnv map[string]string
}

// EnvVar is one line of the stack's .env file.
type EnvVar struct{ Name, Value string }

// Published is a port that the stack opens on the server.
type Published struct {
	ID       string
	Host     int
	Count    int
	Protocol string
	Loopback bool // reachable through nginx only
}

// Project is the result: Compose and Env go to stack.apply. Values has everything needed to render it again, with secrets.
type Project struct {
	Compose string
	Env     []EnvVar
	Values  map[string]string
	Ports   []Published
}

// value prints itself as a quoted YAML string in which Compose replaces nothing. A template can therefore not forget to
// quote what the user typed.
type value string

func (v value) String() string {
	quoted, _ := json.Marshal(strings.ToValidUTF8(string(v), "?"))
	return strings.ReplaceAll(string(quoted), "$", "$$")
}

// Render checks the form and fills in the template.
func (r *Recipe) Render(in Input) (Project, error) {
	values, err := r.values(in.Values)
	if err != nil {
		return Project{}, err
	}
	ports, err := r.ports(in.Ports)
	if err != nil {
		return Project{}, err
	}
	if in.MemoryMB == 0 {
		in.MemoryMB = r.Resources.MemoryMB
	}
	if in.MemoryMB < r.Resources.MinMemoryMB {
		return Project{}, fmt.Errorf("%s needs at least %d MB of memory", r.Name, r.Resources.MinMemoryMB)
	}
	if err := r.CheckModuleEnv(in.ModuleEnv); err != nil {
		return Project{}, err
	}
	return r.fill(values, ports, in.MemoryMB, in.ModuleEnv)
}

func (r *Recipe) fill(values map[string]string, ports []Published, memoryMB int, moduleEnv map[string]string) (Project, error) {
	// printf and the like would turn a value into a plain string and lose the quoting.
	forbidden := func(...any) (string, error) { return "", errors.New("this function is not available in recipes") }
	funcs := template.FuncMap{
		"port":     func(id string) (string, error) { return portMapping(r.Ports, ports, id) },
		"hostport": func(id string) (string, error) { return hostPorts(ports, id) },
		// memory returns a share of what the apps of this stack may use, in MB.
		"memory": func(percent int) int { return (memoryMB - daemonMemoryMB) * percent / 100 },
		"module": func() []moduleVar { return moduleVars(moduleEnv) },
		"printf": forbidden, "print": forbidden, "println": forbidden, "html": forbidden, "js": forbidden, "urlquery": forbidden,
		"slice": forbidden, "index": forbidden, "call": forbidden,
	}
	open, secret := map[string]any{}, map[string]string{}
	for _, f := range r.Fields {
		v := values[f.Name]
		secret[f.Name] = v
		if f.Type != "password" { // the Compose file is logged and shown, so a template that names a password fails
			open[f.Name] = typed(f, v)
		}
	}
	compose, err := execute(r.Compose, funcs, open)
	if err != nil {
		return Project{}, fmt.Errorf("compose: %w", err)
	}
	p := Project{Compose: compose, Values: values, Ports: ports}
	for _, name := range slices.Sorted(maps.Keys(r.Env)) {
		text, err := execute(r.Env[name], funcs, secret)
		if err != nil {
			return Project{}, fmt.Errorf("env %s: %w", name, err)
		}
		p.Env = append(p.Env, EnvVar{name, text})
	}
	return p, nil
}

func typed(f Field, v string) any {
	switch f.Type {
	case "int":
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	case "bool":
		return v == "true"
	}
	return value(v)
}

func execute(text string, funcs template.FuncMap, data any) (string, error) {
	t, err := template.New("recipe").Option("missingkey=error").Funcs(funcs).Parse(text)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	err = t.Execute(&b, data)
	return b.String(), err
}

func (r *Recipe) values(given map[string]string) (map[string]string, error) {
	values := map[string]string{}
	for _, f := range r.Fields {
		v, ok := given[f.Name]
		switch {
		case f.Type == "password" && v == "" && !f.Optional:
			v = generate(f.Format, f.Length)
		case !ok:
			v = f.Default
		}
		if err := f.Check(v); err != nil {
			return nil, err
		}
		values[f.Name] = v
	}
	for name := range given {
		if _, ok := values[name]; !ok {
			return nil, fmt.Errorf("%s has no field %q", r.Name, name)
		}
	}
	return values, nil
}

func (r *Recipe) ports(given map[string]int) ([]Published, error) {
	var list []Published
	for _, p := range r.Ports {
		host, ok := given[p.ID]
		if !ok {
			host = p.Host
		}
		if err := p.checkHost(host); err != nil {
			return nil, err
		}
		for _, other := range list {
			if other.Protocol == p.Protocol && host < other.Host+other.Count && other.Host < host+p.Count {
				return nil, fmt.Errorf("port %d is used twice", host)
			}
		}
		list = append(list, Published{ID: p.ID, Host: host, Count: p.Count, Protocol: p.Protocol, Loopback: p.HTTP})
	}
	for id := range given {
		if !slices.ContainsFunc(r.Ports, func(p Port) bool { return p.ID == id }) {
			return nil, fmt.Errorf("%s has no port %q", r.Name, id)
		}
	}
	return list, nil
}

// hostPorts returns "19140", or "19140-19155" for a range.
func hostPorts(ports []Published, id string) (string, error) {
	i := slices.IndexFunc(ports, func(p Published) bool { return p.ID == id })
	if i < 0 {
		return "", fmt.Errorf("unknown port %q", id)
	}
	return span(ports[i].Host, ports[i].Count), nil
}

func span(first, count int) string {
	if count == 1 {
		return strconv.Itoa(first)
	}
	return fmt.Sprintf("%d-%d", first, first+count-1)
}

func portMapping(defs []Port, ports []Published, id string) (string, error) {
	host, err := hostPorts(ports, id)
	if err != nil {
		return "", err
	}
	def := defs[slices.IndexFunc(defs, func(p Port) bool { return p.ID == id })]
	mapping := host + ":" + span(def.Container, def.Count) + "/" + def.Protocol
	if def.HTTP {
		mapping = "127.0.0.1:" + mapping
	}
	return `"` + mapping + `"`, nil
}

func generate(format string, length int) string {
	raw := make([]byte, length)
	_, _ = rand.Read(raw) // never fails
	switch format {
	case "hex":
		return hex.EncodeToString(raw)
	case "base64":
		return base64.StdEncoding.EncodeToString(raw)
	}
	const letters = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789" // without 0, O, 1, l and I
	b := make([]byte, 0, length)
	for len(b) < length {
		_, _ = rand.Read(raw)
		for _, c := range raw {
			if int(c) < 256/len(letters)*len(letters) && len(b) < length {
				b = append(b, letters[int(c)%len(letters)])
			}
		}
	}
	return string(b)
}

// Example fills in required fields without a default. Recipes are checked with it.
func (r *Recipe) Example() Input {
	in := Input{Values: map[string]string{}}
	for _, f := range r.Fields {
		if f.Required && f.Default == "" {
			for _, sample := range []string{"app.example.org", "203.0.113.10", "example", "true", "1"} {
				if f.Check(sample) == nil {
					in.Values[f.Name] = sample
					break
				}
			}
		}
	}
	return in
}
