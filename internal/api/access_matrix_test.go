package api

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/cloudauth"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/store/db"
)

// Every route is called through the real handler, and what has to be refused comes from the permission table alone: a new
// operation is covered without anybody thinking of it. A refusal only counts with the status and code of the very check, so
// that a bad body, a wrong path or a failure further in can't pass for one.

// publicOperations answer without a session. Whoever adds one says so here.
var publicOperations = []string{
	"DeployHook", "GetSession", "Login", "LoginPasskeyBegin", "LoginPasskeyFinish", "LoginRecovery", "LoginTotp", "Logout", "Setup",
}

// accessExceptions are checks that don't hold on purpose, as "check Operation". One that holds after all fails the test.
var accessExceptions = map[string]string{
	"object-owner DeleteDrive": "owners disconnect the drive of anybody, without seeing into it",
}

const (
	strangerSite  = "999999" // no site has this ID
	routeDeadline = 5 * time.Second
)

var (
	routeParameter = regexp.MustCompile(`\{[a-z_]+\}`)
	staffRoles     = []auth.Role{auth.RoleViewer, auth.RoleDeveloper, auth.RoleAdmin, auth.RoleOwner}
)

// refusal is how one check says no.
type refusal struct {
	status int
	code   string // or, outside of JSON, a part of the text
}

var (
	refusedSignedOut = refusal{errSignIn.Status, errSignIn.Code}
	refusedRole      = refusal{errDenied.Status, errDenied.Code}
	refusedSite      = refusal{errNotFound.Status, errNotFound.Code}
	refusedReauth    = refusal{errReauth.Status, errReauth.Code}
	refusedToken     = refusal{errBrowserOnly.Status, errBrowserOnly.Code}
	refusedReadOnly  = refusal{http.StatusForbidden, "read_only_token"}
	refusedCSRF      = refusal{http.StatusForbidden, "csrf"}
	refusedElsewhere = refusal{errElsewhere.Status, errElsewhere.Code}
	refusedOrigin    = refusal{http.StatusForbidden, "cross-origin request"}
	refusedFeature   = refusal{http.StatusForbidden, "feature_off"}
)

// matrix is a panel with two sites, an agent that counts its calls, and the cases of one check.
type matrix struct {
	*testAPI
	t           *testing.T
	agent       *systemAgent
	mine, other db.Site
	people      map[auth.Role]*person
	cases       map[string]bool // operations that the check called
}

// newMatrix has all features on, and everybody below admin reaches mine only.
func newMatrix(t *testing.T) *matrix {
	t.Helper()
	a, agent := newSystemAPI(t)
	for _, f := range features.All {
		a.enable(f.Name)
	}
	a.clouds.client = cloudauth.Client{HTTP: &http.Client{Transport: &fakeCloud{account: "account1"}}}
	return &matrix{testAPI: a, t: t, agent: agent, mine: a.site("mine"), other: a.site("other"), people: map[auth.Role]*person{}, cases: map[string]bool{}}
}

// who signs each role in once.
func (m *matrix) who(role auth.Role) *person {
	if m.people[role] == nil {
		sites := []int64{m.mine.ID}
		if role == auth.RoleAdmin || role == auth.RoleOwner {
			sites = nil
		}
		m.people[role] = m.as(role, sites...)
	}
	return m.people[role]
}

func (m *matrix) token(role auth.Role, readOnly bool) *person {
	m.t.Helper()
	_, secret, err := m.Auth.NewAPIToken(m.t.Context(), m.who(role).user.ID, nil, "ci", readOnly, time.Hour)
	if err != nil {
		m.t.Fatal(err)
	}
	return &person{api: m.testAPI, header: http.Header{"Authorization": {"Bearer " + secret}}}
}

