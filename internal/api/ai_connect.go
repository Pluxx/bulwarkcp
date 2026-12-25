package api

import (
	"cmp"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/netguard"
	"bulwarkcp/internal/policy"
	"bulwarkcp/internal/redact"
	"bulwarkcp/internal/secrets"
	"bulwarkcp/internal/store/db"
)

// An app gets into an agent through OAuth 2.1 as the Model Context Protocol asks for it: the app names itself by the
// address of its description, an owner signs in and picks the agent, and the app gets a short token that it renews.
const (
	mcpPath           = "/api/mcp"
	tokenPath         = "/api/oauth/token" //nolint:gosec // an address
	resourceMetadata  = "/.well-known/oauth-protected-resource"
	serverMetadata    = "/.well-known/oauth-authorization-server"
	authorizePath     = "/connect"
	codeLifetime      = 5 * time.Minute
	refreshLifetime   = 30 * 24 * time.Hour
	maxDescription    = 16 << 10
	descriptionTime   = 8 * time.Second
	tokenRequestLimit = 16 << 10
	tokensPerMinute   = 30
)

func (s *Server) connectRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET "+resourceMetadata, s.showResource)
	mux.HandleFunc("GET "+resourceMetadata+mcpPath, s.showResource)
	mux.HandleFunc("GET "+serverMetadata, s.showAuthorizationServer)
	mux.HandleFunc("POST "+tokenPath, s.issueToken)
}

func (s *Server) writeMetadata(w http.ResponseWriter, r *http.Request, content func(origin string) map[string]any) {
	if !features.Enabled(r.Context(), s.Store, "agents") {
		s.writeError(w, errNotFound)
		return
	}
	writePlain(w, http.StatusOK, content(newRequest(w, r).origin))
}

func writePlain(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) showResource(w http.ResponseWriter, r *http.Request) {
	s.writeMetadata(w, r, func(origin string) map[string]any {
		return map[string]any{"resource": origin + mcpPath, "authorization_servers": []string{origin}, "bearer_methods_supported": []string{"header"}, "resource_name": "BulwarkCP"}
	})
}

func (s *Server) showAuthorizationServer(w http.ResponseWriter, r *http.Request) {
	s.writeMetadata(w, r, func(origin string) map[string]any {
		return map[string]any{
			"issuer": origin, "authorization_endpoint": origin + authorizePath, "token_endpoint": origin + tokenPath,
			"response_types_supported": []string{"code"}, "grant_types_supported": []string{"authorization_code", "refresh_token"},
			"code_challenge_methods_supported": []string{"S256"}, "token_endpoint_auth_methods_supported": []string{"none"},
			"client_id_metadata_document_supported": true, "authorization_response_iss_parameter_supported": true,
		}
	})
}

// clientDescription is what an app says about itself. Only the addresses are proof of anything.
type clientDescription struct {
	ClientID     string   `json:"client_id"`
	Name         string   `json:"client_name"`
	RedirectURIs []string `json:"redirect_uris"`
	AuthMethod   string   `json:"token_endpoint_auth_method"`
}

var errClient = badInput("client_id", "This app can't be connected: its description can't be read or doesn't fit the request.")

func checkClientID(id string) error {
	u, err := url.Parse(id)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Fragment != "" || u.Path == "" || u.Path == "/" || strings.Contains(u.Path, "/.") {
		return errClient
	}
	return netguard.CheckURL(u)
}

