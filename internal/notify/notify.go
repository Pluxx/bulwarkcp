// Package notify sends alerts by e-mail and to web services.
package notify

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/mail"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"bulwarkcp/internal/netguard"
)

// Message is an alert in words. Severity is info, warning or critical.
type Message struct {
	Title, Text, Severity, Server string
	Resolved                      bool
	At                            time.Time
}

func (m Message) headline() string {
	head := map[string]string{"warning": "Warning", "critical": "Critical"}[m.Severity]
	switch {
	case m.Resolved:
		head = "Solved"
	case head == "":
		head = "Info"
	}
	return head + ": " + m.Title
}

func (m Message) body() string {
	text := m.headline()
	if m.Text != "" && !m.Resolved {
		text += "\n" + m.Text
	}
	return text + "\nServer: " + m.Server
}

// Config holds the settings of a channel. It is stored sealed, because most kinds contain a secret.
type Config map[string]string

const timeout = 15 * time.Second

// fields lists what each kind needs; the ones after "" are optional.
var fields = map[string][]string{
	"email":    {"host", "from", "to", "", "port", "username", "password"},
	"webhook":  {"url", "", "secret"},
	"ntfy":     {"topic", "", "url", "token"},
	"telegram": {"token", "chat_id"},
	"slack":    {"url"},
	"discord":  {"url"},
}

var (
	ntfyTopic     = regexp.MustCompile(`\A[A-Za-z0-9_-]{1,64}\z`)
	telegramToken = regexp.MustCompile(`\A[0-9]{1,20}:[A-Za-z0-9_-]{20,80}\z`)
	telegramChat  = regexp.MustCompile(`\A(?:-?[0-9]{1,20}|@[A-Za-z0-9_]{1,64})\z`)
)

// FieldError names the setting that has to be corrected.
type FieldError struct{ Field, Message string }

func (e *FieldError) Error() string { return e.Message }

// Check validates the settings of a channel.
func (c Config) Check(kind string) error {
	known, ok := fields[kind]
	if !ok {
		return &FieldError{"kind", "Choose one of the offered kinds of channel."}
	}
	for k, v := range c {
		if k == "" || !slices.Contains(known, k) {
			return &FieldError{k, "This setting doesn't exist for this kind of channel."}
		}
		if len(v) > 2000 || strings.ContainsAny(v, "\r\n\x00") {
			return &FieldError{k, "This value is too long or contains line breaks."}
		}
	}
	for _, k := range known {
		if k == "" {
			break
		}
		if c[k] == "" {
			return &FieldError{k, "Fill in this field."}
		}
	}
	if raw := c["url"]; raw != "" {
		u, err := url.Parse(raw)
		if err == nil {
			err = netguard.CheckURL(u)
		}
		if err != nil {
			return &FieldError{"url", "Enter a public address that starts with https://."}
		}
		if u.Scheme != "https" {
			return &FieldError{"url", "Use an address with https://, so that nobody can read the messages on the way."}
		}
		host := u.Hostname()
		if (kind == "slack" && host != "hooks.slack.com") || (kind == "discord" && host != "discord.com" && host != "discordapp.com") {
			return &FieldError{"url", "This isn't a webhook address of " + kind + ". Copy it from the settings there."}
		}
	}
	switch kind {
	case "ntfy":
		if !ntfyTopic.MatchString(c["topic"]) {
			return &FieldError{"topic", "Use letters, digits, - and _ for the topic."}
		}
	case "telegram":
		if !telegramToken.MatchString(c["token"]) {
			return &FieldError{"token", "This isn't a bot token. BotFather shows it when you create a bot."}
		}
		if !telegramChat.MatchString(c["chat_id"]) {
			return &FieldError{"chat_id", "Enter the number of the chat, or the @name of a channel."}
		}
	case "email":
		return c.checkMail()
	}
	return nil
}

