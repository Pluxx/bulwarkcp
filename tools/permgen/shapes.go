package main

import (
	"fmt"
	"log"
	"maps"
	"slices"
	"strings"
)

type schema struct {
	Ref       string            `yaml:"$ref"`
	Type      string            `yaml:"type"`
	Enum      []string          `yaml:"enum"`
	MaxLength int               `yaml:"maxLength"`
	MaxItems  int               `yaml:"maxItems"`
	Minimum   *int64            `yaml:"minimum"`
	Maximum   *int64            `yaml:"maximum"`
	Items     *schema           `yaml:"items"`
	Fields    map[string]schema `yaml:"properties"`
	Values    any               `yaml:"additionalProperties"`
	ReadOnly  bool              `yaml:"readOnly"`
	AllOf     any               `yaml:"allOf"`
	AnyOf     any               `yaml:"anyOf"`
	OneOf     any               `yaml:"oneOf"`
}

// shapeWriter writes the shape of each named schema once.
type shapeWriter struct {
	schemas map[string]schema
	done    map[string]string
}

func shapeName(schema string) string { return "shape" + schema }

// body describes the request body of an operation. Lists and texts without a limit are an error: the limits are what
// keeps a small request from growing into a lot of memory.
func (w shapeWriter) body(o operation) string {
	out := ""
	if o.MaxBody != 0 {
		out = fmt.Sprintf(", MaxBody: %d", o.MaxBody)
	}
	if o.Body == nil {
		return out
	}
	if _, ok := o.Body.Content["application/octet-stream"]; ok {
		return out + ", RawBody: true"
	}
	content, ok := o.Body.Content["application/json"]
	if !ok || content.Schema.Ref == "" {
		log.Fatalf("%s: a request body is a named JSON schema or application/octet-stream", o.ID)
	}
	return out + ", Body: " + w.ref(content.Schema.Ref)
}

func (w shapeWriter) ref(ref string) string {
	name := strings.TrimPrefix(ref, "#/components/schemas/")
	if _, ok := w.done[name]; !ok {
		s, ok := w.schemas[name]
		if !ok {
			log.Fatalf("there is no schema %s", ref)
		}
		w.done[name] = "" // stops a recursion here; Go then refuses the generated code
		w.done[name] = "&shape{" + w.fields(name, s) + "}"
	}
	return shapeName(name)
}

func (w shapeWriter) shape(at string, s schema) string {
	if s.Ref != "" {
		return w.ref(s.Ref)
	}
	return "{" + w.fields(at, s) + "}"
}

func (w shapeWriter) fields(at string, s schema) string {
	if s.AllOf != nil || s.AnyOf != nil || s.OneOf != nil {
		log.Fatalf("%s: permgen does not know allOf, anyOf and oneOf", at)
	}
	switch {
	case s.ReadOnly: // ignored by the server
		return ""
	case len(s.Enum) > 0:
		return fmt.Sprintf("Enum: %#v", s.Enum)
	case s.Type == "string":
		if s.MaxLength == 0 {
			log.Fatalf("%s: a text in a request needs maxLength", at)
		}
		return fmt.Sprintf("Max: %d", s.MaxLength)
	case s.Type == "array":
		if s.MaxItems == 0 || s.Items == nil {
			log.Fatalf("%s: a list in a request needs items and maxItems", at)
		}
		items := w.shape(at+"[]", *s.Items)
		if s.Items.Ref == "" {
			items = "&shape" + items
		}
		return fmt.Sprintf("Max: %d, Items: %s", s.MaxItems, items)
	case s.Type == "integer" && s.Minimum != nil && s.Maximum != nil:
		return fmt.Sprintf("Min: %d, Max: %d, Number: true", *s.Minimum, *s.Maximum)
	case s.Type == "object" && s.Values != nil:
		return "Free: true"
	case s.Type == "object" && s.Fields != nil:
		var b strings.Builder
		for _, name := range slices.Sorted(maps.Keys(s.Fields)) {
			fmt.Fprintf(&b, "%q: %s, ", name, w.shape(at+"."+name, s.Fields[name]))
		}
		return "Fields: map[string]*shape{" + b.String() + "}"
	case s.Type == "integer" || s.Type == "number" || s.Type == "boolean":
		return ""
	}
	log.Fatalf("%s: permgen does not know this schema", at)
	return ""
}
