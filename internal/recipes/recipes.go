// Package recipes loads the app catalog and turns a filled-in form into the input of the agent's stack.apply.
package recipes

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"bulwarkcp/internal/agent/validate"
)

// daemonMemoryMB is the part of a stack's memory that its Docker daemon needs, so apps don't get it.
const daemonMemoryMB = 192

// Recipe is one app of the catalog.
type Recipe struct {
	ID          string    `yaml:"id" json:"id"`
	Name        string    `yaml:"name" json:"name"`
	Category    string    `yaml:"category" json:"category"` // game, web or tool
	Description string    `yaml:"description" json:"description"`
	Docs        string    `yaml:"docs" json:"docs"`
	Image       string    `yaml:"image" json:"image"` // the main image; tools/pin-images writes all digests
	Notes       []string  `yaml:"notes" json:"notes,omitempty"`
	FirstLogin  string    `yaml:"first_login" json:"first_login"` // none, generated or first_visitor, see checkLogin
	Fields      []Field   `yaml:"fields" json:"fields"`
	Ports       []Port    `yaml:"ports" json:"ports"`
	Resources   Resources `yaml:"resources" json:"resources"`
	Console     *Console  `yaml:"console" json:"console,omitempty"`
	Module      *Module   `yaml:"module" json:"-"` // nil: no script can change this app
	Savegame    *Savegame `yaml:"savegame" json:"-"`
	Configs     []Config  `yaml:"configs" json:"-"`
	// Env goes to the stack's .env file. The values are templates too; secrets are only available here.
	Env     map[string]string `yaml:"env" json:"-"`
	Compose string            `yaml:"compose" json:"-"`
}

// Field is one input of the form.
type Field struct {
	Name     string   `yaml:"name" json:"name"`
	Label    string   `yaml:"label" json:"label"`
	Help     string   `yaml:"help" json:"help,omitempty"`
	Type     string   `yaml:"type" json:"type"` // text, int, bool, select or password
	Default  string   `yaml:"default" json:"default"`
	Required bool     `yaml:"required" json:"required"`
	Pattern  string   `yaml:"pattern" json:"pattern,omitempty"` // for the whole value
	Min      *int     `yaml:"min" json:"min,omitempty"`
	Max      *int     `yaml:"max" json:"max,omitempty"`
	Options  []string `yaml:"options" json:"options,omitempty"`
	// OptionLabels are what people see instead of the options, in the same order.
	OptionLabels []string `yaml:"option_labels" json:"option_labels,omitempty"`
	// Format and Length describe a generated password: alnum (default), hex or base64, where Length counts bytes.
	Format string `yaml:"format" json:"-"`
	Length int    `yaml:"length" json:"-"`
	// Optional passwords belong to an account elsewhere, so the panel doesn't make them up.
	Optional bool `yaml:"optional" json:"optional,omitempty"`
	// Internal secrets are generated once and never need to be shown.
	Internal bool `yaml:"internal" json:"internal,omitempty"`

	pattern *regexp.Regexp
}

// Port is a port that the app listens on.
type Port struct {
	ID        string `yaml:"id" json:"id"`
	Label     string `yaml:"label" json:"label"`
	Container int    `yaml:"container" json:"container"`
	Count     int    `yaml:"count" json:"count"` // consecutive ports, 1 by default
	Protocol  string `yaml:"protocol" json:"protocol"`
	Host      int    `yaml:"host" json:"host"` // suggested port on the server
	// HTTP ports are published on 127.0.0.1 and meant to be exposed through nginx.
	HTTP bool `yaml:"http" json:"http"`
	// SameAsContainer: the app announces its own port, so both numbers must be equal.
	SameAsContainer bool `yaml:"same_as_container" json:"same_as_container"`
}

// Resources are the suggested limits of the whole stack.
type Resources struct {
	MemoryMB    int `yaml:"memory_mb" json:"memory_mb"`
	MinMemoryMB int `yaml:"min_memory_mb" json:"min_memory_mb"`
	CPUPercent  int `yaml:"cpu_percent" json:"cpu_percent"`
	Tasks       int `yaml:"tasks" json:"tasks"`
}

// Console runs inside a container, through stack.exec, for each line that the user enters.
type Console struct {
	Service string   `yaml:"service" json:"service"`
	Command []string `yaml:"command" json:"command"`
	// Stdin is how the command gets the line. Otherwise it is appended as arguments, which every local user can read.
	Stdin bool `yaml:"stdin" json:"stdin"`
	// Say is the console command that shows a text to the players. Its last element "{{text}}" stands for the text.
	Say []string `yaml:"say" json:"-"`
}

