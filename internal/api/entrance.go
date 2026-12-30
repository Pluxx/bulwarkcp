package api

import (
	"context"
	"net/http"
	"regexp"
	"strings"

	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/entrance"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
)

// nginx answers this page itself with its own 404, so nothing tells it from an empty server. Only an nginx config from before an
// update asks the panel for it.
const (
	nothingPage = "/bulwarkcp-nothing-here"
	nothingHere = "<html>\r\n<head><title>404 Not Found</title></head>\r\n<body>\r\n<center><h1>404 Not Found</h1></center>\r\n<hr><center>nginx</center>\r\n</body>\r\n</html>\r\n"
)

func answerNothing(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html")
	if r.URL.Path != nothingPage {
		w.Header().Set("X-Accel-Redirect", nothingPage)
	}
	w.WriteHeader(http.StatusNotFound)
	_, _ = w.Write([]byte(nothingHere))
}

// hidden shows the panel only to browsers that came through the secret address, if there is one. The SSH tunnel and programs of this
// server aren't asked, so nobody can lock themselves out.
func (s *Server) hidden(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !throughNginx(r) {
			next.ServeHTTP(w, r)
			return
		}
		secret, err := entrance.Load(r.Context(), s.Store, s.Box)
		if err != nil {
			s.Log.Error("secret address of the panel", "error", err)
			answerNothing(w, r)
			return
		}
		if secret == "" {
			next.ServeHTTP(w, r)
			return
		}
		if page, ok := entrance.Inside(r, secret); ok {
			http.SetCookie(w, entrance.Cookie(secret))
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Referrer-Policy", "no-referrer")
			w.Header().Set("Location", page) // the browser keeps the part behind "#", such as the token of an invitation
			w.WriteHeader(http.StatusSeeOther)
			return
		}
		known := entrance.Known(r, secret)
		if known && r.Method == http.MethodGet && r.URL.Path == "/api/session" { // each page load, so that it never runs out in use
			http.SetCookie(w, entrance.Cookie(secret))
		}
		if known || s.isProgram(r) {
			next.ServeHTTP(w, r)
			return
		}
		answerNothing(w, r)
	})
}

// throughNginx: it always says whose request it forwards. The updater uses the same socket and doesn't.
func throughNginx(r *http.Request) bool {
	trusted, _ := r.Context().Value(trustKey{}).(bool)
	return trusted && r.Header.Get("X-Real-IP") != ""
}

var hookPath = regexp.MustCompile(`^/api/hooks/\d+$`)

// isProgram lets those in that can't open a page first: webhooks, which prove themselves, AI apps while agents are allowed, and scripts
// with a valid token.
func (s *Server) isProgram(r *http.Request) bool {
	switch path := r.URL.Path; {
	case hookPath.MatchString(path): // nothing else below it, or "/api/hooks/../login" would tell strangers of the panel
		return r.Method == http.MethodPost
	case path == mcpPath, path == tokenPath, path == serverMetadata, path == resourceMetadata, path == resourceMetadata+mcpPath:
		return features.Enabled(r.Context(), s.Store, "agents")
	case strings.HasPrefix(path, "/api/"):
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok {
			return false
		}
		p, err := s.Auth.Bearer(r.Context(), token)
		return err == nil && p != nil
	}
	return false
}

func (s *Server) entranceNow(ctx context.Context, secret string) (out apigen.Entrance, err error) {
	name, err := s.Store.Setting(ctx, jobs.SettingHostname)
	if err != nil || secret == "" {
		return out, err
	}
	out.Enabled, out.Path = true, new("/"+secret)
	if name != "" {
		out.URL = new(entrance.Address(jobs.PanelURL(name), secret))
	}
	return out, nil
}

func (s *Server) GetEntrance(ctx context.Context, _ apigen.GetEntranceRequestObject) (apigen.GetEntranceResponseObject, error) {
	secret, err := entrance.Load(ctx, s.Store, s.Box)
	if err != nil {
		return nil, err
	}
	out, err := s.entranceNow(ctx, secret)
	return apigen.GetEntrance200JSONResponse(out), err
}

func (s *Server) SetEntrance(ctx context.Context, in apigen.SetEntranceRequestObject) (apigen.SetEntranceResponseObject, error) {
	if !s.Auth.RecentlyConfirmed(who(ctx).Session) { // who gets in is never decided by an open browser alone
		return nil, errReauth
	}
	note(ctx, "enabled", in.Body.Enabled)
	secret := ""
	err := s.Store.Tx(ctx, func(q *db.Queries) (err error) {
		st := &store.Store{Queries: q}
		if !in.Body.Enabled {
			return entrance.Close(ctx, st)
		}
		if !deref(in.Body.Renew) {
			if secret, err = entrance.Load(ctx, st, s.Box); err != nil || secret != "" {
				return err
			}
		}
		secret, err = entrance.Renew(ctx, st, s.Box)
		return err
	})
	if err != nil {
		return nil, err
	}
	if req := from(ctx); secret != "" && req.proxied {
		http.SetCookie(req.w, entrance.Cookie(secret))
	}
	out, err := s.entranceNow(ctx, secret)
	return apigen.SetEntrance200JSONResponse(out), err
}

// inviteBase is where somebody without an account can open the panel.
func (s *Server) inviteBase(ctx context.Context) (string, error) {
	req := from(ctx)
	if !req.proxied {
		return req.origin, nil
	}
	secret, err := entrance.Load(ctx, s.Store, s.Box)
	return entrance.Address(req.origin, secret), err
}