// request calls a route as p. Unlike do it gives up, so that a route that lets somebody in can't hang the test on a stream.
func (m *matrix) request(p *person, method, path string, body string) *httptest.ResponseRecorder {
	ctx, cancel := context.WithTimeout(m.t.Context(), routeDeadline)
	defer cancel()
	var in io.Reader
	if body != "" {
		in = strings.NewReader(body)
	}
	r := httptest.NewRequestWithContext(ctx, method, "http://localhost:8443/api"+path, in)
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if p.cookie != nil {
		r.AddCookie(p.cookie)
	}
	if p.csrf != "" {
		r.Header.Set("X-CSRF-Token", p.csrf)
	}
	maps.Copy(r.Header, p.header)
	w := httptest.NewRecorder()
	m.h.ServeHTTP(w, r)
	return w
}

// address of an operation; site is what stands for {site_id}, and 1 for every other parameter.
func address(operation, site string) (method, path string) {
	method, path, _ = strings.Cut(permissions[operation].Route, " ")
	path = strings.ReplaceAll(path, "{site_id}", site)
	return method, routeParameter.ReplaceAllString(path, "1")
}

func siteID(site db.Site) string { return strconv.FormatInt(site.ID, 10) }

// report counts an operation as checked, and tells about a wrong outcome unless it is a listed exception.
func (m *matrix) report(check, operation, wrong string) {
	m.t.Helper()
	m.cases[operation] = true
	key := check + " " + operation
	switch reason, excepted := accessExceptions[key]; {
	case excepted && wrong == "":
		m.t.Errorf("%q is no longer an exception (%s): remove it", key, reason)
	case !excepted && wrong != "":
		m.t.Errorf("%s: %s", key, wrong)
	}
}

// refused calls an operation on a site and expects the answer of one check.
func (m *matrix) refused(check, operation, label string, p *person, site string, want refusal) {
	m.t.Helper()
	method, path := address(operation, site)
	m.report(check, operation, wrongAnswer(label, m.request(p, method, path, ""), want))
}

func wrongAnswer(label string, w *httptest.ResponseRecorder, want refusal) string {
	var out struct{ Code string }
	matches := strings.Contains(w.Body.String(), want.code)
	if json.Unmarshal(w.Body.Bytes(), &out) == nil {
		matches = out.Code == want.code
	}
	if w.Code == want.status && matches {
		return ""
	}
	return fmt.Sprintf("%s got %d %.200s, want %d %s", label, w.Code, strings.TrimSpace(w.Body.String()), want.status, want.code)
}

// state is everything a call could have changed. Signing in and using a token only move their times.
func (m *matrix) state(without ...string) string {
	m.t.Helper()
	tables := m.rows("SELECT name FROM sqlite_master WHERE type = 'table' ORDER BY name")
	var out strings.Builder
	for _, table := range tables {
		name := table[0].(string)
		if slices.Contains(without, name) {
			continue
		}
		rows := m.rows("SELECT * FROM " + name)
		if name == "sessions" || name == "api_tokens" {
			fmt.Fprintf(&out, "%s %d\n", name, len(rows))
			continue
		}
		fmt.Fprintf(&out, "%s %d %x\n", name, len(rows), sha256.Sum256([]byte(fmt.Sprint(rows))))
	}
	return out.String()
}

func (m *matrix) rows(query string) (all [][]any) {
	m.t.Helper()
	rows, err := m.Store.DB.QueryContext(m.t.Context(), query)
	if err != nil {
		m.t.Fatal(err)
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		m.t.Fatal(err)
	}
	for rows.Next() {
		values, targets := make([]any, len(columns)), make([]any, len(columns))
		for i := range values {
			targets[i] = &values[i]
		}
		if err := rows.Scan(targets...); err != nil {
			m.t.Fatal(err)
		}
		all = append(all, values)
	}
	if err := rows.Err(); err != nil {
		m.t.Fatal(err)
	}
	return all
}

func (m *matrix) agentCalls() map[string]int {
	m.agent.mu.Lock()
	defer m.agent.mu.Unlock()
	return maps.Clone(m.agent.calls)
}

