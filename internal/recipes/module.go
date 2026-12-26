package recipes

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"

	"gopkg.in/yaml.v3"
)

const maxModuleVariable = 32 << 10

// Module is what a script may set in an app, see ADR 032: fields of the form, and variables of one service that the form doesn't have. It
// also has the commands that a script may send to the console.
type Module struct {
	Service   string     `yaml:"service"`
	Fields    []string   `yaml:"fields"`
	Variables []Variable `yaml:"variables"`
	// Console is nil if modules can't use it.
	Console *ModuleConsole `yaml:"console"`
}

// Variable is always allowed to be empty. Otherwise its whole value has to match the pattern.
type Variable struct {
	Name    string `yaml:"name"`
	Pattern string `yaml:"pattern"`
	Max     int    `yaml:"max"` // bytes

	pattern *regexp.Regexp
}

// CheckChange says whether a module may set these fields and variables to these values. Nothing else about the values is safe.
func (r *Recipe) CheckChange(fields, env map[string]string) error {
	if r.Module == nil {
		return fmt.Errorf("%s can't be changed by modules", r.Name)
	}
	for _, name := range slices.Sorted(maps.Keys(fields)) {
		i := slices.IndexFunc(r.Fields, func(f Field) bool { return f.Name == name })
		if i < 0 || !slices.Contains(r.Module.Fields, name) {
			return fmt.Errorf("a module may not set %q in %s", name, r.Name)
		}
		if err := r.Fields[i].Check(fields[name]); err != nil {
			return err
		}
	}
	return r.CheckModuleEnv(env)
}

// CheckModuleEnv is the part of CheckChange for variables. Render does it as well.
func (r *Recipe) CheckModuleEnv(env map[string]string) error {
	for _, name := range slices.Sorted(maps.Keys(env)) {
		i := -1
		if r.Module != nil {
			i = slices.IndexFunc(r.Module.Variables, func(v Variable) bool { return v.Name == name })
		}
		if i < 0 {
			return fmt.Errorf("a module may not set %q in %s", name, r.Name)
		}
		if err := r.Module.Variables[i].check(env[name]); err != nil {
			return err
		}
	}
	return nil
}

func (v Variable) check(value string) error {
	if len(value) > v.Max {
		return fmt.Errorf("%s is too long", v.Name)
	}
	if value != "" && !v.pattern.MatchString(value) {
		return fmt.Errorf("%s has a wrong format", v.Name)
	}
	return nil
}

// moduleVar is what a template sees: {{range module}}{{.Name}}: {{.Value}}{{end}}
type moduleVar struct {
	Name  string // checked against the recipe
	Value value
}

func moduleVars(env map[string]string) []moduleVar {
	list := make([]moduleVar, 0, len(env))
	for _, name := range slices.Sorted(maps.Keys(env)) {
		list = append(list, moduleVar{name, value(env[name])})
	}
	return list
}

func (r *Recipe) checkModule() error {
	m := r.Module
	if m == nil {
		return nil
	}
	for i, name := range m.Fields {
		known := slices.ContainsFunc(r.Fields, func(f Field) bool { return f.Name == name && f.Type != "password" })
		if !known || slices.Contains(m.Fields[:i], name) {
			return fmt.Errorf("module: %q is no field that a module can set, or named twice", name)
		}
	}
	for i := range m.Variables {
		v := &m.Variables[i]
		twice := slices.ContainsFunc(m.Variables[:i], func(o Variable) bool { return o.Name == v.Name })
		if !envPattern.MatchString(v.Name) || secretName.MatchString(v.Name) || twice {
			return fmt.Errorf("module: %q is not a valid name of a variable, or used twice", v.Name)
		}
		if v.Pattern == "" || v.Max < 1 || v.Max > maxModuleVariable {
			return fmt.Errorf("module: %s needs a pattern and a maximum", v.Name)
		}
		var err error
		if v.pattern, err = regexp.Compile(`\A(?:` + v.Pattern + `)\z`); err != nil {
			return fmt.Errorf("module: %s: %w", v.Name, err)
		}
	}
	return r.checkModuleConsole()
}

// checkModuleEnv renders the app with every variable, empty as after removing the last mod, and looks where they end up.
func (r *Recipe) checkModuleEnv() error {
	if r.Module == nil {
		return nil
	}
	in := r.Example()
	in.ModuleEnv = map[string]string{}
	for _, v := range r.Module.Variables {
		in.ModuleEnv[v.Name] = ""
	}
	p, err := r.Render(in)
	if err != nil {
		return err
	}
	if err := r.checkProject(p); err != nil { // also when the Compose file sets one of them itself
		return fmt.Errorf("module: %w", err)
	}
	var project struct {
		Services map[string]struct{ Environment map[string]string }
	}
	if err := yaml.Unmarshal([]byte(p.Compose), &project); err != nil {
		return err
	}
	if _, ok := project.Services[r.Module.Service]; !ok {
		return fmt.Errorf("module: no service %q", r.Module.Service)
	}
	for service, s := range project.Services {
		for name := range in.ModuleEnv {
			if _, set := s.Environment[name]; set != (service == r.Module.Service) {
				return errors.New("module: the Compose file must put the variables into the service of the module, and only there")
			}
		}
	}
	return nil
}
