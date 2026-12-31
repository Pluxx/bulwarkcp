// Package api serves the panel's HTTP API. The spec in spec/api/openapi.yaml decides routes, roles and shapes.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/events"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/history"
	"bulwarkcp/internal/issues"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/secrets"
	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
)

const anonymousAudits = 60 // a minute, each for failed sign-ins, failed passkeys and the rest

// Permission is one row of the generated table.
type Permission struct {
	Role     auth.Role
	Customer bool // open to customers, who may call nothing else
	Reauth   bool
	Site     bool // the path names a site
	Write    bool
	Tier     string // risk tier for AI agents, empty when never offered
	Feature  string
	Summary  string
	Route    string // method and path, as the router knows them
	MaxBody  int64  // of the request in bytes, or 0 for smallBody
	RawBody  bool   // passed to the handler as it comes in
	Body     *shape // of a JSON body
}

// Agent is the part of the root agent's client the API calls directly. Tests replace it.
type Agent = *ops.Client

type Server struct {
	Store       *store.Store
	Box         *secrets.Box
	Auth        *auth.Passkeys
	Agent       Agent
	Hub         *events.Hub
	Log         *slog.Logger
	Version     string
	Scripts     jobs.ScriptRunner // nil outside of tests
	Issues      *issues.Client    // nil outside of tests
	fetching    sync.Mutex        // of issues
	scripts     scriptCalls
	sources     limiter // sign-ins by where they come from; strangers can fill it
	logins      limiter // sign-ins by account and listener; strangers can't make up a key
	devices     limiter // sign-ins by known browser
	passkeys    limiter // passkey sign-ins by where they come from
	hooks       limiter // webhooks by where they come from
	audits      limiter
	dropped     droppedAudits
	customers   limiter // requests of each
	logChecks   limiter
	mailTests   limiter
	streams     streamCount
	shells      terminals
	ssh         sshShells
	sshCommands sshCommands
	monitor     monitor
	facts       serverFacts
	ai          aiState
	clouds      cloudSignIns
	// driveSignIns are apart from those of backups, so that neither can finish the other.
	driveSignIns cloudSignIns
	driveGrants  driveGrants
	listings     streamCount // of folders in drives, by person
	apps         sync.Mutex  // keeps the Google projects of backups and drives apart
	slots        bodySlots
}

var _ apigen.StrictServerInterface = (*Server)(nil)

// Problem is an error meant for the user.
type Problem struct {
	Status  int
	Code    string
	Message string
	Field   string
}

func (p *Problem) Error() string { return p.Message }

func problem(status int, code, format string, args ...any) error {
	return &Problem{Status: status, Code: code, Message: fmt.Sprintf(format, args...)}
}

func badInput(field, format string, args ...any) error {
	return &Problem{Status: http.StatusUnprocessableEntity, Code: "invalid", Field: field, Message: fmt.Sprintf(format, args...)}
}

var (
	errNotFound    = &Problem{Status: http.StatusNotFound, Code: "not_found", Message: "This doesn't exist, or you have no access to it."}
	errDenied      = &Problem{Status: http.StatusForbidden, Code: "forbidden", Message: "Your role doesn't allow this."}
	errSignIn      = &Problem{Status: http.StatusUnauthorized, Code: "signed_out", Message: "Sign in to continue."}
	errReauth      = &Problem{Status: http.StatusForbidden, Code: "reauth_required", Message: "Confirm your identity to continue."}
	errBrowserOnly = &Problem{Status: http.StatusForbidden, Code: "browser_only", Message: "This action needs a person signed in to the panel."}
	errElsewhere   = &Problem{Status: http.StatusForbidden, Code: "cross_site", Message: "This request came from another website. Open the panel itself."}
)

type ctxKey struct{}

// languageNames of the UI besides English, as told to an AI model. A fixed list, so that the header never gets into a prompt.
var languageNames = map[string]string{
	"de": "German", "es": "Spanish", "fr": "French", "it": "Italian", "ja": "Japanese", "ko": "Korean", "nl": "Dutch", "ru": "Russian", "zh": "Simplified Chinese",
}

