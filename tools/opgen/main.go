// Command opgen turns spec/agent/ops.yaml into Go types, validators, a dispatcher and a client.
package main

import (
	"bytes"
	"fmt"
	"go/format"
	"log"
	"os"
	"reflect"
	"strings"
	"text/template"

	"gopkg.in/yaml.v3"
)

type field struct {
	Name     string
	Type     string `yaml:"type"`
	Rule     string `yaml:"rule"`
	Doc      string `yaml:"doc"` // for readers of the spec
	Enum     []any  `yaml:"enum"`
	Min      *int64 `yaml:"min"`
	Max      *int64 `yaml:"max"`
	MinItems int    `yaml:"min_items"`
	MaxItems int    `yaml:"max_items"`
	Optional bool   `yaml:"optional"`
	Secret   bool   `yaml:"secret"`
}

type fields []field

func (f *fields) UnmarshalYAML(n *yaml.Node) error {
	return decodeEntries(n, field{}, func(name string, x field) {
		x.Name = name
		*f = append(*f, x)
	})
}

// decodeEntries reads the values of a mapping in their order. Each starts as a copy of preset.
func decodeEntries[T any](n *yaml.Node, preset T, add func(name string, x T)) error {
	for i := 0; i < len(n.Content); i += 2 {
		x := preset
		if err := onlyKeys(n.Content[i+1], x); err != nil {
			return fmt.Errorf("%s: %w", n.Content[i].Value, err)
		}
		if err := n.Content[i+1].Decode(&x); err != nil {
			return err
		}
		add(n.Content[i].Value, x)
	}
	return nil
}

// onlyKeys refuses keys that no field of the struct reads: a misspelt "secret" would put a password into the log.
func onlyKeys(n *yaml.Node, into any) error {
	known := map[string]bool{}
	t := reflect.TypeOf(into)
	for field := range t.Fields() {
		known[field.Tag.Get("yaml")] = true
	}
	for i := 0; n.Kind == yaml.MappingNode && i < len(n.Content); i += 2 {
		if key := n.Content[i].Value; key == "" || !known[key] {
			return fmt.Errorf("line %d: unknown key %q", n.Content[i].Line, key)
		}
	}
	return nil
}

type op struct {
	Name    string
	Doc     string `yaml:"doc"`
	Mutates bool   `yaml:"mutates"`
	Timeout int    `yaml:"timeout"`
	Input   fields `yaml:"input"`
	Output  fields `yaml:"output"`
}

type spec struct {
	Version string `yaml:"version"`
	Types   orderedTypes
	Ops     orderedOps
}

type namedType struct {
	Name   string
	Fields fields
}

type orderedTypes []namedType

func (o *orderedTypes) UnmarshalYAML(n *yaml.Node) error {
	for i := 0; i < len(n.Content); i += 2 {
		t := namedType{Name: n.Content[i].Value}
		if err := n.Content[i+1].Decode(&t.Fields); err != nil {
			return err
		}
		*o = append(*o, t)
	}
	return nil
}

type orderedOps []op

func (o *orderedOps) UnmarshalYAML(n *yaml.Node) error {
	return decodeEntries(n, op{Timeout: 30}, func(name string, x op) {
		x.Name = name
		*o = append(*o, x)
	})
}

var initialisms = map[string]string{
	"id": "ID", "ip": "IP", "ips": "IPs", "php": "PHP", "mb": "MB", "s": "S", "db": "DB", "url": "URL", "pem": "PEM",
	"cpu": "CPU", "ssh": "SSH", "os": "OS", "http3": "HTTP3", "https": "HTTPS", "hsts": "HSTS", "rps": "RPS", "etag": "ETag",
}

func goName(s string) string {
	var b strings.Builder
	for _, p := range strings.FieldsFunc(s, func(r rune) bool { return r == '_' || r == '.' }) {
		if v, ok := initialisms[p]; ok {
			b.WriteString(v)
			continue
		}
		b.WriteString(strings.ToUpper(p[:1]) + p[1:])
	}
	return b.String()
}

func goType(t string) string {
	if t == "bytes" {
		return "[]byte"
	}
	return t
}

func isStruct(t string) bool {
	t = strings.TrimPrefix(t, "[]")
	return t[0] >= 'A' && t[0] <= 'Z'
}

