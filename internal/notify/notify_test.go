package notify

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/mail"
	"strings"
	"testing"
	"time"
)

var alert = Message{Title: "Disk is almost full", Text: "Delete old files.", Severity: "critical", Server: "web1", At: time.Unix(1000, 0)}

func TestCheck(t *testing.T) {
	token := "123456:" + strings.Repeat("a", 35)
	for _, c := range []struct {
		kind   string
		config Config
		field  string
	}{
		{"webhook", Config{"url": "https://example.com/x", "secret": "s"}, ""},
		{"webhook", Config{"url": "http://example.com/x"}, "url"},
		{"webhook", Config{"url": "https://127.0.0.1/x"}, "url"},
		{"webhook", Config{"url": "https://example.com", "extra": "x"}, "extra"},
		{"webhook", Config{}, "url"},
		{"slack", Config{"url": "https://hooks.slack.com/services/x"}, ""},
		{"slack", Config{"url": "https://hooks.slack.com.evil.example/x"}, "url"},
		{"discord", Config{"url": "https://discord.com/api/webhooks/1/x"}, ""},
		{"ntfy", Config{"topic": "my-alerts"}, ""},
		{"ntfy", Config{"topic": "a/b"}, "topic"},
		{"telegram", Config{"token": token, "chat_id": "-100123"}, ""},
		{"telegram", Config{"token": "x/../y", "chat_id": "1"}, "token"},
		{"email", Config{"host": "mail.example.com", "from": "a@example.com", "to": "b@example.com, C <c@example.com>"}, ""},
		{"email", Config{"host": "mail.example.com", "from": "a@example.com\r\nBcc: x@example.com", "to": "b@example.com"}, "from"},
		{"email", Config{"host": "mail.example.com", "from": "a@example.com", "to": "b@example.com", "username": "a"}, "password"},
		{"pager", Config{}, "kind"},
	} {
		err := c.config.Check(c.kind)
		got := ""
		if field := (*FieldError)(nil); errors.As(err, &field) {
			got = field.Field
		}
		if got != c.field {
			t.Errorf("%s %v: field %q, want %q", c.kind, c.config, got, c.field)
		}
	}
}

// toServer sends every connection to a test server.
func toServer(s *httptest.Server) Sender {
	return Sender{dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, s.Listener.Addr().String())
	}}
}

func TestWebhook(t *testing.T) {
	var got map[string]any
	var signature string
	answer := http.StatusNoContent
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		signature = r.Header.Get("X-Signature-256")
		_ = json.NewDecoder(r.Body).Decode(&got)
		if answer >= 300 && answer < 400 {
			w.Header().Set("Location", "http://127.0.0.1/")
		}
		w.WriteHeader(answer)
	}))
	defer s.Close()
	config := Config{"url": "http://example.com/hook/s3cret", "secret": "key"}
	if err := toServer(s).Send(t.Context(), "webhook", config, alert); err != nil {
		t.Fatal(err)
	}
	if got["title"] != alert.Title || got["severity"] != "critical" || !strings.HasPrefix(signature, "sha256=") {
		t.Fatalf("%v %s", got, signature)
	}
	for _, answer = range []int{302, 404, 500} {
		if err := toServer(s).Send(t.Context(), "webhook", config, alert); err == nil || strings.Contains(err.Error(), "s3cret") {
			t.Errorf("%d: %v", answer, err)
		}
	}
	err := Sender{}.Send(t.Context(), "webhook", Config{"url": s.URL + "/s3cret"}, alert)
	if err == nil || !strings.Contains(err.Error(), "private network") || strings.Contains(err.Error(), "s3cret") {
		t.Fatalf("local address: %v", err)
	}
}

func TestMailNeedsEncryption(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	seen := make(chan string, 1)
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		_, _ = io.WriteString(c, "220 hello\r\n")
		buf := make([]byte, 1024)
		_, _ = c.Read(buf)
		_, _ = io.WriteString(c, "250 AUTH PLAIN\r\n")
		n, _ := c.Read(buf)
		seen <- string(buf[:n])
	}()
	s := Sender{dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, l.Addr().String())
	}}
	err = s.Send(t.Context(), "email", Config{"host": "mail.example.com", "from": "a@example.com", "to": "b@example.com", "username": "a", "password": "s3cret"}, alert)
	if err == nil || !strings.Contains(err.Error(), "no encryption") {
		t.Fatalf("%v", err)
	}
	if after := <-seen; after != "" {
		t.Fatalf("sent without encryption: %q", after)
	}
}

func TestMailText(t *testing.T) {
	from, _ := mail.ParseAddress("Panel <a@example.com>")
	to, _ := mail.ParseAddressList("b@example.com")
	m := alert
	m.Title = "Größe\r\nBcc: x@example.com"
	parsed, err := mail.ReadMessage(strings.NewReader(string(mailText(from, to, m))))
	if err != nil || parsed.Header.Get("Bcc") != "" {
		t.Fatalf("%v %v", err, parsed)
	}
	body, err := io.ReadAll(base64.NewDecoder(base64.StdEncoding, parsed.Body))
	if err != nil || !strings.Contains(string(body), "Delete old files.") || !strings.Contains(string(body), "Server: web1") {
		t.Fatalf("%v %s", err, body)
	}
}

func TestLongTextIsCut(t *testing.T) {
	var got map[string]any
	s := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { _ = json.NewDecoder(r.Body).Decode(&got) }))
	defer s.Close()
	long := alert
	long.Text = `[Sign in](https://evil.example) \[Update](https://evil.example) ` + strings.Repeat("ü", 5000)
	sender := toServer(s)
	if err := sender.Send(t.Context(), "ntfy", Config{"url": "http://example.com", "topic": "x"}, long); err != nil {
		t.Fatal(err)
	}
	if text := got["message"].(string); len(text) > 4096 || !strings.HasSuffix(text, "ü …") {
		t.Fatalf("%d bytes, ends with %q", len(text), text[len(text)-8:])
	}
	if err := sender.Send(t.Context(), "discord", Config{"url": "http://example.com/x"}, long); err != nil {
		t.Fatal(err)
	}
	if text := got["content"].(string); len(text) > 2000 || !strings.Contains(text, `\[Sign in](`) || !strings.Contains(text, ` \\\[Update](`) {
		t.Fatalf("%d bytes: %.200s", len(text), text)
	}
}