func (s *Server) describeClient(ctx context.Context, id string) (d clientDescription, err error) {
	if err := checkClientID(id); err != nil {
		return d, errClient
	}
	ctx, cancel := context.WithTimeout(ctx, descriptionTime)
	defer cancel()
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, id, nil)
	if err != nil {
		return d, errClient
	}
	r.Header.Set("Accept", "application/json")
	client := s.ai.fetch
	if client == nil {
		client = netguard.Client(netguard.Dialer{Timeout: descriptionTime, Ports: []uint16{443}}, 0)
	}
	res, err := client.Do(r)
	if err != nil {
		return d, errClient
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxDescription+1))
	if err != nil || res.StatusCode != http.StatusOK || len(raw) > maxDescription || json.Unmarshal(raw, &d) != nil || d.ClientID != id {
		return d, errClient
	}
	if d.AuthMethod != "" && d.AuthMethod != "none" { // it would expect a secret that nobody exchanged
		return d, errClient
	}
	d.Name = clipText(strings.Join(strings.Fields(redact.Clean(d.Name)), " "), 60)
	return d, nil
}

// checkRedirect allows https and the person's own computer. There, the app may pick any free port.
func checkRedirect(d clientDescription, wanted string) error {
	u, err := url.Parse(wanted)
	if err != nil || u.User != nil || u.Fragment != "" || u.Host == "" {
		return errClient
	}
	if u.Scheme == "https" && slices.Contains(d.RedirectURIs, wanted) {
		return nil
	}
	if u.Scheme != "http" || !loopback(u.Hostname()) {
		return errClient
	}
	for _, known := range d.RedirectURIs {
		k, err := url.Parse(known)
		if err == nil && k.Scheme == "http" && k.Hostname() == u.Hostname() && k.Path == u.Path && k.RawQuery == u.RawQuery {
			return nil
		}
	}
	return errClient
}

func loopback(host string) bool {
	ip, err := netip.ParseAddr(host)
	return host == "localhost" || err == nil && ip.IsLoopback()
}

var challengeForm = regexp.MustCompile(`\A[A-Za-z0-9_-]{43}\z`)

func (s *Server) checkConnect(ctx context.Context, b *apigen.ConnectRequest) (clientDescription, error) {
	if !challengeForm.MatchString(b.CodeChallenge) {
		return clientDescription{}, errClient
	}
	if b.Resource != "" && strings.TrimSuffix(b.Resource, "/") != from(ctx).origin+mcpPath {
		return clientDescription{}, badInput("resource", "The app asked for access to something else than this panel.")
	}
	if !s.ai.limit.allow("connect", tokensPerMinute) {
		return clientDescription{}, problem(http.StatusTooManyRequests, "rate_limited", "Too many requests. Wait a minute.")
	}
	d, err := s.describeClient(ctx, b.ClientID)
	if err != nil {
		return d, err
	}
	return d, checkRedirect(d, b.RedirectURI)
}

// CheckConnect says who asks, before the owner decides.
func (s *Server) CheckConnect(ctx context.Context, in apigen.CheckConnectRequestObject) (apigen.CheckConnectResponseObject, error) {
	d, err := s.checkConnect(ctx, in.Body)
	if err != nil {
		return nil, err
	}
	id, _ := url.Parse(in.Body.ClientID)
	back, _ := url.Parse(in.Body.RedirectURI)
	return apigen.CheckConnect200JSONResponse{Name: d.Name, Host: id.Hostname(), ReturnsTo: back.Hostname(), Local: loopback(back.Hostname())}, nil
}

