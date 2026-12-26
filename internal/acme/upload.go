package acme

import (
	"bytes"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"bulwarkcp/internal/agent/validate"
)

// InputError tells which field of an upload is wrong.
type InputError struct{ Field, Message string }

func (e *InputError) Error() string { return e.Message }

func badCertificate(format string, args ...any) error {
	return &InputError{"certificate_pem", fmt.Sprintf(format, args...)}
}

func badKey(message string) error { return &InputError{"key_pem", message} }

// KeyPair is a checked certificate with its chain in the right order.
type KeyPair struct {
	ChainPEM, KeyPEM string
	Leaf             *x509.Certificate
	Domains          []string
	// Warning is set when browsers won't trust the certificate by themselves.
	Warning string
}

// ParseUpload accepts what people paste: extra text, a wrong order and a root certificate are fine.
func ParseUpload(certificates, key string, now time.Time) (KeyPair, error) {
	certs, err := parseCertificates([]byte(certificates))
	if err != nil {
		return KeyPair{}, err
	}
	keyPEM, err := cleanKey([]byte(key))
	if err != nil {
		return KeyPair{}, err
	}
	at := slices.IndexFunc(certs, func(c *x509.Certificate) bool {
		_, err := tls.X509KeyPair(encode(c), keyPEM)
		return err == nil
	})
	if at < 0 {
		return KeyPair{}, badKey("The private key doesn't belong to this certificate.")
	}
	leaf := certs[at]
	chain := orderChain(leaf, certs)
	switch {
	case now.After(leaf.NotAfter):
		return KeyPair{}, badCertificate("This certificate expired on %s.", leaf.NotAfter.Format(time.DateOnly))
	case now.Before(leaf.NotBefore):
		return KeyPair{}, badCertificate("This certificate is valid only from %s on.", leaf.NotBefore.Format(time.DateOnly))
	case len(leaf.ExtKeyUsage) > 0 && !slices.Contains(leaf.ExtKeyUsage, x509.ExtKeyUsageServerAuth) && !slices.Contains(leaf.ExtKeyUsage, x509.ExtKeyUsageAny):
		return KeyPair{}, badCertificate("This certificate isn't made for web servers.")
	case len(chain) == 1 && len(leaf.IssuingCertificateURL) > 0:
		return KeyPair{}, badCertificate("The intermediate certificate of %q is missing. Paste the full chain.", IssuerName(leaf))
	}
	if k, ok := leaf.PublicKey.(*rsa.PublicKey); ok && k.N.BitLen() < 2048 {
		return KeyPair{}, badCertificate("The RSA key has only %d bits; nginx needs at least 2048.", k.N.BitLen())
	}
	pair := KeyPair{ChainPEM: string(encode(chain...)), KeyPEM: string(keyPEM), Leaf: leaf, Domains: Domains(leaf)}
	if len(pair.Domains) == 0 {
		return KeyPair{}, badCertificate("This certificate names no domain.")
	}
	pool := x509.NewCertPool()
	for _, c := range chain[1:] {
		pool.AddCert(c)
	}
	if _, err := leaf.Verify(x509.VerifyOptions{Intermediates: pool, CurrentTime: now}); err != nil {
		pair.Warning = fmt.Sprintf("Browsers don't trust the issuer %q by themselves and will show a warning, unless a proxy in front accepts it.", IssuerName(leaf))
	}
	return pair, nil
}

// Trusted reports whether browsers accept a stored chain for this name. The certificates of this system stand for those of browsers.
func Trusted(chainPEM, name string, now time.Time) bool {
	certs, err := parseCertificates([]byte(chainPEM))
	if err != nil || len(certs) == 0 {
		return false
	}
	pool := x509.NewCertPool()
	for _, c := range certs[1:] {
		pool.AddCert(c)
	}
	_, err = certs[0].Verify(x509.VerifyOptions{DNSName: name, Intermediates: pool, CurrentTime: now})
	return err == nil
}

// ParseChain returns the first certificate of a stored chain.
func ParseChain(chainPEM string) (*x509.Certificate, error) {
	block, _ := pem.Decode([]byte(chainPEM))
	if block == nil {
		return nil, errors.New("no certificate")
	}
	return x509.ParseCertificate(block.Bytes)
}

// Domains lists the names of a certificate that a site can use.
func Domains(leaf *x509.Certificate) []string {
	out := []string{}
	for _, name := range leaf.DNSNames {
		name = strings.ToLower(name)
		if validate.Domain(name) == nil && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}

func IssuerName(leaf *x509.Certificate) string {
	name := strings.TrimSpace(strings.Join(leaf.Issuer.Organization, ", ") + " " + leaf.Issuer.CommonName)
	if name == "" {
		return "unknown"
	}
	return name
}

func parseCertificates(text []byte) ([]*x509.Certificate, error) {
	var certs []*x509.Certificate
	for {
		var block *pem.Block
		block, text = pem.Decode(text)
		switch {
		case block == nil && len(certs) == 0:
			return nil, badCertificate("This isn't a certificate in PEM format. It starts with -----BEGIN CERTIFICATE-----.")
		case block == nil:
			return certs, nil
		case strings.HasSuffix(block.Type, "PRIVATE KEY"):
			return nil, badCertificate("There is a private key among the certificates. It belongs in its own field.")
		case block.Type != "CERTIFICATE":
			return nil, badCertificate("There is something else than certificates in here: %s.", block.Type)
		}
		c, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, badCertificate("One of the certificates is damaged.")
		}
		if certs = append(certs, c); len(certs) > 10 {
			return nil, badCertificate("These are too many certificates. Paste only the one of your domain and its chain.")
		}
	}
}

func cleanKey(text []byte) ([]byte, error) {
	for {
		var block *pem.Block
		block, text = pem.Decode(text)
		switch {
		case block == nil:
			return nil, badKey("This isn't a private key in PEM format. It starts with -----BEGIN PRIVATE KEY-----.")
		case block.Type == "ENCRYPTED PRIVATE KEY" || block.Headers["DEK-Info"] != "":
			return nil, badKey("The private key is protected by a passphrase. Remove it first: openssl pkey -in key.pem -out plain.pem")
		case strings.HasSuffix(block.Type, "PRIVATE KEY"):
			return pem.EncodeToMemory(&pem.Block{Type: block.Type, Bytes: block.Bytes}), nil
		}
	}
}

// orderChain puts each issuer after what it signed and leaves out certificates that don't belong.
func orderChain(leaf *x509.Certificate, certs []*x509.Certificate) []*x509.Certificate {
	chain := []*x509.Certificate{leaf}
	for len(chain) <= len(certs) {
		last := chain[len(chain)-1]
		next := slices.IndexFunc(certs, func(c *x509.Certificate) bool {
			return !slices.ContainsFunc(chain, c.Equal) && last.CheckSignatureFrom(c) == nil
		})
		if next < 0 {
			break
		}
		chain = append(chain, certs[next])
	}
	return chain
}

func encode(certs ...*x509.Certificate) []byte {
	var out bytes.Buffer
	for _, c := range certs {
		_ = pem.Encode(&out, &pem.Block{Type: "CERTIFICATE", Bytes: c.Raw})
	}
	return out.Bytes()
}
