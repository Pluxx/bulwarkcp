package jobs

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/netip"
	"slices"
	"strings"
	"time"

	"bulwarkcp/internal/acme"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/events"
	"bulwarkcp/internal/siteconf"
	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
)

type CertificateArgs struct {
	ID int64 `json:"id"`
	// SiteID uses the certificate once it is installed.
	SiteID int64 `json:"site_id,omitempty"`
	// PurgedSite is being deleted and doesn't count as a user of the certificate.
	PurgedSite int64 `json:"purged_site,omitempty"`
	// Note is shown in the job's log.
	Note string `json:"note,omitempty"`
}

const (
	// CertificateLock runs all certificate work in order: it shares one account and the CA's rate limits.
	CertificateLock = "certificates"
	// claim is how long a pending certificate waits for its job before another one may take over.
	claim = 30 * time.Minute
	// recheck is the pause when the DNS wasn't ready; no CA was asked.
	recheck = 24 * time.Hour
	// recheckAddress is for the certificate of an IP address, which ends within days.
	recheckAddress = 12 * time.Hour
	// firstPatience is how long a new site may wait for its certificate before people hear of it.
	firstPatience = 24 * time.Hour
	giveUp        = 30 * 24 * time.Hour
	// manualRetries may follow each other at once, below the five failures an hour the CA accepts.
	manualRetries = 4
)

// ACME is set by the worker only, so that the API and the command line don't carry the client. Tests replace all three.
var (
	ACME         acme.Issuer
	DNS          = acme.NewChecker()
	challengeDir = acme.ChallengeDir
)

// ServerDNS is DNS with the addresses that an owner entered for this server, if any.
func ServerDNS(ctx context.Context, s *store.Store) (acme.Checker, error) {
	checker := DNS
	entered, err := s.Setting(ctx, SettingServerIPs)
	if err != nil {
		return checker, err
	}
	if entered != "" {
		if err := json.Unmarshal([]byte(entered), &checker.Configured); err != nil {
			return checker, fmt.Errorf("stored addresses of this server: %w", err)
		}
	}
	if len(checker.Configured) == 0 {
		checker.LookedUp, err = lookedUpAddress(ctx, s)
	}
	return checker, err
}

func CertificateKeyLabel(name string) string { return "certificates:" + name + ":key" }
func DNSAccountLabel(name string) string     { return "dns_accounts:" + name + ":credentials" }

func certificateDomains(c db.Certificate) []string {
	var domains []string
	_ = json.Unmarshal([]byte(c.Domains), &domains)
	return domains
}

// CertificateName derives a unique name that is also a folder on the server.
func CertificateName(ctx context.Context, q *db.Queries, domain string) (string, error) {
	base := strings.ReplaceAll(strings.Replace(domain, "*", "wildcard", 1), ":", "-")
	base = strings.TrimRight(base[:min(len(base), 90)], ".-")
	for n := 1; ; n++ {
		name := base
		if n > 1 {
			name = fmt.Sprintf("%s-%d", base, n)
		}
		if _, err := q.GetCertificateByName(ctx, name); errors.Is(err, sql.ErrNoRows) {
			return name, nil
		} else if err != nil {
			return "", err
		}
	}
}

// NewACMECertificate stores a request; enqueue IssueSpec for it.
func NewACMECertificate(ctx context.Context, q *db.Queries, domains []string, challenge string, account *int64) (db.Certificate, error) {
	name, err := CertificateName(ctx, q, domains[0])
	if err != nil {
		return db.Certificate{}, err
	}
	list, err := json.Marshal(domains)
	if err != nil {
		return db.Certificate{}, err
	}
	now := time.Now()
	return q.CreateCertificate(ctx, db.CreateCertificateParams{
		Name: name, Domains: string(list), Kind: "acme", Challenge: challenge, DnsAccountID: account, RenewAt: now.Add(claim).Unix(), CreatedAt: now.Unix(),
	})
}

// ClaimCertificate marks a certificate as in progress. It is false when a job is at it already.
func ClaimCertificate(ctx context.Context, q *db.Queries, id int64) (bool, error) {
	now := time.Now()
	n, err := q.ClaimCertificate(ctx, db.ClaimCertificateParams{ID: id, Now: now.Unix(), Until: now.Add(claim).Unix()})
	return n > 0, err
}

// MayRetry protects the CA's limits from an impatient button. The time says when the next attempt is fine.
func MayRetry(c db.Certificate) (time.Time, bool) {
	next := time.Unix(c.RenewAt, 0)
	return next, c.State != "failed" || c.Failures < manualRetries || !next.After(time.Now())
}

func IssueSpec(c db.Certificate, siteID *int64) Spec {
	args := CertificateArgs{ID: c.ID}
	if siteID != nil {
		args.SiteID = *siteID
	}
	return Spec{Kind: "certificate.issue", Title: "Certificate for " + certificateTitle(c), Lock: CertificateLock, SiteID: siteID, Args: args}
}

func certificateTitle(c db.Certificate) string {
	domains := certificateDomains(c)
	switch len(domains) {
	case 0:
		return c.Name
	case 1:
		return domains[0]
	}
	return fmt.Sprintf("%s and %d more", domains[0], len(domains)-1)
}