// unchanged runs refused calls and expects that nothing happened: no row, no job, no call of the agent, no open drive.
func (m *matrix) unchanged(calls func(), without ...string) {
	m.t.Helper()
	before := m.state(without...)
	calls()
	if after := m.state(without...); after != before {
		m.t.Errorf("a refused call changed the store:\n%s\nbefore:\n%s", after, before)
	}
	if called := m.agentCalls(); len(called) != 0 {
		m.t.Errorf("a refused call reached the agent: %v", called)
	}
	m.driveGrants.mu.Lock()
	defer m.driveGrants.mu.Unlock()
	if len(m.driveGrants.open) != 0 {
		m.t.Error("a refused call opened a drive")
	}
}

// passes expects that the checks in front of an operation let p through: a body that isn't JSON is refused right behind them,
// so nothing runs. Operations without a body are left out.
func (m *matrix) passes(operation string, p *person) {
	m.t.Helper()
	if permissions[operation].Body == nil {
		return
	}
	method, path := address(operation, siteID(m.mine))
	m.report("passes", operation, wrongAnswer(fmt.Sprintf("%s should pass the checks and", p.user.Role), m.request(p, method, path, "{"), refusal{http.StatusBadRequest, "invalid"}))
}

// lowestRole is the weakest staff role that may call an operation.
func lowestRole(p Permission) auth.Role {
	return staffRoles[slices.IndexFunc(staffRoles, func(r auth.Role) bool { return p.Role == auth.RolePublic || r.Has(p.Role) })]
}

