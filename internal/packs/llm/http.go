package llm

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"iter"
	"net"
	"net/http"
	"net/http/httptrace"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"bulwarkcp/internal/packs/protocol"
)

const (
	maxAnswer    = protocol.MaxStreamed // of text, thoughts and arguments
	maxBody      = 8 << 20              // the same with everything around it
	maxEvent     = 1 << 20              // of one event in it
	maxList      = 4096                 // elements of a list in an event; read, an empty one takes far more memory than it has bytes
	maxErrorBody = 64 << 10
	maxRetries   = 2
	patience     = 30 * time.Second  // the longest wait before another try
	silence      = 120 * time.Second // without a single byte, a connection counts as dead
)

var (
	errTooMuch   = errors.New("the answer is too large")
	errRedirect  = errors.New("the address points somewhere else")
	errBrokenOff = errors.New("the answer broke off")
	// errUnanswered means that the provider may have got the request, so it can cost something and is never sent again.
	errUnanswered = errors.New("no answer came")
)

// newClient ignores proxies from the environment and never follows a redirect: the key and the data only go to the address
// that was chosen.
func newClient() *http.Client {
	return &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return errRedirect },
		Transport: guarded{&http.Transport{
			DialContext:            (&net.Dialer{Timeout: 10 * time.Second}).DialContext,
			TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12},
			TLSHandshakeTimeout:    10 * time.Second,
			ResponseHeaderTimeout:  silence,
			ForceAttemptHTTP2:      true,
			DisableCompression:     true, // so that maxBody is what really arrives
			MaxResponseHeaderBytes: 64 << 10,
			MaxIdleConns:           2,
		}},
	}
}

// guarded limits every answer, also those that the SDK reads.
type guarded struct{ next http.RoundTripper }

func (g guarded) RoundTrip(r *http.Request) (*http.Response, error) {
	res, err := g.next.RoundTrip(r)
	if err != nil {
		return nil, err
	}
	most := int64(maxBody)
	if res.StatusCode != http.StatusOK {
		most = maxErrorBody
	}
	res.Body = &limitedBody{ReadCloser: res.Body, left: most}
	return res, nil
}

type limitedBody struct {
	io.ReadCloser
	left        int64
	event, line int // bytes until now, since the last empty line and the last line
	values      *values
}

func (b *limitedBody) Read(p []byte) (int, error) {
	if b.left <= 0 || b.event > maxEvent {
		return 0, errTooMuch
	}
	n, err := b.ReadCloser.Read(p[:min(int64(len(p)), b.left)])
	b.left -= int64(n)
	b.count(p[:n])
	if b.values != nil && !b.values.few(p[:n]) {
		return 0, errTooMuch
	}
	return n, err
}

// sparse is for the SDK, which needs several kilobytes for each value in a list, however short it is.
type sparse struct{ next http.RoundTripper }

func (s sparse) RoundTrip(r *http.Request) (*http.Response, error) {
	res, err := s.next.RoundTrip(r)
	if err != nil {
		return nil, err
	}
	if body, ok := res.Body.(*limitedBody); ok {
		body.values = new(values)
	}
	return res, nil
}

const maxValues = 1000 // in one event; usual are less than fifty

// values counts them roughly, by the signs of JSON outside of strings.
type values struct {
	count           int
	quoted, escaped bool
	last            byte
}

func (v *values) few(p []byte) bool {
	for _, c := range p {
		switch {
		case c == '\n':
			if v.last == '\n' {
				v.count = 0
			}
			v.quoted, v.escaped = false, false
		case v.escaped:
			v.escaped = false
		case v.quoted && c == '\\':
			v.escaped = true
		case c == '"':
			v.quoted = !v.quoted
		case !v.quoted && (c == ',' || c == '{' || c == '['):
			v.count++
		}
		if c != '\r' {
			v.last = c
		}
		if v.count > maxValues {
			return false
		}
	}
	return true
}