func publishCertificate(ctx context.Context, d *Deps, id int64, state string) {
	// Only the fact travels: who may see the certificate is decided when the page loads it.
	_ = events.Publish(ctx, d.Store, events.Event{Type: "certificate", Data: map[string]any{"id": id, "state": state}})
}

func issueCertificate(ctx context.Context, r *Run, a CertificateArgs) error {
	cert, err := r.Store.GetCertificate(ctx, a.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return errors.New("the certificate was deleted meanwhile")
	}
	if err != nil {
		return err
	}
	if cert.State != "pending" {
		r.Result = "Another job took care of it."
		return nil
	}
	if a.Note != "" {
		r.Printf("%s", a.Note)
	}
	return issueAndUse(ctx, r, cert, a.SiteID)
}

// issueAndUse does the work of a pending certificate and leaves it valid or failed.
func issueAndUse(ctx context.Context, r *Run, cert db.Certificate, siteID int64) error {
	err := obtain(ctx, r, &cert)
	if err == nil {
		err = install(ctx, r, &cert)
	}
	if err != nil {
		return certificateFailed(context.WithoutCancel(ctx), r, cert, err)
	}
	return useCertificate(ctx, r, cert, siteID)
}

// notReady is a failure before the CA was asked, so it doesn't count towards its limits.
type notReady struct{ message string }

func (e notReady) Error() string { return e.message }

func certificateFailed(ctx context.Context, r *Run, cert db.Certificate, failure error) error {
	failures, wait := cert.Failures, recheck
	if forAddress(cert) {
		wait = recheckAddress
	}
	if early := (notReady{}); !errors.As(failure, &early) && !errors.Is(failure, context.Canceled) {
		failures++
	}
	next := time.Now().Add(wait)
	if limited := new(acme.RateLimited); errors.As(failure, &limited) && limited.Until.After(next) {
		next = limited.Until
	}
	sites, err := r.Store.SitesOfCertificate(ctx, &cert.ID)
	if err != nil {
		return errors.Join(failure, err)
	}
	off, err := r.Store.Setting(ctx, SettingCertificatesOff)
	if err != nil {
		return errors.Join(failure, err)
	}
	if len(sites) > 0 && (cert.NotAfter > 0 || off != "1") && next.Before(time.Unix(cert.CreatedAt, 0).Add(giveUp)) {
		r.Result = "The panel tries it again by itself, after " + next.Format("2006-01-02 15:04") + "."
	}
	err = r.Store.SetCertificateFailed(ctx, db.SetCertificateFailedParams{LastError: failure.Error(), Failures: failures, RenewAt: next.Unix(), ID: cert.ID})
	publishCertificate(ctx, r.Deps, cert.ID, "failed")
	if !errors.Is(failure, context.Canceled) {
		err = errors.Join(err, alertRenewal(ctx, r.Deps, cert, failures))
	}
	return errors.Join(failure, err)
}

const (
	renewalAlertBefore   = 21 * 24 * time.Hour
	renewalAlertFailures = 3
	renewalCritical      = 7 * 24 * time.Hour
)

// addressPatience is for certificates of about 6 days, which are renewed when 3 are left. The first failure is no news yet.
const (
	addressAlertBefore   = 60 * time.Hour
	addressAlertFailures = 2
	addressCritical      = 36 * time.Hour
)

// forAddress reports whether a certificate is for an IP address, so that it lasts only days.
func forAddress(cert db.Certificate) bool {
	domains := certificateDomains(cert)
	return len(domains) > 0 && acme.IsAddress(domains[0])
}

// RunsOutSoon reports whether a certificate ends within a time. One for an address always does, so it counts only when its renewal is late.
func RunsOutSoon(cert db.Certificate, now time.Time, within time.Duration) bool {
	if forAddress(cert) {
		within = addressAlertBefore
	}
	return cert.NotAfter > 0 && time.Unix(cert.NotAfter, 0).Sub(now) < within
}

func certificateAlertKey(id int64) string { return fmt.Sprintf("certificate:%d", id) }

// alertFirst tells people about a site that is still without HTTPS after a day. A certificate that no site uses isn't tried again.
func alertFirst(ctx context.Context, d *Deps, cert db.Certificate) error {
	created := time.Unix(cert.CreatedAt, 0)
	sites, err := d.Store.SitesOfCertificate(ctx, &cert.ID)
	if err != nil || len(sites) == 0 || time.Since(created) < firstPatience {
		return err
	}
	return raiseCertificateAlert(ctx, d, cert, Alert{
		Key: certificateAlertKey(cert.ID), Severity: "warning", Title: "There is no certificate for " + certificateTitle(cert) + " yet",
		Detail: "The panel tries again by itself until " + created.Add(giveUp).Format(time.DateOnly) + ". Open Certificates to see what is missing. Most often the domain doesn't point at this server.",
	})
}

// raiseCertificateAlert shows it to the people of the site that uses the certificate. With several sites, only admins see it.
func raiseCertificateAlert(ctx context.Context, d *Deps, cert db.Certificate, alert Alert) error {
	sites, err := d.Store.SitesOfCertificate(ctx, &cert.ID)
	if err != nil {
		return err
	}
	if len(sites) == 1 {
		alert.SiteID = &sites[0].ID
	}
	return RaiseAlert(ctx, d, alert)
}

