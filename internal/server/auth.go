package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/seekr-osint/seekr/internal/store"
)

const sessionCookie = "seekr_session"
const sessionTTL = 30 * 24 * time.Hour

var (
	dummyOnce sync.Once
	dummyHash []byte
)

type ctxKey int

const actorKey ctxKey = 0

// Actor is who performs a request: a logged-in user, an API token or an
// in-process caller such as the MCP server or the scheduler.
type Actor struct {
	User *store.User
	// Name is shown in the audit log: a username, a token name, "system".
	Name string
	// Via is web, api, mcp or system.
	Via string
	// Scope is store.ScopeRead or store.ScopeWrite.
	Scope string
	// Admin may manage users, configuration and the audit log.
	Admin bool
	// Access restricts members-only cases; nil means unrestricted.
	Access *store.Access
}

func actorFrom(ctx context.Context) *Actor {
	a, _ := ctx.Value(actorKey).(*Actor)
	if a == nil {
		return &Actor{Name: "local", Via: "web", Scope: store.ScopeWrite, Admin: true}
	}
	return a
}

// WithActor returns a context carrying a for in-process requests.
func WithActor(ctx context.Context, a *Actor) context.Context {
	return store.WithAuthor(context.WithValue(ctx, actorKey, a), a.Name)
}

func currentUser(ctx context.Context) *store.User { return actorFrom(ctx).User }

func (s *Server) sessionUser(r *http.Request) *store.User {
	c, err := r.Cookie(sessionCookie)
	if err != nil || c.Value == "" {
		return nil
	}
	u, err := s.Store.SessionUser(r.Context(), c.Value)
	if err != nil {
		return nil
	}
	return &u
}

func bearerToken(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if len(h) > 7 && strings.EqualFold(h[:7], "bearer ") {
		return strings.TrimSpace(h[7:])
	}
	return ""
}

// actorForUser builds the actor of a logged-in user.
func (s *Server) actorForUser(ctx context.Context, u *store.User, via string) (*Actor, error) {
	a := &Actor{User: u, Name: u.Username, Via: via, Scope: store.ScopeWrite, Admin: u.Role != store.RoleMember}
	if !a.Admin {
		acc, err := s.Store.AccessFor(ctx, u.ID)
		if err != nil {
			return nil, err
		}
		a.Access = acc
	}
	return a, nil
}

// authenticate resolves the actor of a request, or nil when it may not proceed.
func (s *Server) authenticate(r *http.Request) (*Actor, int, string) {
	ctx := r.Context()
	if a, ok := ctx.Value(actorKey).(*Actor); ok && a != nil {
		return a, 0, ""
	}
	if tok := bearerToken(r); tok != "" {
		t, err := s.Store.TokenBySecret(ctx, tok)
		if err != nil {
			return nil, http.StatusUnauthorized, "invalid API token"
		}
		a := &Actor{Name: "token:" + t.Name, Via: "api", Scope: t.Scope, Admin: true}
		if t.UserID != "" {
			u, err := s.Store.GetUser(ctx, t.UserID)
			if err != nil {
				return nil, http.StatusUnauthorized, "invalid API token"
			}
			ua, err := s.actorForUser(ctx, &u, "api")
			if err != nil {
				return nil, http.StatusInternalServerError, "internal error"
			}
			ua.Name, ua.Scope = u.Username+" (token "+t.Name+")", t.Scope
			a = ua
		}
		return a, 0, ""
	}
	if !s.Config.Auth.Enabled {
		return &Actor{Name: "local", Via: "web", Scope: store.ScopeWrite, Admin: true}, 0, ""
	}
	u := s.sessionUser(r)
	if u == nil {
		return nil, http.StatusUnauthorized, "login required"
	}
	a, err := s.actorForUser(ctx, u, "web")
	if err != nil {
		return nil, http.StatusInternalServerError, "internal error"
	}
	return a, 0, ""
}

// readScopeAllowed reports whether a read-only token may make the request:
// reading data and running stand-alone lookups, but no changes.
func readScopeAllowed(r *http.Request) bool {
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		return true
	}
	p := strings.TrimPrefix(r.URL.Path, "/api")
	if strings.HasPrefix(p, "/external/") {
		// Running and canceling tools are lookups; saving results is a write.
		return !strings.HasSuffix(p, "/save")
	}
	return strings.HasPrefix(p, "/tools/") || p == "/mcp"
}

