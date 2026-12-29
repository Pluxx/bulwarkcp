package provider

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

type cloudflare struct{ rest }

type cloudflareRecord struct {
	ID      string `json:"id,omitempty"`
	Type    string `json:"type,omitempty"`
	Name    string `json:"name,omitempty"`
	Content string `json:"content"`
	TTL     int    `json:"ttl,omitempty"`
}

func (p cloudflare) zone(ctx context.Context, zone string) (string, error) {
	var out struct{ Result []struct{ ID, Name string } }
	if err := p.call(ctx, http.MethodGet, []string{"zones"}, url.Values{"name": {zone}}, nil, &out); err != nil {
		return "", err
	}
	for _, z := range out.Result {
		if z.Name == zone {
			return z.ID, nil
		}
	}
	return "", errMissing
}

func (p cloudflare) Has(ctx context.Context, zone string) (bool, error) {
	_, err := p.zone(ctx, zone)
	return found(err)
}

func (p cloudflare) records(ctx context.Context, zone, name, kind string) (id string, list []cloudflareRecord, err error) {
	if id, err = p.zone(ctx, zone); err != nil {
		return "", nil, err
	}
	var out struct{ Result []cloudflareRecord }
	err = p.call(ctx, http.MethodGet, []string{"zones", id, "dns_records"}, url.Values{"name": {fullName(zone, name)}, "type": {kind}, "per_page": {"100"}}, nil, &out)
	return id, out.Result, err
}

func (p cloudflare) Values(ctx context.Context, zone, name, kind string) (values []string, err error) {
	_, list, err := p.records(ctx, zone, name, kind)
	for _, r := range list {
		values = append(values, r.Content)
	}
	return values, err
}

func (p cloudflare) Create(ctx context.Context, zone, name, kind, value string) error {
	id, err := p.zone(ctx, zone)
	if err != nil {
		return err
	}
	return p.call(ctx, http.MethodPost, []string{"zones", id, "dns_records"}, nil, cloudflareRecord{Type: kind, Name: fullName(zone, name), Content: value, TTL: ttl}, nil)
}

// Replace leaves the proxy of Cloudflare as it is.
func (p cloudflare) Replace(ctx context.Context, zone, name, kind, old, value string) error {
	id, list, err := p.records(ctx, zone, name, kind)
	if err != nil {
		return err
	}
	for _, r := range list {
		if r.Content == old {
			return p.call(ctx, http.MethodPatch, []string{"zones", id, "dns_records", r.ID}, nil, cloudflareRecord{Content: value}, nil)
		}
	}
	return errMissing
}

type digitalOcean struct{ rest }

type digitalOceanRecord struct {
	ID   int64  `json:"id,omitempty"`
	Type string `json:"type"`
	Name string `json:"name,omitempty"`
	Data string `json:"data"`
	TTL  int    `json:"ttl,omitempty"`
}

func (p digitalOcean) Has(ctx context.Context, zone string) (bool, error) {
	return found(p.call(ctx, http.MethodGet, []string{"domains", zone}, nil, nil, nil))
}

func (p digitalOcean) records(ctx context.Context, zone, name, kind string) ([]digitalOceanRecord, error) {
	var out struct {
		Records []digitalOceanRecord `json:"domain_records"`
	}
	err := p.call(ctx, http.MethodGet, []string{"domains", zone, "records"}, url.Values{"name": {fullName(zone, name)}, "type": {kind}, "per_page": {"200"}}, nil, &out)
	return out.Records, err
}

func (p digitalOcean) Values(ctx context.Context, zone, name, kind string) (values []string, err error) {
	list, err := p.records(ctx, zone, name, kind)
	for _, r := range list {
		values = append(values, r.Data)
	}
	return values, err
}

func (p digitalOcean) Create(ctx context.Context, zone, name, kind, value string) error {
	return p.call(ctx, http.MethodPost, []string{"domains", zone, "records"}, nil, digitalOceanRecord{Type: kind, Name: name, Data: value, TTL: ttl}, nil)
}