// alertRenewal stays quiet while a renewal has plenty of time left to succeed by itself.
func alertRenewal(ctx context.Context, d *Deps, cert db.Certificate, failures int64) error {
	if cert.Kind == "acme" && cert.NotAfter == 0 {
		return alertFirst(ctx, d, cert)
	}
	expires := time.Unix(cert.NotAfter, 0)
	left := time.Until(expires)
	before, critical, enough := renewalAlertBefore, renewalCritical, int64(renewalAlertFailures)
	detail := "It is valid until " + expires.Format(time.DateOnly) + ". Open Certificates to see why, and check that the domain still points at this server."
	if forAddress(cert) {
		before, critical, enough = addressAlertBefore, addressCritical, addressAlertFailures
		detail = "It is valid until " + expires.Format("2006-01-02 15:04") + ". Open Certificates to see why, and check that port 80 of this address is open to everyone. Without the certificate the panel opens only through an SSH tunnel."
	}
	if cert.Kind != "acme" || (left >= before && failures < enough) {
		return nil
	}
	alert := Alert{
		Key: certificateAlertKey(cert.ID), Severity: "warning", Title: "The certificate for " + certificateTitle(cert) + " could not be renewed",
		Detail: detail,
	}
	if left < critical {
		alert.Severity = "critical"
	}
	return raiseCertificateAlert(ctx, d, cert, alert)
}

// alertUploaded warns about uploaded certificates in use: nothing renews them.
func alertUploaded(ctx context.Context, d *Deps) error {
	certs, err := d.Store.ListCertificates(ctx)
	if err != nil {
		return err
	}
	panel, err := AppliedPanel(ctx, d.Store)
	if err != nil {
		return err
	}
	for _, cert := range certs {
		if cert.Kind != "custom" || cert.NotAfter == 0 {
			continue
		}
		sites, err := d.Store.SitesOfCertificate(ctx, &cert.ID)
		if err != nil {
			return err
		}
		sites = slices.DeleteFunc(sites, func(s db.Site) bool { return s.State == "trashed" })
		expires := time.Unix(cert.NotAfter, 0)
		left := time.Until(expires)
		if left >= renewalAlertBefore || (len(sites) == 0 && panel.Certificate != cert.Name) {
			if err := ClearAlert(ctx, d, certificateAlertKey(cert.ID)); err != nil {
				return err
			}
			continue
		}
		alert := Alert{
			Key: certificateAlertKey(cert.ID), Severity: "warning", Title: "The uploaded certificate for " + certificateTitle(cert) + " runs out on " + expires.Format(time.DateOnly),
			Detail: "It is not renewed automatically. Get a new one where you bought it and upload it under the same name under Certificates.",
		}
		if left < renewalCritical {
			alert.Severity = "critical"
		}
		if len(sites) == 1 { // with more, only admins see it
			alert.SiteID = &sites[0].ID
		}
		if err := RaiseAlert(ctx, d, alert); err != nil {
			return err
		}
	}
	return nil
}

// obtain fills chain and key of an ACME certificate. They are stored before anything else can go wrong: each order counts
// towards the CA's limits.
func obtain(ctx context.Context, r *Run, cert *db.Certificate) error {
	if cert.Kind != "acme" {
		return nil
	}
	if waiting(*cert) {
		r.Printf("The certificate was issued before, only the installation is left")
		return nil
	}
	if ACME == nil {
		return errors.New("no ACME client")
	}
	order := acme.Order{Domains: certificateDomains(*cert), Challenge: cert.Challenge}
	if order.Challenge == acme.DNS01 {
		if err := dnsCredentials(ctx, r, *cert, &order); err != nil {
			return err
		}
	} else if forAddress(*cert) {
		order.Profile = acme.ShortLived
		if err := checkAddress(ctx, r, order.Domains[0]); err != nil {
			return err
		}
	} else if err := checkDNS(ctx, r, order.Domains); err != nil {
		return err
	}
	test, err := r.Store.Setting(ctx, SettingACMEStaging)
	if err != nil {
		return err
	}
	directory := acme.Directory(test == "1")
	if cert.ChainPem != "" && directory == certificateDirectory(*cert) {
		order.Replaces = cert.ChainPem
	}
	account, err := acmeAccount(ctx, r, directory, test == "1")
	if err != nil {
		return err
	}
	if test == "1" {
		r.Printf("Using Let's Encrypt's test server: browsers won't trust this certificate")
	}
	r.Printf("Requesting a certificate for %s", strings.Join(order.Domains, ", "))
	chain, key, err := ACME.Obtain(ctx, account, order)
	if errors.Is(err, acme.ErrNoAccount) {
		err = errors.Join(err, r.Store.SetSetting(context.WithoutCancel(ctx), db.SetSettingParams{Key: accountSetting(test == "1")}))
	}
	if err != nil {
		return err
	}
	cert.ChainPem, cert.KeyEnc = chain, r.Box.Seal(CertificateKeyLabel(cert.Name), []byte(key))
	return r.Store.SetCertificateFiles(context.WithoutCancel(ctx), db.SetCertificateFilesParams{ChainPem: cert.ChainPem, KeyEnc: cert.KeyEnc, ID: cert.ID})
}

