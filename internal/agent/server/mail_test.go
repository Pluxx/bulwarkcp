package server

import (
	"os"
	"strings"
	"testing"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/sitemail"
)

func TestRefusedSignInIsForgottenOnceItWorks(t *testing.T) {
	now := time.Now()
	counts := func(signIn bool) sitemail.Counts {
		return sitemail.Counts{
			Steps:     map[int64]*sitemail.Numbers{now.Truncate(10 * time.Minute).Unix(): {Taken: 5, Sent: 2, Failed: 3, Refused: 1}},
			LastError: "x", SignIn: signIn, ErrorAt: now.UnixNano(),
		}
	}
	for name, c := range map[string]struct {
		signIn bool
		works  int64
		want   string
	}{
		"still refused": {true, now.UnixNano() - 1, "x"}, // the last success was in the same second
		"works again":   {true, now.UnixNano() + 1, ""},
		"other error":   {false, now.UnixNano() + 1, "x"},
	} {
		want := ops.MailCount{Site: "shop", Sent: 2, Failed: 3, Refused: 1, LastError: c.want}
		if got := mailCount("shop", counts(c.signIn), c.works, now); got != want {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

func TestDamagedCountsStayWithTheirSite(t *testing.T) {
	dir := t.TempDir()
	if c := readMailCounts(dir); c.LastError != "" {
		t.Errorf("a site that never sent: %+v", c)
	}
	if err := os.WriteFile(dir+"/counts.json", []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if c := mailCount("shop", readMailCounts(dir), time.Now().UnixNano(), time.Now()); !strings.Contains(c.LastError, "can't be counted") {
		t.Errorf("%+v", c)
	}
}

func TestMailProviderNeedsEncryption(t *testing.T) {
	good := ops.MailApplyIn{Enabled: true, Host: "mail.example.org", Port: 587, Security: "starttls", Sender: "a@example.org", HourlyLimit: 10}
	for name, change := range map[string]func(*ops.MailApplyIn){
		"no encryption": func(in *ops.MailApplyIn) { in.Security = "" }, "no host": func(in *ops.MailApplyIn) { in.Host = "" },
		"no port": func(in *ops.MailApplyIn) { in.Port = 0 }, "no sender": func(in *ops.MailApplyIn) { in.Sender = "" },
		"no limit": func(in *ops.MailApplyIn) { in.HourlyLimit = 0 }, "wildcard": func(in *ops.MailApplyIn) { in.Host = "*.example.org" },
	} {
		in := good
		change(&in)
		if err := writeMailRelay(in); ops.ErrorCode(err) != "invalid" {
			t.Errorf("%s: %v", name, err)
		}
	}
}
