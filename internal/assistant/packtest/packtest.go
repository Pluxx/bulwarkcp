// Package packtest is a stand-in for the LLM Module in tests: it speaks its protocol on a socket and answers from a script.
package packtest

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"

	"bulwarkcp/internal/packs/protocol"
)

// Reply is one scripted answer.
type Reply struct {
	Blocks []Block
	Fail   *protocol.Failure // after the blocks
	Usage  *protocol.Usage   // nil: Used
	Crash  bool              // the connection ends without a last word
	Wait   bool              // until the panel cancels
	Before func()            // runs when the request has arrived
}

// Block is a piece of an answer: text, a note or the call of a tool.
type Block struct {
	text, note string
	call       *protocol.Call
}

func Text(s string) Block { return Block{text: s} }
func Note(s string) Block { return Block{note: s} }

func ToolUse(id, name string, input any) Block {
	raw, _ := json.Marshal(input)
	return Block{call: &protocol.Call{ID: id, Name: name, Input: raw}}
}

func Answer(blocks ...Block) Reply          { return Reply{Blocks: blocks} }
func Fail(f *protocol.Failure) Reply        { return Reply{Fail: f} }
func (r Reply) Uses(u protocol.Usage) Reply { r.Usage = &u; return r }

// Used is what each answer costs unless the script says something else. A server of one's own costs nothing.
var Used = protocol.Usage{Input: 100, Output: 20, Cost: 800}

// Request is what the module was asked. Messages has everything that the model would read besides System and Tools.
type Request struct {
	Messages, System, Tools string
	Target                  protocol.Target
	Step                    *protocol.Step
	Fill                    *protocol.Fill
}

// Server answers with the replies in order and repeats the last one.
type Server struct {
	Socket   string
	mu       sync.Mutex
	hello    protocol.Hello
	hellos   int
	replies  []Reply
	requests []Request
}

// Hello is a small catalogue with a provider of each kind.
func Hello() protocol.Hello {
	return protocol.Hello{Name: "llm", Version: "1.0.0", Protocol: protocol.Version, Providers: []protocol.Provider{
		{
			ID: "anthropic", Name: "Anthropic (Claude)", Company: "Anthropic PBC", Country: "USA", NeedsKey: true, KeyURL: "https://platform.claude.com/settings/keys",
			DefaultModel: "claude-opus-5-6", SmallModel: "claude-haiku-5-5", Notice: "The data goes to Anthropic.",
			Models: []protocol.Model{{ID: "claude-opus-5-6", Name: "Claude Opus 5.6", Input: 4, Output: 20, Notice: "Kept for 30 days."}, {ID: "claude-haiku-5-5", Name: "Claude Haiku 5.5", Input: .1, Output: .5}},
		},
		{
			ID: "google", Name: "Google (Gemini)", Company: "Google LLC", Country: "USA", NeedsKey: true, DefaultModel: "gemini-helium", SmallModel: "gemini-helium", Notice: "The data goes to Google.",
			Regions: []protocol.Choice{{ID: "eu", Name: "Europe", Notice: "Costs 10 % more."}}, Models: []protocol.Model{{ID: "gemini-helium", Name: "Gemini Helium", Input: 1.5, Output: 7.5}},
		},
		{
			ID: "own", Name: "Your own server", Company: "You", Country: "Where your server is", Own: true, Notice: "The data goes to your server.",
			Formats: []protocol.Choice{{ID: "anthropic", Name: "Anthropic Messages"}, {ID: "chat", Name: "OpenAI chat completions"}},
		},
	}}
}

func New(t testing.TB, replies ...Reply) *Server {
	t.Helper()
	dir, err := os.MkdirTemp("", "pack") // names of tests are too long for the path of a socket
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Socket: filepath.Join(dir, "s"), hello: Hello(), replies: replies}
	l, err := net.Listen("unix", s.Socket)
	if err != nil {
		t.Fatal(err)
	}
	var open sync.WaitGroup
	t.Cleanup(func() {
		l.Close()
		open.Wait()
		os.RemoveAll(dir)
	})
	open.Go(func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			open.Go(func() {
				defer conn.Close()
				_ = protocol.Serve(context.Background(), conn, conn, &visit{s, conn})
			})
		}
	})
	return s
}

