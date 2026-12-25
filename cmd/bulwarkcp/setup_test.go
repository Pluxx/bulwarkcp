package main

import (
	"bufio"
	"io"
	"slices"
	"strconv"
	"strings"
	"testing"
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
			got, err := wizard{in: bufio.NewScanner(strings.NewReader(c.input)), out: io.Discard}.run(c.ask, false)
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
		got, err := wizard{in: bufio.NewScanner(strings.NewReader(input)), out: io.Discard}.run(false, true)
		if err != nil || got.Confirm == nil || *got.Confirm != want {
			t.Errorf("%q: %v %v", last, got.Confirm, err)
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
	c, _, _ := parseSetup([]string{"--yes", "--docker", "--database=mariadb"})
	if f := c.features(); !slices.Contains(f, "docker") || !slices.Contains(f, "databases") {
		t.Errorf("features: %v", f)
	}
}
