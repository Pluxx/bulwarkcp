package server

import (
	"encoding/json"
	"io"
	"os"
	"testing"
	"time"
)

func TestParseFail2ban(t *testing.T) {
	bans := parseFail2ban(sshJail, "198.51.100.7 \t2026-12-24 15:28:57 + 600 = 2026-12-24 15:38:57\n2001:db8::7 \t2026-12-24 15:28:57 + 600 = 2026-12-24 15:38:57\nnonsense \t2026-12-24 15:28:57 + 600 = 2026-12-24 15:38:57\n")
	if len(bans) != 2 || bans[1].Address != "2001:db8::7" || bans[0].Until-bans[0].Since != 600 {
		t.Fatalf("%+v", bans)
	}
}

func TestCountBans(t *testing.T) {
	log := "2026-12-23 10:00:00,1 fail2ban.actions        [8]: NOTICE  [sshd] Ban 198.51.100.7\n" +
		"2026-12-24 10:00:00,1 fail2ban.actions        [8]: NOTICE  [sshd] Ban 198.51.100.8\n" +
		"2026-12-24 10:00:01,1 fail2ban.actions        [8]: NOTICE  [sshd] Unban 198.51.100.8\n" +
		"2026-12-24 10:00:02,1 fail2ban.actions        [8]: NOTICE  [sshd] Restore Ban 198.51.100.8\nBan\n"
	if got := countBans(log, time.Date(2026, 12, 24, 0, 0, 0, 0, time.Local)); got != 1 {
		t.Fatal(got)
	}
}

func TestBansOf(t *testing.T) {
	var alerts []crowdsecAlert
	if err := json.Unmarshal([]byte("null"), &alerts); err != nil || len(bansOf(alerts, time.Now())) != 0 {
		t.Fatal(err)
	}
	text := `[{"created_at":"2026-12-24T10:00:00Z","decisions":[
		{"value":"198.51.100.7","scope":"Ip","scenario":"crowdsecurity/ssh-bf","duration":"3h59m1s","type":"ban"},
		{"value":"198.51.100.8","scope":"Ip","scenario":"x","duration":"-5s","type":"ban"},
		{"value":"198.51.100.9","scope":"Ip","scenario":"x","duration":"1h","type":"captcha"}]}]`
	if err := json.Unmarshal([]byte(text), &alerts); err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_800_000_000, 0)
	if bans := bansOf(alerts, now); len(bans) != 1 || bans[0].Until != now.Unix()+14341 || bans[0].Reason != "crowdsecurity/ssh-bf" {
		t.Fatalf("%+v", bans)
	}
}

func TestLimitedBuffer(t *testing.T) {
	b := limitedBuffer{max: 4}
	if _, err := b.Write([]byte("1234")); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Write([]byte("5")); err == nil || b.String() != "1234" {
		t.Fatal(b.String(), err)
	}
	// os/exec copies through io.Copy, which looks for a way around Write.
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		_, _ = w.WriteString("12345")
		_ = w.Close()
	}()
	b = limitedBuffer{max: 4}
	if _, err := io.Copy(&b, r); err == nil || b.String() != "" {
		t.Fatal(b.String(), err)
	}
}