// Load reads every recipe in the folder "docker" and fails if one of them is wrong.
func Load(files fs.FS) ([]Recipe, error) {
	names, err := fs.Glob(files, "docker/*.yaml")
	if err != nil {
		return nil, err
	}
	var list []Recipe
	var errs []error
	for _, name := range names {
		r, err := load(files, name)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", name, err))
			continue
		}
		list = append(list, r)
	}
	if len(names) == 0 {
		errs = append(errs, errors.New("no recipes found"))
	}
	slices.SortFunc(list, func(a, b Recipe) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	return list, errors.Join(errs...)
}

// Find reads one recipe, for whoever needs no other. It is false for one that isn't in the catalog any more.
func Find(files fs.FS, id string) (r Recipe, known bool, err error) {
	if !idPattern.MatchString(id) {
		return r, false, nil
	}
	r, err = load(files, "docker/"+id+".yaml")
	if errors.Is(err, fs.ErrNotExist) {
		return Recipe{}, false, nil
	}
	return r, err == nil, err
}

func load(files fs.FS, name string) (r Recipe, err error) {
	data, err := fs.ReadFile(files, name)
	if err != nil {
		return r, err
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&r); err != nil {
		return r, err
	}
	if err := dec.Decode(new(any)); !errors.Is(err, io.EOF) {
		return r, errors.New("more than one YAML document")
	}
	if want := strings.TrimSuffix(path.Base(name), ".yaml"); r.ID != want {
		return r, fmt.Errorf("the id must be %q like the file name", want)
	}
	return r, r.check()
}

var (
	idPattern    = regexp.MustCompile(`\A[a-z][a-z0-9-]{1,39}\z`)
	fieldPattern = regexp.MustCompile(`\A[a-z][a-z0-9_]{0,39}\z`)
	envPattern   = regexp.MustCompile(`\A[A-Z][A-Z0-9_]{0,60}\z`)
	pinnedImage  = regexp.MustCompile(`\A[a-z0-9][a-z0-9./_-]*:[A-Za-z0-9][A-Za-z0-9._-]*@sha256:[0-9a-f]{64}\z`)
)

func (r *Recipe) check() error {
	docs, err := url.Parse(r.Docs)
	switch {
	case !idPattern.MatchString(r.ID):
		return errors.New("not a valid id")
	case r.Name == "" || r.Description == "":
		return errors.New("name or description is missing")
	case !slices.Contains([]string{"game", "web", "tool"}, r.Category):
		return errors.New("unknown category")
	case err != nil || docs.Scheme != "https" || docs.Host == "":
		return errors.New("docs must be an https address")
	case !pinnedImage.MatchString(r.Image) || strings.Contains(r.Image, ":latest@"):
		return errors.New("image needs a version tag and a digest")
	case r.Resources.MinMemoryMB < 256 || r.Resources.MemoryMB < r.Resources.MinMemoryMB || r.Resources.CPUPercent < 5 || r.Resources.Tasks < 64:
		return errors.New("resources are missing or too small")
	}
	for _, check := range []func() error{r.checkFields, r.checkPorts, r.checkLogin, r.checkModule, r.checkSavegame, r.checkConfigs} {
		if err := check(); err != nil {
			return err
		}
	}
	for name := range r.Env {
		if !envPattern.MatchString(name) || strings.HasPrefix(name, "DOCKER_") || strings.HasPrefix(name, "COMPOSE_") {
			return fmt.Errorf("env: %q is not a valid name", name)
		}
	}
	project, err := r.Render(r.Example())
	if err != nil {
		return err
	}
	if err := r.checkProject(project); err != nil {
		return err
	}
	return r.checkModuleEnv()
}

// checkLogin makes every recipe say who gets in first. There is no value for a publicly known login, on purpose.
func (r *Recipe) checkLogin() error {
	switch r.FirstLogin {
	case "none": // no accounts, or players only
		if r.Category != "game" {
			return errors.New("first_login: only games come without a login")
		}
	case "generated":
		if !slices.ContainsFunc(r.Fields, func(f Field) bool { return f.Type == "password" && !f.Internal }) {
			return errors.New("first_login: needs a generated password that the user can see")
		}
	case "first_visitor":
		if !slices.ContainsFunc(r.Ports, func(p Port) bool { return p.HTTP }) {
			return errors.New("first_login: the setup page needs an HTTP port, which stays on loopback")
		}
		if !slices.ContainsFunc(r.Notes, func(n string) bool { return strings.Contains(n, "first visitor") }) {
			return errors.New("first_login: a note must warn about the first visitor")
		}
	default:
		return errors.New("first_login must be none, generated or first_visitor; an app with a known default login is not allowed")
	}
	return nil
}

var (
	secretName = regexp.MustCompile(`(?i)(PASS|PASSWORD|PASSWD|SECRET|TOKEN)\z`)
	variable   = regexp.MustCompile(`\A\$\{([A-Z][A-Z0-9_]*)\}\z`)
)

