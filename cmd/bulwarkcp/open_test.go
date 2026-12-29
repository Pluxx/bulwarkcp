package main

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/entrance"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/store/db"
)

func TestSSHSession(t *testing.T) {
	for text, want := range map[string]struct {
		public bool
		source string
	}{
		"198.51.100.7 50000 203.0.113.5 22":           {true, "198.51.100.7"},
		"::ffff:198.51.100.7 50000 ::ffff:9.9.9.9 22": {true, "198.51.100.7"},
		"2a01:4f8:1:2:3:4:5:6 50000 2a01:4f8:9::1 22": {true, "2a01:4f8:1:2::/64"},
		"198.51.100.7 50000 10.0.0.4 22":              {false, "198.51.100.7"}, // a cloud network
		"192.168.1.20 50000 203.0.113.5 22":           {false, "192.168.1.20"},
		"fe80::1%eth0 50000 fe80::2%eth0 22":          {false, "fe80::/64"},
	} {
		s, ok := parseSSH(text)
		if !ok || s.public() != want.public || s.source() != want.source {
			t.Errorf("%s: %v %v %s", text, ok, s.public(), s.source())
		}
	}
	for _, text := range []string{"", "x 1 203.0.113.5 22", "198.51.100.7 50000 203.0.113.5"} {
		if s, ok := parseSSH(text); ok || s.public() {
			t.Errorf("%q was accepted", text)
		}
	}
}

func TestPanelWithAccountsStaysAsItIs(t *testing.T) {
	p := newPanel(t)
	p.ssh, _ = parseSSH("198.51.100.7 50000 203.0.113.5 22")
	s := &auth.Service{Store: p.st, Box: p.box}
	token, _, err := s.OwnerLink(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Accept(t.Context(), token, "Alex", "a@example.com", "Correct-horse-battery-staple-1"); err != nil {
		t.Fatal(err)
	}
	if err := openForFirstOwner(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	if want, err := jobs.WantedPanel(t.Context(), p.st); err != nil || want.Hostname != "" {
		t.Errorf("the panel was opened at %q, %v", want.Hostname, err)
	}
}

func TestFailedOpeningIsTakenBack(t *testing.T) {
	p := newPanel(t)
	if _, err := wantAddress(t.Context(), p, "203.0.113.5", []string{"198.51.100.7"}, true); err != nil {
		t.Fatal(err)
	}
	if want, err := jobs.WantedPanel(t.Context(), p.st); err != nil || want.Hostname != "203.0.113.5" || len(want.AllowIPs) != 1 {
		t.Fatalf("wanted: %+v, %v", want, err)
	}
	if err := goBack(t.Context(), p, jobs.PanelTarget{}); err != nil {
		t.Fatal(err)
	}
	if want, err := jobs.WantedPanel(t.Context(), p.st); err != nil || want.Hostname != "" || len(want.AllowIPs) != 0 {
		t.Errorf("still wanted: %+v, %v", want, err)
	}
}

// sudo drops the variable: this test runs itself below a shell that still has it.
func TestFindsTheSSHSessionBehindSudo(t *testing.T) {
	if os.Getenv("BELOW_SHELL") == "1" {
		t.Logf("client %s", currentSSH().client)
		return
	}
	shell := exec.Command("sh", "-c", `env -u SSH_CONNECTION "$0" -test.v -test.run='^TestFindsTheSSHSessionBehindSudo$'; true`, os.Args[0])
	shell.Env = append(os.Environ(), "BELOW_SHELL=1", "SSH_CONNECTION=198.51.100.7 50000 203.0.113.5 22")
	out, err := shell.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "client 198.51.100.7") {
		t.Errorf("%v\n%s", err, out)
	}
}

func TestPanelAddressHasTheSecretPart(t *testing.T) {
	p := newPanel(t)
	if got, err := panelAddress(t.Context(), p); err != nil || got != localPanel {
		t.Errorf("without a name: %s, %v", got, err)
	}
	if err := p.st.SetSetting(t.Context(), db.SetSettingParams{Key: jobs.SettingHostname, Value: "panel.example.com"}); err != nil {
		t.Fatal(err)
	}
	secret, err := entrance.Renew(t.Context(), p.st, p.box)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := panelAddress(t.Context(), p); err != nil || !strings.Contains(got, secret) {
		t.Errorf("the secret part is missing: %v", err)
	}
}

func TestAccessList(t *testing.T) {
	for text, want := range map[string]string{"everyone": "0.0.0.0/0 ::/0", "203.0.113.9/24 2001:db8::1": "203.0.113.0/24 2001:db8::1", "everyone 1.2.3.4": "", "fe80::1%eth0": "", "x; deny all": ""} {
		got, err := accessList(strings.Fields(text))
		if strings.Join(got, " ") != want || (err == nil) != (want != "") {
			t.Errorf("%s: %v, %v", text, got, err)
		}
	}
}
