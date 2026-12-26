// Package sitemail sends the messages of sites through the mail provider of the owner. A site hands its message to a socket. systemd starts
// one process for it, which alone can read the password and which knows the site from the socket. See ADR 033.
package sitemail

import (
	"errors"
	"slices"
	"strings"
	"time"
)

const (
	Program = "/usr/lib/bulwarkcp/bulwarkcp-mail"
	// Folder is for the PATH of commands: it only holds a link with the name that programs look for.
	Folder   = "/usr/lib/bulwarkcp/mail"
	Sendmail = Folder + "/sendmail"
	// INIFolder tells PHP on the command line about Sendmail.
	INIFolder = Folder + "/php"

	// RelayCredential and SiteCredential are what systemd hands to the process.
	RelayCredential = "relay"
	SiteCredential  = "site"

	MaxMessage    = 25 << 20
	MaxRecipients = 50
	// TimeLimit is a little shorter than what the unit allows, so that the site still gets an answer.
	TimeLimit = 280 * time.Second
	UnitLimit = 300 * time.Second
)

const (
	STARTTLS = "starttls"
	TLS      = "tls"
)

// Relay is the account at the mail provider.
type Relay struct {
	Host        string `json:"host"`
	Port        int    `json:"port"`
	Security    string `json:"security"`
	Username    string `json:"username"`
	Password    string `json:"password"`
	Sender      string `json:"sender"`
	HourlyLimit int    `json:"hourly_limit"`
}

// Check is the last look before something is sent, so that a damaged file never leads to a connection without encryption.
func (r Relay) Check() error {
	switch {
	case r.Host == "" || r.Port < 1 || r.Port > 65535:
		return errors.New("the mail provider has no address")
	case r.Security != STARTTLS && r.Security != TLS:
		return errors.New("the connection to the mail provider has to be encrypted")
	case !PlainAddress(r.Sender):
		return errors.New("the sender is not an email address")
	case r.HourlyLimit < 1:
		return errors.New("the limit of messages is missing")
	case r.Username == "" && r.Password != "":
		return errors.New("a password needs a user name")
	}
	return nil
}

// Site is what root says about the site behind a socket.
type Site struct {
	Name    string   `json:"name"`
	UID     int      `json:"uid"`
	Domains []string `json:"domains"` // may start with "*."
}

func (s Site) owns(address string) bool {
	at := strings.LastIndexByte(address, '@')
	if at < 0 {
		return false
	}
	domain := strings.ToLower(address[at+1:])
	return slices.ContainsFunc(s.Domains, func(d string) bool {
		if parent, ok := strings.CutPrefix(d, "*."); ok {
			return strings.HasSuffix(domain, "."+strings.ToLower(parent))
		}
		return strings.EqualFold(d, domain)
	})
}

// SignInFailed starts the text of every Refusal about the account.
const SignInFailed = "The sign-in at the mail provider failed"

// Refusal is why a message was not sent, in words that are fit for the state file and the site: they never quote an address.
type Refusal struct {
	Text   string
	SignIn bool // the provider doesn't accept the account
}

func (r *Refusal) Error() string { return r.Text }

func refuse(text string) error { return &Refusal{Text: text} }

// textOf keeps everything out of sight that isn't a Refusal: such an error may hold parts of the message.
func textOf(err error) (text string, signIn bool) {
	var r *Refusal
	if errors.As(err, &r) {
		return r.Text, r.SignIn
	}
	return "The message could not be sent.", false
}