func (c Config) checkMail() error {
	if _, err := mail.ParseAddress(c["from"]); err != nil {
		return &FieldError{"from", "This isn't an e-mail address."}
	}
	if to, err := mail.ParseAddressList(c["to"]); err != nil || len(to) > 20 {
		return &FieldError{"to", "Enter up to 20 e-mail addresses, separated by commas."}
	}
	if p := c["port"]; p != "" {
		if n, err := strconv.ParseUint(p, 10, 16); err != nil || n == 0 {
			return &FieldError{"port", "Enter a port number, usually 465 or 587."}
		}
	}
	if (c["username"] == "") != (c["password"] == "") {
		return &FieldError{"password", "Enter both user name and password, or neither."}
	}
	return nil
}

// Sender sends messages. The zero value is ready to use; tests replace the dialer.
type Sender struct{ dial dialer }

func (s Sender) dialer() dialer {
	if s.dial != nil {
		return s.dial
	}
	return netguard.Dialer{Timeout: timeout}.DialContext
}

// Send delivers a message. The error is a sentence for the user and holds no secrets.
func (s Sender) Send(ctx context.Context, kind string, c Config, m Message) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var target string
	var payload any
	header := http.Header{"Content-Type": {"application/json"}}
	switch kind {
	case "email":
		return s.mail(ctx, c, m)
	case "webhook":
		target = c["url"]
		payload = map[string]any{"title": m.Title, "text": m.Text, "severity": m.Severity, "resolved": m.Resolved, "server": m.Server, "at": m.At.Unix()}
	case "ntfy":
		if target = c["url"]; target == "" {
			target = "https://ntfy.sh"
		}
		priority := map[string]int{"critical": 5, "warning": 4}[m.Severity]
		if m.Resolved || priority == 0 {
			priority = 3
		}
		payload = map[string]any{"topic": c["topic"], "title": m.headline(), "message": clip(strings.TrimPrefix(m.body(), m.headline()+"\n"), 4000), "priority": priority}
		if c["token"] != "" {
			header.Set("Authorization", "Bearer "+c["token"])
		}
	case "telegram":
		target = "https://api.telegram.org/bot" + c["token"] + "/sendMessage"
		payload = map[string]any{"chat_id": c["chat_id"], "text": clip(m.body(), 4000)}
	case "slack":
		target = c["url"]
		payload = map[string]any{"text": strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(m.body())}
	case "discord":
		target = c["url"]
		payload = map[string]any{"content": clip(strings.NewReplacer(`\`, `\\`, "[", `\[`).Replace(m.body()), 1900), // no links that hide their address
			"allowed_mentions": map[string]any{"parse": []string{}}}
	default:
		return errors.New("This kind of channel is unknown.") //nolint:staticcheck // shown to the user
	}
	return s.post(ctx, target, header, payload, c["secret"])
}

// clip keeps a message below what a service accepts, counted in bytes. It would refuse a longer one.
func clip(s string, most int) string {
	if len(s) <= most {
		return s
	}
	return strings.ToValidUTF8(s[:most], "") + " …"
}

func (s Sender) post(ctx context.Context, target string, header http.Header, payload any, secret string) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return errors.New("The address isn't valid.") //nolint:staticcheck // shown to the user
	}
	req.Header = header
	req.Header.Set("User-Agent", "BulwarkCP")
	if secret != "" {
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write(body)
		req.Header.Set("X-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	}
	client := netguard.Client(netguard.Dialer{Timeout: timeout}, 0)
	client.Transport.(*http.Transport).DialContext = s.dialer()
	res, err := client.Do(req)
	if err != nil {
		return errors.New(netguard.Explain(err)) // the original error contains the address and with it a token
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
	switch {
	case res.StatusCode < 300:
		return nil
	case res.StatusCode == http.StatusUnauthorized, res.StatusCode == http.StatusForbidden, res.StatusCode == http.StatusNotFound:
		return fmt.Errorf("The service refused the message (%d). Check the address and the token.", res.StatusCode) //nolint:staticcheck,revive // shown to the user
	}
	return fmt.Errorf("The service answered with an error (%d).", res.StatusCode) //nolint:staticcheck,revive // shown to the user
}