// Then sets the next replies.
func (s *Server) Then(replies ...Reply) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.replies = replies
}

// Describe changes what the module says about itself.
func (s *Server) Describe(h protocol.Hello) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hello = h
}

func (s *Server) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Request(nil), s.requests...)
}

// Hellos counts how often somebody asked what the module can do.
func (s *Server) Hellos() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hellos
}

// visit is one connection.
type visit struct {
	s    *Server
	conn net.Conn
}

func (v *visit) Hello() protocol.Hello {
	v.s.mu.Lock()
	defer v.s.mu.Unlock()
	v.s.hellos++
	return v.s.hello
}

var label = regexp.MustCompile(`\[ip-[0-9a-f]+\]`)

// AnyIP stands for the last masked address of the request, which a test can't know in advance.
const AnyIP = "[ip-*]"

func (v *visit) next(r Request) Reply {
	v.s.mu.Lock()
	v.s.requests = append(v.s.requests, r)
	reply := v.s.replies[0]
	if len(v.s.replies) > 1 {
		v.s.replies = v.s.replies[1:]
	}
	v.s.mu.Unlock()
	if reply.Before != nil {
		reply.Before()
	}
	if known := label.FindAllString(r.Messages, -1); len(known) > 0 {
		put := func(s string) string { return strings.ReplaceAll(s, AnyIP, known[len(known)-1]) }
		blocks := make([]Block, len(reply.Blocks))
		for i, b := range reply.Blocks {
			b.text, b.note = put(b.text), put(b.note)
			blocks[i] = b
		}
		reply.Blocks = blocks
	}
	return reply
}

// end finishes a request. The usage is part of a failure, too.
func (v *visit) end(ctx context.Context, r Reply, t protocol.Target, done protocol.Done) (protocol.Done, error) {
	if r.Crash {
		v.conn.Close()
		return done, protocol.ErrInternal
	}
	if done.Usage = Used; r.Usage != nil {
		done.Usage = *r.Usage
	}
	if t.Provider == "own" {
		done.Usage.Cost = 0
	}
	if r.Wait {
		<-ctx.Done()
		return protocol.Done{Usage: done.Usage}, protocol.ErrCanceled
	}
	if r.Fail != nil {
		return protocol.Done{Usage: done.Usage}, r.Fail
	}
	return done, nil
}

func encode(v any) json.RawMessage {
	raw, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return raw
}

func (v *visit) Step(ctx context.Context, s *protocol.Step, out protocol.Stream) (protocol.Done, error) {
	asked := encode(map[string]any{"role": "user", "results": s.Results, "text": s.Question})
	r := v.next(Request{Messages: string(encode(append(s.History[:len(s.History):len(s.History)], asked))), System: s.System, Tools: string(encode(s.Tools)), Target: s.Target, Step: s})
	var done protocol.Done
	text := ""
	for _, b := range r.Blocks {
		switch {
		case b.call != nil:
			done.Calls = append(done.Calls, *b.call)
		case b.note != "":
			out.Note(b.note)
			out.Note("")
		default:
			text += b.text
			out.Text(b.text)
		}
	}
	done.Messages = []json.RawMessage{asked, encode(map[string]any{"role": "assistant", "text": text, "calls": done.Calls})}
	return v.end(ctx, r, s.Target, done)
}

func (v *visit) Fill(ctx context.Context, f *protocol.Fill) (protocol.Done, error) {
	input := f.Input
	if f.Log != nil {
		input = string(encode(f.Log))
	}
	r := v.next(Request{Messages: input, System: f.System, Target: f.Target, Fill: f})
	done := protocol.Done{Value: json.RawMessage("{}")}
	for _, b := range r.Blocks {
		done.Value = json.RawMessage(b.text)
	}
	if !done.Value.IsValid() && r.Fail == nil {
		r.Fail = protocol.ErrNoResult
	}
	return v.end(ctx, r, f.Target, done)
}