// validateField returns the checks for one field of receiver v.
func validateField(f field) string {
	var b strings.Builder
	ref := "v." + goName(f.Name)
	path := fmt.Sprintf("%q", f.Name)
	list := strings.HasPrefix(f.Type, "[]")
	elem := strings.TrimPrefix(f.Type, "[]")
	if list && f.MaxItems == 0 {
		log.Fatalf("list %q needs max_items", f.Name)
	}
	if elem == "string" && f.Rule == "" && len(f.Enum) == 0 {
		log.Fatalf("input string %q needs a rule or enum", f.Name)
	}
	if f.Type == "bytes" {
		fmt.Fprintf(&b, "if len(%s) > %d { return validate.Errorf(%s, \"too large\") }\n", ref, *f.Max, path)
		return b.String()
	}
	if list {
		fmt.Fprintf(&b, "if n := len(%s); n < %d || n > %d { return validate.Errorf(%s, \"wrong number of entries\") }\n", ref, f.MinItems, f.MaxItems, path)
		fmt.Fprintf(&b, "for _, x := range %s {\n", ref)
		switch {
		case isStruct(elem):
			fmt.Fprintf(&b, "if err := x.Validate(); err != nil { return validate.Wrap(%s, err) }\n", path)
		case elem == "int":
			fmt.Fprintf(&b, "if x < %d || x > %d { return validate.Errorf(%s, \"out of range\") }\n", *f.Min, *f.Max, path)
		default:
			fmt.Fprintf(&b, "if err := validate.%s(x); err != nil { return validate.Wrap(%s, err) }\n", f.Rule, path)
		}
		b.WriteString("}\n")
		return b.String()
	}
	if isStruct(elem) {
		fmt.Fprintf(&b, "if err := %s.Validate(); err != nil { return validate.Wrap(%s, err) }\n", ref, path)
		return b.String()
	}
	if len(f.Enum) > 0 {
		var cases []string
		for _, e := range f.Enum {
			if s, ok := e.(string); ok {
				cases = append(cases, fmt.Sprintf("%q", s))
			} else {
				cases = append(cases, fmt.Sprint(e))
			}
		}
		fmt.Fprintf(&b, "switch %s {\ncase %s:\ndefault: return validate.Errorf(%s, \"not an allowed value\")\n}\n", ref, strings.Join(cases, ", "), path)
	}
	if f.Rule != "" {
		check := fmt.Sprintf("if err := validate.%s(%s); err != nil { return validate.Wrap(%s, err) }\n", f.Rule, ref, path)
		if f.Optional {
			check = fmt.Sprintf("if %s != \"\" {\n%s}\n", ref, check)
		}
		b.WriteString(check)
	}
	if elem == "int" || elem == "int64" {
		if f.Min == nil && f.Max == nil && len(f.Enum) == 0 {
			log.Fatalf("input number %q needs min or max", f.Name)
		}
		if f.Min != nil {
			fmt.Fprintf(&b, "if %s < %d { return validate.Errorf(%s, \"too small\") }\n", ref, *f.Min, path)
		}
		if f.Max != nil {
			fmt.Fprintf(&b, "if %s > %d { return validate.Errorf(%s, \"too large\") }\n", ref, *f.Max, path)
		}
	}
	return b.String()
}

// redactField returns the statement that hides secrets of one field, or nothing.
func redactField(f field, secretTypes map[string]bool) string {
	ref := "v." + goName(f.Name)
	elem := strings.TrimPrefix(f.Type, "[]")
	switch {
	case f.Secret && f.Type == "bytes":
		return ref + " = nil\n"
	case f.Secret && f.Type == "string":
		return fmt.Sprintf("if %s != \"\" { %s = redacted }\n", ref, ref)
	case f.Secret && f.Type == "[]string":
		return fmt.Sprintf("if len(%s) > 0 { %s = []string{redacted} }\n", ref, ref)
	case f.Secret:
		log.Fatalf("%s: secret is not supported for %s", f.Name, f.Type) // better no code than a secret in the log
	case secretTypes[elem] && strings.HasPrefix(f.Type, "[]"):
		return fmt.Sprintf("%s = append(%s(nil), %s...)\nfor i := range %s { %s[i] = %s[i].Redact() }\n", ref, f.Type, ref, ref, ref, ref)
	case secretTypes[elem]:
		return fmt.Sprintf("%s = %s.Redact()\n", ref, ref)
	}
	return ""
}

