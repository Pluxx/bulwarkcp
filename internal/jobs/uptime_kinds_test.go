package jobs

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/store/db"
)

func TestFileCheck(t *testing.T) {
	r, agent := newRun(t)
	site := newSite(t, r, "shop")
	files := map[string]ops.FileEntry{"dump.sql": {Name: "dump.sql", Size: 5000, Modified: time.Now().Add(-2 * time.Hour).Unix()}}
	agent.on("file.read", func(in map[string]any) (any, error) {
		switch name := in["path"].(string); name {
		case "backups/latest": // a link
			return ops.FileReadOut{Size: 5000, Path: "backups/dump.sql"}, nil
		case "backups/folder":
			return nil, proto.Errorf("invalid", "not a file")
		case "backups/busy":
			return nil, proto.Errorf("failed", "secret detail")
		}
		return nil, proto.Errorf("not_found", "no such file")
	})
	truncated := false
	agent.on("file.list", func(in map[string]any) (any, error) {
		out := ops.FileListOut{Truncated: truncated}
		for _, f := range files {
			out.Entries = append(out.Entries, f)
		}
		return out, nil
	})
	check := func(name, options string) string {
		err := probe(t.Context(), r.Deps, db.UptimeCheck{Kind: UptimeFile, SiteID: &site.ID, Url: name, Options: options})
		if err == nil {
			return ""
		}
		return err.Error()
	}
	for _, c := range []struct{ name, options, want string }{
		{"backups/latest", `{}`, ""}, {"backups/latest", `{"max_age_minutes":180,"min_bytes":5000,"max_bytes":5000}`, ""},
		{"backups/latest", `{"max_age_minutes":60}`, "expected is 1 hours"}, {"backups/latest", `{"min_bytes":5001}`, "only 4.9 KB"},
		{"backups/latest", `{"max_bytes":4999}`, "The most expected"}, {"backups/none", `{}`, "missing"}, {"backups/folder", `{}`, "folder"},
		{"backups/busy", `{}`, "couldn't look"}, {"backups/latest", `broken`, "Save them again"},
	} {
		if got := check(c.name, c.options); (got == "") != (c.want == "") || !strings.Contains(got, c.want) || strings.Contains(got, "secret") {
			t.Errorf("%s %s: %q", c.name, c.options, got)
		}
	}
	clear(files)
	truncated = true
	if got := check("backups/latest", `{"max_age_minutes":180}`); !strings.Contains(got, "too many files") {
		t.Errorf("a large folder: %q", got)
	}
}

func TestPortCheck(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	_, port, _ := net.SplitHostPort(l.Addr().String())
	for _, kind := range []string{UptimeTCP, UptimeCertificate} { // also for an administrator
		err := probe(t.Context(), newDeps(t), db.UptimeCheck{Kind: kind, Options: `{"own_ports":true}`, Url: "localhost:" + port})
		if err == nil || !strings.Contains(err.Error(), "private") {
			t.Errorf("%s: %v", kind, err)
		}
	}
}

func TestCertificateProblem(t *testing.T) {
	s := httptest.NewTLSServer(http.NotFoundHandler()) // for example.com, until 2084
	defer s.Close()
	trusted := x509.NewCertPool()
	trusted.AddCert(s.Certificate())
	plain := httptest.NewServer(http.NotFoundHandler())
	defer plain.Close()
	end := s.Certificate().NotAfter
	for name, c := range map[string]struct {
		server *httptest.Server
		config *tls.Config
		warn   int
		want   string
	}{
		"fine":       {s, &tls.Config{RootCAs: trusted, ServerName: "example.com"}, 14, ""},
		"soon":       {s, &tls.Config{RootCAs: trusted, ServerName: "example.com"}, int(time.Until(end).Hours()/24) + 1, "ends on"},
		"other name": {s, &tls.Config{RootCAs: trusted, ServerName: "example.org"}, 14, "another name"},
		"untrusted":  {s, &tls.Config{RootCAs: x509.NewCertPool(), ServerName: "example.com"}, 14, "isn't trusted"},
		"ended":      {s, &tls.Config{RootCAs: trusted, ServerName: "example.com", Time: func() time.Time { return end.Add(time.Hour) }}, 14, "isn't valid yet"},
		"no TLS":     {plain, &tls.Config{RootCAs: trusted, ServerName: "example.com"}, 14, "without TLS"},
	} {
		conn, err := net.Dial("tcp", c.server.Listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		err = certificateProblem(t.Context(), conn, c.config, c.warn)
		_ = conn.Close()
		if (err == nil) != (c.want == "") || err != nil && !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
		if errors.As(err, new(endsSoon)) != (name == "soon") {
			t.Errorf("%s: wrong severity", name)
		}
	}
	past := x509.CertificateInvalidError{Cert: &x509.Certificate{NotAfter: time.Unix(1e9, 0)}, Reason: x509.Expired}
	if got := explainTLS(past, "x").Error(); !strings.Contains(got, "ended on 2001-09-09") {
		t.Errorf("expired: %s", got)
	}
}

func TestAlertAfter(t *testing.T) {
	d := newDeps(t)
	original := probe
	t.Cleanup(func() { probe = original })
	failure := error(endsSoon{errors.New("Soon.")})
	probe = func(ctx context.Context, d *Deps, c db.UptimeCheck) error { return failure }
	add := func(after int64) int64 {
		id, err := d.Store.CreateUptimeCheck(t.Context(), db.CreateUptimeCheckParams{Kind: UptimeCertificate, Options: "{}", Url: "a.test:443", AlertAfter: after, IntervalS: 3600, Enabled: 1})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	first, fifth := add(1), add(5)
	now := time.Now()
	for i, open := range []int{1, 1, 1, 1, 2} {
		if err := checkUptime(t.Context(), d, now.Add(time.Duration(i)*31*time.Second)); err != nil {
			t.Fatal(err)
		}
		if got := len(unresolved(t, d)); got != open {
			t.Fatalf("round %d: %d alerts, want %d", i, got, open)
		}
	}
	a, _ := d.Store.GetUptimeCheck(t.Context(), first)
	b, _ := d.Store.GetUptimeCheck(t.Context(), fifth)
	if a.Failures != 1 || b.Failures != 5 { // after its alert, a check keeps to its interval
		t.Errorf("%d and %d checks", a.Failures, b.Failures)
	}
	failure = errors.New("Ended.")
	if err := checkUptime(t.Context(), d, now.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	for _, alert := range unresolved(t, d) {
		if alert.Severity != "critical" {
			t.Errorf("a certificate that ended is still a %s", alert.Severity)
		}
	}
}