func (s *Server) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a, status, msg := s.authenticate(r)
		if a == nil {
			writeError(w, status, msg)
			return
		}
		if a.Scope != store.ScopeWrite && !readScopeAllowed(r) {
			writeError(w, http.StatusForbidden, "this API token is read-only")
			return
		}
		next.ServeHTTP(w, r.WithContext(WithActor(r.Context(), a)))
	})
}

// requireAdmin restricts a route to admins.
func requireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !actorFrom(r.Context()).Admin {
			writeError(w, http.StatusForbidden, "admins only")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func newToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

func (s *Server) startSession(w http.ResponseWriter, r *http.Request, u store.User) error {
	tok := newToken()
	exp := time.Now().Add(sessionTTL)
	if err := s.Store.CreateSession(r.Context(), tok, u.ID, exp); err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: tok, Path: "/", Expires: exp,
		HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: r.TLS != nil,
	})
	return nil
}

type credentials struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Role     string `json:"role"`
}

func validCredentials(c credentials) error {
	if strings.TrimSpace(c.Username) == "" || len(c.Username) > 64 {
		return errors.New("username must be 1-64 characters")
	}
	if len(c.Password) < 8 {
		return errors.New("password must be at least 8 characters")
	}
	if len(c.Password) > 72 {
		return errors.New("password must be at most 72 characters")
	}
	return nil
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var c credentials
	if !readJSON(w, r, &c) {
		return
	}
	u, err := s.Store.GetUserByName(r.Context(), strings.TrimSpace(c.Username))
	if err != nil || bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(c.Password)) != nil {
		// Constant work for unknown users.
		if err != nil {
			dummyOnce.Do(func() { dummyHash, _ = bcrypt.GenerateFromPassword([]byte("dummy password"), bcrypt.DefaultCost) })
			bcrypt.CompareHashAndPassword(dummyHash, []byte(c.Password))
		}
		writeError(w, http.StatusUnauthorized, "invalid username or password")
		return
	}
	if t, err := s.Store.GetTOTP(r.Context(), u.ID); err == nil && t.Enabled {
		// The password is right; the second factor finishes the sign-in.
		writeJSON(w, http.StatusOK, map[string]any{"two_factor_required": true, "challenge": s.challenges.add(u.ID)})
		return
	}
	if err := s.startSession(w, r, u); err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, u)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		s.Store.DeleteSession(r.Context(), c.Value)
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: r.TLS != nil})
	w.WriteHeader(http.StatusNoContent)
}

// handleSetup creates the first user; only allowed while no user exists.
func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) {
	n, err := s.Store.CountUsers(r.Context())
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	if n > 0 {
		writeError(w, http.StatusConflict, "setup already done")
		return
	}
	u, ok := s.createUser(w, r)
	if !ok {
		return
	}
	if u.Role != store.RoleAdmin {
		s.Store.SetUserRole(r.Context(), u.ID, store.RoleAdmin)
		u.Role = store.RoleAdmin
	}
	if err := s.startSession(w, r, u); err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, u)
}

func (s *Server) createUser(w http.ResponseWriter, r *http.Request) (store.User, bool) {
	var c credentials
	if !readJSON(w, r, &c) {
		return store.User{}, false
	}
	if err := validCredentials(c); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return store.User{}, false
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(c.Password), bcrypt.DefaultCost)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return store.User{}, false
	}
	u := store.User{Username: strings.TrimSpace(c.Username), PasswordHash: string(hash), Role: c.Role}
	if err := s.Store.CreateUser(r.Context(), &u); err != nil {
		s.writeStoreError(w, err)
		return store.User{}, false
	}
	return u, true
}

func (s *Server) handleListUsers(w http.ResponseWriter, r *http.Request) {
	us, err := s.Store.ListUsers(r.Context())
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	on, err := s.Store.TOTPUsers(r.Context())
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	for i := range us {
		us[i].TwoFactor = on[us[i].ID]
	}
	writeJSON(w, http.StatusOK, us)
}

func (s *Server) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	if u, ok := s.createUser(w, r); ok {
		writeJSON(w, http.StatusCreated, u)
	}
}

