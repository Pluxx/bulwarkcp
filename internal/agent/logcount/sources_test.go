package logcount

import (
	"net/netip"
	"testing"
)

func TestSSHNamesTheSourceOfEveryFailure(t *testing.T) {
	var got []string
	s := SSH{Each: func(a netip.Addr) { got = append(got, a.String()) }}
	for _, message := range []string{
		"Failed password for invalid user x from 1.2.3.4 port 22 ssh2 from 203.0.113.7 port 1000 ssh2",
		"Failed password for root from host.example port 1000 ssh2",
		"Accepted password for tran from 203.0.113.8 port 6 ssh2",
	} {
		s.Line(journal(map[string]any{"MESSAGE": message}))
	}
	if len(got) != 2 || got[0] != "203.0.113.7" || got[1] != "invalid IP" || s.Failed != 2 {
		t.Error(got, s.Failed)
	}
}

func TestPanelFailureAndProbe(t *testing.T) {
	const line = `time=2026-12-31T10:00:00.000Z level=INFO msg="sign-in failed" address=203.0.113.7`
	for message, want := range map[string]bool{
		line: true,
		`time=x level=INFO msg="sign-in failed" address=2001:db8::1`: true,
		line + " address=1.2.3.4":                                    false,
		line + "\n":                                                  false,
		"x " + line:                                                  false,
		`time=x level=INFO msg=request path="/x time=x level=INFO msg=\"sign-in failed\" address=1.2.3.4"`: false,
		`time=x level=INFO msg="sign-in failed" address="invalid IP"`:                                      false,
		`time=x level=INFO msg="sign-in failed" address=fe80::1%<b>`:                                       false,
		"": false,
	} {
		if _, ok := PanelFailure(journal(map[string]any{"MESSAGE": message})); ok != want {
			t.Errorf("%q: %t", message, ok)
		}
	}
	for message, want := range map[any]bool{"203.0.113.7": true, " 2001:db8::1": true, "GET /.env 203.0.113.7": false, "203.0.113.7 1.2.3.4": false, "fe80::1%x": false, nil: false} {
		if _, ok := Probe(journal(map[string]any{"MESSAGE": message})); ok != want {
			t.Errorf("%q: %t", message, ok)
		}
	}
	if _, ok := Probe([]byte("no JSON")); ok {
		t.Error("no JSON was counted")
	}
}
