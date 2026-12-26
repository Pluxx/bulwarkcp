package history

import (
	"bytes"
	"cmp"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"bulwarkcp/internal/redact"
	"bulwarkcp/internal/secrets"
)

// State is a set of settings by their path, such as php.memory_mb. A list is one setting.
type State struct {
	Values map[string]json.RawMessage `json:"values,omitempty"`
	// Secrets only tell whether a value is still the same. Nobody can get it back from here.
	Secrets map[string]string `json:"secrets,omitempty"`
	// Large are values that take too much space, kept in the same way.
	Large map[string]string `json:"large,omitempty"`
}

// Of takes any settings with a JSON form, so that new ones need no code here. What is null counts as missing.
func Of(settings any) (State, error) {
	s := none()
	raw, err := json.Marshal(settings)
	if err != nil {
		return s, fmt.Errorf("read settings: %w", err)
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var plain map[string]any
	if err := d.Decode(&plain); err != nil {
		return s, fmt.Errorf("read settings: %w", err)
	}
	return s, s.flatten("", plain)
}

func (s State) flatten(prefix string, fields map[string]any) error {
	for key, v := range fields {
		path := prefix + key
		if inner, ok := v.(map[string]any); ok && len(inner) > 0 {
			if err := s.flatten(path+".", inner); err != nil {
				return err
			}
			continue
		}
		if v == nil {
			continue
		}
		raw, err := json.Marshal(v)
		if err != nil {
			return fmt.Errorf("read the setting %s: %w", path, err)
		}
		s.Values[path] = raw
	}
	return nil
}

// Into writes the settings into v, which has the form that Of took. What has no value here is left out.
func (s State) Into(v any) error {
	root := map[string]any{}
	for _, path := range slices.Sorted(maps.Keys(s.Values)) {
		at, keys := root, strings.Split(path, ".")
		for _, key := range keys[:len(keys)-1] {
			inner, ok := at[key].(map[string]any)
			if !ok { // also replaces the empty object that a setting was before
				inner = map[string]any{}
				at[key] = inner
			}
			at = inner
		}
		at[keys[len(keys)-1]] = s.Values[path]
	}
	raw, err := json.Marshal(root)
	if err == nil {
		err = json.Unmarshal(raw, v)
	}
	if err != nil {
		return fmt.Errorf("bring back settings: %w", err)
	}
	return nil
}

// AddSecret notes a value that must not be stored.
func (s State) AddSecret(box *secrets.Box, path, value string) (err error) {
	s.Secrets[path], err = fingerprint(box, path, value)
	return err
}

func fingerprint(box *secrets.Box, path, value string) (string, error) {
	key, err := box.Derive("revisions")
	if err != nil {
		return "", fmt.Errorf("compare values: %w", err)
	}
	sum := hmac.New(sha256.New, key)
	_, _ = sum.Write([]byte(path + "\x00" + value))
	return hex.EncodeToString(sum.Sum(nil)[:16]), nil
}

// shrink gives up the largest values until the rest fits.
func (s *State) shrink(box *secrets.Box) error {
	if s == nil {
		return nil
	}
	size := 0
	for path, raw := range s.Values {
		size += len(path) + len(raw)
	}
	if size <= maxState {
		return nil
	}
	paths := slices.SortedFunc(maps.Keys(s.Values), func(a, b string) int {
		return cmp.Or(cmp.Compare(len(s.Values[b]), len(s.Values[a])), cmp.Compare(a, b))
	})
	for _, path := range paths {
		if size <= maxState {
			break
		}
		size -= len(s.Values[path])
		if err := s.giveUp(box, path); err != nil {
			return err
		}
	}
	return nil
}

func (s State) giveUp(box *secrets.Box, path string) (err error) {
	s.Large[path], err = fingerprint(box, path, string(s.Values[path]))
	delete(s.Values, path)
	return err
}

// Like returns the settings in the form that stored has, so that both can be compared.
func (s State) Like(box *secrets.Box, stored State) (State, error) {
	out := none().With(s.Paths(), s)
	for path := range stored.Large {
		if _, ok := out.Values[path]; !ok {
			continue
		}
		if err := out.giveUp(box, path); err != nil {
			return out, err
		}
	}
	return out, nil
}

// Paths lists the settings in order.
func (s State) Paths() []string {
	out := slices.AppendSeq(slices.Collect(maps.Keys(s.Values)), maps.Keys(s.Secrets))
	out = slices.AppendSeq(out, maps.Keys(s.Large))
	slices.Sort(out)
	return slices.Compact(out)
}

// value is missing for an empty list, too: which of the two is stored says nothing.
func (s State) value(path string) string {
	if raw := string(s.Values[path]); raw != "[]" {
		return raw
	}
	return ""
}

// Same reports whether a setting has the same value in both.
func (s State) Same(path string, other State) bool {
	return s.value(path) == other.value(path) && s.Secrets[path] == other.Secrets[path] && s.Large[path] == other.Large[path]
}

// With returns the settings with some of them as they are in other.
func (s State) With(paths []string, other State) State {
	out := State{Values: maps.Clone(s.Values), Secrets: maps.Clone(s.Secrets), Large: maps.Clone(s.Large)}
	for _, path := range paths {
		delete(out.Values, path)
		delete(out.Secrets, path)
		delete(out.Large, path)
		if raw, ok := other.Values[path]; ok {
			out.Values[path] = raw
		}
		if sum, ok := other.Secrets[path]; ok {
			out.Secrets[path] = sum
		}
		if sum, ok := other.Large[path]; ok {
			out.Large[path] = sum
		}
	}
	return out
}

func changed(before, after State) []string {
	paths := append(before.Paths(), after.Paths()...)
	slices.Sort(paths)
	return slices.DeleteFunc(slices.Compact(paths), func(path string) bool { return before.Same(path, after) })
}

func none() State {
	return State{Values: map[string]json.RawMessage{}, Secrets: map[string]string{}, Large: map[string]string{}}
}

const (
	hidden   = "[secret]"
	tooLarge = "[too large to keep]"
)

// Text is a setting for people: a list has one entry on each line. Passwords that somebody wrote into a text are hidden, so never store
// the result as a setting.
func (s State) Text(path string) (string, error) {
	if _, ok := s.Secrets[path]; ok {
		return hidden, nil
	}
	if _, ok := s.Large[path]; ok {
		return tooLarge, nil
	}
	raw, ok := s.Values[path]
	if !ok {
		return "", nil
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		return "", fmt.Errorf("read the setting %s: %w", path, err)
	}
	m := new(redact.Masker)
	text, err := textOf(m, v)
	if err != nil {
		return "", fmt.Errorf("show the setting %s: %w", path, err)
	}
	if raw[0] != 't' && raw[0] != 'f' && text != "" && redact.SecretKey(path[strings.LastIndexByte(path, '.')+1:]) {
		return hidden, nil
	}
	for label, address := range m.Addresses() { // these are what a firewall is about
		text = strings.ReplaceAll(text, label, address)
	}
	return text, nil
}

func textOf(m *redact.Masker, v any) (string, error) {
	switch v := v.(type) {
	case string:
		return m.Text(v), nil
	case []any:
		return listText(m, v)
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return maskedLine(m, raw)
}

func maskedLine(m *redact.Masker, raw []byte) (string, error) {
	clean, err := m.JSON(raw)
	if err != nil {
		return "", err
	}
	var plain bytes.Buffer // without \u003c, which is only for models
	e := json.NewEncoder(&plain)
	e.SetEscapeHTML(false)
	var v any
	d := json.NewDecoder(bytes.NewReader(clean))
	d.UseNumber()
	if err := d.Decode(&v); err != nil {
		return "", err
	}
	if err := e.Encode(v); err != nil {
		return "", err
	}
	return strings.TrimSpace(plain.String()), nil
}

func listText(m *redact.Masker, items []any) (string, error) {
	var lines []string
	for _, item := range items {
		if line, ok := item.(string); ok {
			lines = append(lines, line)
		}
	}
	if len(items) == 0 {
		return "", nil
	}
	if len(lines) == len(items) { // together, because a password may follow its name as the next argument
		return strings.Join(m.Lines(lines), "\n"), nil
	}
	lines = lines[:0]
	for _, item := range items {
		line, err := textOf(m, item)
		if err != nil {
			return "", err
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n"), nil
}