func TestAccessMatrix(t *testing.T) {
	operations := slices.Sorted(maps.Keys(permissions))
	for key := range accessExceptions {
		if _, operation, _ := strings.Cut(key, " "); permissions[operation].Route == "" {
			t.Errorf("exception %q: there is no such operation", key)
		}
	}
	// each runs one check in a panel of its own, over all operations that the table says it applies to.
	each := func(name string, applies func(operation string, p Permission) bool, check func(m *matrix, operation string, p Permission), prepare ...func(m *matrix)) {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := newMatrix(t)
			for _, step := range prepare {
				step(m)
			}
			var recorded []string
			if name == "token-drives" { // refused by the handlers, which the audit log records
				recorded = []string{"audit"}
			}
			m.unchanged(func() {
				for _, operation := range operations {
					if p := permissions[operation]; applies(operation, p) {
						check(m, operation, p)
					}
				}
			}, recorded...)
			t.Logf("%s: %d routes", name, len(m.cases))
		})
	}
	signedIn := func(_ string, p Permission) bool { return p.Role != auth.RolePublic }
	// People sign in before the store is compared.
	everybody := func(m *matrix) {
		for _, role := range append(slices.Clone(staffRoles), auth.RoleCustomer) {
			m.who(role)
		}
	}

	t.Run("public", func(t *testing.T) {
		var found []string
		for _, operation := range operations {
			if permissions[operation].Role == auth.RolePublic {
				found = append(found, operation)
			}
		}
		if !slices.Equal(found, publicOperations) {
			t.Errorf("public are %v, listed are %v", found, publicOperations)
		}
	})

	each("signed-out", signedIn, func(m *matrix, operation string, _ Permission) {
		m.refused("signed-out", operation, "nobody", &person{api: m.testAPI}, siteID(m.mine), refusedSignedOut)
	})

	each("role", signedIn, func(m *matrix, operation string, p Permission) {
		for _, role := range staffRoles {
			if !role.Has(p.Role) {
				m.refused("role", operation, string(role), m.who(role), siteID(m.mine), refusedRole)
			}
		}
	}, everybody)

	each("customer", signedIn, func(m *matrix, operation string, p Permission) {
		m.customers = limiter{} // more routes than one customer may call in a minute
		customer := m.who(auth.RoleCustomer)
		switch {
		case !p.Customer:
			m.refused("customer", operation, "customer", customer, siteID(m.mine), refusedRole)
		case p.Site:
			m.hidden("customer-site", operation, customer)
		}
	}, everybody)

	each("foreign-site", func(_ string, p Permission) bool { return p.Site && p.Role != auth.RolePublic }, func(m *matrix, operation string, p Permission) {
		// Admins and owners reach every site, so only the roles below them count.
		for _, role := range []auth.Role{auth.RoleViewer, auth.RoleDeveloper} {
			if role.Has(p.Role) {
				m.hidden("foreign-site", operation, m.who(role))
			}
		}
	}, everybody)

	var readers, writers *person
	each("read-only-token", func(_ string, p Permission) bool { return p.Write && p.Role != auth.RolePublic }, func(m *matrix, operation string, _ Permission) {
		m.refused("read-only-token", operation, "read-only token", readers, siteID(m.mine), refusedReadOnly)
	}, func(m *matrix) { readers = m.token(auth.RoleOwner, true) })

	each("forgery", func(_ string, p Permission) bool { return p.Write }, func(m *matrix, operation string, _ Permission) {
		owner := *m.who(auth.RoleOwner)
		for label, c := range map[string]struct {
			csrf   string
			header http.Header
			want   refusal
		}{
			"without the CSRF token":  {"", nil, refusedCSRF},
			"with a wrong CSRF token": {"wrong", nil, refusedCSRF},
			"from a foreign origin":   {owner.csrf, http.Header{"Origin": {"https://evil.example"}}, refusedOrigin},
			"from another website":    {owner.csrf, http.Header{"Sec-Fetch-Site": {"cross-site"}}, refusedElsewhere},
		} {
			forged := owner
			forged.csrf, forged.header = c.csrf, c.header
			m.refused("forgery", operation, label, &forged, siteID(m.mine), c.want)
		}
	}, everybody)

	reauth := func(_ string, p Permission) bool { return p.Reauth }
	unconfirmed := func(m *matrix) { m.exec("UPDATE sessions SET reauth_at = 1") }
	neverAsks := func(m *matrix) {
		m.exec("INSERT OR REPLACE INTO settings (key, value) VALUES (?, '0')", jobs.SettingConfirmActions)
	}
	unconfirmedRefused := func(check string) func(m *matrix, operation string, p Permission) {
		return func(m *matrix, operation string, p Permission) {
			m.customers = limiter{}
			roles := []auth.Role{lowestRole(p), auth.RoleOwner}
			if p.Customer {
				roles = append(roles, auth.RoleCustomer)
			}
			for _, role := range slices.Compact(roles) {
				m.refused(check, operation, string(role), m.who(role), siteID(m.mine), refusedReauth)
			}
		}
	}
	each("reauth", reauth, unconfirmedRefused("reauth"), everybody, unconfirmed)
	each("reauth-setting-off", func(operation string, _ Permission) bool { return slices.Contains(alwaysConfirmed, operation) },
		unconfirmedRefused("reauth-setting-off"), everybody, unconfirmed, neverAsks)

	// A token can't confirm anything, whatever the setting says.
	tokenRefused := func(check string) func(m *matrix, operation string, p Permission) {
		return func(m *matrix, operation string, _ Permission) {
			m.refused(check, operation, "owner's token", writers, siteID(m.mine), refusedToken)
		}
	}
	signIn := func(m *matrix) { writers = m.token(auth.RoleOwner, false) }
	t.Run("token", func(t *testing.T) { // writers is one variable: these two take turns
		t.Parallel()
		for name, prepare := range map[string][]func(m *matrix){"asking": {signIn}, "setting-off": {signIn, neverAsks}} {
			t.Run(name, func(t *testing.T) {
				m := newMatrix(t)
				for _, step := range prepare {
					step(m)
				}
				m.unchanged(func() {
					for _, operation := range operations {
						if p := permissions[operation]; p.Reauth {
							tokenRefused("token")(m, operation, p)
						}
					}
				})
				t.Logf("token %s: %d routes", name, len(m.cases))
			})
		}
	})

	// The handlers of cloud drives refuse tokens themselves; the table knows them by their feature.
	var driveToken, customerToken *person
	each("token-drives", func(_ string, p Permission) bool { return p.Feature == "drives" }, func(m *matrix, operation string, p Permission) {
		method, path := address(operation, "")
		body := ""
		if p.Body != nil {
			body = "{}"
		}
		if method == http.MethodGet && strings.HasSuffix(path, "/files") {
			path += "?path=." // else the parameter is refused before the handler
		}
		m.report("token-drives", operation, wrongAnswer("owner's token", m.request(driveToken, method, path, body), refusedToken))
	}, func(m *matrix) { driveToken = m.token(auth.RoleOwner, false) })

	each("token-customer", func(_ string, p Permission) bool { return p.Customer }, func(m *matrix, operation string, _ Permission) {
		m.customers = limiter{}
		m.refused("token-customer", operation, "customer's token", customerToken, siteID(m.mine), refusedRole)
	}, func(m *matrix) { customerToken = m.token(auth.RoleCustomer, false) })

	var stranger *person
	each("feature-off", func(_ string, p Permission) bool { return p.Feature != "" }, func(m *matrix, operation string, p Permission) {
		caller := m.who(auth.RoleOwner)
		if p.Role == auth.RolePublic {
			caller = stranger
		}
		m.refused("feature-off", operation, "switched off", caller, siteID(m.mine), refusedFeature)
	}, everybody, func(m *matrix) {
		stranger = &person{api: m.testAPI}
		for _, f := range features.All {
			if err := features.Set(t.Context(), m.Store, f.Name, false); err != nil {
				t.Fatal(err)
			}
		}
	})

	// Without these, a check that refuses everybody would look right.
	each("passes", signedIn, func(m *matrix, operation string, p Permission) {
		m.customers = limiter{}
		m.passes(operation, m.who(lowestRole(p)))
		if p.Customer {
			m.passes(operation, m.who(auth.RoleCustomer))
		}
	}, everybody)
}

