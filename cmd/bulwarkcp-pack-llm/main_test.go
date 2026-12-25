package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"bulwarkcp/internal/packs/llm"
	"bulwarkcp/internal/packs/protocol"
)

const asProgram = "BCP_TEST_PACK"

func TestMain(m *testing.M) {
	if os.Getenv(asProgram) != "" {
		main()
		return
	}
	os.Exit(m.Run())
}

// listen starts one process for each connection, the way systemd does it. BCP_PACK names another program than this test.
func listen(t *testing.T) (protocol.Client, func() int64) {
	program, socket := os.Getenv("BCP_PACK"), filepath.Join(t.TempDir(), "s")
	if program == "" {
		program = os.Args[0]
	}
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	memory := make(chan int64, 10)
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			file, _ := conn.(*net.UnixConn).File()
			conn.Close()
			cmd := exec.Command(program)
			cmd.Env = []string{asProgram + "=1", "HTTP_PROXY=http://127.0.0.1:1", "ANTHROPIC_BASE_URL=http://127.0.0.1:1"}
			cmd.Stdin, cmd.Stdout = file, file
			if cmd.Start() != nil {
				return
			}
			file.Close()
			memory <- peak(cmd.Process.Pid)
			_ = cmd.Wait()
		}
	}()
	return protocol.Client{Socket: socket}, func() int64 { return <-memory }
}

// peak watches a process until it ends. What wait4 reports would include the memory of the test, from which it was forked.
func peak(pid int) (kilobytes int64) {
	for {
		raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
		_, rest, ok := strings.Cut(string(raw), "VmHWM:")
		if err != nil || !ok { // a zombie has no memory
			return kilobytes
		}
		_, _ = fmt.Sscan(rest, &kilobytes)
		time.Sleep(200 * time.Microsecond)
	}
}

