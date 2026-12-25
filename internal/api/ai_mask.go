package api

import (
	"bytes"
	"cmp"
	"encoding/json"
	"iter"
	"maps"
	"slices"
	"strings"

	"bulwarkcp/internal/redact"
)

const (
	// maskTail is longer than nearly every secret. One that is cut in two isn't recognized any more, and it lies in this part.
	maskTail = 8 << 10
	cutMark  = "[cut off]"

	maxRecorded  = 2000 // of the input of a tool call
	maxRecordedS = 600  // of one text in it, so that a long one doesn't push out the others
)

// maskedJSON returns at most the first keep bytes of the redacted document. It redacts only a little more than that,
// because this is slow. each limits single texts, 0 doesn't.
func maskedJSON(m *redact.Masker, raw []byte, keep, each int) (text string, cut bool, err error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		return "", false, err
	}
	c := cutter{m: m, each: each, left: 2*keep + maskTail, names: keep} // labels are often shorter than what they hide
	short, err := json.Marshal(c.shorten(v))
	if err != nil {
		return "", false, err
	}
	clean, err := m.JSON(short)
	if err != nil {
		return "", false, err
	}
	if each > 0 || len(clean) > keep {
		clean = shortFirst(clean, sortedLevels)
	}
	return clipText(string(clean), keep), c.cut || len(clean) > keep, nil
}

// sortedLevels is how deep shortFirst looks. Each level copies what is inside, and an agent chooses the depth.
const sortedLevels = 8

// shortFirst sorts the fields of each object by their length, so that a long one can't push out the others.
func shortFirst(raw []byte, levels int) []byte {
	if levels == 0 {
		return raw
	}
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) == nil && items != nil {
		parts := make([][]byte, len(items))
		for i, item := range items {
			parts[i] = shortFirst(item, levels-1)
		}
		return slices.Concat([]byte("["), bytes.Join(parts, []byte(",")), []byte("]"))
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return raw
	}
	keys := slices.SortedFunc(maps.Keys(fields), func(a, b string) int {
		return cmp.Or(len(fields[a])-len(fields[b]), strings.Compare(a, b))
	})
	parts := [][]byte{}
	for _, key := range keys {
		name, err := json.Marshal(key)
		if err != nil {
			return raw
		}
		parts = append(parts, slices.Concat(name, []byte(":"), shortFirst(fields[key], levels-1)))
	}
	return slices.Concat([]byte("{"), bytes.Join(parts, []byte(",")), []byte("}"))
}

// cutter shortens a document before it is redacted.
type cutter struct {
	m     *redact.Masker
	each  int
	left  int // bytes of text that still get in
	names int // bytes of names that get in after that, with a mark in place of their texts
	cut   bool
}

// text returns a cut text already redacted and without its end, where half a secret could stand.
func (c *cutter) text(s string) (short string, cut bool) {
	limit := c.left
	if c.each > 0 {
		limit = min(limit, c.each+maskTail)
	}
	if len(s) <= limit && (c.each == 0 || len(s) <= c.each) {
		c.left -= len(s)
		return s, false
	}
	c.cut = true
	part := clipText(s, max(0, limit))
	c.left -= len(part)
	masked := c.m.Text(part)
	if len(part) < len(s) {
		masked = clipText(masked, max(0, len(masked)-maskTail))
	}
	if c.each > 0 {
		masked = clipText(masked, c.each)
	}
	return masked + cutMark, true
}

func (c *cutter) shorten(v any) any {
	switch v := v.(type) {
	case string:
		short, _ := c.text(v)
		return short
	case []any:
		return c.list(v)
	case map[string]any:
		return c.object(v)
	}
	c.left -= 4
	return v
}

func (c *cutter) list(items []any) any {
	if lines, ok := allText(items); ok { // redacted together, see redact.Masker
		if c.each > 0 && len(lines) > 1 {
			return c.record(items, lines)
		}
		return c.lines(items, lines)
	}
	out := []any{}
	for _, item := range items {
		if c.left <= 0 {
			c.cut = true
			return append(out, cutMark)
		}
		c.left--
		out = append(out, c.shorten(item))
	}
	return out
}