func (p digitalOcean) Replace(ctx context.Context, zone, name, kind, old, value string) error {
	list, err := p.records(ctx, zone, name, kind)
	if err != nil {
		return err
	}
	for _, r := range list {
		if r.Data == old {
			return p.call(ctx, http.MethodPatch, []string{"domains", zone, "records", strconv.FormatInt(r.ID, 10)}, nil, digitalOceanRecord{Type: kind, Data: value}, nil)
		}
	}
	return errMissing
}

type hetzner struct{ rest }

type hetznerValue struct {
	Value   string `json:"value"`
	Comment string `json:"comment,omitempty"`
}

func (p hetzner) Has(ctx context.Context, zone string) (bool, error) {
	return found(p.call(ctx, http.MethodGet, []string{"zones", zone}, nil, nil, nil))
}

func (p hetzner) records(ctx context.Context, zone, name, kind string) ([]hetznerValue, error) {
	var out struct {
		Set struct{ Records []hetznerValue } `json:"rrset"`
	}
	_, err := found(p.call(ctx, http.MethodGet, []string{"zones", zone, "rrsets", name, kind}, nil, nil, &out))
	return out.Set.Records, err
}

func (p hetzner) Values(ctx context.Context, zone, name, kind string) (values []string, err error) {
	list, err := p.records(ctx, zone, name, kind)
	for _, r := range list {
		values = append(values, r.Value)
	}
	return values, err
}

func (p hetzner) Create(ctx context.Context, zone, name, kind, value string) error {
	return p.call(ctx, http.MethodPost, []string{"zones", zone, "rrsets"}, nil, map[string]any{"name": name, "type": kind, "ttl": ttl, "records": []hetznerValue{{Value: value}}}, nil)
}

func (p hetzner) Replace(ctx context.Context, zone, name, kind, old, value string) error {
	list, err := p.records(ctx, zone, name, kind)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(list, func(r hetznerValue) bool { return r.Value == old })
	if i < 0 { // changed since the panel looked
		return errMissing
	}
	list[i].Value = value
	return p.call(ctx, http.MethodPost, []string{"zones", zone, "rrsets", name, kind, "actions", "set_records"}, nil, map[string]any{"records": list}, nil)
}

type gandi struct{ rest }

type gandiSet struct {
	Values []string `json:"rrset_values"`
	TTL    int      `json:"rrset_ttl,omitempty"`
}

func (p gandi) Has(ctx context.Context, zone string) (bool, error) {
	return found(p.call(ctx, http.MethodGet, []string{"domains", zone}, nil, nil, nil))
}

func (p gandi) set(ctx context.Context, zone, name, kind string) (out gandiSet, err error) {
	_, err = found(p.call(ctx, http.MethodGet, []string{"domains", zone, "records", name, kind}, nil, nil, &out))
	return out, err
}

func (p gandi) Values(ctx context.Context, zone, name, kind string) ([]string, error) {
	set, err := p.set(ctx, zone, name, kind)
	return set.Values, err
}

func (p gandi) Create(ctx context.Context, zone, name, kind, value string) error {
	return p.call(ctx, http.MethodPost, []string{"domains", zone, "records", name, kind}, nil, gandiSet{Values: []string{value}, TTL: ttl}, nil)
}

func (p gandi) Replace(ctx context.Context, zone, name, kind, old, value string) error {
	set, err := p.set(ctx, zone, name, kind)
	if err != nil {
		return err
	}
	i := slices.Index(set.Values, old)
	if i < 0 {
		return errMissing
	}
	set.Values[i] = value
	return p.call(ctx, http.MethodPut, []string{"domains", zone, "records", name, kind}, nil, set, nil)
}

func trimDot(s string) string { return strings.TrimSuffix(s, ".") }
