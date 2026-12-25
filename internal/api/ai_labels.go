package api

import (
	"regexp"
	"strconv"
	"strings"
	"sync"

	"bulwarkcp/internal/redact"
)

// maxLabels limits how many addresses are remembered. The oldest go first; a tool then asks the model to look again.
const maxLabels = 5000

// placeholder is what a Masker leaves behind. None may ever be saved in place of the real value.
var placeholder = regexp.MustCompile(`\[(?:(?:ip|email|id)-[0-9a-f]{1,8}|secret)\]|\[value of [^\]\n]{1,200} hidden, \d+ characters\]`)

// labels remembers which address is behind a label, for the person and for tools that write. A model never gets it back.
type labels struct {
	mu     sync.Mutex
	values map[string]string
	order  []string
}

// scope separates agents and people: a label only works for the one it was made for.
func (c toolCaller) scope() string {
	return strings.Join([]string{strconv.FormatInt(c.who.User.ID, 10), strconv.FormatInt(deref(c.agentID()), 10)}, "/") + " "
}

func (l *labels) remember(scope string, m *redact.Masker) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.values == nil {
		l.values = map[string]string{}
	}
	for label, value := range m.Addresses() {
		if _, known := l.values[scope+label]; !known {
			l.values[scope+label] = value
			l.order = append(l.order, scope+label)
		}
	}
	if extra := len(l.order) - maxLabels; extra > 0 {
		for _, key := range l.order[:extra] {
			delete(l.values, key)
		}
		l.order = append([]string(nil), l.order[extra:]...)
	}
}

// restore puts the addresses back. What it doesn't know stays as it is.
func (l *labels) restore(scope, text string) string {
	return placeholder.ReplaceAllStringFunc(text, func(label string) string {
		l.mu.Lock()
		defer l.mu.Unlock()
		if value, ok := l.values[scope+label]; ok {
			return value
		}
		return label
	})
}

// unmask restores every string of a tool's input and refuses what it can't restore.
func (l *labels) unmask(scope string, v any) (any, error) {
	switch v := v.(type) {
	case string:
		text := l.restore(scope, v)
		if left := placeholder.FindString(text); left != "" {
			return nil, badInput("body", "%s is a placeholder for a hidden value and can't be saved. Leave out this field to keep it as it is, or read it again.", left)
		}
		return text, nil
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			next, err := l.unmask(scope, item)
			if err != nil {
				return nil, err
			}
			out[i] = next
		}
		return out, nil
	case map[string]any:
		out := make(map[string]any, len(v))
		for key, item := range v {
			next, err := l.unmask(scope, item)
			if err != nil {
				return nil, err
			}
			out[key] = next
		}
		return out, nil
	}
	return v, nil
}

// labelWriter restores labels in a text that arrives in pieces, which can end in the middle of one.
type labelWriter struct {
	restore func(string) string
	held    string
}

const longestLabel = 24

func (w *labelWriter) push(piece string) string {
	text := w.held + piece
	w.held = ""
	if at := strings.LastIndexByte(text, '['); at >= 0 && len(text)-at < longestLabel && !strings.Contains(text[at:], "]") {
		text, w.held = text[:at], text[at:]
	}
	return w.restore(text)
}

func (w *labelWriter) rest() string {
	text := w.held
	w.held = ""
	return text
}