// hidden expects that a site of others looks exactly like one that doesn't exist.
func (m *matrix) hidden(check, operation string, p *person) {
	m.t.Helper()
	method, path := address(operation, siteID(m.other))
	foreign := m.request(p, method, path, "")
	_, nowhere := address(operation, strangerSite)
	missing := m.request(p, method, nowhere, "")
	wrong := wrongAnswer(p.user.Role+" on a foreign site", foreign, refusedSite)
	if wrong == "" && (foreign.Code != missing.Code || foreign.Body.String() != missing.Body.String()) {
		wrong = fmt.Sprintf("a foreign site answers %s, a missing one %d %s", foreign.Body, missing.Code, missing.Body)
	}
	m.report(check, operation, wrong)
}

// object is something behind an ID in a path, or in a body. Site access doesn't cover it: the handler has to.
type object struct {
	// personal things belong to one account, and not even admins reach them. All others belong to a site.
	personal bool
	// make returns the ID of one that the caller must not reach, and of one that the legitimate person does reach: the same
	// one, or for an ID below a site's path one of that site.
	make func(m *matrix) (foreign, own string)
	// control replaces the request of the legitimate person, where the operation itself can't run in a test.
	control *struct{ method, body string }
}

func (m *matrix) insert(query string, args ...any) string {
	m.t.Helper()
	res, err := m.Store.DB.ExecContext(m.t.Context(), query, args...)
	if err != nil {
		m.t.Fatal(err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		m.t.Fatal(err)
	}
	return strconv.FormatInt(id, 10)
}

func same(id string) (string, string) { return id, id }

// ofBothSites makes one for the foreign site and one for the own.
func (m *matrix) ofBothSites(make func(site db.Site) string) (string, string) {
	return make(m.other), make(m.mine)
}

// cronOfOther sets a cron job of the foreign site up through the API, which also records a revision and queues a job.
func (m *matrix) cronOfOther() {
	m.t.Helper()
	m.who(auth.RoleOwner).want(202, "", "POST", "/sites/"+siteID(m.other)+"/cron",
		map[string]any{"name": "mails", "schedule": "daily", "command": []string{"php", "mail.php"}, "timeout_s": 60, "enabled": true})
}

// victim owns the personal things. It is a developer, whom the callers outrank.
func (m *matrix) victim() db.User { return m.who(auth.RoleDeveloper).user }

// objects by the path up to their ID.
var objects = map[string]object{
	"/account/passkeys/{id}": {personal: true, make: func(m *matrix) (string, string) {
		return same(m.insert("INSERT INTO passkeys (user_id, credential_id, credential, name, created_at) VALUES (?, x'78', '{}', 'key', 1)", m.victim().ID))
	}},
	"/account/sessions/{id}": {personal: true, make: func(m *matrix) (string, string) {
		_, session, err := m.Auth.StartSession(m.t.Context(), m.victim(), auth.StateFull, auth.Client{IP: "127.0.0.9"}, nil)
		if err != nil {
			m.t.Fatal(err)
		}
		return same(strconv.FormatInt(session.ID, 10))
	}},
	"/account/tokens/{id}": {personal: true, make: func(m *matrix) (string, string) {
		id, _, err := m.Auth.NewAPIToken(m.t.Context(), m.victim().ID, nil, "theirs", true, time.Hour)
		if err != nil {
			m.t.Fatal(err)
		}
		return same(strconv.FormatInt(id, 10))
	}},
	"/ai/conversations/{id}": {personal: true, make: func(m *matrix) (string, string) {
		return same(m.insert("INSERT INTO ai_conversations (user_id, title, messages_enc, updated_at) VALUES (?, 'theirs', x'', 1)", m.victim().ID))
	}},
	"/drives/{id}": {personal: true, make: func(m *matrix) (string, string) {
		user := m.victim().ID
		sealed, err := m.Box.SealJSON(jobs.DriveLabel(user, "theirs"), ops.CloudAccount{})
		if err != nil {
			m.t.Fatal(err)
		}
		return same(m.insert("INSERT INTO drives (user_id, name, kind, account, account_enc, created_at, used_at) VALUES (?, 'theirs', 'gdrive', 'victim@example.com', ?, 1, 1)", user, sealed))
	}},
	"/databases/{id}": {make: func(m *matrix) (string, string) {
		d, _ := m.database(m.other, "theirs")
		return same(strconv.FormatInt(d.ID, 10))
	}},
	"/uptime/{id}": {make: func(m *matrix) (string, string) {
		return same(m.insert("INSERT INTO uptime_checks (site_id, url) VALUES (?, 'https://other.test/')", m.other.ID))
	}},
	"/certificates/{id}": {make: func(m *matrix) (string, string) {
		return same(m.insert(`INSERT INTO certificates (name, domains, kind, created_at) VALUES ('other', '["other.test"]', 'acme', 1)`))
	}},
	"/change-sets/{id}": {make: func(m *matrix) (string, string) {
		return same(m.insert("INSERT INTO change_sets (user_id, tool, tier, input, hash, summary, diff, site_id, created_at, expires_at) VALUES (?, 'update_site', 'change', '{}', x'00', 'theirs', ?, ?, 1, ?)",
			m.who(auth.RoleOwner).user.ID, m.sealText(changeDiffLabel, []byte("-a\n+b")), m.other.ID, time.Now().Add(time.Hour).Unix()))
	}},
	"/jobs/{id}": {make: func(m *matrix) (string, string) {
		m.cronOfOther()
		return same(strconv.Itoa(m.number("SELECT max(id) FROM jobs WHERE site_id = ?", m.other.ID)))
	}},
	"/revisions/{id}": {make: func(m *matrix) (string, string) {
		m.cronOfOther()
		return same(strconv.Itoa(m.number("SELECT max(id) FROM revisions WHERE site_id = ?", m.other.ID)))
	}},
	"/sites/{site_id}/cron/{id}": {make: func(m *matrix) (string, string) {
		return m.ofBothSites(func(site db.Site) string {
			return m.insert(`INSERT INTO cron_jobs (site_id, name, schedule, command, created_at) VALUES (?, 'mails', 'daily', '["php","mail.php"]', 1)`, site.ID)
		})
	}},
	"/sites/{site_id}/ssh-keys/{id}": {make: func(m *matrix) (string, string) {
		return m.ofBothSites(func(site db.Site) string {
			return m.insert("INSERT INTO ssh_keys (site_id, name, public_key, created_at) VALUES (?, 'key', 'ssh-ed25519 AAAA', 1)", site.ID)
		})
	}},
	"/sites/{site_id}/errors/{error_id}": {make: func(m *matrix) (string, string) {
		return m.ofBothSites(func(site db.Site) string {
			return m.insert("INSERT INTO site_errors (site_id, fingerprint, kind, level, message, place, count, first_at, last_at) VALUES (?, 'x', 'php', 'error', 'broken', 'index.php:1', 1, 1, 1)", site.ID)
		})
	}},
	"/sites/{site_id}/container-app/releases/{number}": {make: func(m *matrix) (string, string) {
		number := 0
		return m.ofBothSites(func(site db.Site) string {
			number++
			stack := m.insert("INSERT INTO stacks (name, compose, limits, state, created_at) VALUES (?, '', '{}', 'active', 1)", "app-"+site.Name)
			m.exec("INSERT INTO apps (site_id, stack_id, config, created_at) VALUES (?, ?, '{}', 1)", site.ID, stack)
			m.exec("INSERT INTO app_releases (site_id, number, state, config, created_at) VALUES (?, ?, 'ready', '{}', 1)", site.ID, number)
			return strconv.Itoa(number)
		})
	}},
	// Somebody else on the same site: a terminal belongs to one session.
	"/sites/{site_id}/terminal/{terminal}": {control: &struct{ method, body string }{http.MethodPost, `{"keep":true}`}, make: func(m *matrix) (string, string) {
		owner := m.who(auth.RoleOwner)
		p, err := m.Auth.Session(m.t.Context(), owner.cookie.Value, "127.0.0.1")
		if err != nil {
			m.t.Fatal(err)
		}
		m.shells.open = map[string]*terminal{"theirs": {id: "theirs", place: terminalPlace{site: m.mine.ID}, owner: p, done: make(chan struct{})}}
		return same("theirs")
	}},
}

// objectBodies are the smallest bodies with which a handler gets as far as looking for the object.
var objectBodies = map[string]string{
	"ActivateAppRelease": `{"load_dump":false}`,
	"CopyFromDrive":      `{"paths":["a"],"folder":".","site_id":1}`,
	"DecideChangeSet":    `{"approve":false,"comment":"","digest":"x"}`,
	"ImportDatabase":     `{"path":"backups/dump.sql"}`,
	"SetSiteError":       `{"state":"done"}`,
	"UpdateCron":         `{"name":"mails","schedule":"daily","command":["php","mail.php"],"timeout_s":60,"enabled":true}`,
	"UpdateUptime":       `{"url":"https://other.test/","keyword":"","interval_s":300,"enabled":true}`,
	"WriteTerminal":      `{}`,
}

var objectQueries = map[string]string{"ListDriveFiles": "?path=."}

// firstObjectParameter cuts a route after its first parameter besides the site.
var firstObjectParameter = regexp.MustCompile(`^(?:/sites/\{site_id\})?[^{]*\{[a-z_]+\}`)

// Every ID that somebody below admin may put into a path leads to one of the objects, and a stranger's is not found.
func TestForeignObjects(t *testing.T) {
	routes := 0
	for _, operation := range slices.Sorted(maps.Keys(permissions)) {
		p := permissions[operation]
		if p.Role == auth.RolePublic || (!auth.RoleDeveloper.Has(p.Role) && !p.Customer) {
			continue
		}
		method, route, _ := strings.Cut(p.Route, " ")
		prefix := firstObjectParameter.FindString(route)
		if prefix == "" || strings.HasSuffix(prefix, "{site_id}") {
			continue
		}
		o, known := objects[prefix]
		if !known {
			t.Errorf("%s: %s names something that no test knows: add it to objects", operation, p.Route)
			continue
		}
		routes++
		t.Run(operation, func(t *testing.T) {
			t.Parallel()
			foreignObject(t, operation, method, route, prefix, o)
		})
	}
	// An ID in a body.
	t.Run("StartDriveSignIn", func(t *testing.T) {
		t.Parallel()
		m := newMatrix(t)
		id, _ := objects["/drives/{id}"].make(m)
		admin, owner := m.who(auth.RoleAdmin), m.who(auth.RoleOwner)
		m.unchanged(func() {
			for _, caller := range []*person{admin, owner} {
				w := m.request(caller, http.MethodPost, "/drives/sign-in", `{"drive_id":`+id+`}`)
				m.report("object-"+caller.user.Role, "StartDriveSignIn", wrongAnswer(caller.user.Role, w, refusedSite))
			}
		}, "audit")
		m.victim()
		if w := m.request(m.who(auth.RoleDeveloper), http.MethodPost, "/drives/sign-in", `{"drive_id":`+id+`}`); w.Code == http.StatusNotFound {
			t.Errorf("its owner doesn't find it either: %s", w.Body)
		}
	})
	t.Logf("%d routes with the ID of an object", routes)
}

func foreignObject(t *testing.T, operation, method, route, prefix string, o object) {
	m := newMatrix(t)
	p := permissions[operation]
	foreign, own := o.make(m)

	var callers []auth.Role
	if o.personal {
		callers = []auth.Role{auth.RoleAdmin, auth.RoleOwner}
	} else if auth.RoleDeveloper.Has(p.Role) {
		callers = []auth.Role{auth.RoleDeveloper}
	}
	if p.Customer {
		callers = append(callers, auth.RoleCustomer)
	}
	// The path of a site that the caller reaches, with the object of another.
	target := func(id string) string {
		path := strings.ReplaceAll(route, "{site_id}", siteID(m.mine))
		open := strings.ReplaceAll(prefix, "{site_id}", siteID(m.mine))
		open = open[:strings.LastIndexByte(open, '{')]
		rest := routeParameter.ReplaceAllString(path[len(open):], id)
		return open + rest + objectQueries[operation]
	}
	body := objectBodies[operation]
	for _, role := range callers {
		m.who(role)
	}
	legitimate := m.who(auth.RoleOwner)
	if o.personal {
		legitimate = m.who(auth.RoleDeveloper)
	}

	for _, role := range callers {
		check := "object-" + string(role)
		if _, excepted := accessExceptions[check+" "+operation]; excepted {
			continue // below, in a panel of its own
		}
		m.unchanged(func() {
			w := m.request(m.who(role), method, target(foreign), body)
			m.report(check, operation, wrongAnswer(string(role), w, refusedSite))
		}, "audit") // refusals by a handler are recorded
	}

	controlMethod, controlBody := method, body
	if o.control != nil {
		controlMethod, controlBody = o.control.method, o.control.body
	}
	if w := m.request(legitimate, controlMethod, target(own), controlBody); w.Code/100 != 2 && w.Code != http.StatusConflict {
		t.Errorf("the call itself is wrong, so the refusals prove nothing: %s %s gives %d %s", controlMethod, target(own), w.Code, w.Body)
	}

	for _, role := range callers {
		if _, excepted := accessExceptions["object-"+string(role)+" "+operation]; excepted {
			apart := newMatrix(t) // the call may go through, and use the object up
			theirs, _ := o.make(apart)
			w := apart.request(apart.who(role), method, target(theirs), body)
			apart.report("object-"+string(role), operation, wrongAnswer(string(role), w, refusedSite))
		}
	}
}
