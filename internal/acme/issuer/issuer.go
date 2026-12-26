// Package issuer talks to the certificate authority. Only the worker imports it, because the ACME client is large.
package issuer

import (
	"context"
	"crypto"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	lego "github.com/go-acme/lego/v4/acme"
	"github.com/go-acme/lego/v4/acme/api"
	"github.com/go-acme/lego/v4/certcrypto"
	"github.com/go-acme/lego/v4/certificate"
	"github.com/go-acme/lego/v4/challenge"
	client "github.com/go-acme/lego/v4/lego"
	"github.com/go-acme/lego/v4/registration"

	"bulwarkcp/internal/acme"
)

type Issuer struct {
	ChallengeDir string
}

var _ acme.Issuer = Issuer{}

type user struct {
	email string
	key   crypto.PrivateKey
	uri   string
}

func (u user) GetEmail() string                 { return u.email }
func (u user) GetPrivateKey() crypto.PrivateKey { return u.key }
func (u user) GetRegistration() *registration.Resource {
	if u.uri == "" {
		return nil
	}
	return &registration.Resource{URI: u.uri}
}

// stoppable ends the work at the next request, because lego takes no context.
type stoppable struct {
	ctx  context.Context
	next http.RoundTripper
}

func (s stoppable) RoundTrip(r *http.Request) (*http.Response, error) {
	if err := s.ctx.Err(); err != nil {
		return nil, err
	}
	return s.next.RoundTrip(r)
}

func connect(ctx context.Context, directory string, u user) (*client.Client, error) {
	c := client.NewConfig(u)
	c.CADirURL, c.UserAgent = directory, "bulwarkcp"
	c.HTTPClient.Timeout = 30 * time.Second
	c.HTTPClient.Transport = stoppable{ctx, c.HTTPClient.Transport}
	c.Certificate.KeyType = certcrypto.EC256
	c.Certificate.Timeout = 90 * time.Second
	c.Certificate.DisableCommonName = true // it holds 64 characters at most
	cl, err := client.NewClient(c)
	if err != nil {
		return nil, fmt.Errorf("the certificate authority can't be reached: %w", explain(err))
	}
	return cl, nil
}

func (Issuer) Register(ctx context.Context, directory, email string) (acme.Account, error) {
	key, err := certcrypto.GeneratePrivateKey(certcrypto.EC256)
	if err != nil {
		return acme.Account{}, err
	}
	c, err := connect(ctx, directory, user{email: email, key: key})
	if err != nil {
		return acme.Account{}, err
	}
	res, err := c.Registration.Register(registration.RegisterOptions{TermsOfServiceAgreed: true})
	if err != nil {
		return acme.Account{}, explain(err)
	}
	return acme.Account{Directory: directory, Email: email, Key: string(certcrypto.PEMEncode(key)), URI: res.URI}, nil
}

func (i Issuer) Obtain(ctx context.Context, account acme.Account, order acme.Order) (chainPEM, keyPEM string, err error) {
	key, err := certcrypto.ParsePEMPrivateKey([]byte(account.Key))
	if err != nil {
		return "", "", err
	}
	c, err := connect(ctx, account.Directory, user{email: account.Email, key: key, uri: account.URI})
	if err != nil {
		return "", "", err
	}
	if order.Challenge == acme.DNS01 {
		provider, err := dnsProvider(order.Provider, order.Credentials)
		if err != nil {
			return "", "", err
		}
		err = c.Challenge.SetDNS01Provider(provider)
		if err != nil {
			return "", "", err
		}
	} else if err := c.Challenge.SetHTTP01Provider(webroot(i.ChallengeDir)); err != nil {
		return "", "", err
	}
	request := certificate.ObtainRequest{Domains: order.Domains, Bundle: true, Profile: order.Profile}
	if order.Replaces != "" {
		if leaf, err := acme.ParseChain(order.Replaces); err == nil {
			request.ReplacesCertID, _ = certificate.MakeARICertID(leaf)
		}
	}
	res, err := c.Certificate.Obtain(request)
	if replaced := new(lego.AlreadyReplacedError); errors.As(err, &replaced) {
		request.ReplacesCertID = ""
		res, err = c.Certificate.Obtain(request)
	}
	if err != nil {
		return "", "", explain(err)
	}
	return string(res.Certificate), string(res.PrivateKey), nil
}

func (Issuer) RenewalWindow(ctx context.Context, directory, chainPEM string) (start, end time.Time, err error) {
	leaf, err := acme.ParseChain(chainPEM)
	if err != nil {
		return start, end, err
	}
	key, err := certcrypto.GeneratePrivateKey(certcrypto.EC256) // the client wants one; this request isn't signed
	if err != nil {
		return start, end, err
	}
	c, err := connect(ctx, directory, user{key: key})
	if err != nil {
		return start, end, err
	}
	info, err := c.Certificate.GetRenewalInfo(certificate.RenewalInfoRequest{Cert: leaf})
	if err != nil {
		return start, end, explain(err)
	}
	return info.SuggestedWindow.Start, info.SuggestedWindow.End, nil
}

type webroot string

var _ challenge.Provider = webroot("")

func (w webroot) Present(_, token, answer string) error {
	return acme.WriteChallenge(string(w), token, answer)
}

func (w webroot) CleanUp(_, token, _ string) error { return acme.RemoveChallenge(string(w), token) }

const problemPrefix = "urn:ietf:params:acme:error:"

// explain keeps what the CA says and drops addresses and codes around it.
func explain(err error) error {
	if limited := new(lego.RateLimitedError); errors.As(err, &limited) {
		wait, parseErr := api.ParseRetryAfter(limited.RetryAfter)
		if parseErr != nil || wait <= 0 {
			wait = time.Hour
		}
		return &acme.RateLimited{Until: time.Now().Add(wait), Detail: limited.Detail}
	}
	details := problems(err)
	if len(details) == 0 {
		return err
	}
	if details[0].Type == problemPrefix+"accountDoesNotExist" {
		return acme.ErrNoAccount
	}
	var texts []string
	for _, p := range details {
		text := p.Detail
		for _, sub := range p.SubProblems {
			text += " " + sub.Identifier.Value + ": " + sub.Detail
		}
		if !slices.Contains(texts, text) {
			texts = append(texts, text)
		}
	}
	slices.Sort(texts)
	return fmt.Errorf("the certificate authority refused: %s", strings.Join(texts, "; "))
}

// problems collects the CA's answers from an error tree with one branch per domain.
func problems(err error) []*lego.ProblemDetails {
	if p, ok := err.(*lego.ProblemDetails); ok { //nolint:errorlint // this walks the tree itself
		return []*lego.ProblemDetails{p}
	}
	switch e := err.(type) { //nolint:errorlint // see above
	case interface{ Unwrap() []error }:
		var out []*lego.ProblemDetails
		for _, inner := range e.Unwrap() {
			out = append(out, problems(inner)...)
		}
		return out
	case interface{ Unwrap() error }:
		return problems(e.Unwrap())
	}
	return nil
}