// request is what handlers need to know beyond the decoded input.
type request struct {
	w       http.ResponseWriter
	https   bool
	proxied bool   // came through nginx, so client.IP is the visitor's address
	host    string // without port
	shared  bool   // client.IP may belong to a CDN, or the attempt to a page of somebody else: never count it against the address
	origin  string
	// language of the UI in English, empty if it isn't one of ours.
	language string
	client   auth.Client
	who      *auth.Principal
	detail   map[string]any // extra audit detail; never secrets
	target   string
	siteID   *int64
	started  time.Time
	// allowed is the operation that enter let through.
	allowed string
}

func from(ctx context.Context) *request { return ctx.Value(ctxKey{}).(*request) }

func who(ctx context.Context) *auth.Principal { return from(ctx).who }

// actor names who is behind a request, also when the assistant of the panel asks for them.
func (r *request) actor() string {
	switch {
	case r.who == nil:
		return ""
	case r.detail["via"] == "assistant":
		return r.who.Name() + " (AI assistant)"
	}
	return r.who.Name()
}

// note adds a detail to the audit entry of this request.
func note(ctx context.Context, key string, value any) { from(ctx).detail[key] = value }

type trustKey struct{}

// TrustProxy marks connections from nginx, whose forwarding headers count. The loopback port is reachable for
// hosted sites too, so headers there are ignored.
func TrustProxy(ctx context.Context, c net.Conn) context.Context {
	return context.WithValue(ctx, trustKey{}, c.LocalAddr().Network() == "unix")
}

// Handler returns the API below /api and ui for everything else.
func (s *Server) Handler(ui http.Handler) http.Handler {
	s.slots = newBodySlots()
	strict := apigen.NewStrictHandlerWithOptions(s, []apigen.StrictMiddlewareFunc{s.record}, apigen.StrictHTTPServerOptions{
		RequestErrorHandlerFunc: func(w http.ResponseWriter, _ *http.Request, _ error) {
			s.writeError(w, problem(http.StatusBadRequest, "invalid", "The request could not be read."))
		},
		ResponseErrorHandlerFunc: func(w http.ResponseWriter, _ *http.Request, err error) { s.writeError(w, err) },
	})
	routes := apigen.HandlerWithOptions(strict, apigen.StdHTTPServerOptions{BaseURL: "/api", BaseRouter: s.newGuard(), ErrorHandlerFunc: func(w http.ResponseWriter, _ *http.Request, err error) {
		s.writeError(w, problem(http.StatusBadRequest, "invalid", "A parameter is missing or has the wrong form."))
	}})
	s.ai.routes = routes
	mux := http.NewServeMux()
	mux.HandleFunc(mcpPath, s.serveMCP)
	s.connectRoutes(mux)
	mux.Handle("/api/", s.context(http.NewCrossOriginProtection().Handler(routes)))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		if err := s.Store.DB.PingContext(r.Context()); err != nil {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte("ok\n"))
	})
	mux.Handle("/", ui)
	return s.hidden(s.knownHost(mux))
}

