package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/route53"
	"github.com/aws/aws-sdk-go-v2/service/route53/types"
	"github.com/ovh/go-ovh/ovh"

	"bulwarkcp/internal/dnszone"
)

// The keys of these two sign each request, so their own libraries do it. They are in the worker anyway, for certificates.

type amazon struct{ client *route53.Client }

func newRoute53(c map[string]string) amazon {
	return amazon{route53.New(route53.Options{
		Region: "us-east-1", HTTPClient: newClient(), Credentials: credentials.NewStaticCredentialsProvider(c["access_key_id"], c["secret_access_key"], ""),
	})}
}

func (p amazon) zone(ctx context.Context, zone string) (*string, error) {
	out, err := p.client.ListHostedZonesByName(ctx, &route53.ListHostedZonesByNameInput{DNSName: aws.String(zone + ".")})
	if err != nil {
		return nil, amazonError(err)
	}
	for _, z := range out.HostedZones {
		if trimDot(aws.ToString(z.Name)) == zone && (z.Config == nil || !z.Config.PrivateZone) {
			return z.Id, nil
		}
	}
	return nil, errMissing
}

func amazonError(err error) error {
	var status interface{ HTTPStatusCode() int }
	if errors.As(err, &status) && (status.HTTPStatusCode() == http.StatusForbidden || status.HTTPStatusCode() == http.StatusUnauthorized) {
		return dnszone.ErrRefused
	}
	return fmt.Errorf("the DNS provider answers: %w", err)
}

func (p amazon) Has(ctx context.Context, zone string) (bool, error) {
	_, err := p.zone(ctx, zone)
	return found(err)
}

func (p amazon) set(ctx context.Context, zone, name, kind string) (id *string, set *types.ResourceRecordSet, err error) {
	if id, err = p.zone(ctx, zone); err != nil {
		return nil, nil, err
	}
	out, err := p.client.ListResourceRecordSets(ctx, &route53.ListResourceRecordSetsInput{
		HostedZoneId: id, StartRecordName: aws.String(fullName(zone, name) + "."), StartRecordType: types.RRType(kind), MaxItems: aws.Int32(1),
	})
	if err != nil {
		return nil, nil, amazonError(err)
	}
	for _, s := range out.ResourceRecordSets { // the list starts there, but goes on with others
		if trimDot(aws.ToString(s.Name)) == fullName(zone, name) && string(s.Type) == kind {
			return id, &s, nil
		}
	}
	return id, nil, nil
}

func (p amazon) Values(ctx context.Context, zone, name, kind string) (values []string, err error) {
	_, set, err := p.set(ctx, zone, name, kind)
	if err != nil || set == nil {
		return nil, err
	}
	if set.AliasTarget != nil {
		return []string{trimDot(aws.ToString(set.AliasTarget.DNSName))}, nil
	}
	if set.SetIdentifier != nil { // one of several answers by weight, region or health
		return []string{"a routing policy"}, nil
	}
	for _, r := range set.ResourceRecords {
		values = append(values, aws.ToString(r.Value))
	}
	return values, nil
}

func (p amazon) change(ctx context.Context, id *string, action types.ChangeAction, set types.ResourceRecordSet) error {
	_, err := p.client.ChangeResourceRecordSets(ctx, &route53.ChangeResourceRecordSetsInput{
		HostedZoneId: id, ChangeBatch: &types.ChangeBatch{Changes: []types.Change{{Action: action, ResourceRecordSet: &set}}},
	})
	if err != nil {
		return amazonError(err)
	}
	return nil
}

func (p amazon) Create(ctx context.Context, zone, name, kind, value string) error {
	id, err := p.zone(ctx, zone)
	if err != nil {
		return err
	}
	return p.change(ctx, id, types.ChangeActionCreate, types.ResourceRecordSet{
		Name: aws.String(fullName(zone, name) + "."), Type: types.RRType(kind), TTL: aws.Int64(ttl), ResourceRecords: []types.ResourceRecord{{Value: aws.String(value)}},
	})
}

