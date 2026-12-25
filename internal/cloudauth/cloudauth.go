// Package cloudauth signs the panel in to Google Drive and OneDrive with the app of the person: the authorization code flow with PKCE
// and an address on this computer that nothing listens on (RFC 8252, section 7.3). People copy that address into the panel.
package cloudauth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"bulwarkcp/internal/agent/validate"
)

const (
	Google    = "gdrive"
	Microsoft = "onedrive"
)

// Message is written for people.
type Message string

func (m Message) Error() string { return string(m) }

// App is what a person registered at Google or Microsoft.
type App struct {
	Kind   string
	ID     string
	Secret string
	Tenant string // Microsoft only; empty: all accounts
}

type service struct {
	name     string
	redirect string
	scope    string
	needs    string // the part of the scope that the answer has to name
}

// Google takes any loopback address for a "Desktop app". The form of Microsoft refuses 127.0.0.1 and takes localhost, where the port
// doesn't matter but the path does: https://learn.microsoft.com/entra/identity-platform/reply-url
var services = map[string]service{
	Google:    {"Google", "http://127.0.0.1:53682/", "https://www.googleapis.com/auth/drive.file", "https://www.googleapis.com/auth/drive.file"},
	Microsoft: {"Microsoft", "http://localhost:53682/", "Files.ReadWrite offline_access", "Files.ReadWrite"},
}

func (a App) RedirectURI() string { return services[a.Kind].redirect }

func (a App) Service() string { return services[a.Kind].name }

func (a App) endpoint(name string) string {
	if a.Kind == Google {
		return map[string]string{"authorize": "https://accounts.google.com/o/oauth2/v2/auth", "token": "https://oauth2.googleapis.com/token"}[name] //nolint:gosec // addresses
	}
	tenant := a.Tenant
	if tenant == "" {
		tenant = "common"
	}
	return "https://login.microsoftonline.com/" + url.PathEscape(tenant) + "/oauth2/v2.0/" + name
}

// AuthURL is where the person signs in.
func (a App) AuthURL(state, verifier string) string {
	challenge := sha256.Sum256([]byte(verifier))
	q := url.Values{
		"client_id": {a.ID}, "redirect_uri": {a.RedirectURI()}, "response_type": {"code"}, "scope": {services[a.Kind].scope}, "state": {state},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(challenge[:])}, "code_challenge_method": {"S256"},
	}
	if a.Kind == Google { // without these a second sign-in brings no lasting access for some kinds of apps
		q.Set("access_type", "offline")
		q.Set("prompt", "consent")
	} else {
		q.Set("prompt", "select_account")
	}
	return a.endpoint("authorize") + "?" + q.Encode()
}

// Answer is what the address holds that the browser ended on.
type Answer struct{ State, Code, Refused string }

func ReadAnswer(address string) (Answer, error) {
	u, err := url.Parse(strings.TrimSpace(address))
	if err != nil || u.Scheme != "http" || !slices.Contains([]string{"127.0.0.1", "localhost"}, u.Hostname()) {
		return Answer{}, Message("Copy the whole address from the address bar of the browser. It starts with http://127.0.0.1 or http://localhost.")
	}
	q := u.Query()
	a := Answer{State: q.Get("state"), Code: q.Get("code"), Refused: q.Get("error")}
	if a.State == "" || a.Code == "" && a.Refused == "" {
		return Answer{}, Message("This address holds no answer to the sign-in. Copy it after you allowed the access.")
	}
	return a, nil
}

const (
	timeout   = 20 * time.Second
	maxAnswer = 128 << 10
)

// Client talks only to the fixed hosts of Google and Microsoft. The zero value works; HTTP is for tests.
type Client struct{ HTTP *http.Client }

var plain = &http.Client{
	Timeout:       timeout,
	Transport:     &http.Transport{TLSHandshakeTimeout: 10 * time.Second, ResponseHeaderTimeout: timeout, DisableKeepAlives: true, ForceAttemptHTTP2: true},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }, // the secrets stay with the host they are for
}

