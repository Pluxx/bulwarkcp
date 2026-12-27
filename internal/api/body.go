package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"bulwarkcp/internal/auth"
)

const (
	smallBody = 64 << 10 // the limit of an operation without x-max-body
	// Values below an object whose keys the caller chooses, such as the credentials of a DNS provider.
	maxFreeValues = 1000
	slotWait      = 10 * time.Second
	hookTime      = 10 * time.Second // to send the body of a webhook
)

var errTooBig = &Problem{Status: http.StatusRequestEntityTooLarge, Code: "too_large", Message: "The request is too large."}

// bodySlots bound how many large bodies are in memory at once. Webhooks come from strangers and have slots of their own.
// Those that don't come through nginx, which reads a body before it passes it on, could be slow and don't hold up the rest.
type bodySlots struct{ json, upload, hook, localHook chan struct{} }

func newBodySlots() bodySlots {
	return bodySlots{json: make(chan struct{}, 2), upload: make(chan struct{}, 8), hook: make(chan struct{}, 2), localHook: make(chan struct{}, 1)}
}

func (b bodySlots) of(p Permission, proxied bool) chan struct{} {
	switch {
	case !p.RawBody:
		return b.json
	case !p.hook():
		return b.upload
	case proxied:
		return b.hook
	}
	return b.localHook
}

// hook reports a body that anyone may send, whose proof can only be checked once it is read.
func (p Permission) hook() bool { return p.RawBody && p.Role == auth.RolePublic }

func takeSlot(ctx context.Context, slots chan struct{}) (release func(), err error) {
	timer := time.NewTimer(slotWait)
	defer timer.Stop()
	select {
	case slots <- struct{}{}:
		return func() { <-slots }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-timer.C:
		return nil, problem(http.StatusServiceUnavailable, "busy", "The panel is busy with other large requests. Try again in a moment.")
	}
}

// takeBody limits the body of an allowed request. JSON is read and checked here, because decoding can take many times
// the size of the body in memory: a list of a million empty objects fits in 3 MB. Call release when the request is done.
func (s *Server) takeBody(w http.ResponseWriter, r *http.Request, p Permission) (release func(), err error) {
	req := from(r.Context())
	if p.hook() && !s.hooks.allow(req.source(), hooksPerMinute) {
		return nil, problem(http.StatusTooManyRequests, "too_many", "Too many webhook calls. Try again in a minute.")
	}
	limit := max(p.MaxBody, smallBody)
	if r.ContentLength > limit {
		return nil, errTooBig
	}
	release = func() {}
	upload := p.RawBody && !p.hook() // takes a buffer whatever its size
	if limit > smallBody && (upload || r.ContentLength < 0 || r.ContentLength > smallBody) {
		if release, err = takeSlot(r.Context(), s.slots.of(p, req.proxied)); err != nil {
			return nil, err
		}
	}
	if p.hook() {
		_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(hookTime)) // else a slow sender holds the slot for minutes
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	if p.Body == nil {
		return release, nil
	}
	if err := checkBody(r, p.Body); err != nil {
		release()
		return nil, err
	}
	return release, nil
}

func checkBody(r *http.Request, s *shape) error {
	var body bytes.Buffer
	if r.ContentLength > 0 {
		body.Grow(int(r.ContentLength) + bytes.MinRead) // no copies while it grows
	}
	if _, err := io.Copy(&body, r.Body); err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			return errTooBig
		}
		return problem(http.StatusBadRequest, "invalid", "The request could not be read.")
	}
	if body.Len() == 0 { // the decoder knows who may leave it out, and refuses the others
		r.Body = http.NoBody
		return nil
	}
	if !json.Valid(body.Bytes()) {
		return problem(http.StatusBadRequest, "invalid", "The request could not be read.")
	}
	if err := (&bodyWalk{json: body.Bytes()}).value(s); err != nil {
		return badInput(strings.TrimPrefix(err.at, "config."), "%s", err.message) // forms name the fields of a site without its config
	}
	r.Body = io.NopCloser(&body)
	return nil
}

// shape holds the limits of a value in a request body, generated from the OpenAPI spec. The zero shape has none; the
// decoder still refuses a value of the wrong type.
type shape struct {
	Max    int // characters of a text, items of a list or the highest number
	Min    int
	Number bool
	Enum   []string
	Items  *shape            // of a list
	Fields map[string]*shape // of an object
	Free   bool              // an object with any keys and values
}

type bodyError struct{ at, message string }

func (e *bodyError) in(name string) *bodyError {
	switch {
	case e.at == "":
		e.at = name
	case name != "":
		e.at = name + "." + e.at
	}
	return e
}

func tooFar(format string, n int) *bodyError {
	return &bodyError{message: strings.Replace(format, "%d", strconv.Itoa(n), 1)}
}

// bodyWalk goes through JSON that is known to be valid without building anything.
type bodyWalk struct {
	json []byte
	at   int
	free int // values below free objects
	// depth of the value that is read: each level takes memory, and nobody has to be signed in for that
	depth int
}

