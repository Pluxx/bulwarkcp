package jobs

import (
	"bufio"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"time"

	"bulwarkcp/internal/acme"
	"bulwarkcp/internal/dnszone"
	"bulwarkcp/internal/events"
	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
)

const (
	// SettingLookUpAddress is "1" while the panel asks for its public address, for a connection whose address changes.
	SettingLookUpAddress = "look_up_address"
	settingLookedUpIP    = "looked_up_ip"

	dnsRecordKind = "dns.record"
	dnsRepeat     = time.Hour // after a failure

	DNSRecordPending = "pending"
	DNSRecordOK      = "ok"
	DNSRecordFailed  = "failed"
)

// OpenDNS is set by the worker, so that the API doesn't carry the clients of the providers.
var OpenDNS func(provider string, credentials map[string]string) (dnszone.Provider, error)

type DNSRecordArgs struct {
	ID int64 `json:"id"`
}

func DNSRecordSpec(r db.DnsRecord) Spec {
	return Spec{Kind: dnsRecordKind, Title: "Check the DNS records of " + r.Domain, Lock: "dns", Args: DNSRecordArgs{ID: r.ID}}
}

// PublishDNSRecords tells open pages to look again.
func PublishDNSRecords(ctx context.Context, d *Deps) error {
	return events.Publish(ctx, d.Store, events.Event{Type: "dns-records"})
}

func dnsAlertKey(id int64) string { return fmt.Sprintf("dns-record:%d", id) }

// ForgetDNSAlert is for a domain that the panel no longer keeps.
func ForgetDNSAlert(ctx context.Context, d *Deps, id int64) error {
	return ClearAlert(ctx, d, dnsAlertKey(id))
}

func writtenRecord(r db.DnsRecord) dnszone.Record {
	out := dnszone.Record{Domain: r.Domain}
	out.IPv4, _ = netip.ParseAddr(r.Ipv4) // empty: none
	out.IPv6, _ = netip.ParseAddr(r.Ipv6)
	return out
}

func addressText(a netip.Addr) string {
	if !a.IsValid() {
		return ""
	}
	return a.String()
}

func syncDNSRecord(ctx context.Context, r *Run, a DNSRecordArgs) error {
	clean := context.WithoutCancel(ctx)
	defer func() { _ = PublishDNSRecords(clean, r.Deps) }()
	row, err := r.Store.GetDNSRecord(ctx, a.ID)
	if errors.Is(err, sql.ErrNoRows) { // removed from the list meanwhile
		return nil
	}
	if err != nil {
		return err
	}
	next, failed := writeDNSRecord(ctx, r, row)
	state, reason, at := DNSRecordOK, "", time.Now().Unix()
	switch {
	case failed != nil && ctx.Err() != nil: // says nothing about the provider: the next tick goes on
		state, at = DNSRecordPending, 0
	case failed != nil:
		state, reason = DNSRecordFailed, outsideReason(failed)
	}
	n, err := r.Store.SetDNSRecord(clean, db.SetDNSRecordParams{
		State: state, Ipv4: addressText(next.IPv4), Ipv6: addressText(next.IPv6), LastError: reason, ChangedAt: at, ID: row.ID,
	})
	if err == nil && n == 0 { // removed from the list meanwhile, its alert too
		return nil
	}
	if failed == nil {
		return errors.Join(err, ClearAlert(clean, r.Deps, dnsAlertKey(row.ID)))
	}
	if ctx.Err() == nil && (row.Ipv4 != "" || row.Ipv6 != "") { // it worked before, so nobody may be looking
		err = errors.Join(err, RaiseAlert(clean, r.Deps, Alert{
			Key: dnsAlertKey(row.ID), Severity: "warning", Title: "The DNS records of " + row.Domain + " could not be brought up to date",
			Detail: reason + " The panel tries again every hour.",
		}))
	}
	return errors.Join(failed, err)
}

func writeDNSRecord(ctx context.Context, r *Run, row db.DnsRecord) (dnszone.Record, error) {
	record := writtenRecord(row)
	if OpenDNS == nil {
		return record, errors.New("no client for DNS providers")
	}
	account, err := r.Store.GetDNSAccount(ctx, row.DnsAccountID)
	if err != nil {
		return record, err
	}
	var credentials map[string]string
	if err := r.Box.OpenJSON(DNSAccountLabel(account.Name), account.CredentialsEnc, &credentials); err != nil {
		return record, err
	}
	provider, err := OpenDNS(account.Provider, credentials)
	if err != nil {
		return record, err
	}
	if err := refreshAddress(ctx, r.Deps); err != nil {
		return record, err
	}
	target, err := dnsTarget(ctx, r.Deps)
	if err != nil {
		return record, err
	}
	if target.NoNewIPv6 && !slices.ContainsFunc(target.Addresses, netip.Addr.Is4) {
		return record, errors.New("the public address of this server could not be looked up yet")
	}
	target.Unsettled = row.State != DNSRecordOK
	next, err := dnszone.Sync(ctx, provider, record, target)
	if err == nil {
		r.Printf("%s leads to %s", row.Domain, strings.TrimSpace(addressText(next.IPv4)+" "+addressText(next.IPv6)))
	}
	return next, err
}