// knownHost refuses other names, which stops DNS rebinding.
func (s *Server) knownHost(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if host := hostOnly(r.Host); !isLocal(host) {
			name, err := s.Store.Setting(r.Context(), "hostname")
			if err != nil || name == "" || !strings.EqualFold(name, host) {
				http.Error(w, "unknown host name", http.StatusMisdirectedRequest)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func hostOnly(hostport string) string {
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		return h
	}
	return strings.Trim(hostport, "[]")
}

// newRequest reads where a request comes from.
func newRequest(w http.ResponseWriter, r *http.Request) *request {
	req := &request{w: w, host: hostOnly(r.Host), language: languageNames[r.Header.Get("Accept-Language")], client: auth.Client{UserAgent: r.UserAgent()}, detail: map[string]any{}, target: strings.TrimPrefix(r.URL.Path, "/api"), started: time.Now()}
	req.client.IP, req.client.Local = hostOnly(r.RemoteAddr), true
	if trusted, _ := r.Context().Value(trustKey{}).(bool); trusted {
		req.proxied, req.https = true, r.Header.Get("X-Forwarded-Proto") == "https"
		req.client.IP, req.client.Local = r.Header.Get("X-Real-IP"), false
		req.shared = r.Header.Get("X-Bcp-Proxies") != ""
	}
	req.client.Device = ownCookie(w, r, auth.DeviceCookieName(req.https), req.https)
	scheme := "http://"
	if req.https {
		scheme = "https://"
	}
	req.origin = scheme + r.Host
	if from := r.Header.Get("Origin"); from != "" && from != req.origin {
		req.shared = true
	}
	return req
}

// ownCookie returns the value of a cookie that says who somebody is, or "" if the browser sends several of that name. Cookies don't
// belong to a port: a page of another program on localhost can plant one for a longer path, which browsers send first. Then nobody can
// tell which one is ours, so all of them are deleted, and signing in works again with the next request.
func ownCookie(w http.ResponseWriter, r *http.Request, name string, https bool) string {
	found := r.CookiesNamed(name)
	switch len(found) {
	case 0:
		return ""
	case 1:
		return found[0].Value
	}
	for _, path := range cookiePaths(r.URL.EscapedPath()) {
		gone := http.Cookie{Name: name, Path: path, HttpOnly: true, Secure: https, SameSite: http.SameSiteStrictMode, MaxAge: -1} //nolint:gosec // Secure follows the scheme, as for the session
		http.SetCookie(w, &gone)
		gone.Secure, gone.Partitioned = true, true // browsers keep these apart from the others
		http.SetCookie(w, &gone)
	}
	return ""
}

// maxCookiePaths is more than any route has.
const maxCookiePaths = 32

// cookiePaths lists the paths whose cookies a browser sends to this one.
func cookiePaths(path string) []string {
	out := []string{"/"}
	for i := 1; i < len(path) && len(out) < maxCookiePaths; i++ {
		if path[i] == '/' {
			out = append(out, path[:i], path[:i+1])
		}
	}
	if !strings.HasSuffix(path, "/") {
		out = append(out, path)
	}
	return out
}

// fromElsewhere reports whether a page of another origin made the browser send this. The panel itself, a typed address and programs, which
// send no such header, aren't meant. No page elsewhere has to open anything below /api: sign-ins, invitations and connected apps come
// back to pages of the UI.
func fromElsewhere(r *http.Request) bool {
	site := r.Header.Get("Sec-Fetch-Site")
	return site == "same-site" || site == "cross-site"
}

func (s *Server) context(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if fromElsewhere(r) {
			s.writeError(w, errElsewhere)
			return
		}
		req := newRequest(w, r)

		var err error
		if token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
			req.who, err = s.Auth.Bearer(r.Context(), token)
			if err == nil && (req.who == nil || req.who.ActorType() == "agent") { // agents use the MCP endpoint
				err = errSignIn
			}
		} else if session := ownCookie(w, r, auth.CookieName(req.https), req.https); session != "" {
			req.who, err = s.Auth.Session(r.Context(), session, req.client.IP)
			if err == nil && req.who != nil && r.Method != http.MethodGet && !equal(r.Header.Get("X-CSRF-Token"), req.who.Session.Csrf) {
				err = problem(http.StatusForbidden, "csrf", "The page is out of date. Reload it and try again.")
			}
		}
		if err != nil {
			s.writeError(w, err)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, req)))
	})
}

// enrollOps are open to a session that still has to set up its second factor.
var enrollOps = map[string]bool{"TotpBegin": true, "TotpConfirm": true, "PasskeyBegin": true, "PasskeyFinish": true}

// guard is the router of the generated code. It puts enter in front of every operation, so that nobody can make the
// panel read, decode or do anything their role doesn't allow, and no operation can be added without it.
type guard struct {
	*http.ServeMux
	s          *Server
	operations map[string]string // by route
}