func (b *bodyWalk) space() {
	for strings.IndexByte(" \t\r\n", b.json[b.at]) >= 0 {
		b.at++
	}
}

// deepest is far more than any request has.
const deepest = 200

func (b *bodyWalk) value(s *shape) *bodyError {
	if b.depth++; b.depth > deepest {
		return &bodyError{message: "This is nested too deeply."}
	}
	defer func() { b.depth-- }()
	b.space()
	if s != nil && s.Free {
		if b.free++; b.free > maxFreeValues {
			return tooFar("Use at most %d values.", maxFreeValues)
		}
	}
	switch b.json[b.at] {
	case '{':
		return b.object(s)
	case '[':
		return b.list(s)
	case '"':
		return s.checkText(b.text())
	}
	start := b.at
	for b.at < len(b.json) && strings.IndexByte(",]} \t\r\n", b.json[b.at]) < 0 {
		b.at++
	}
	return s.checkNumber(b.json[start:b.at])
}

// text returns what stands between the quotes, still escaped.
func (b *bodyWalk) text() []byte {
	b.at++
	start := b.at
	for b.json[b.at] != '"' {
		if b.json[b.at] == '\\' {
			b.at++
		}
		b.at++
	}
	b.at++
	return b.json[start : b.at-1]
}

// more steps over a comma, or over the end of a list or object.
func (b *bodyWalk) more() bool {
	b.space()
	b.at++
	return b.json[b.at-1] == ','
}

func (b *bodyWalk) empty(end byte) bool {
	b.at++
	b.space()
	if b.json[b.at] != end {
		return false
	}
	b.at++
	return true
}

func (b *bodyWalk) list(s *shape) *bodyError {
	if b.empty(']') {
		return nil
	}
	items := s
	if s != nil && !s.Free {
		items = s.Items
	}
	for n := 0; ; n++ {
		if items != s && items != nil && n >= s.Max {
			return tooFar("Use at most %d entries.", s.Max)
		}
		if err := b.value(items); err != nil && items == s {
			return err
		} else if err != nil {
			return err.in(strconv.Itoa(n))
		}
		if !b.more() {
			return nil
		}
	}
}

func (b *bodyWalk) object(s *shape) *bodyError {
	if b.empty('}') {
		return nil
	}
	for {
		b.space()
		name, field := s.field(b.text())
		b.space()
		b.at++ // the colon
		if err := b.value(field); err != nil {
			return err.in(name)
		}
		if !b.more() {
			return nil
		}
	}
}

// field finds a field as the decoder does, which ignores case. Unknown fields have no shape: the decoder skips them.
func (s *shape) field(raw []byte) (string, *shape) {
	if s == nil {
		return "", nil
	}
	if s.Free {
		return "", s
	}
	if f, ok := s.Fields[string(raw)]; ok {
		return string(raw), f
	}
	name := string(raw)
	if bytes.IndexByte(raw, '\\') >= 0 {
		name = unquote(raw)
	}
	for known, f := range s.Fields {
		if strings.EqualFold(known, name) {
			return known, f
		}
	}
	return "", nil
}

func unquote(raw []byte) (text string) {
	_ = json.Unmarshal(slices.Concat([]byte{'"'}, raw, []byte{'"'}), &text)
	return text
}

func (s *shape) checkText(raw []byte) *bodyError {
	switch {
	case s == nil || s.Free || len(raw) == 0: // handlers treat an empty text as a missing one
		return nil
	case len(s.Enum) > 0:
		if len(raw) > 6*64 || !slices.Contains(s.Enum, unquote(raw)) {
			return &bodyError{message: "Choose one of: " + strings.Join(s.Enum, ", ") + "."}
		}
	case s.Max > 0 && len(raw) > s.Max && characters(raw) > s.Max:
		return tooFar("Use at most %d characters.", s.Max)
	}
	return nil
}

// characters counts an escaped text without decoding it.
func characters(raw []byte) (n int) {
	for i := 0; i < len(raw); n++ {
		switch {
		case raw[i] != '\\':
			_, size := utf8.DecodeRune(raw[i:]) // an invalid byte counts as one, as for the decoder
			i += size
		case raw[i+1] != 'u':
			i += 2
		case surrogate(raw[i:], "89ab") && surrogate(raw[i+6:], "cdef"):
			i += 12
		default:
			i += 6
		}
	}
	return n
}

// surrogate recognizes one half of a character above U+FFFF, such as \ud83d. second tells which half.
func surrogate(raw []byte, second string) bool {
	return len(raw) >= 6 && raw[0] == '\\' && raw[1] == 'u' && raw[2]|0x20 == 'd' && strings.IndexByte(second, raw[3]|0x20) >= 0
}

func (s *shape) checkNumber(raw []byte) *bodyError {
	if s == nil || !s.Number {
		return nil
	}
	n, err := strconv.Atoi(string(raw))
	if err != nil || (n >= s.Min && n <= s.Max) { // null, true and fractions are up to the decoder
		return nil
	}
	return &bodyError{message: "Enter a number from " + strconv.Itoa(s.Min) + " to " + strconv.Itoa(s.Max) + "."}
}