// waiting reports a stored certificate that is newer than the installed one.
func waiting(cert db.Certificate) bool {
	leaf, err := acme.ParseChain(cert.ChainPem)
	return err == nil && leaf.NotAfter.Unix() > cert.NotAfter && acme.RenewAt(leaf.NotBefore, leaf.NotAfter).After(time.Now())
}

// certificateDirectory tells the CA of a stored certificate by its issuer; Let's Encrypt marks its test certificates.
func certificateDirectory(cert db.Certificate) string {
	return acme.Directory(strings.Contains(cert.Issuer, "STAGING"))
}

func dnsCredentials(ctx context.Context, r *Run, cert db.Certificate, order *acme.Order) error {
	if cert.DnsAccountID == nil {
		return notReady{"The DNS account of this certificate was removed. Request the certificate again with another one."}
	}
	account, err := r.Store.GetDNSAccount(ctx, *cert.DnsAccountID)
	if err != nil {
		return err
	}
	order.Provider = account.Provider
	r.Printf("Proving ownership through DNS at %s; this can take a few minutes", account.Provider)
	return r.Box.OpenJSON(DNSAccountLabel(account.Name), account.CredentialsEnc, &order.Credentials)
}

// checkAddress makes sure that an address still belongs to this server before the CA is asked.
func checkAddress(ctx context.Context, r *Run, address string) error {
	dns, err := ServerDNS(ctx, r.Store)
	if err != nil {
		return err
	}
	mine, err := dns.Addresses()
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(mine, func(a netip.Addr) bool { return a.String() == address }) {
		return notReady{address + " is not a public address of this server. Choose another one under Settings, Access. Behind a router, enter the public address there first."}
	}
	return nil
}

// checkDNS makes sure the CA can reach this server before it is asked.
func checkDNS(ctx context.Context, r *Run, domains []string) error {
	dns, err := ServerDNS(ctx, r.Store)
	if err != nil {
		return err
	}
	var problems []string
	for _, domain := range domains {
		if strings.HasPrefix(domain, "*.") {
			return notReady{"A wildcard such as " + domain + " needs the DNS check."}
		}
		result := dns.Check(ctx, domain)
		if result.Status == acme.DNSElsewhere {
			ok, err := allReachUs(ctx, dns, domain, result.Addresses)
			if err != nil {
				return err
			}
			if ok {
				r.Printf("%s goes through another server, which passes requests on", domain)
				continue
			}
		}
		if result.Status == acme.DNSElsewhere || result.Status == acme.DNSBroken {
			problems = append(problems, result.Message)
		} else {
			r.Printf("%s", result.Message)
		}
	}
	if len(problems) > 0 {
		return notReady{strings.Join(problems, " ")}
	}
	return ctx.Err()
}

// allReachUs asks every address that isn't this server's own: the CA may use any of them.
func allReachUs(ctx context.Context, dns acme.Checker, domain string, addresses []netip.Addr) (bool, error) {
	mine, _ := dns.Addresses() // unknown: all of them are asked
	for _, a := range addresses {
		if slices.Contains(mine, a) {
			continue
		}
		if ok, err := acme.ReachesUs(ctx, challengeDir, domain, a); err != nil || !ok {
			return false, err
		}
	}
	return true, nil
}

func accountSetting(test bool) string {
	if test {
		return "acme_account_staging"
	}
	return "acme_account"
}

func acmeAccount(ctx context.Context, r *Run, directory string, test bool) (account acme.Account, err error) {
	key := accountSetting(test)
	stored, err := r.Store.Setting(ctx, key)
	if err != nil {
		return account, err
	}
	if stored != "" {
		sealed, err := base64.StdEncoding.DecodeString(stored)
		if err != nil {
			return account, err
		}
		if err := r.Box.OpenJSON("settings:"+key, sealed, &account); err != nil || account.Directory == directory {
			return account, err
		}
	}
	email, err := r.Store.Setting(ctx, SettingACMEEmail)
	if err != nil {
		return account, err
	}
	r.Printf("Creating an account at the certificate authority")
	if account, err = ACME.Register(ctx, directory, email); err != nil {
		return account, err
	}
	sealed, err := r.Box.SealJSON("settings:"+key, account)
	if err != nil {
		return account, err
	}
	return account, r.Store.SetSetting(ctx, db.SetSettingParams{Key: key, Value: base64.StdEncoding.EncodeToString(sealed)})
}

