package main

import (
	"bufio"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/metrics"
	"bulwarkcp/internal/store/db"
)

func TestWizard(t *testing.T) {
	newest, preset := phpVersions[0], defaultPHP()
	if preset == newest {
		t.Fatalf("the default is the newest PHP: %v", phpVersions)
	}
	for name, c := range map[string]struct {
		input, want string
		ask, panel  bool
		fails       bool
	}{
		"defaults are small":         {input: strings.Repeat("\n", 8), want: "php" + preset + " composer"},
		"nothing":                    {input: "\nnone\n\n\n\n\n\n\n", want: ""},
		"everything":                 {input: "all\n" + newest + "\n24\nwrong\nmariadb\ny\ny\ncrowdsec\ny\ny\n", want: "php" + newest + " composer node24 mariadb ldb docker crowdsec"},
		"fail2ban":                   {input: "\nnone\n\n\n\nfail2ban\n\n\n", want: "fail2ban"},
		"end of life is not offered": {input: "\n8.1\nnone\n\n\n\n\n\n\n", want: ""},
		"panel updates by default":   {input: "\nnone" + strings.Repeat("\n", 8), ask: true, panel: true},
		"no panel updates":           {input: "\nnone\n\n\n\n\n\nn\n\n", ask: true},
		"stop":                       {input: "\n\n\n\n\n\n\nn\n", fails: true},
		"input ends":                 {input: "\n", fails: true},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := wizard{in: bufio.NewScanner(strings.NewReader(c.input)), out: io.Discard}.run(c.ask, false, false)
			if (err != nil) != c.fails {
				t.Fatal(err)
			}
			if s := strings.Join(got.components(), " "); !c.fails && s != c.want {
				t.Errorf("got %q, want %q", s, c.want)
			}
			if !c.fails && ((got.PanelUpdates != nil) != c.ask || (c.ask && *got.PanelUpdates != c.panel)) {
				t.Errorf("panel updates: %v", got.PanelUpdates)
			}
		})
	}
}

func TestWizardAsksAboutConfirmation(t *testing.T) {
	for last, want := range map[string]bool{"\n": true, "n\n": false} {
		input := "\nnone" + strings.Repeat("\n", 6) + last + "\n"
		got, err := wizard{in: bufio.NewScanner(strings.NewReader(input)), out: io.Discard}.run(false, false, true)
		if err != nil || got.Confirm == nil || *got.Confirm != want {
			t.Errorf("%q: %v %v", last, got.Confirm, err)
		}
	}
}

func TestWizardAsksAboutTheSecondFactor(t *testing.T) {
	for last, want := range map[string]struct{ factor, confirm bool }{"\n\n": {true, true}, "n\n\n": {false, true}, "n\nn\n": {false, false}} {
		var out strings.Builder
		input := "\nnone" + strings.Repeat("\n", 6) + last + "\n"
		got, err := wizard{in: bufio.NewScanner(strings.NewReader(input)), out: &out}.run(false, true, true)
		if err != nil || *got.SecondFactor != want.factor || *got.Confirm != want.confirm {
			t.Errorf("%q: %v %v %v", last, got.SecondFactor, got.Confirm, err)
		}
		if strings.Contains(out.String(), "Ask for your password again") == want.factor {
			t.Errorf("%q asks for the wrong thing:\n%s", last, out.String())
		}
	}
}

func TestLanguagesInSetup(t *testing.T) {
	for input, want := range map[string]string{"\n": "", "none\n": "", "de, fr\n": "de fr", "klingon\nDE\n": "de"} {
		got, err := wizard{in: bufio.NewScanner(strings.NewReader(input)), out: io.Discard}.several("?", []string{"de", "fr"})
		if err != nil || strings.Join(got, " ") != want {
			t.Errorf("%q: %v, %v", input, got, err)
		}
	}
}