// checkSecrets refuses passwords written into the recipe: each one must come from a generated field.
func (r *Recipe) checkSecrets(env map[string]string) error {
	for name, v := range env {
		if !secretName.MatchString(name) {
			continue
		}
		m := variable.FindStringSubmatch(v)
		if m == nil || !slices.ContainsFunc(r.Fields, func(f Field) bool {
			return f.Type == "password" && r.Env[m[1]] == "{{."+f.Name+"}}"
		}) {
			return fmt.Errorf("compose: %s must be a variable with a generated password", name)
		}
	}
	return nil
}

func (r *Recipe) checkFields() error {
	seen := map[string]bool{}
	for i := range r.Fields {
		f := &r.Fields[i]
		if !fieldPattern.MatchString(f.Name) || f.Label == "" || seen[f.Name] {
			return fmt.Errorf("field %q: name or label is missing or used twice", f.Name)
		}
		seen[f.Name] = true
		if err := f.check(); err != nil {
			return fmt.Errorf("field %s: %w", f.Name, err)
		}
	}
	return nil
}

func (f *Field) check() (err error) {
	switch f.Type {
	case "text", "int", "bool":
	case "select":
		if len(f.Options) < 2 {
			return errors.New("needs options")
		}
		if len(f.OptionLabels) > 0 && len(f.OptionLabels) != len(f.Options) {
			return errors.New("needs a label for each option")
		}
	case "password":
		if f.Default != "" {
			return errors.New("a password is generated and has no default")
		}
		if f.Pattern != "" && (f.Format != "" || f.Optional) {
			return errors.New("a pattern is only for generated passwords of letters and digits")
		}
		if f.Optional {
			return nil
		}
		if f.Length < 16 || f.Length > 128 {
			return errors.New("length must be between 16 and 128")
		}
		if !slices.Contains([]string{"", "alnum", "hex", "base64"}, f.Format) {
			return errors.New("unknown format")
		}
	default:
		return errors.New("unknown type")
	}
	if f.Pattern != "" {
		if f.pattern, err = regexp.Compile(`\A(?:` + f.Pattern + `)\z`); err != nil {
			return err
		}
	}
	if f.Default == "" { // the form asks for it, or it may stay empty
		return nil
	}
	return f.Check(f.Default)
}

func (r *Recipe) checkPorts() error {
	seen := map[string]bool{}
	for i := range r.Ports {
		p := &r.Ports[i]
		p.Count = max(p.Count, 1)
		switch {
		case !fieldPattern.MatchString(p.ID) || p.Label == "" || seen[p.ID]:
			return fmt.Errorf("port %q: id or label is missing or used twice", p.ID)
		case p.Protocol != "tcp" && p.Protocol != "udp":
			return fmt.Errorf("port %s: protocol must be tcp or udp", p.ID)
		case p.Container < 1 || p.Container+p.Count-1 > 65535:
			return fmt.Errorf("port %s: container port is out of range", p.ID)
		case p.HTTP && (p.Protocol != "tcp" || p.Count != 1):
			return fmt.Errorf("port %s: an HTTP port is a single TCP port", p.ID)
		}
		if err := p.checkHost(p.Host); err != nil {
			return err
		}
		seen[p.ID] = true
	}
	return nil
}

func (p Port) checkHost(host int) error {
	if err := validate.HostPorts(host, host+p.Count-1); err != nil {
		return fmt.Errorf("port %s: %w", p.ID, err)
	}
	if p.SameAsContainer && host != p.Container {
		return fmt.Errorf("port %s: this app needs port %d", p.ID, p.Container)
	}
	return nil
}

// checkProject looks at the rendered result: the linter has no objection, and what the recipe names exists.
func (r *Recipe) checkProject(p Project) error {
	for _, f := range validate.LintCompose(p.Compose) {
		if f.Blocking || f.Rule == "image-not-pinned" || f.Rule == "no-memory-limit" || f.Rule == "no-healthcheck" {
			return fmt.Errorf("compose: %s: %s (%s)", f.Service, f.Message, f.Rule)
		}
	}
	var project struct {
		Services map[string]struct {
			Image       string
			Environment map[string]string // the list form fails here, so nothing in it goes unchecked
		}
	}
	if err := yaml.Unmarshal([]byte(p.Compose), &project); err != nil {
		return err
	}
	main := false
	for _, s := range project.Services {
		main = main || s.Image == r.Image
		if err := r.checkSecrets(s.Environment); err != nil {
			return err
		}
	}
	if !main {
		return errors.New("compose: no service uses the image of the recipe")
	}
	if c := r.Console; c != nil {
		if _, ok := project.Services[c.Service]; !ok || len(c.Command) == 0 {
			return fmt.Errorf("console: no command, or no service %q", c.Service)
		}
		if err := c.checkSay(); err != nil {
			return err
		}
	}
	return nil
}