const tpl = `// Code generated by tools/opgen from spec/agent/ops.yaml. DO NOT EDIT.

package ops

import (
	"context"
	"time"

	"bulwarkcp/internal/agent/validate"
)

// ProtocolVersion is checked on every request: same major, minor not newer than the agent's.
const ProtocolVersion = "{{.Version}}"

const redacted = "[redacted]"

{{define "struct"}}
type {{.Name}} struct {
{{range .Fields}}	{{go .Name}} {{gotype .Type}} ` + "`json:\"{{.Name}}{{if .Optional}},omitempty{{end}}\"`" + `
{{end}}}
{{end}}
{{define "checks"}}
func (v {{.Name}}) Validate() error {
{{range .Fields}}{{check .}}{{end}}	return nil
}

// Redact returns a copy that is safe to log.
func (v {{.Name}}) Redact() {{.Name}} {
{{range .Fields}}{{redact .}}{{end}}	return v
}
{{end}}
{{range .Types}}{{template "struct" .}}{{if input .Name}}{{template "checks" .}}{{end}}{{end}}
{{range .Ops}}{{template "struct" (in .)}}{{template "checks" (in .)}}{{template "struct" (out .)}}{{end}}

// Handler implements every operation.
type Handler interface {
{{range .Ops}}	// {{go .Name}}: {{.Doc}}
	{{go .Name}}(ctx context.Context, in {{go .Name}}In) ({{go .Name}}Out, error)
{{end}}}

// Table maps operation names to handlers.
func Table(h Handler) map[string]Op {
	return map[string]Op{
{{range .Ops}}		"{{.Name}}": define({{.Mutates}}, {{.Timeout}}*time.Second, h.{{go .Name}}),
{{end}}	}
}

{{range .Ops}}
// {{go .Name}}: {{.Doc}}
func (c *Client) {{go .Name}}(ctx context.Context, in {{go .Name}}In) ({{go .Name}}Out, error) {
	return call[{{go .Name}}In, {{go .Name}}Out](ctx, c, "{{.Name}}", {{.Timeout}}*time.Second, in)
}
{{end}}`

func main() {
	raw, err := os.ReadFile("spec/agent/ops.yaml")
	if err != nil {
		log.Fatal(err)
	}
	var s spec
	if err := yaml.Unmarshal(raw, &s); err != nil {
		log.Fatal(err)
	}
	byName := map[string]fields{}
	for _, t := range s.Types {
		byName[t.Name] = t.Fields
	}
	inputs := map[string]bool{}
	var mark func(fields)
	mark = func(fs fields) {
		for _, f := range fs {
			if e := strings.TrimPrefix(f.Type, "[]"); isStruct(e) && !inputs[e] {
				if byName[e] == nil {
					log.Fatalf("unknown type %s", e)
				}
				inputs[e] = true
				mark(byName[e])
			}
		}
	}
	for _, o := range s.Ops {
		mark(o.Input)
	}
	secret := map[string]bool{}
	for range s.Types { // repeat until nested types settle
		for _, t := range s.Types {
			for _, f := range t.Fields {
				if f.Secret || secret[strings.TrimPrefix(f.Type, "[]")] {
					secret[t.Name] = true
				}
			}
		}
	}
	t := template.Must(template.New("").Funcs(template.FuncMap{
		"go": goName, "gotype": goType, "check": validateField,
		"redact": func(f field) string { return redactField(f, secret) },
		"input":  func(n string) bool { return inputs[n] },
		"in":     func(o op) namedType { return namedType{goName(o.Name) + "In", o.Input} },
		"out":    func(o op) namedType { return namedType{goName(o.Name) + "Out", o.Output} },
	}).Parse(tpl))
	var buf bytes.Buffer
	if err := t.Execute(&buf, s); err != nil {
		log.Fatal(err)
	}
	src, err := format.Source(buf.Bytes())
	if err != nil {
		log.Fatalf("%v\n%s", err, buf.Bytes())
	}
	if err := os.WriteFile("internal/agent/ops/ops.gen.go", src, 0o644); err != nil {
		log.Fatal(err)
	}
}