func (s *Server) newGuard() guard {
	g := guard{ServeMux: http.NewServeMux(), s: s, operations: make(map[string]string, len(permissions))}
	for operation, p := range permissions {
		g.operations[p.Route] = operation
	}
	return g
}

func (g guard) HandleFunc(pattern string, next func(http.ResponseWriter, *http.Request)) {
	operation, known := g.operations[strings.Replace(pattern, " /api/", " /", 1)]
	g.ServeMux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		if !known {
			g.s.writeError(w, errDenied)
			return
		}
		release, err := g.s.enter(w, r, operation)
		if err != nil {
			g.s.writeError(w, err)
			return
		}
		defer release()
		next(w, r)
	})
}

// enter applies the permission table before the request's parameters and body are read.
func (s *Server) enter(w http.ResponseWriter, r *http.Request, operation string) (release func(), err error) {
	req, p := from(r.Context()), permissions[operation]
	if err := s.mayDo(r.Context(), req, r, operation, p); err != nil {
		return nil, err
	}
	if release, err = s.takeBody(w, r, p); err != nil {
		return nil, err
	}
	req.allowed = operation
	return release, nil
}

// unrecorded operations write, but only keep something going, happen with every key, concern only the own view or change nothing. Opening a terminal is recorded.
var unrecorded = map[string]bool{"WatchMetrics": true, "ReadAlerts": true, "WriteTerminal": true, "WriteConsole": true, "ShowStackModule": true, "SetSiteFavourite": true, "SetStackFavourite": true}

// record writes the audit entry after a handler ran.
func (s *Server) record(next apigen.StrictHandlerFunc, operation string) apigen.StrictHandlerFunc {
	return func(ctx context.Context, w http.ResponseWriter, r *http.Request, in any) (any, error) {
		req := from(ctx)
		if req.allowed != operation {
			return nil, errDenied
		}
		out, err := next(history.By(ctx, req.actor()), w, r, in)
		err = hideFromCustomer(ctx, s, err)
		if permissions[operation].Write && !unrecorded[operation] {
			s.audit(ctx, req, operation, err)
		}
		return out, err
	}
}

func (s *Server) mayDo(ctx context.Context, req *request, r *http.Request, operation string, p Permission) error {
	if p.Role != auth.RolePublic {
		switch {
		case req.who == nil:
			return errSignIn
		case req.who.Session != nil && req.who.Session.State != auth.StateFull && (req.who.Session.State != auth.StateEnroll || !enrollOps[operation]):
			return errSignIn
		case !p.openTo(req.who):
			return errDenied
		case req.who.Customer != nil && !s.customers.allow(req.who.User.Email, customerRequests):
			return problem(http.StatusTooManyRequests, "too_many", "Too many requests. Wait a minute.")
		case req.who.Token != nil && p.Write && req.who.Token.ReadOnly != 0:
			return problem(http.StatusForbidden, "read_only_token", "This token may only read.")
		}
	}
	if p.Feature != "" && !features.Enabled(ctx, s.Store, p.Feature) {
		return problem(http.StatusForbidden, "feature_off", "This feature is switched off. An owner can switch it on under Settings, Features.")
	}
	if p.Site && p.Role != auth.RolePublic {
		// Only the plain form of a number counts, so this check and the handler can't read two different sites.
		raw := r.PathValue("site_id")
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || strconv.FormatInt(id, 10) != raw || !req.who.CanSite(id) {
			return errNotFound
		}
		req.siteID = &id
	}
	if p.Reauth {
		if slices.Contains(alwaysConfirmed, operation) && !s.Auth.RecentlyConfirmed(req.who.Session) && req.who.Token == nil {
			return errReauth
		}
		if err := s.recentlyConfirmed(ctx, req.who); err != nil {
			return err
		}
	}
	if req.who != nil && req.who.Customer != nil && grows[operation] {
		return s.hasStorage(ctx, req.who.Customer, 0)
	}
	return nil
}