// install hands a stored certificate to the agent, which reloads nginx when it is in use.
func install(ctx context.Context, r *Run, cert *db.Certificate) error {
	leaf, err := acme.ParseChain(cert.ChainPem)
	if err != nil {
		return err
	}
	key, err := r.Box.Open(CertificateKeyLabel(cert.Name), cert.KeyEnc)
	if err != nil {
		return err
	}
	r.Printf("Installing the certificate")
	if _, err := r.Agent.CertInstall(ctx, ops.CertInstallIn{Name: cert.Name, CertificatePEM: cert.ChainPem, KeyPEM: string(key)}); err != nil {
		return err
	}
	ctx = context.WithoutCancel(ctx)
	fresh := cert.NotAfter != leaf.NotAfter.Unix()
	cert.Issuer, cert.NotBefore, cert.NotAfter = acme.IssuerName(leaf), leaf.NotBefore.Unix(), leaf.NotAfter.Unix()
	renew := time.Time{}
	if cert.Kind == "acme" {
		renew = acme.RenewAt(leaf.NotBefore, leaf.NotAfter)
		if fresh {
			renew = renewalTime(ctx, r.Deps, *cert, renew)
		}
	} else if domains, err := json.Marshal(acme.Domains(leaf)); err == nil {
		cert.Domains = string(domains)
	}
	cert.RenewAt = max(renew.Unix(), 0)
	r.Result = "Valid until " + leaf.NotAfter.Format(time.DateOnly)
	err = r.Store.SetCertificateInstalled(ctx, db.SetCertificateInstalledParams{
		Domains: cert.Domains, Issuer: cert.Issuer, NotBefore: cert.NotBefore, NotAfter: cert.NotAfter, RenewAt: cert.RenewAt, ID: cert.ID,
	})
	publishCertificate(ctx, r.Deps, cert.ID, "valid")
	return errors.Join(err, ClearAlert(ctx, r.Deps, certificateAlertKey(cert.ID)))
}

