package api

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"

	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
)

func (s *Server) ListDNSRecords(ctx context.Context, _ apigen.ListDNSRecordsRequestObject) (apigen.ListDNSRecordsResponseObject, error) {
	rows, err := s.Store.ListDNSRecords(ctx)
	if err != nil {
		return nil, err
	}
	lookup, err := s.Store.Setting(ctx, jobs.SettingLookUpAddress)
	if err != nil {
		return nil, err
	}
	checker, err := jobs.ServerDNS(ctx, s.Store)
	if err != nil {
		return nil, err
	}
	mine, err := checker.Addresses()
	if err != nil {
		return nil, err
	}
	out := apigen.ListDNSRecords200JSONResponse{Lookup: lookup == "1", Addresses: []string{}, Records: mapAll(rows, func(r db.DnsRecord) apigen.DNSRecord {
		return apigen.DNSRecord{
			ID: r.ID, Domain: r.Domain, DNSAccountID: r.DnsAccountID, State: apigen.DNSRecordState(r.State), LastError: r.LastError, ChangedAt: r.ChangedAt,
			Addresses: strings.Fields(r.Ipv4 + " " + r.Ipv6),
		}
	})}
	for _, a := range mine {
		out.Addresses = append(out.Addresses, a.String())
	}
	return out, nil
}

func (s *Server) AddDNSRecord(ctx context.Context, in apigen.AddDNSRecordRequestObject) (apigen.AddDNSRecordResponseObject, error) {
	domains, err := cleanDomains([]string{in.Body.Domain})
	if err != nil {
		return nil, badInput("domain", "%q is not a valid domain name.", in.Body.Domain)
	}
	domain := domains[0]
	if strings.HasPrefix(domain, "*.") {
		return nil, badInput("domain", "Enter a single domain, not a wildcard.")
	}
	note(ctx, "domain", domain)
	ref, err := s.enqueueTx(ctx, func(q *db.Queries) (int64, error) {
		if _, err := q.GetDNSAccount(ctx, in.Body.DNSAccountID); errors.Is(err, sql.ErrNoRows) {
			return 0, badInput("dns_account_id", "This DNS account doesn't exist any more.")
		} else if err != nil {
			return 0, err
		}
		row, err := q.CreateDNSRecord(ctx, db.CreateDNSRecordParams{Domain: domain, DnsAccountID: in.Body.DNSAccountID, ChangedAt: time.Now().Unix()})
		if store.IsUnique(err) {
			return 0, badInput("domain", "The panel keeps the records of this domain already.")
		}
		if err != nil {
			return 0, err
		}
		return s.enqueueIn(ctx, q, jobs.DNSRecordSpec(row))
	})
	if err != nil {
		return nil, err
	}
	_ = jobs.PublishDNSRecords(ctx, s.deps()) // stored already, so a lost event is no failure
	return apigen.AddDNSRecord202JSONResponse(ref), nil
}

func (s *Server) SyncDNSRecord(ctx context.Context, in apigen.SyncDNSRecordRequestObject) (apigen.SyncDNSRecordResponseObject, error) {
	row, err := s.Store.GetDNSRecord(ctx, in.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errNotFound
	}
	if err != nil {
		return nil, err
	}
	note(ctx, "domain", row.Domain)
	ref, err := s.enqueueOnce(ctx, jobs.DNSRecordSpec(row), problem(http.StatusConflict, "running", "A check of DNS records is waiting or running already."), func(*db.Queries) error { return nil })
	return apigen.SyncDNSRecord202JSONResponse(ref), err
}

func (s *Server) ForgetDNSRecord(ctx context.Context, in apigen.ForgetDNSRecordRequestObject) (apigen.ForgetDNSRecordResponseObject, error) {
	if err := found(s.Store.DeleteDNSRecord(ctx, in.ID)); err != nil {
		return nil, err
	}
	return apigen.ForgetDNSRecord204Response{}, jobs.ForgetDNSAlert(ctx, s.deps(), in.ID)
}

func (s *Server) SetAddressLookup(ctx context.Context, in apigen.SetAddressLookupRequestObject) (apigen.SetAddressLookupResponseObject, error) {
	note(ctx, "enabled", in.Body.Enabled)
	entered, err := s.Store.Setting(ctx, jobs.SettingServerIPs)
	if err != nil {
		return nil, err
	}
	if in.Body.Enabled && len(fromJSON[[]string](entered)) > 0 {
		return nil, problem(http.StatusConflict, "in_use", "Addresses of this server are entered in the settings, and those count. Remove them there first.")
	}
	return apigen.SetAddressLookup204Response{}, jobs.SetAddressLookup(ctx, s.Store, in.Body.Enabled)
}
