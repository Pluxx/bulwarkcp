package issuer

import (
	"errors"
	"fmt"
	"slices"

	"github.com/go-acme/lego/v4/challenge"
	"github.com/go-acme/lego/v4/providers/dns/cloudflare"
	"github.com/go-acme/lego/v4/providers/dns/digitalocean"
	"github.com/go-acme/lego/v4/providers/dns/gandiv5"
	"github.com/go-acme/lego/v4/providers/dns/hetzner"
	"github.com/go-acme/lego/v4/providers/dns/ovh"
	"github.com/go-acme/lego/v4/providers/dns/route53"

	"bulwarkcp/internal/acme"
)

// dnsProvider imports only what the panel offers; lego's own list would add dozens of megabytes.
func dnsProvider(name string, c map[string]string) (challenge.Provider, error) {
	for _, field := range acme.ProviderFields[name] {
		if c[field] == "" {
			return nil, fmt.Errorf("the DNS account misses %s", field)
		}
	}
	switch name {
	case "cloudflare":
		conf := cloudflare.NewDefaultConfig()
		conf.AuthToken = c["token"]
		return cloudflare.NewDNSProviderConfig(conf)
	case "hetzner":
		conf := hetzner.NewDefaultConfig()
		conf.APIToken = c["token"]
		return hetzner.NewDNSProviderConfig(conf)
	case "digitalocean":
		conf := digitalocean.NewDefaultConfig()
		conf.AuthToken = c["token"]
		return digitalocean.NewDNSProviderConfig(conf)
	case "gandi":
		conf := gandiv5.NewDefaultConfig()
		conf.PersonalAccessToken = c["token"]
		return gandiv5.NewDNSProviderConfig(conf)
	case "route53":
		conf := route53.NewDefaultConfig()
		conf.AccessKeyID, conf.SecretAccessKey, conf.Region = c["access_key_id"], c["secret_access_key"], "us-east-1"
		return route53.NewDNSProviderConfig(conf)
	case "ovh":
		if !slices.Contains(acme.OVHEndpoints, c["endpoint"]) {
			return nil, errors.New("unknown OVH endpoint")
		}
		conf := ovh.NewDefaultConfig()
		conf.APIEndpoint, conf.ApplicationKey, conf.ApplicationSecret, conf.ConsumerKey = c["endpoint"], c["application_key"], c["application_secret"], c["consumer_key"]
		return ovh.NewDNSProviderConfig(conf)
	}
	return nil, fmt.Errorf("unknown DNS provider %q", name)
}