// alwaysConfirmed can give somebody lasting access, so an open browser alone is never enough, whatever the setting says.
var alwaysConfirmed = []string{
	"TotpDisable", "NewRecoveryCodes", "DeletePasskey", "CreateToken", "InviteUser", "UpdateUser", "DeleteUser", "ResetSecondFactor",
	"CreateAgent", "UpdateAgent", "CreateAgentToken", "ConnectAgent", "ChangeSSH",
	"StartDriveSignIn", "OpenDrive", "SetVpn", "AddVpnDevice", "DeleteVpnDevice",
}

// recentlyConfirmed is also for operations that need a confirmation only in some cases.
func (s *Server) recentlyConfirmed(ctx context.Context, p *auth.Principal) error {
	if s.mayAct(ctx, p.Session) {
		return nil
	}
	return s.surelyConfirmed(p)
}

// surelyConfirmed is for what alwaysConfirmed says, within an operation.
func (s *Server) surelyConfirmed(p *auth.Principal) error {
	switch {
	case s.Auth.RecentlyConfirmed(p.Session):
		return nil
	case p.Token != nil:
		return errBrowserOnly
	}
	return errReauth
}

// mayAct says whether a session may do risky things: its owner confirmed it a moment ago, or this server doesn't ask.
func (s *Server) mayAct(ctx context.Context, session *db.Session) bool {
	return s.Auth.RecentlyConfirmed(session) || (session != nil && s.asksNoConfirmation(ctx))
}

func (s *Server) asksNoConfirmation(ctx context.Context) bool {
	value, err := s.Store.Setting(ctx, jobs.SettingConfirmActions)
	return err == nil && value == "0"
}

// signIns are the operations whose failures somebody may look for later.
var signIns = []string{"Login", "LoginTotp", "LoginRecovery", "Setup"}

// auditFits keeps strangers from filling the disk, and from hiding failed sign-ins behind something else. What succeeded for an account
// is always recorded.
func (s *Server) auditFits(req *request, operation string, failure error) bool {
	if p := req.who; p != nil && (failure == nil || p.Session == nil || p.Session.State == auth.StateFull) {
		return true
	}
	budget := "others"
	var p *Problem
	refused := errors.As(failure, &p) && p.Status == http.StatusTooManyRequests // nothing was checked
	switch {
	case failure == nil || refused:
	case operation == "LoginPasskeyFinish": // has no limit for all strangers together, so it could hide guessed passwords
		budget = "passkeys"
	case slices.Contains(signIns, operation):
		budget = "sign-ins"
	}
	return s.audits.allow(budget, anonymousAudits)
}

// droppedAudits counts the entries that didn't fit, for one entry about them.
type droppedAudits struct {
	mu sync.Mutex
	n  int
}

// dropAudit writes the entry when the minute is over. Nothing runs without a flood.
func (s *Server) dropAudit() {
	s.dropped.mu.Lock()
	defer s.dropped.mu.Unlock()
	if s.dropped.n++; s.dropped.n == 1 {
		now := time.Now()
		time.AfterFunc(now.Truncate(time.Minute).Add(time.Minute).Sub(now), s.recordDropped)
	}
}

func (s *Server) recordDropped() {
	s.dropped.mu.Lock()
	n := s.dropped.n
	s.dropped.n = 0
	s.dropped.mu.Unlock()
	if n == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	e := db.AddAuditParams{At: time.Now().Unix(), ActorType: "system", Actor: "system", Action: "audit-entries-dropped", Detail: toJSON(map[string]int{"dropped": n}), Ok: 1}
	if err := s.Store.AddAudit(ctx, e); err != nil {
		s.Log.Error("audit", "action", e.Action, "dropped", n, "error", err)
	}
}