func TestProgram(t *testing.T) {
	got := make(chan int, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n, _ := io.Copy(io.Discard, r.Body)
		got <- int(n)
		if strings.Contains(r.URL.Path, "completions") {
			_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"content":"fine"},"finish_reason":"stop"}]}`+"\n\n")
		}
	}))
	defer srv.Close()
	client, memory := listen(t)
	hello, err := client.Hello(t.Context())
	if err != nil || hello.Provider("own") == nil {
		t.Fatalf("%v %+v", err, hello)
	}
	t.Logf("hello: %d KB", memory())

	s := protocol.Step{Target: protocol.Target{Provider: "own", Model: "a", BaseURL: srv.URL, Format: "chat"}, System: "rules", Question: "why?"}
	for range 20 {
		raw, _ := json.Marshal(map[string]string{"role": "user", "content": strings.Repeat("log line ", 12_000)})
		s.History = append(s.History, raw)
	}
	text := ""
	done, err := client.Step(t.Context(), s, protocol.Stream{Text: func(p string) { text += p }})
	if err != nil || text != "fine" || done.Usage.Cost != 0 || <-got < 2_000_000 {
		t.Fatalf("%v %q %+v", err, text, done)
	}
	used := memory()
	t.Logf("a step with 2 MB: %d KB", used)
	if used > 64<<10 && !withRaceDetector() {
		t.Errorf("used %d KB", used)
	}

	s.Target.Key = "sk-very-secret"
	s.Target.BaseURL = "http://127.0.0.1:1"
	_, err = client.Step(t.Context(), s, protocol.Stream{})
	if f, ok := errors.AsType[*protocol.Failure](err); !ok || f.Code != "own_unavailable" {
		t.Errorf("nobody there: %v", err)
	}
	memory()
}

// Nothing that a server sends may take more than the unit allows, or the panel never learns the price.
func TestHostileAnswers(t *testing.T) {
	if withRaceDetector() {
		t.Skip("takes several times the memory")
	}
	const size = 16 << 20
	long, letters := strings.Repeat("a", 100<<10), strings.Repeat("a", 900<<10)
	block := `data: {"type":"message_start","message":{"id":"1","type":"message","role":"assistant","content":[],"usage":{"input_tokens":1,"output_tokens":1}}}` + "\n\n" +
		`data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}` + "\n\n"
	named := func(body string) string {
		return regexp.MustCompile(`data: \{"type":"(\w+)"`).ReplaceAllString(body, "event: $1\n$0")
	}
	for name, c := range map[string]struct{ format, before, again string }{
		"chat, large pieces":       {"chat", "", `data: {"choices":[{"delta":{"content":"` + long + `"}}]}` + "\n\n"},
		"chat, single letters":     {"chat", "", `data: {"choices":[{"delta":{"content":"a"}}]}` + "\n\n"},
		"chat, arguments":          {"chat", "", `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"1","function":{"name":"a","arguments":"aaaaaaaa"}}]}}]}` + "\n\n"},
		"chat, empty elements":     {"chat", "", `data: {"choices":[` + strings.Repeat("{},", 300_000) + "{}]}\n\n"},
		"chat, no end of a line":   {"chat", "", long},
		"claude, large pieces":     {"anthropic", block, `data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"` + letters + `"}}` + "\n\n"},
		"claude, single letters":   {"anthropic", block, `data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"a"}}` + "\n\n"},
		"claude, empty blocks":     {"anthropic", "", `data: {"type":"message_start","message":{"id":"1","type":"message","role":"assistant","content":[` + strings.Repeat("{},", 300_000) + "{}]}}\n\n"},
		"claude, no end of a line": {"anthropic", block, long},
	} {
		t.Run(name, func(t *testing.T) {
			again := named(c.again)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, named(c.before))
				_, _ = io.WriteString(w, strings.Repeat(again, size/len(again)))
			}))
			defer srv.Close()
			client, memory := listen(t)
			start := time.Now()
			done, err := client.Step(t.Context(), protocol.Step{Target: protocol.Target{Provider: "own", Model: "a", BaseURL: srv.URL, Format: c.format}, System: "rules", Question: "why?"}, protocol.Stream{})
			took, used := time.Since(start), memory()
			t.Logf("%v, %d KB, %v", took.Round(time.Millisecond), used, err)
			if err == nil || errors.Is(err, protocol.ErrBroken) || errors.Is(err, protocol.ErrUnavailable) || done.Usage.Input == 0 {
				t.Errorf("%v %+v", err, done)
			}
			if used > 64<<10 || took > 10*time.Second {
				t.Errorf("%v and %d KB", took, used)
			}
		})
	}
}

func TestTheLongestAnswer(t *testing.T) {
	piece := strings.Repeat("<a>\\n", 20<<10)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for range 1<<20/(4*20<<10) + 1 {
			_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"content":"`+piece+`"}}]}`+"\n\n")
		}
		_, _ = io.WriteString(w, `data: {"choices":[{"delta":{},"finish_reason":"stop"}]}`+"\n\n")
	}))
	defer srv.Close()
	client, memory := listen(t)
	s := protocol.Step{Target: protocol.Target{Provider: "own", Model: "a", BaseURL: srv.URL, Format: "chat"}, System: "rules", Question: "why?"}
	s.History = []json.RawMessage{[]byte(`{"role":"user","content":"` + strings.Repeat("a", 1<<20) + `"}`)}
	n := 0
	done, err := client.Step(t.Context(), s, protocol.Stream{Text: func(p string) { n += len(p) }})
	used := memory()
	t.Logf("%d bytes, %d KB", n, used)
	if err != nil || n < 1<<20 || len(done.Messages) != 2 || used > 64<<10 && !withRaceDetector() {
		t.Errorf("%v, %d messages, %d KB", err, len(done.Messages), used)
	}
}

func TestHide(t *testing.T) {
	if err := hide(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = unix.Prctl(unix.PR_SET_DUMPABLE, 1, 0, 0, 0) })
	if v, err := unix.PrctlRetInt(unix.PR_GET_DUMPABLE, 0, 0, 0, 0); err != nil || v != 0 {
		t.Errorf("%v %d", err, v)
	}
}

// withRaceDetector takes several times the memory.
func withRaceDetector() bool {
	info, _ := debug.ReadBuildInfo()
	return slices.Contains(info.Settings, debug.BuildSetting{Key: "-race", Value: "true"})
}

func TestManifest(t *testing.T) {
	raw, err := os.ReadFile("../../packaging/packs/llm/manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Name, Program string
		Protocol      int
	}
	if err := json.Unmarshal(raw, &m); err != nil || m.Name != llm.Name || m.Program != "bulwarkcp-pack-llm" || m.Protocol != protocol.Version {
		t.Errorf("%v %+v", err, m)
	}
}