// count finds out how large the current event is, because the SDK reads events of any size.
func (b *limitedBody) count(p []byte) {
	for len(p) > 0 {
		end := bytes.IndexByte(p, '\n')
		if end < 0 {
			b.event += len(p)
			b.line += len(p)
			return
		}
		b.event += end + 1
		if b.line += len(bytes.TrimSuffix(p[:end], []byte("\r"))); b.line == 0 {
			b.event = 0
		}
		b.line = 0
		p = p[end+1:]
	}
}

// amount counts what an answer brings and stops one that has no end.
type amount int

func (a *amount) add(n int) error {
	if *a += amount(n); *a > maxAnswer {
		return errTooMuch
	}
	return nil
}

// list is a slice with a limited length.
type list[T any] []T

func (l *list[T]) UnmarshalJSON(raw []byte) error {
	in := jsontext.NewDecoder(bytes.NewReader(raw), json.DefaultOptionsV1())
	if start, err := in.ReadToken(); err != nil || start.Kind() == 'n' {
		return err
	} else if start.Kind() != '[' {
		return errors.New("not a list")
	}
	for in.PeekKind() != ']' {
		if len(*l) >= maxList {
			return errTooMuch
		}
		var v T
		if err := jsonv2.UnmarshalDecode(in, &v, json.DefaultOptionsV1()); err != nil {
			return err
		}
		*l = append(*l, v)
	}
	return nil
}

func retryAfter(h http.Header) (time.Duration, bool) {
	v := h.Get("Retry-After")
	if v == "" {
		return 0, false
	}
	if seconds, err := strconv.ParseFloat(v, 64); err == nil && seconds >= 0 {
		return time.Duration(min(seconds, 86400) * float64(time.Second)), true
	}
	if at, err := http.ParseTime(v); err == nil {
		return max(time.Until(at), 0), true
	}
	return 0, false
}

// apiError is an answer other than 200. Words are the codes in it, which are compared but never shown.
type apiError struct {
	status int
	words  []string
	wait   time.Duration
	known  bool // whether the provider said how long to wait
	stay   bool // whether it said not to try again
}

func (e *apiError) Error() string { return fmt.Sprintf("status %d", e.status) }

func readError(res *http.Response) *apiError {
	defer res.Body.Close()
	e := &apiError{status: res.StatusCode, stay: res.Header.Get("X-Should-Retry") == "false"}
	e.wait, e.known = retryAfter(res.Header)
	raw, _ := io.ReadAll(res.Body) // limited by guarded; half of it is no JSON and tells nothing
	var body struct {
		Error json.RawMessage `json:"error"`
		problem
	}
	if json.Unmarshal(raw, &body) != nil {
		return e
	}
	inner := body.problem
	if body.Error.Kind() == '{' && json.Unmarshal(body.Error, &inner) != nil {
		return e
	}
	e.words = inner.words()
	for _, d := range inner.Details {
		if wait, err := time.ParseDuration(d.RetryDelay); err == nil && !e.known && wait >= 0 {
			e.wait, e.known = wait, true
		}
	}
	return e
}

// problem has the fields in which the providers put their codes. A code can also be a number.
type problem struct {
	Code    any     `json:"code"`
	Type    any     `json:"type"`
	Status  any     `json:"status"`
	Details details `json:"details"`
}

type detail struct {
	Reason     string `json:"reason"`
	RetryDelay string `json:"retryDelay"`
}

// details is a list at Google only; elsewhere the field may be anything.
type details []detail

func (d *details) UnmarshalJSON(raw []byte) error {
	var list []detail
	if json.Unmarshal(raw, &list) == nil {
		*d = list
	}
	return nil
}

func (p problem) words() (out []string) {
	for _, v := range []any{p.Code, p.Type, p.Status} {
		if s, ok := v.(string); ok {
			out = append(out, s)
		}
	}
	for _, d := range p.Details {
		out = append(out, d.Reason)
	}
	return out
}

// stream is a running answer.
type stream struct {
	body   io.ReadCloser
	alive  *time.Timer
	cancel context.CancelFunc
}

func (s *stream) Close() {
	s.alive.Stop()
	s.cancel()
	_ = s.body.Close()
}