func (s *Server) audit(ctx context.Context, req *request, operation string, failure error) {
	if req.who == nil && operation == "Logout" {
		return // nobody was signed in
	}
	if !s.auditFits(req, operation, failure) {
		s.dropAudit()
		return
	}
	e := db.AddAuditParams{At: req.started.Unix(), ActorType: "system", Actor: "anonymous", Action: operation, Target: req.target, SiteID: req.siteID, Ip: req.client.IP, Ok: 1}
	if req.who != nil {
		e.ActorType, e.Actor, e.UserID = req.who.ActorType(), req.who.Name(), &req.who.User.ID
	}
	if failure != nil {
		e.Ok = 0
		if p, ok := errors.AsType[*Problem](failure); ok {
			req.detail["error"] = p.Code
		}
	}
	e.Detail = toJSON(req.detail)
	if err := s.Store.AddAudit(context.WithoutCancel(ctx), e); err != nil {
		s.Log.Error("audit", "action", operation, "error", err)
	}
}

func (s *Server) writeError(w http.ResponseWriter, err error) {
	var p *Problem
	if !errors.As(err, &p) {
		switch code := ops.ErrorCode(err); code {
		case "":
			if errors.Is(err, context.Canceled) {
				return
			}
			s.Log.Error("request", "error", err)
			p = &Problem{Status: http.StatusInternalServerError, Code: "internal", Message: "Something went wrong on the server. The details are in the panel's log."}
		case "invalid":
			p = &Problem{Status: http.StatusUnprocessableEntity, Code: code, Message: err.Error()}
		case "not_found":
			p = &Problem{Status: http.StatusNotFound, Code: code, Message: err.Error()}
		case "busy":
			p = &Problem{Status: http.StatusTooManyRequests, Code: "too_many", Message: "Many drives are in use right now. Try again in a moment."}
		case "conflict":
			p = &Problem{Status: http.StatusConflict, Code: code, Message: err.Error()}
		default:
			p = &Problem{Status: http.StatusBadGateway, Code: code, Message: err.Error()}
		}
	}
	body := apigen.Error{Code: p.Code, Message: p.Message, Field: some(p.Field)}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(p.Status)
	_ = json.NewEncoder(w).Encode(body)
}

// enqueue starts a job on behalf of the caller.
func (s *Server) enqueue(ctx context.Context, spec jobs.Spec) (apigen.JobRef, error) {
	id, err := s.enqueueIn(ctx, s.Store.Queries, spec)
	if err == nil {
		s.announce(ctx, id)
	}
	return apigen.JobRef{JobID: id}, err
}

// enqueueIn is enqueue inside a transaction; call announce after the commit.
func (s *Server) enqueueIn(ctx context.Context, q *db.Queries, spec jobs.Spec) (int64, error) {
	p := who(ctx)
	if p != nil && p.Customer != nil {
		if err := customerMayQueue(ctx, q, *p.Customer, spec.Kind); err != nil {
			return 0, err
		}
	}
	if p != nil {
		spec.UserID, spec.Actor = &p.User.ID, from(ctx).actor()
	} else if spec.Actor == "" {
		spec.Actor = "system"
	}
	return jobs.Enqueue(ctx, q, s.Box, spec)
}

// enqueueTx runs change in a transaction and announces the job it returns.
func (s *Server) enqueueTx(ctx context.Context, change func(q *db.Queries) (int64, error)) (apigen.JobRef, error) {
	var id int64
	err := s.Store.Tx(ctx, func(q *db.Queries) (err error) {
		id, err = change(q)
		return err
	})
	if err != nil {
		return apigen.JobRef{}, err
	}
	s.announce(ctx, id)
	return apigen.JobRef{JobID: id}, nil
}

func (s *Server) announce(ctx context.Context, id int64) {
	jobs.Wake()
	if job, err := s.Store.GetJob(ctx, id); err == nil {
		jobs.PublishJob(ctx, s.Store, job)
	}
}

// site loads a site; access was checked by authorize. Trashed sites count as missing unless allowed.
func (s *Server) site(ctx context.Context, id int64, trashed bool) (db.Site, error) {
	site, err := s.Store.GetSite(ctx, id)
	if err != nil {
		return site, notFoundOr(err)
	}
	if site.State == "trashed" && !trashed {
		return site, errNotFound
	}
	return site, nil
}