func TestParseSetup(t *testing.T) {
	for args, ok := range map[string]bool{
		"":      true,
		"--yes": true,
		"--yes --docker --php=" + strings.Join(phpVersions[:2], ","): true,
		"--php=" + phpVersions[0]:                                    false,
		"--yes --php=5.6":                                            false,
		"--yes --php=8.1":                                            false,
		"--yes --ldb":                                                false,
		"--yes --database=mariadb --ldb":                             true,
		"--yes --features=traffic,uptime":                            true,
		"--yes --features=nonsense":                                  false,
		"--yes --languages=de,fr":                                    true,
		"--yes --languages=xx":                                       false,
	} {
		if _, _, err := parseSetup(strings.Fields(args)); (err == nil) != ok {
			t.Errorf("%q: %v", args, err)
		}
	}
	for args, want := range map[string]string{"--yes": "unset", "--yes --panel-updates=false": "false", "--yes --panel-updates": "true"} {
		c, _, err := parseSetup(strings.Fields(args))
		got := "unset"
		if c.PanelUpdates != nil {
			got = strconv.FormatBool(*c.PanelUpdates)
		}
		if err != nil || got != want {
			t.Errorf("%q: %s, %v", args, got, err)
		}
	}
	if c, _, _ := parseSetup([]string{"--yes"}); c.SecondFactor != nil {
		t.Error("a later setup would change the sign-in")
	}
	if c, _, err := parseSetup([]string{"--yes", "--second-factor=false"}); err != nil || c.SecondFactor == nil || *c.SecondFactor {
		t.Errorf("%v %v", c.SecondFactor, err)
	}
	c, _, _ := parseSetup([]string{"--yes", "--docker", "--database=mariadb"})
	if f := c.features(); !slices.Contains(f, "docker") || !slices.Contains(f, "databases") {
		t.Errorf("features: %v", f)
	}
}

func TestFail2banOnNewServers(t *testing.T) {
	for args, want := range map[string]struct{ fresh, later bool }{
		"--yes":                             {true, false},
		"--yes --fail2ban":                  {true, true},
		"--yes --fail2ban=false":            {false, false},
		"--yes --crowdsec":                  {false, false},
		"--yes --crowdsec --fail2ban":       {true, true},
		"--yes --database=mariadb --docker": {true, false},
	} {
		c, _, err := parseSetup(strings.Fields(args))
		if err != nil {
			t.Fatal(err)
		}
		has := func(fresh bool) bool { return slices.Contains(c.withDefaults(fresh).components(), "fail2ban") }
		if has(true) != want.fresh || has(false) != want.later {
			t.Errorf("%q: new server %v, later %v", args, has(true), has(false))
		}
	}
	for answer, want := range map[string]string{"": "fail2ban", "none": "", "crowdsec": "crowdsec"} {
		input := "\nnone\n\n\n\n" + answer + "\n\n\n\n\n"
		got, err := wizard{in: bufio.NewScanner(strings.NewReader(input)), out: io.Discard, fresh: true}.run(false, false, false)
		if s := strings.Join(got.withDefaults(true).components(), " "); err != nil || s != want {
			t.Errorf("answer %q: %q, %v", answer, s, err)
		}
	}
}

func TestFirewallOnNewServers(t *testing.T) {
	for args, want := range map[string]struct{ fresh, later bool }{
		"--yes":                  {true, false},
		"--yes --firewall":       {true, true},
		"--yes --firewall=false": {false, false},
	} {
		c, _, err := parseSetup(strings.Fields(args))
		if err != nil {
			t.Fatal(err)
		}
		if *c.withDefaults(true).Firewall != want.fresh || *c.withDefaults(false).Firewall != want.later {
			t.Errorf("%q: %+v", args, c)
		}
	}
	for answer, want := range map[string]bool{"": true, "n": false} {
		input := "\nnone\n\n\n\n\n" + answer + "\n\n\n\n"
		got, err := wizard{in: bufio.NewScanner(strings.NewReader(input)), out: io.Discard, fresh: true}.run(false, false, false)
		if err != nil || *got.withDefaults(true).Firewall != want {
			t.Errorf("answer %q: %+v, %v", answer, got, err)
		}
	}
	got, err := wizard{in: bufio.NewScanner(strings.NewReader(strings.Repeat("\n", 8))), out: io.Discard}.run(false, false, false)
	if err != nil || *got.withDefaults(false).Firewall {
		t.Errorf("a later setup: %+v, %v", got, err)
	}
}

