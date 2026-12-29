package jobs

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"

	"bulwarkcp/internal/dnszone"
	"bulwarkcp/internal/store/db"
)

// oneZone knows every domain as a zone and holds A records only.
type oneZone struct{ a []string }

func (z *oneZone) Has(context.Context, string) (bool, error) { return true, nil }
func (z *oneZone) Values(_ context.Context, _, _, kind string) ([]string, error) {
	if kind != "A" {
		return nil, nil
	}
	return z.a, nil
}
func (z *oneZone) Create(_ context.Context, _, _, _, value string) error {
	z.a = append(z.a, value)
	return nil
}
func (z *oneZone) Replace(_ context.Context, _, _, _, _, value string) error {
	z.a = []string{value}
	return nil
}

func TestDNSRecordFollowsTheAddress(t *testing.T) {
	d, ctx := newDeps(t), t.Context()
	zone, address := &oneZone{}, "203.0.113.4"
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprintf(w, "h=x\nip=%s\nts=1\n", address) }))
	defer service.Close()
	oldService, oldOpen, oldDNS := addressService, OpenDNS, DNS
	t.Cleanup(func() { addressService, OpenDNS, DNS = oldService, oldOpen, oldDNS })
	addressService = service.URL
	OpenDNS = func(string, map[string]string) (dnszone.Provider, error) { return zone, nil }
	DNS.Local = func() ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("192.168.1.5"), netip.MustParseAddr("2001:db8::5")}, nil
	}

	sealed, err := d.Box.SealJSON(DNSAccountLabel("main"), map[string]string{"token": "x"})
	if err != nil {
		t.Fatal(err)
	}
	account, err := d.Store.CreateDNSAccount(ctx, db.CreateDNSAccountParams{Name: "main", Provider: "hetzner", CredentialsEnc: sealed})
	if err != nil {
		t.Fatal(err)
	}
	row, err := d.Store.CreateDNSRecord(ctx, db.CreateDNSRecordParams{Domain: "www.example.com", DnsAccountID: account, ChangedAt: time.Now().Unix()})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Store.SetSetting(ctx, db.SetSettingParams{Key: SettingLookUpAddress, Value: "1"}); err != nil {
		t.Fatal(err)
	}
	sync := func() (db.DnsRecord, error) {
		t.Helper()
		if err := refreshAddress(ctx, d); err != nil {
			t.Fatal(err)
		}
		failed := syncDNSRecord(ctx, &Run{Deps: d}, DNSRecordArgs{ID: row.ID})
		got, err := d.Store.GetDNSRecord(ctx, row.ID)
		if err != nil {
			t.Fatal(err)
		}
		return got, failed
	}
	if got, err := sync(); err != nil || got.State != DNSRecordOK || got.Ipv4 != address || got.Ipv6 != "" {
		t.Fatalf("first: %+v, %v", got, err)
	}
	stopped, stop := context.WithCancel(ctx)
	stop()
	address = "203.0.113.8"
	_ = syncDNSRecord(stopped, &Run{Deps: d}, DNSRecordArgs{ID: row.ID})
	if got, err := d.Store.GetDNSRecord(ctx, row.ID); err != nil || got.State == DNSRecordFailed {
		t.Errorf("stopped: %+v, %v", got, err)
	}
	if _, err := d.Store.OpenAlert(ctx, dnsAlertKey(row.ID)); err == nil {
		t.Error("an alert because the worker stopped")
	}
	address = "203.0.113.9"
	if got, err := sync(); err != nil || zone.a[0] != address || got.Ipv4 != address {
		t.Fatalf("moved: %+v, %v, %v", got, zone.a, err)
	}
	address = "192.168.1.1" // a service that lies, or a proxy
	if got, err := sync(); err != nil || got.Ipv4 != "203.0.113.9" {
		t.Errorf("private address: %+v, %v", got, err)
	}
	address, zone.a = "203.0.113.10", []string{"198.51.100.1"}
	got, err := sync()
	if err == nil || got.State != DNSRecordFailed || got.LastError == "" || zone.a[0] != "198.51.100.1" {
		t.Errorf("changed by somebody else: %+v, %v, %v", got, zone.a, err)
	}
	target, err := dnsTarget(ctx, d)
	if err != nil {
		t.Fatal(err)
	}
	if now := time.Unix(got.ChangedAt, 0); dnsRecordDue(got, target, now.Add(time.Minute)) || !dnsRecordDue(got, target, now.Add(dnsRepeat)) {
		t.Error("a failure is repeated after an hour")
	}
	if err := SetAddressLookup(ctx, d.Store, true); err != nil {
		t.Fatal(err)
	}
	if old, err := lookedUpAddress(ctx, d.Store); err != nil || old.IsValid() {
		t.Errorf("kept the old address %s, %v", old, err)
	}
	zone.a, address = nil, "none" // the service doesn't answer: nothing may be written, no AAAA either
	if _, err := sync(); err == nil || len(zone.a) > 0 {
		t.Errorf("wrote %v without knowing the address, %v", zone.a, err)
	}
	if err := d.Store.DeleteAllDNSRecords(ctx); err != nil {
		t.Fatal(err)
	}
	if err := syncDNSRecord(ctx, &Run{Deps: d}, DNSRecordArgs{ID: row.ID}); err != nil {
		t.Errorf("removed meanwhile: %v", err)
	}
}