// ConnectAgent lets the app in and says where the browser has to go. It replaces every earlier way into the agent.
func (s *Server) ConnectAgent(ctx context.Context, in apigen.ConnectAgentRequestObject) (apigen.ConnectAgentResponseObject, error) {
	if who(ctx).Session == nil {
		return nil, problem(http.StatusForbidden, "browser_only", "This action needs a person signed in to the panel.")
	}
	agent, _, err := s.agentReady(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	d, err := s.checkConnect(ctx, in.Body)
	if err != nil {
		return nil, err
	}
	code, now := secrets.Token(), time.Now()
	err = s.Store.Tx(ctx, func(q *db.Queries) error {
		if err := q.DeleteAgentTokens(ctx, &agent.ID); err != nil {
			return err
		}
		if err := q.DeleteAgentConnections(ctx, &agent.ID); err != nil {
			return err
		}
		return q.CreateAgentConnection(ctx, db.CreateAgentConnectionParams{
			AgentID: agent.ID, UserID: agent.OwnerID, ClientID: in.Body.ClientID, ClientName: d.Name, RedirectUri: in.Body.RedirectURI,
			Resource: from(ctx).origin + mcpPath, Challenge: in.Body.CodeChallenge, CodeHash: hashOf(code), CodeExpiresAt: now.Add(codeLifetime).Unix(), CreatedAt: now.Unix(),
		})
	})
	if err != nil {
		return nil, err
	}
	note(ctx, "agent", agent.Name)
	note(ctx, "app", in.Body.ClientID)
	back, err := url.Parse(in.Body.RedirectURI)
	if err != nil {
		return nil, err
	}
	query := back.Query()
	query.Set("code", code)
	query.Set("iss", from(ctx).origin)
	if in.Body.State != "" {
		query.Set("state", in.Body.State)
	}
	back.RawQuery = query.Encode()
	return apigen.ConnectAgent200JSONResponse{Redirect: back.String()}, nil
}

func hashOf(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

// issueToken is the token endpoint. Its answers and errors have the form of OAuth, not of this API.
func (s *Server) issueToken(w http.ResponseWriter, r *http.Request) {
	refuse := func(status int, code string) { writePlain(w, status, map[string]string{"error": code}) }
	ctx := r.Context()
	if !features.Enabled(ctx, s.Store, "agents") {
		s.writeError(w, errNotFound)
		return
	}
	if !s.ai.tokens.allow(newRequest(w, r).client.IP, tokensPerMinute) {
		refuse(http.StatusTooManyRequests, "temporarily_unavailable")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, tokenRequestLimit)
	if err := r.ParseForm(); err != nil {
		refuse(http.StatusBadRequest, "invalid_request")
		return
	}
	form := r.PostForm
	var row db.AgentConnection
	var err error
	switch form.Get("grant_type") {
	case "authorization_code":
		row, err = s.redeemCode(ctx, form)
	case "refresh_token":
		row, err = s.redeemRefresh(ctx, form)
	default:
		refuse(http.StatusBadRequest, "unsupported_grant_type")
		return
	}
	var out map[string]any
	if err == nil {
		out, err = s.connectionTokens(ctx, row)
	}
	var p *Problem
	switch {
	case errors.Is(err, errGrant), errors.As(err, &p):
		refuse(http.StatusBadRequest, "invalid_grant")
	case err != nil:
		s.Log.Error("token for an app", "error", err)
		refuse(http.StatusInternalServerError, "server_error")
	default:
		writePlain(w, http.StatusOK, out)
	}
}

var errGrant = errors.New("invalid grant")

func grantOr(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return errGrant
	}
	return err
}

// redeemCode uses up the code before it checks the rest, so that nobody can try twice.
func (s *Server) redeemCode(ctx context.Context, form url.Values) (db.AgentConnection, error) {
	code, verifier := form.Get("code"), form.Get("code_verifier")
	if code == "" || len(verifier) < 43 || len(verifier) > 128 {
		return db.AgentConnection{}, errGrant
	}
	row, err := s.Store.UseConnectionCode(ctx, hashOf(code))
	if err != nil {
		return row, grantOr(err)
	}
	sum := sha256.Sum256([]byte(verifier))
	proof := base64.RawURLEncoding.EncodeToString(sum[:])
	resource := strings.TrimSuffix(form.Get("resource"), "/")
	if row.CodeExpiresAt <= time.Now().Unix() || subtle.ConstantTimeCompare([]byte(proof), []byte(row.Challenge)) != 1 ||
		form.Get("client_id") != row.ClientID || form.Get("redirect_uri") != row.RedirectUri || resource != "" && resource != row.Resource {
		return row, cmp.Or(s.Store.DeleteAgentConnections(ctx, &row.AgentID), errGrant)
	}
	return row, nil
}

// redeemRefresh accepts each refresh token once. If an old one comes back, somebody has a copy: then nobody gets in.
func (s *Server) redeemRefresh(ctx context.Context, form url.Values) (db.AgentConnection, error) {
	token := form.Get("refresh_token")
	if token == "" {
		return db.AgentConnection{}, errGrant
	}
	row, err := s.Store.UseConnectionRefresh(ctx, hashOf(token))
	if errors.Is(err, sql.ErrNoRows) {
		stolen, err := s.Store.ConnectionByUsedRefresh(ctx, hashOf(token))
		if err != nil {
			return row, grantOr(err)
		}
		return row, cmp.Or(s.disconnect(ctx, stolen.AgentID), errGrant)
	}
	if err != nil {
		return row, err
	}
	if row.ExpiresAt <= time.Now().Unix() || form.Get("client_id") != row.ClientID {
		return row, cmp.Or(s.disconnect(ctx, row.AgentID), errGrant)
	}
	return row, nil
}

func (s *Server) disconnect(ctx context.Context, agentID int64) error {
	return s.Store.Tx(ctx, func(q *db.Queries) error {
		return errors.Join(q.DeleteAgentTokens(ctx, &agentID), q.DeleteAgentConnections(ctx, &agentID))
	})
}

func (s *Server) connectionTokens(ctx context.Context, row db.AgentConnection) (map[string]any, error) {
	agent, p, err := s.agentReady(ctx, row.AgentID)
	if err != nil {
		return nil, err
	}
	lifetime := min(time.Duration(p.TokenMinutes)*time.Minute, time.Hour) // it can renew it, so it needs no longer one
	refresh, token := secrets.Token(), ""
	err = s.Store.Tx(ctx, func(q *db.Queries) error {
		n, err := q.SetConnectionRefresh(ctx, db.SetConnectionRefreshParams{
			RefreshHash: hashOf(refresh), ExpiresAt: time.Now().Add(refreshLifetime).Unix(), AgentID: agent.ID, Challenge: row.Challenge,
		})
		if err == nil && n == 0 {
			err = errGrant
		}
		if err != nil {
			return err
		}
		if err := q.DeleteAgentTokens(ctx, &agent.ID); err != nil {
			return err
		}
		_, token, err = s.Auth.NewAPITokenIn(ctx, q, agent.OwnerID, &agent.ID, agent.Name, false, lifetime)
		return err
	})
	return map[string]any{"access_token": token, "token_type": "Bearer", "expires_in": int(lifetime.Seconds()), "refresh_token": refresh}, err
}

// agentReady finds an agent that may get a token now.
func (s *Server) agentReady(ctx context.Context, id int64) (db.AiAgent, policy.Policy, error) {
	agent, err := s.Store.GetAgent(ctx, id)
	if err != nil {
		return agent, policy.Policy{}, notFoundOr(err)
	}
	p, err := policy.Parse(agent.Policy)
	switch {
	case err != nil:
		return agent, p, err
	case agent.Paused != 0 || agentsPaused(ctx, s.Store):
		return agent, p, problem(http.StatusConflict, "agent_paused", "This agent is paused. Resume it first.")
	case p.Expired(time.Now()):
		return agent, p, problem(http.StatusConflict, "expired", "The policy of this agent has expired. Change it first.")
	}
	return agent, p, nil
}

// DisconnectAgent takes away every token of the agent, and the connected app.
func (s *Server) DisconnectAgent(ctx context.Context, in apigen.DisconnectAgentRequestObject) (apigen.DisconnectAgentResponseObject, error) {
	if _, err := s.Store.GetAgent(ctx, in.ID); err != nil {
		return nil, notFoundOr(err)
	}
	return apigen.DisconnectAgent204Response{}, s.disconnect(ctx, in.ID)
}
