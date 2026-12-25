package llm

import (
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"slices"

	"github.com/google/jsonschema-go/jsonschema"
)

// form checks a value against a JSON schema.
type form struct{ resolved *jsonschema.Resolved }

func newForm(raw json.RawMessage) (*form, error) {
	var schema jsonschema.Schema
	if err := json.Unmarshal(raw, &schema); err != nil {
		return nil, fmt.Errorf("read the schema: %w", err)
	}
	resolved, err := schema.Resolve(nil) // without a loader, a reference to another address is an error
	if err != nil {
		return nil, fmt.Errorf("resolve the schema: %w", err)
	}
	return &form{resolved}, nil
}

func (f *form) check(value json.RawMessage) error {
	var v map[string]any
	if jsonv2.Unmarshal(value, &v) != nil || v == nil { // v2 refuses repeated names
		return errors.New("the answer isn't a JSON object")
	}
	if f.resolved.Validate(v) != nil {
		return errors.New("the answer doesn't fit the schema")
	}
	return nil
}

// limits are keywords that Anthropic refuses in the schema of an answer. The form checks them afterwards.
var limits = []string{"minLength", "maxLength", "pattern", "minItems", "maxItems", "uniqueItems", "minimum", "maximum", "exclusiveMinimum", "exclusiveMaximum", "multipleOf"}

// withoutLimits returns the schema without the keywords in limits.
func withoutLimits(raw json.RawMessage) (map[string]any, error) {
	var schema map[string]any
	if err := json.Unmarshal(raw, &schema); err != nil {
		return nil, fmt.Errorf("read the schema: %w", err)
	}
	walk(schema, func(node map[string]any) {
		for _, name := range limits {
			delete(node, name)
		}
	})
	return schema, nil
}

// walk visits the schema and every schema inside it, but not the names of properties, which may be called like a keyword.
func walk(node map[string]any, visit func(map[string]any)) {
	visit(node)
	for name, v := range node {
		switch v := v.(type) {
		case map[string]any:
			switch name {
			case "properties", "patternProperties", "$defs", "definitions", "dependentSchemas":
				for _, inner := range v {
					if inner, ok := inner.(map[string]any); ok {
						walk(inner, visit)
					}
				}
			case "items", "additionalItems", "unevaluatedItems", "contains", "additionalProperties", "unevaluatedProperties", "propertyNames", "not", "if", "then", "else":
				walk(v, visit)
			}
		case []any:
			if name != "anyOf" && name != "allOf" && name != "oneOf" && name != "prefixItems" && name != "items" {
				continue
			}
			for _, inner := range v {
				if inner, ok := inner.(map[string]any); ok {
					walk(inner, visit)
				}
			}
		}
	}
}

// strict reports whether the schema meets what OpenAI and Mistral demand before they enforce it: every property is
// required and no others are allowed.
func strict(raw json.RawMessage) bool {
	var schema map[string]any
	if json.Unmarshal(raw, &schema) != nil {
		return false
	}
	ok := true
	walk(schema, func(node map[string]any) {
		properties, isObject := node["properties"].(map[string]any)
		if !isObject {
			ok = ok && node["type"] != "object"
			return
		}
		required, _ := node["required"].([]any)
		for name := range properties {
			ok = ok && slices.Contains(required, any(name))
		}
		ok = ok && node["additionalProperties"] == false
	})
	return ok
}

// inWords asks for the form in the prompt, for providers that enforce nothing.
func inWords(schema json.RawMessage) string {
	out := "\n\nAnswer with one JSON object and nothing else. It has to fit this JSON schema:\n" + string(schema)
	var root map[string]any
	if json.Unmarshal(schema, &root) != nil {
		return out
	}
	if example, err := json.Marshal(example(root)); err == nil {
		out += "\nAn example of the form, not of the content:\n" + string(example)
	}
	return out
}

func example(node map[string]any) any {
	if values, ok := node["enum"].([]any); ok && len(values) > 0 {
		return values[0]
	}
	kind := node["type"]
	if kinds, ok := kind.([]any); ok && len(kinds) > 0 {
		kind = kinds[0]
	}
	switch kind {
	case "object":
		out := map[string]any{}
		properties, _ := node["properties"].(map[string]any)
		for name, inner := range properties {
			if inner, ok := inner.(map[string]any); ok {
				out[name] = example(inner)
			}
		}
		return out
	case "array":
		if items, ok := node["items"].(map[string]any); ok {
			return []any{example(items)}
		}
		return []any{}
	case "string":
		return "text"
	case "integer", "number":
		return 1
	case "boolean":
		return true
	}
	return nil
}

// takesObject says whether a schema of a tool has the form that all providers want.
func takesObject(schema json.RawMessage) bool {
	var s struct {
		Type       string                     `json:"type"`
		Properties map[string]json.RawMessage `json:"properties"`
		Required   []string                   `json:"required"`
	}
	return json.Unmarshal(schema, &s) == nil && s.Type == "object"
}