func (p amazon) Replace(ctx context.Context, zone, name, kind, old, value string) error {
	id, set, err := p.set(ctx, zone, name, kind)
	if err != nil {
		return err
	}
	if set == nil {
		return errMissing
	}
	i := slices.IndexFunc(set.ResourceRecords, func(r types.ResourceRecord) bool { return aws.ToString(r.Value) == old })
	if i < 0 {
		return errMissing
	}
	set.ResourceRecords[i].Value = aws.String(value)
	return p.change(ctx, id, types.ChangeActionUpsert, *set)
}

type ovhCloud struct{ client *ovh.Client }

type ovhRecord struct {
	FieldType string `json:"fieldType,omitempty"`
	SubDomain string `json:"subDomain"`
	Target    string `json:"target"`
	TTL       int    `json:"ttl,omitempty"`
}

func newOVH(c map[string]string) (dnszone.Provider, error) {
	client, err := ovh.NewClient(c["endpoint"], c["application_key"], c["application_secret"], c["consumer_key"])
	if err != nil {
		return nil, err
	}
	client.Client = newClient()
	return ovhCloud{client}, nil
}

func ovhError(err error) error {
	var failed *ovh.APIError
	if errors.As(err, &failed) {
		switch failed.Code {
		case http.StatusNotFound:
			return errMissing
		case http.StatusForbidden, http.StatusUnauthorized:
			return dnszone.ErrRefused
		}
	}
	if err != nil {
		return fmt.Errorf("the DNS provider answers: %w", err)
	}
	return nil
}

func ovhName(name string) string {
	if name == "@" {
		return ""
	}
	return name
}

func ovhPath(zone, rest string) string { return "/domain/zone/" + url.PathEscape(zone) + rest }

func (p ovhCloud) Has(ctx context.Context, zone string) (bool, error) {
	var out struct{ Name string }
	return found(ovhError(p.client.GetWithContext(ctx, ovhPath(zone, ""), &out)))
}

func (p ovhCloud) records(ctx context.Context, zone, name, kind string) (map[int64]ovhRecord, error) {
	var ids []int64
	query := url.Values{"fieldType": {kind}, "subDomain": {ovhName(name)}}
	if err := ovhError(p.client.GetWithContext(ctx, ovhPath(zone, "/record?"+query.Encode()), &ids)); err != nil {
		return nil, err
	}
	out := map[int64]ovhRecord{}
	for _, id := range ids {
		var r ovhRecord
		if err := ovhError(p.client.GetWithContext(ctx, ovhPath(zone, fmt.Sprintf("/record/%d", id)), &r)); err != nil {
			return nil, err
		}
		if r.SubDomain == ovhName(name) { // an empty filter may mean none
			out[id] = r
		}
	}
	return out, nil
}

func (p ovhCloud) Values(ctx context.Context, zone, name, kind string) (values []string, err error) {
	list, err := p.records(ctx, zone, name, kind)
	for _, r := range list {
		values = append(values, r.Target)
	}
	return values, err
}

// Publish makes the name servers of OVH serve what was changed.
func (p ovhCloud) Publish(ctx context.Context, zone string) error {
	return ovhError(p.client.PostWithContext(ctx, ovhPath(zone, "/refresh"), nil, nil))
}

func (p ovhCloud) Create(ctx context.Context, zone, name, kind, value string) error {
	return ovhError(p.client.PostWithContext(ctx, ovhPath(zone, "/record"), ovhRecord{kind, ovhName(name), value, ttl}, nil))
}

func (p ovhCloud) Replace(ctx context.Context, zone, name, kind, old, value string) error {
	list, err := p.records(ctx, zone, name, kind)
	if err != nil {
		return err
	}
	for id, r := range list {
		if r.Target == old {
			return ovhError(p.client.PutWithContext(ctx, ovhPath(zone, fmt.Sprintf("/record/%d", id)), ovhRecord{SubDomain: r.SubDomain, Target: value, TTL: r.TTL}, nil))
		}
	}
	return errMissing
}