// renewalTime asks the CA when to renew and keeps current when it doesn't say.
func renewalTime(ctx context.Context, d *Deps, cert db.Certificate, current time.Time) time.Time {
	if ACME == nil {
		return current
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	start, end, err := ACME.RenewalWindow(ctx, certificateDirectory(cert), cert.ChainPem)
	if err != nil {
		d.Log.Info("no renewal information", "certificate", cert.Name, "error", err)
		return current
	}
	return acme.RenewInWindow(current, start, end, time.Unix(cert.NotBefore, 0), time.Unix(cert.NotAfter, 0), rand.Int64N)
}

// useCertificate switches HTTPS on for siteID and for sites that waited for this certificate. The sites change in jobs of
// their own, under their own lock.
func useCertificate(ctx context.Context, r *Run, cert db.Certificate, siteID int64) error {
	ctx = context.WithoutCancel(ctx)
	if siteID != 0 {
		if err := r.Store.SetSiteCertificate(ctx, db.SetSiteCertificateParams{CertificateID: &cert.ID, ID: siteID}); err != nil {
			return err
		}
	}
	sites, err := r.Store.SitesOfCertificate(ctx, &cert.ID)
	if err != nil {
		return err
	}
	for _, site := range sites {
		if site.State == "trashed" {
			continue
		}
		c, err := siteconf.Parse(site)
		if err != nil {
			return err
		}
		for _, name := range append(c.Domains, c.RedirectDomains...) {
			if !acme.Covers(certificateDomains(cert), name) {
				r.Printf("This certificate doesn't cover %s: visitors of that name will see a warning", name)
			}
		}
		_, err = Enqueue(ctx, r.Store.Queries, r.Box, Spec{
			Kind: "site.apply", Title: "Switch on HTTPS for " + site.Name, Lock: SiteLock(site.ID), Actor: r.Job.Actor, UserID: r.Job.UserID, SiteID: &site.ID, Args: SiteArgs{SiteID: site.ID},
		})
		if err != nil {
			return err
		}
	}
	if len(sites) > 0 {
		Wake()
	}
	return nil
}

func deleteCertificate(ctx context.Context, r *Run, a CertificateArgs) error {
	cert, err := r.Store.GetCertificate(ctx, a.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	sites, err := r.Store.SitesOfCertificate(ctx, &cert.ID)
	if err != nil {
		return err
	}
	if i := slices.IndexFunc(sites, func(s db.Site) bool { return s.ID != a.PurgedSite }); i >= 0 {
		return fmt.Errorf("the site %s uses this certificate", sites[i].Name)
	}
	panel, err := AppliedPanel(ctx, r.Store)
	if err != nil {
		return err
	}
	if panel.Certificate == cert.Name {
		return errors.New("the panel itself uses this certificate")
	}
	if _, err := r.Agent.CertDelete(ctx, ops.CertDeleteIn{Name: cert.Name}); err != nil && ops.ErrorCode(err) != "not_found" {
		return err
	}
	err = r.Store.Tx(ctx, func(q *db.Queries) error {
		return errors.Join(q.DeleteCertificate(ctx, cert.ID), MarkUpload(ctx, q, cert.Name, false))
	})
	if err != nil {
		return err
	}
	publishCertificate(ctx, r.Deps, cert.ID, "deleted")
	return ClearAlert(ctx, r.Deps, certificateAlertKey(cert.ID))
}

// certificateForNewSite never fails the creation of the site: the certificate is a job of its own that can be repeated.
func certificateForNewSite(ctx context.Context, r *Run, site db.Site, a SiteCreateArgs) error {
	if !a.Certificate {
		return nil
	}
	c, err := siteconf.Parse(site)
	if err != nil {
		return err
	}
	if off, err := r.Store.Setting(ctx, SettingCertificatesOff); err != nil {
		return err
	} else if off == "1" {
		r.Printf("No certificate was requested: that is switched off in the settings.")
		return nil
	}
	domains := slices.Compact(slices.Sorted(slices.Values(append(slices.Clone(c.RedirectDomains), c.Domains...))))
	if name := acme.PrivateName(domains); name != "" {
		r.Printf("No certificate was requested: %s only works in private networks, so no public authority can check it.", name)
		return nil
	}
	if i := slices.IndexFunc(domains, func(d string) bool { return strings.HasPrefix(d, "*.") }); i >= 0 {
		r.Printf("No certificate was requested: %s needs the DNS check. Request it under Certificates.", domains[i])
		return nil
	}
	// The first domain of the site names the certificate.
	domains = append([]string{c.Domains[0]}, slices.DeleteFunc(domains, func(d string) bool { return d == c.Domains[0] })...)
	err = r.Store.Tx(ctx, func(q *db.Queries) error {
		if err := RoomForCertificate(ctx, q, r.Job.UserID); err != nil { // several new sites may have waited
			return err
		}
		cert, err := NewACMECertificate(ctx, q, domains, acme.HTTP01, nil)
		if err != nil {
			return err
		}
		if err := q.SetSiteCertificate(ctx, db.SetSiteCertificateParams{CertificateID: &cert.ID, ID: site.ID}); err != nil {
			return err
		}
		spec := IssueSpec(cert, &site.ID)
		spec.Actor, spec.UserID = r.Job.Actor, r.Job.UserID
		_, err = Enqueue(ctx, q, r.Box, spec)
		return err
	})
	if errors.Is(err, ErrCertificateLimit) {
		r.Printf("No certificate was requested: there were many today. Request it tomorrow under Certificates.")
		return nil
	}
	if err != nil {
		r.Log.Error("certificate of a new site", "site", site.Name, "error", err)
		r.Printf("The certificate could not be requested. Request it under Certificates.")
		return nil
	}
	Wake()
	r.Printf("The site is ready. Its certificate follows in a separate job.")
	return nil
}

// dropSiteCertificate removes the ACME certificate that only a deleted site used. Uploaded ones stay.
func dropSiteCertificate(ctx context.Context, r *Run, site db.Site) error {
	if site.CertificateID == nil {
		return nil
	}
	cert, err := r.Store.GetCertificate(ctx, *site.CertificateID)
	if err != nil || cert.Kind != "acme" {
		return err
	}
	if borrowed, err := borrowsWildcard(ctx, r.Store.Queries, site.ID, cert); err != nil || borrowed {
		return err
	}
	sites, err := r.Store.SitesOfCertificate(ctx, &cert.ID)
	if err != nil {
		return err
	}
	panel, err := AppliedPanel(ctx, r.Store)
	if err != nil || len(sites) > 1 || panel.Certificate == cert.Name {
		return err
	}
	return enqueueCertificateDelete(ctx, r, cert, site.ID)
}

// putOff moves a first request that nobody should repeat, because it would fill the list of those that are due.
func putOff(ctx context.Context, d *Deps, cert db.Certificate, private string, now time.Time) error {
	next := db.SetCertificateFailedParams{LastError: cert.LastError, Failures: cert.Failures, RenewAt: now.Add(recheck).Unix(), ID: cert.ID}
	if private != "" {
		next.LastError = private + " only works in private networks, so no public authority can check it. Upload a certificate of your own instead."
		next.RenewAt = now.Add(giveUp).Unix()
	}
	if err := d.Store.SetCertificateFailed(ctx, next); err != nil {
		return err
	}
	return ClearAlert(ctx, d, certificateAlertKey(cert.ID))
}

func renewDue(ctx context.Context, d *Deps) error {
	panel, err := AppliedPanel(ctx, d.Store)
	if err != nil {
		return err
	}
	now := time.Now()
	due, err := d.Store.DueCertificates(ctx, db.DueCertificatesParams{Now: now.Unix(), GiveUp: now.Add(-giveUp).Unix(), Panel: panel.Certificate})
	if err != nil {
		return err
	}
	off, err := d.Store.Setting(ctx, SettingCertificatesOff)
	if err != nil {
		return err
	}
	for _, cert := range due {
		if name := acme.PrivateName(certificateDomains(cert)); cert.NotAfter == 0 && (off == "1" || name != "") {
			if err := putOff(ctx, d, cert, name, now); err != nil {
				return err
			}
			continue
		}
		err := d.Store.Tx(ctx, func(q *db.Queries) error {
			claimed, err := ClaimCertificate(ctx, q, cert.ID)
			if err != nil || !claimed {
				return err
			}
			spec := IssueSpec(cert, nil)
			spec.Actor = "system"
			_, err = Enqueue(ctx, q, d.Box, spec)
			return err
		})
		if err != nil {
			return err
		}
	}
	if len(due) > 0 {
		Wake()
	}
	return nil
}

// refreshRenewalTimes notices when a CA moves its windows, for example before it revokes certificates.
func refreshRenewalTimes(ctx context.Context, d *Deps) error {
	if ACME == nil {
		return nil
	}
	certs, err := d.Store.RenewableCertificates(ctx, time.Now().Unix())
	if err != nil {
		return err
	}
	for _, cert := range certs {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		current := time.Unix(cert.RenewAt, 0)
		if next := renewalTime(ctx, d, cert, current); !next.Equal(current) {
			if err := d.Store.SetCertificateRenewAt(ctx, db.SetCertificateRenewAtParams{RenewAt: next.Unix(), ID: cert.ID}); err != nil {
				return err
			}
		}
	}
	return nil
}

// PanelURL is the address of the panel at a name or an IP address.
func PanelURL(hostname string) string {
	if strings.Contains(hostname, ":") {
		hostname = "[" + hostname + "]"
	}
	return "https://" + hostname
}

// PanelTarget is how the panel is reachable by name or IP address.
type PanelTarget struct {
	Hostname    string   `json:"hostname"`
	Certificate string   `json:"certificate"`
	AllowIPs    []string `json:"allow_ips"`
	// VPN: also for the devices of the VPN, which are never in the list itself.
	VPN bool `json:"vpn,omitempty"`
}

// AppliedPanel is what the agent serves now; WantedPanel is what the settings ask for.
func AppliedPanel(ctx context.Context, s *store.Store) (p PanelTarget, err error) {
	v, err := s.Setting(ctx, "panel_applied")
	if err != nil || v == "" {
		return p, err
	}
	return p, json.Unmarshal([]byte(v), &p)
}

func WantedPanel(ctx context.Context, s *store.Store) (p PanelTarget, err error) {
	if p.Hostname, err = s.GetSetting(ctx, SettingHostnameWanted); errors.Is(err, sql.ErrNoRows) {
		p.Hostname, err = s.Setting(ctx, SettingHostname)
	}
	if err != nil {
		return p, err
	}
	ips, err := s.Setting(ctx, SettingPanelIPs)
	if err != nil || ips == "" {
		return p, err
	}
	return p, json.Unmarshal([]byte(ips), &p.AllowIPs)
}

// Everyone is the list that lets every address open the panel.
func Everyone() []string { return []string{"0.0.0.0/0", "::/0"} }

// ApplyPanelSpec brings the address of the panel in line with the settings.
func ApplyPanelSpec(title string) Spec {
	return Spec{Kind: "panel.apply", Title: title, Lock: CertificateLock, Args: struct{}{}}
}

// EndSetupLimit lets everyone open the sign-in page once the first account protects it, unless somebody has changed the list since.
func EndSetupLimit(ctx context.Context, q *db.Queries) (spec Spec, ended bool, err error) {
	limit, err := q.GetSetting(ctx, SettingSetupIPs)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && limit == "") {
		return spec, false, nil
	}
	if err != nil {
		return spec, false, err
	}
	if err := q.SetSetting(ctx, db.SetSettingParams{Key: SettingSetupIPs, Value: ""}); err != nil {
		return spec, false, err
	}
	now, err := q.GetSetting(ctx, SettingPanelIPs)
	if err != nil || now != limit {
		return spec, false, err
	}
	everyone, err := json.Marshal(Everyone())
	if err != nil {
		return spec, false, err
	}
	return ApplyPanelSpec("Open the sign-in page for every address"), true, q.SetSetting(ctx, db.SetSettingParams{Key: SettingPanelIPs, Value: string(everyone)})
}

// applyPanel makes the panel reachable under the wanted name. The old name works until the new one does, localhost always.
func applyPanel(ctx context.Context, r *Run, _ struct{}) error {
	want, err := WantedPanel(ctx, r.Store)
	if err != nil {
		return err
	}
	if want.Hostname == "" {
		panelMu.Lock()
		defer panelMu.Unlock()
		if _, err := r.Agent.PanelUnexpose(ctx, ops.PanelUnexposeIn{}); err != nil {
			return err
		}
		return panelApplied(ctx, r, want)
	}
	if err := validate.DomainOrIP(want.Hostname); err != nil {
		return err
	}
	cert, err := panelCertificate(ctx, r, want.Hostname)
	if err != nil {
		return fmt.Errorf("the panel stays as it was, because %s has no certificate yet: %w", want.Hostname, err)
	}
	want.Certificate = cert.Name
	r.Printf("Opening the panel at %s", want.Hostname)
	r.Result = PanelURL(want.Hostname)
	return exposeWanted(ctx, r, want)
}

// exposeWanted decides about the VPN last and with its lock: otherwise one that is just being closed could be let in again.
func exposeWanted(ctx context.Context, r *Run, want PanelTarget) (err error) {
	vpnMu.Lock()
	defer vpnMu.Unlock()
	panelMu.Lock()
	defer panelMu.Unlock()
	if want.VPN, err = VPNMayOpenPanel(ctx, r.Store.Queries); err != nil {
		return err
	}
	if err := exposePanel(ctx, r, want); err != nil {
		return err
	}
	return panelApplied(ctx, r, want)
}

// dropAddressCertificates deletes those that the panel used or tried before: nothing else can use a certificate for an address.
func dropAddressCertificates(ctx context.Context, r *Run, now PanelTarget) error {
	certs, err := r.Store.ListCertificates(ctx)
	if err != nil {
		return err
	}
	for _, cert := range certs {
		if cert.Kind != "acme" || !forAddress(cert) || cert.Name == now.Certificate {
			continue
		}
		if err := enqueueCertificateDelete(ctx, r, cert, 0); err != nil {
			return err
		}
	}
	return nil
}

func enqueueCertificateDelete(ctx context.Context, r *Run, cert db.Certificate, purgedSite int64) error {
	_, err := Enqueue(ctx, r.Store.Queries, r.Box, Spec{
		Kind: "certificate.delete", Title: "Delete the certificate " + cert.Name, Lock: CertificateLock, Actor: r.Job.Actor, UserID: r.Job.UserID,
		Args: CertificateArgs{ID: cert.ID, PurgedSite: purgedSite},
	})
	Wake()
	return err
}

func panelApplied(ctx context.Context, r *Run, p PanelTarget) error {
	ctx = context.WithoutCancel(ctx)
	raw, err := json.Marshal(p)
	if err != nil {
		return err
	}
	err = r.Store.Tx(ctx, func(q *db.Queries) error {
		if err := leavePanelName(ctx, q, p.Hostname); err != nil {
			return fmt.Errorf("leave the former name of the panel: %w", err)
		}
		return errors.Join(
			q.SetSetting(ctx, db.SetSettingParams{Key: SettingHostname, Value: p.Hostname}),
			q.SetSetting(ctx, db.SetSettingParams{Key: "panel_applied", Value: string(raw)}),
		)
	})
	if err != nil {
		return err
	}
	return errors.Join(
		events.Publish(ctx, r.Store, events.Event{Type: "system", AdminOnly: true, Data: map[string]any{"panel": true}}),
		dropAddressCertificates(ctx, r, p),
	)
}

// mayServePanel: an admin who is no owner can upload certificates as well, and must not put one of their own in front of everybody's
// sign-in. The one in use stays, so that old uploads, of which nobody knows the owner, keep working.
func mayServePanel(ctx context.Context, s *store.Store, cert db.Certificate, hostname string) (bool, error) {
	if cert.Kind != "custom" || acme.Trusted(cert.ChainPem, hostname, time.Now()) {
		return true, nil
	}
	if panel, err := AppliedPanel(ctx, s); err != nil || panel.Certificate == cert.Name {
		return err == nil, err
	}
	owned, err := namesIn(ctx, s, settingOwnerUploads)
	return slices.Contains(owned, cert.Name), err
}

// MarkUpload remembers whether an owner uploaded what this certificate holds now.
func MarkUpload(ctx context.Context, q *db.Queries, name string, byOwner bool) error {
	names, err := namesIn(ctx, &store.Store{Queries: q}, settingOwnerUploads)
	if err != nil || slices.Contains(names, name) == byOwner {
		return err
	}
	if byOwner {
		return saveNames(ctx, q, settingOwnerUploads, append(names, name))
	}
	return saveNames(ctx, q, settingOwnerUploads, slices.DeleteFunc(names, func(n string) bool { return n == name }))
}

// panelCertificate finds the installed certificate that lasts longest, or requests one.
func panelCertificate(ctx context.Context, r *Run, hostname string) (db.Certificate, error) {
	certs, err := r.Store.ListCertificates(ctx)
	if err != nil {
		return db.Certificate{}, err
	}
	var best, own db.Certificate
	for _, c := range certs {
		if c.NotAfter > max(best.NotAfter, time.Now().Unix()) && acme.Covers(certificateDomains(c), hostname) {
			if may, err := mayServePanel(ctx, r.Store, c, hostname); err != nil {
				return db.Certificate{}, err
			} else if may {
				best = c
			} else {
				r.Printf("The uploaded certificate %s is left out: browsers don't trust it, and no owner has uploaded it", c.Name)
			}
		}
		if c.Kind == "acme" && c.Challenge == acme.HTTP01 && slices.Equal(certificateDomains(c), []string{hostname}) {
			own = c
		}
	}
	if best.ID != 0 {
		return best, nil
	}
	if own.ID == 0 {
		own, err = NewACMECertificate(ctx, r.Store.Queries, []string{hostname}, acme.HTTP01, nil)
	} else if next, ok := MayRetry(own); !ok {
		err = fmt.Errorf("%s The next attempt is possible at %s", own.LastError, next.Format("2006-01-02 15:04 MST"))
	} else {
		var claimed bool
		if claimed, err = ClaimCertificate(ctx, r.Store.Queries, own.ID); err == nil && !claimed {
			err = fmt.Errorf("another job is requesting the certificate for %s. Try again when it is done", hostname)
		}
	}
	if err != nil {
		return own, err
	}
	return own, issueAndUse(ctx, r, own, 0)
}

func init() {
	Handle("certificate.issue", issueCertificate)
	Handle("certificate.delete", deleteCertificate)
	Handle("panel.apply", applyPanel)
	afterCreate = append(afterCreate, certificateForNewSite)
	duringPurge = append(duringPurge, dropSiteCertificate)
	Every("certificates", time.Hour, renewDue)
	Every("uploaded certificates", time.Hour, alertUploaded)
	Every("renewal windows", 12*time.Hour, refreshRenewalTimes)
}