// Exchange turns the code into a token in the form that rclone reads.
func (c Client) Exchange(ctx context.Context, a App, code, verifier string) (string, error) {
	form := url.Values{
		"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {a.RedirectURI()}, "client_id": {a.ID}, "client_secret": {a.Secret}, "code_verifier": {verifier},
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, a.endpoint("token"), strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var out struct {
		Access  string `json:"access_token"`
		Refresh string `json:"refresh_token"`
		Type    string `json:"token_type"`
		Seconds int64  `json:"expires_in"`
		Scope   string `json:"scope"`
		Error   string `json:"error"`
	}
	status, err := c.do(a, r, &out)
	if err != nil {
		return "", err
	}
	if status != http.StatusOK || out.Error != "" {
		return "", refusal(a, out.Error, status)
	}
	if !slices.ContainsFunc(strings.Fields(out.Scope), func(s string) bool {
		return strings.EqualFold(strings.TrimPrefix(s, "https://graph.microsoft.com/"), services[a.Kind].needs)
	}) {
		return "", Message("The access to files was not allowed. Start again and leave its box ticked.")
	}
	if out.Refresh == "" {
		return "", Message(a.Service() + " gave no lasting access. Remove the app from your account's connected apps and start again.")
	}
	return token(a, out.Access, out.Refresh, out.Type, out.Seconds)
}

func token(a App, access, refresh, kind string, seconds int64) (string, error) {
	if !strings.EqualFold(kind, "Bearer") {
		return "", Message(a.Service() + " gave an unknown kind of token.")
	}
	raw, err := json.Marshal(map[string]any{
		"access_token": access, "token_type": "Bearer", "refresh_token": refresh, "expiry": time.Now().UTC().Add(time.Duration(min(max(seconds, 0), 86400)) * time.Second).Truncate(time.Second),
	})
	if err != nil {
		return "", err
	}
	if err := validate.CloudToken(string(raw)); err != nil {
		return "", Message(a.Service() + " gave a token that the panel can't use.")
	}
	return string(raw), nil
}

var errorCode = regexp.MustCompile(`\A[a-z_]{1,60}\z`)

// refusal never quotes what the server wrote, except its code.
func refusal(a App, code string, status int) error {
	switch code {
	case "invalid_client", "unauthorized_client":
		return Message(a.Service() + " doesn't know this client ID and secret. Check both; at Microsoft copy the value of the secret, not its ID.")
	case "invalid_grant":
		return Message("The sign-in took too long, or its address was used already. Start again.")
	case "redirect_uri_mismatch":
		return Message("The app has another redirect address. Enter " + a.RedirectURI() + " there.")
	}
	if !errorCode.MatchString(code) {
		code = fmt.Sprintf("status %d", status)
	}
	return Message(a.Service() + " refused the sign-in (" + code + ").")
}

// Refused explains the error in the address the browser ended on.
func Refused(a App, code string) error {
	if code == "access_denied" || code == "consent_required" {
		return Message("The access was not allowed. Start again if that was a mistake.")
	}
	return refusal(a, code, http.StatusBadRequest)
}

// Drive says whose storage it is. Google has no ID of the drive for the narrow access, so it is the one of the account.
func (c Client) Drive(ctx context.Context, a App, token string) (id, kind string, err error) {
	var t struct {
		Access string `json:"access_token"`
	}
	if err := json.Unmarshal([]byte(token), &t); err != nil {
		return "", "", errors.New("read the token of the sign-in")
	}
	address := "https://www.googleapis.com/drive/v3/about?fields=user(permissionId)"
	if a.Kind == Microsoft {
		address = "https://graph.microsoft.com/v1.0/me/drive?$select=id,driveType"
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return "", "", err
	}
	r.Header.Set("Authorization", "Bearer "+t.Access)
	var out struct {
		ID   string `json:"id"`
		Kind string `json:"driveType"`
		User struct {
			ID string `json:"permissionId"`
		} `json:"user"`
	}
	status, err := c.do(a, r, &out)
	if err != nil {
		return "", "", err
	}
	if a.Kind == Google {
		out.ID = out.User.ID
	}
	switch {
	case status == http.StatusForbidden && a.Kind == Google:
		return "", "", Message("Switch on the Google Drive API for the project of your app, wait a minute and start again.")
	case status != http.StatusOK:
		return "", "", Message(fmt.Sprintf("%s signed you in but doesn't show a drive (status %d). Does this account have one?", a.Service(), status))
	case validate.DriveID(out.ID) != nil, a.Kind == Microsoft && !slices.Contains([]string{"personal", "business", "documentLibrary"}, out.Kind):
		return "", "", Message(a.Service() + " named a drive that the panel can't use.")
	}
	return out.ID, out.Kind, nil
}

func (c Client) do(a App, r *http.Request, out any) (status int, err error) {
	client := c.HTTP
	if client == nil {
		client = plain
	}
	r.Header.Set("Accept", "application/json")
	res, err := client.Do(r) //nolint:gosec // only the fixed hosts above, and the tenant is checked
	if err != nil {          // the error names only the fixed address
		return 0, Message(a.Service() + " can't be reached from this server. Try again in a moment.")
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, maxAnswer+1))
	if err != nil || len(body) > maxAnswer {
		return 0, Message("The answer of " + a.Service() + " can't be read. Try again in a moment.")
	}
	if err := json.Unmarshal(body, out); err != nil && res.StatusCode == http.StatusOK {
		return 0, Message("The answer of " + a.Service() + " can't be read. Try again in a moment.")
	}
	return res.StatusCode, nil
}