// post sends a request. The headers hold the key.
func (t target) post(ctx context.Context, path string, headers map[string]string, raw []byte) (*stream, error) {
	return persist(ctx, func(ctx context.Context) (*stream, error) { return t.once(ctx, path, headers, raw) })
}

// persist tries again when the provider refused the request for a moment, or there was no connection for it.
func persist[T any](ctx context.Context, send func(context.Context) (T, error)) (T, error) {
	var none T
	for try := 0; ; try++ {
		var connected atomic.Bool
		got, err := send(httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotConn: func(httptrace.GotConnInfo) { connected.Store(true) }}))
		if err == nil {
			return got, nil
		}
		if connected.Load() && !answered(err) {
			return none, errors.Join(errUnanswered, err)
		}
		wait, again := delay(err, try)
		if !again || ctx.Err() != nil {
			return none, err
		}
		select {
		case <-ctx.Done():
			return none, ctx.Err()
		case <-time.After(wait):
		}
	}
}

func answered(err error) bool {
	_, refused := errors.AsType[*apiError](err)
	_, explained := errors.AsType[*protocol.Failure](err)
	return refused || explained || errors.Is(err, errRedirect)
}

func (t target) once(ctx context.Context, path string, headers map[string]string, raw []byte) (*stream, error) {
	ctx, cancel := context.WithCancel(ctx)
	alive := time.AfterFunc(silence, cancel)
	stop := func() { alive.Stop(); cancel() }
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.host.url+path, bytes.NewReader(raw))
	if err != nil {
		stop()
		return nil, errors.New("build the request") // the original would name the address
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("User-Agent", "bulwarkcp-pack-llm")
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	res, err := t.http.Do(req)
	if err != nil {
		stop()
		return nil, fmt.Errorf("send the request: %w", err)
	}
	if res.StatusCode != http.StatusOK {
		defer stop()
		return nil, readError(res)
	}
	return &stream{body: res.Body, alive: alive, cancel: cancel}, nil
}

// delay says whether another try makes sense, and when.
func delay(err error, try int) (time.Duration, bool) {
	if try >= maxRetries || errors.Is(err, context.Canceled) || errors.Is(err, errRedirect) {
		return 0, false
	}
	wait := time.Second << try
	api, ok := errors.AsType[*apiError](err)
	if !ok {
		return wait, !answered(err) // there was no connection
	}
	if api.known {
		wait = api.wait
	}
	temporary := api.status == http.StatusRequestTimeout || api.status == http.StatusTooManyRequests || api.status >= 500
	return wait, temporary && !api.stay && !api.outOfCredit() && wait <= patience
}

// events yields the data of each server-sent event until the stream ends or says so.
func (s *stream) events() iter.Seq2[[]byte, error] {
	return func(yield func([]byte, error) bool) {
		in := bufio.NewScanner(s.body)
		in.Buffer(make([]byte, 0, 64<<10), maxEvent)
		var data []byte
		for in.Scan() {
			s.alive.Reset(silence)
			line := in.Bytes()
			if len(line) == 0 {
				if len(data) > 0 && !yield(data, nil) {
					return
				}
				data = data[:0]
				continue
			}
			value, ok := bytes.CutPrefix(line, []byte("data:"))
			if !ok {
				continue
			}
			value = bytes.TrimPrefix(value, []byte(" "))
			if string(value) == "[DONE]" {
				return
			}
			if len(data)+len(value) > maxEvent {
				yield(nil, errTooMuch)
				return
			}
			if len(data) > 0 {
				data = append(data, '\n')
			}
			data = append(data, value...)
		}
		if err := in.Err(); err != nil {
			yield(nil, fmt.Errorf("read the answer: %w", err))
			return
		}
		if len(data) > 0 { // a last event without the empty line
			yield(data, nil)
		}
	}
}

// input returns the arguments of a tool call as an object. Broken ones are no result, so that they never run.
func input(arguments string) (json.RawMessage, bool) {
	if strings.TrimSpace(arguments) == "" {
		return json.RawMessage("{}"), true
	}
	raw := json.RawMessage(arguments)
	return raw, raw.IsValid() && raw.Kind() == '{'
}