func (s *Server) handleDeleteUser(w http.ResponseWriter, r *http.Request) {
	id := urlParam(r, "id")
	if cu := currentUser(r.Context()); cu != nil && cu.ID == id {
		writeError(w, http.StatusBadRequest, "you cannot delete your own account")
		return
	}
	if err := s.Store.DeleteUser(r.Context(), id); err != nil {
		s.writeStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	cu := currentUser(r.Context())
	if cu == nil {
		writeError(w, http.StatusBadRequest, "authentication is disabled")
		return
	}
	var body struct {
		Current string `json:"current"`
		New     string `json:"new"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if bcrypt.CompareHashAndPassword([]byte(cu.PasswordHash), []byte(body.Current)) != nil {
		writeError(w, http.StatusForbidden, "current password is wrong")
		return
	}
	if err := validCredentials(credentials{Username: cu.Username, Password: body.New}); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	hash, _ := bcrypt.GenerateFromPassword([]byte(body.New), bcrypt.DefaultCost)
	if err := s.Store.UpdateUserPassword(r.Context(), cu.ID, string(hash)); err != nil {
		s.writeStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleInfo(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	schema, _ := s.Store.SchemaVersion(ctx)
	info := map[string]any{
		"version":        s.Version,
		"schema_version": schema,
		"auth_enabled":   s.Config.Auth.Enabled,
		"item_kinds":     store.ItemKinds,
		"relation_types": store.RelationTypes,
	}
	if cfg := s.oidcSettings(ctx); cfg.usable() {
		info["sso"] = map[string]any{"name": cfg.Name}
	}
	if s.Config.Auth.Enabled {
		n, _ := s.Store.CountUsers(ctx)
		info["needs_setup"] = n == 0
		if u := s.sessionUser(r); u != nil {
			info["user"] = u
			info["admin"] = u.Role != store.RoleMember
		}
	} else {
		info["admin"] = true
	}
	if !s.Config.Auth.Enabled || info["user"] != nil {
		info["unread_alerts"] = s.Store.CountUnreadAlerts(ctx)
	}
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) handleSetUserRole(w http.ResponseWriter, r *http.Request) {
	id := urlParam(r, "id")
	var body struct {
		Role string `json:"role"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if cu := currentUser(r.Context()); cu != nil && cu.ID == id && body.Role != store.RoleAdmin {
		writeError(w, http.StatusBadRequest, "you cannot remove your own admin role")
		return
	}
	if err := s.Store.SetUserRole(r.Context(), id, body.Role); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			s.writeStoreError(w, err)
		} else {
			writeError(w, http.StatusBadRequest, err.Error())
		}
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- API tokens ---------------------------------------------------------------

func (s *Server) handleListTokens(w http.ResponseWriter, r *http.Request) {
	a := actorFrom(r.Context())
	uid := ""
	if !a.Admin && a.User != nil {
		uid = a.User.ID
	}
	ts, err := s.Store.ListAPITokens(r.Context(), uid)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ts)
}

func (s *Server) handleCreateToken(w http.ResponseWriter, r *http.Request) {
	a := actorFrom(r.Context())
	if a.Via != "web" {
		writeError(w, http.StatusForbidden, "tokens can only be created in the web interface")
		return
	}
	var body struct {
		Name  string `json:"name"`
		Scope string `json:"scope"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	body.Name = strings.TrimSpace(body.Name)
	if body.Name == "" || len(body.Name) > 80 {
		writeError(w, http.StatusBadRequest, "name must be 1-80 characters")
		return
	}
	t := store.APIToken{Name: body.Name, Scope: body.Scope}
	if a.User != nil {
		t.UserID = a.User.ID
	}
	secret := "seekr_" + newToken()
	if err := s.Store.CreateAPIToken(r.Context(), &t, secret); err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"token": t, "secret": secret})
}

func (s *Server) handleDeleteToken(w http.ResponseWriter, r *http.Request) {
	a := actorFrom(r.Context())
	t, err := s.Store.GetAPIToken(r.Context(), urlParam(r, "id"))
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	if !a.Admin && (a.User == nil || t.UserID != a.User.ID) {
		writeError(w, http.StatusForbidden, "not your token")
		return
	}
	if err := s.Store.DeleteAPIToken(r.Context(), t.ID); err != nil {
		s.writeStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleAdminSetPassword sets a new password for another user, for someone
// who forgot theirs. Their sessions end, so the new password is needed everywhere.
func (s *Server) handleAdminSetPassword(w http.ResponseWriter, r *http.Request) {
	id := urlParam(r, "id")
	u, err := s.Store.GetUser(r.Context(), id)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	var body struct {
		Password string `json:"password"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if err := validCredentials(credentials{Username: u.Username, Password: body.Password}); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	hash, _ := bcrypt.GenerateFromPassword([]byte(body.Password), bcrypt.DefaultCost)
	if err := s.Store.UpdateUserPassword(r.Context(), id, string(hash)); err != nil {
		s.writeStoreError(w, err)
		return
	}
	if err := s.Store.DeleteUserSessions(r.Context(), id); err != nil {
		s.writeStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