func TestFirewallLocksNobodyOut(t *testing.T) {
	ssh := ops.SSHShowOut{Installed: true, Port: 22}
	listeners := []metrics.Listener{
		{Protocol: "tcp", Address: "0.0.0.0", Port: 22}, {Protocol: "tcp", Address: "::", Port: 443}, {Protocol: "udp", Address: "192.0.2.1", Port: 68},
		{Protocol: "tcp", Address: "0.0.0.0", Port: 2222}, {Protocol: "tcp", Address: "::", Port: 2222},
		{Protocol: "tcp", Address: "127.0.0.1", Port: 3306}, {Protocol: "udp", Address: "0.0.0.0", Port: 51820},
	}
	if got := closedPorts(listeners, []int{22}, nil); !slices.Equal(got, []string{"2222/tcp", "51820/udp"}) {
		t.Errorf("closed: %v", got)
	}
	game := db.FirewallRule{Protocol: "udp", Port: 51000, PortEnd: 52000, Sources: "[]"}
	if got := closedPorts(listeners, []int{22}, []db.FirewallRule{game}); !slices.Equal(got, []string{"2222/tcp"}) {
		t.Errorf("closed with a rule: %v", got)
	}
	for name, c := range map[string]struct {
		rules     []db.FirewallRule
		connected int
		vpn       bool
		doubt     bool
	}{
		"through a VPN":         {connected: 22, vpn: true, doubt: true},
		"a VPN with a rule":     {rules: []db.FirewallRule{game}, connected: 22, vpn: true},
		"over SSH":              {connected: 22},
		"over the UDP number":   {connected: 51820},
		"over another server":   {connected: 2222, doubt: true},
		"a rule limits SSH":     {rules: []db.FirewallRule{{Protocol: "tcp", Port: 22, Sources: `["192.0.2.0/24"]`}}, connected: 22, doubt: true},
		"a rule for a web port": {rules: []db.FirewallRule{{Protocol: "tcp", Port: 8080, Sources: `["192.0.2.0/24"]`}}, connected: 22},
	} {
		if got := lockOut(ssh, c.rules, listeners, map[int]bool{c.connected: true}, c.vpn); (got != "") != c.doubt {
			t.Errorf("%s: %q", name, got)
		}
	}
}

func TestFindsVPNs(t *testing.T) {
	for file, want := range map[string]bool{"eth0/uevent": false, "wg0/uevent": true, "tun0/tun_flags": true, "bcp-vpn/uevent": false} {
		root := t.TempDir()
		path := filepath.Join(root, "sys/class/net", file)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		content := "INTERFACE=eth0\n"
		if want || file == "bcp-vpn/uevent" {
			content = "DEVTYPE=wireguard\nINTERFACE=wg0\n"
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if hasVPN(root) != want {
			t.Errorf("%s: %v", file, !want)
		}
	}
}

func TestNewServerUntilSetupFinished(t *testing.T) {
	p := newPanel(t)
	if fresh, err := newServer(t.Context(), p); err != nil || !fresh {
		t.Errorf("before: %v, %v", fresh, err)
	}
	if err := saveAutoUpdates(t.Context(), p, nil); err != nil {
		t.Fatal(err)
	}
	if fresh, err := newServer(t.Context(), p); err != nil || fresh {
		t.Errorf("after: %v, %v", fresh, err)
	}
}

// Running setup again to add something leaves the choice of the owner alone.
func TestSetupKeepsAutomaticUpdatesOff(t *testing.T) {
	p, off := newPanel(t), false
	for i, step := range []struct {
		on   *bool
		want string
	}{{nil, "1"}, {&off, "0"}, {nil, "0"}} {
		if err := saveAutoUpdates(t.Context(), p, step.on); err != nil {
			t.Fatal(err)
		}
		if got, err := p.st.Setting(t.Context(), jobs.SettingAutoUpdates); err != nil || got != step.want {
			t.Errorf("step %d: %q, %v", i, got, err)
		}
	}
}

func TestSecretAddressInSetup(t *testing.T) {
	for answer, want := range map[string]bool{"": true, "n": false} {
		input := "\nnone\n\n\n\n\n\n\n" + answer + "\n\n"
		got, err := wizard{in: bufio.NewScanner(strings.NewReader(input)), out: io.Discard, fresh: true}.run(false, false, false)
		if err != nil || got.Entrance == nil || *got.Entrance != want {
			t.Errorf("answer %q: %v, %v", answer, got.Entrance, err)
		}
	}
	for args, want := range map[string]struct{ fresh, later *bool }{
		"--yes": {new(true), nil}, "--yes --secret-address=false": {new(false), new(false)}, "--yes --secret-address": {new(true), new(true)},
	} {
		c, _, err := parseSetup(strings.Fields(args))
		if fresh, later := c.withDefaults(true).Entrance, c.withDefaults(false).Entrance; err != nil || !reflect.DeepEqual(fresh, want.fresh) || !reflect.DeepEqual(later, want.later) {
			t.Errorf("%s: %v %v %v", args, fresh, later, err)
		}
	}
}