// lines cuts a list at its end, already redacted and without its last part, where half a secret could stand.
func (c *cutter) lines(items []any, lines []string) any {
	fit, size := 0, 0
	for fit < len(lines) && size+len(lines[fit]) < c.left {
		size += len(lines[fit]) + 1
		fit++
	}
	if fit == len(lines) {
		c.left -= size + len(items)
		return items
	}
	c.cut = true
	masked := c.m.Lines(append(slices.Clone(lines[:fit]), clipText(lines[fit], max(0, c.left-size))))
	c.left = 0
	for drop := maskTail; drop > 0 && len(masked) > 0; {
		last := masked[len(masked)-1]
		if len(last) >= drop {
			masked[len(masked)-1] = clipText(last, len(last)-drop)
			break
		}
		drop -= len(last) + 1
		masked = masked[:len(masked)-1]
	}
	return append(masked, cutMark)
}

// record keeps the beginning of every text of a list. A secret can span several of them, or be announced at the end of a long one, so
// all are redacted before any is cut. That is only for the input of a tool call, whose size has a limit.
func (c *cutter) record(items []any, lines []string) any {
	size := len(lines) - 1
	for _, line := range lines {
		size += len(line)
	}
	if size <= min(c.left, c.each) {
		c.left -= size + 1
		return items
	}
	c.cut = true
	short := cutEach(c.m.Lines(lines), max(0, min(c.left, c.each)))
	for _, line := range short {
		c.left -= len(line) + 1
	}
	return short
}

// leastShown is what each text of a long list gets before others are left out.
const leastShown = 24

// cutEach shortens the longest texts until all fit into room, and leaves out the last ones if there are too many.
func cutEach(lines []string, room int) []string {
	fit, need := 0, 0
	for fit < len(lines) && need+min(len(lines[fit]), leastShown)+1 <= room {
		need += min(len(lines[fit]), leastShown) + 1
		fit++
	}
	share, left := 0, room-fit
	for i, size := range slices.Sorted(sizes(lines[:fit])) {
		if share = left / (fit - i); size > share {
			break
		}
		share, left = size, left-size
	}
	out := make([]string, 0, fit+1)
	for _, line := range lines[:fit] {
		if len(line) > share {
			line = clipText(line, share) + cutMark
		}
		out = append(out, line)
	}
	if fit < len(lines) {
		out = append(out, cutMark)
	}
	return out
}

func sizes(lines []string) iter.Seq[int] {
	return func(yield func(int) bool) {
		for _, line := range lines {
			if !yield(len(line)) {
				return
			}
		}
	}
}

func allText(items []any) (lines []string, ok bool) {
	for _, item := range items {
		line, isText := item.(string)
		if !isText {
			return nil, false
		}
		lines = append(lines, line)
	}
	return lines, len(lines) > 0
}

// rank puts what is short first, so that a long text can't use up the room of the others.
func (c *cutter) rank(v any) int {
	switch v := v.(type) {
	case string:
		if len(v) > c.each {
			return 2
		}
	case []any, map[string]any:
		return 1
	}
	return 0
}

func (c *cutter) object(fields map[string]any) any {
	out := map[string]any{}
	keys := slices.Sorted(maps.Keys(fields))
	if c.each > 0 {
		slices.SortStableFunc(keys, func(a, b string) int { return c.rank(fields[a]) - c.rank(fields[b]) })
	}
	for _, key := range keys {
		cost := &c.left
		if c.left <= len(key) {
			c.left, cost = 0, &c.names
		}
		if *cost <= len(key) {
			c.cut = true
			out["…"] = cutMark
			return out
		}
		*cost -= len(key) + 1
		out[key] = c.shorten(fields[key])
	}
	return out
}

func recordedInput(raw json.RawMessage) string {
	if len(raw) == 0 {
		return "{}"
	}
	if len(raw) > maxToolInput { // refused, so nothing came of it
		return "(too large)"
	}
	text, _, err := maskedJSON(new(redact.Masker), raw, maxRecorded, maxRecordedS)
	if err != nil {
		return "(not JSON)"
	}
	return text
}