// dnsTarget creates no AAAA record on a connection whose address changes: routers there mostly keep IPv6 connections out.
func dnsTarget(ctx context.Context, d *Deps) (dnszone.Target, error) {
	checker, err := ServerDNS(ctx, d.Store)
	if err != nil {
		return dnszone.Target{}, err
	}
	on, err := d.Store.Setting(ctx, SettingLookUpAddress)
	if err != nil {
		return dnszone.Target{}, err
	}
	mine, err := checker.Addresses()
	return dnszone.Target{Addresses: mine, NoNewIPv6: on == "1" && len(checker.Configured) == 0}, err
}

// addressService answers with lines such as ip=203.0.113.5. Asked by number, it needs no DNS and always goes over IPv4.
var addressService = "https://1.1.1.1/cdn-cgi/trace"

var addressClient = &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func lookUpAddress(ctx context.Context) (netip.Addr, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, addressService, nil)
	if err != nil {
		return netip.Addr{}, err
	}
	req.Header.Set("User-Agent", "bulwarkcp")
	res, err := addressClient.Do(req)
	if err != nil {
		return netip.Addr{}, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return netip.Addr{}, fmt.Errorf("the service for the address answers with status %d", res.StatusCode)
	}
	for lines := bufio.NewScanner(io.LimitReader(res.Body, 4096)); lines.Scan(); {
		if text, ok := strings.CutPrefix(lines.Text(), "ip="); ok {
			address, err := netip.ParseAddr(text)
			if err != nil || !address.Is4() || !acme.Public(address) {
				return netip.Addr{}, errors.New("the service for the address gave none that is public")
			}
			return address, nil
		}
	}
	return netip.Addr{}, errors.New("the service for the address gave none")
}

// SetAddressLookup forgets the last answer: it may be weeks old by now, and the address somebody else's.
func SetAddressLookup(ctx context.Context, s *store.Store, on bool) error {
	value := "0"
	if on {
		value = "1"
	}
	return s.Tx(ctx, func(q *db.Queries) error {
		return errors.Join(
			q.SetSetting(ctx, db.SetSettingParams{Key: settingLookedUpIP, Value: ""}),
			q.SetSetting(ctx, db.SetSettingParams{Key: SettingLookUpAddress, Value: value}),
		)
	})
}

// lookedUpAddress is the last answer while the lookup is on.
func lookedUpAddress(ctx context.Context, s *store.Store) (netip.Addr, error) {
	on, err := s.Setting(ctx, SettingLookUpAddress)
	if err != nil || on != "1" {
		return netip.Addr{}, err
	}
	text, err := s.Setting(ctx, settingLookedUpIP)
	if err != nil || text == "" {
		return netip.Addr{}, err
	}
	return netip.ParseAddr(text)
}

func refreshAddress(ctx context.Context, d *Deps) error {
	on, err := d.Store.Setting(ctx, SettingLookUpAddress)
	if err != nil || on != "1" {
		return err
	}
	address, err := lookUpAddress(ctx)
	if err != nil {
		d.Log.Warn("look up the public address", "error", err) // the connection may be down, and the next attempt is near
		return nil
	}
	before, err := d.Store.Setting(ctx, settingLookedUpIP)
	if err != nil || before == address.String() {
		return err
	}
	if err := d.Store.SetSetting(ctx, db.SetSettingParams{Key: settingLookedUpIP, Value: address.String()}); err != nil {
		return err
	}
	return PublishDNSRecords(ctx, d)
}

func dnsWorkIsDue(ctx context.Context, d *Deps) (bool, error) {
	on, err := d.Store.Setting(ctx, SettingLookUpAddress)
	if err != nil || on == "1" {
		return err == nil, err
	}
	rows, err := d.Store.ListDNSRecords(ctx)
	return len(rows) > 0, err
}

// keepDNSRecords asks the providers only when an address changed, and once an hour after a failure.
func keepDNSRecords(ctx context.Context, d *Deps) error {
	if err := refreshAddress(ctx, d); err != nil {
		return err
	}
	rows, err := d.Store.ListDNSRecords(ctx)
	if err != nil || len(rows) == 0 {
		return err
	}
	target, err := dnsTarget(ctx, d)
	if err != nil || len(target.Addresses) == 0 {
		return err
	}
	open, err := d.Store.CountOpenJobsOfKind(ctx, dnsRecordKind)
	if err != nil || open > 0 {
		return err
	}
	queued := false
	for _, row := range rows {
		if !dnsRecordDue(row, target, time.Now()) {
			continue
		}
		spec := DNSRecordSpec(row)
		spec.Actor = "system"
		err := d.Store.Tx(ctx, func(q *db.Queries) error {
			_, err := Enqueue(ctx, q, d.Box, spec)
			return err
		})
		if err != nil {
			return err
		}
		queued = true
	}
	if queued {
		Wake()
	}
	return nil
}

func dnsRecordDue(row db.DnsRecord, target dnszone.Target, now time.Time) bool {
	if row.State == DNSRecordOK {
		return !writtenRecord(row).Current(target)
	}
	return now.Unix()-row.ChangedAt >= int64(dnsRepeat/time.Second)
}

func init() {
	Handle(dnsRecordKind, syncDNSRecord)
	EveryApart("dns records", 5*time.Minute, dnsWorkIsDue, keepDNSRecords)
}
