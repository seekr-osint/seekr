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

	"github.com/go-chi/chi/v5"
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

const userKey ctxKey = 0

func currentUser(ctx context.Context) *store.User {
	u, _ := ctx.Value(userKey).(*store.User)
	return u
}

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

func (s *Server) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.Config.Auth.Enabled {
			next.ServeHTTP(w, r)
			return
		}
		u := s.sessionUser(r)
		if u == nil {
			writeError(w, http.StatusUnauthorized, "login required")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userKey, u)))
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
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteStrictMode})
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
	u := store.User{Username: strings.TrimSpace(c.Username), PasswordHash: string(hash)}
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
	writeJSON(w, http.StatusOK, us)
}

func (s *Server) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	if u, ok := s.createUser(w, r); ok {
		writeJSON(w, http.StatusCreated, u)
	}
}

func (s *Server) handleDeleteUser(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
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
	if s.Config.Auth.Enabled {
		n, _ := s.Store.CountUsers(ctx)
		info["needs_setup"] = n == 0
		if u := s.sessionUser(r); u != nil {
			info["user"] = u
		}
	}
	writeJSON(w, http.StatusOK, info)
}
