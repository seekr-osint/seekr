// Package server implements seekr's HTTP API and serves the web interface.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/seekr-osint/seekr/internal/config"
	"github.com/seekr-osint/seekr/internal/scan/accounts"
	"github.com/seekr-osint/seekr/internal/scan/email"
	"github.com/seekr-osint/seekr/internal/scan/httpx"
	"github.com/seekr-osint/seekr/internal/scan/netintel"
	"github.com/seekr-osint/seekr/internal/scan/tools"
	"github.com/seekr-osint/seekr/internal/store"
)

// Server holds the application state.
type Server struct {
	Store   *store.Store
	Config  config.Config
	Version string
	// Frontend is the built web interface (index.html at its root). May be nil.
	Frontend fs.FS
	// ServicesFile is the path of the user's custom services.json.
	ServicesFile string
	Log          *slog.Logger

	HTTP     *httpx.Client
	Net      *netintel.Client
	Search   *tools.Search
	Telegram *tools.Telegram
	Wayback  *tools.Wayback
	TempMail *tools.TempMail

	builtin   *accounts.Registry
	mu        sync.RWMutex
	registry  *accounts.Registry
	customErr string
}

// New builds a server from config.
func New(st *store.Store, cfg config.Config, version string, frontend fs.FS) (*Server, error) {
	hc, err := httpx.New(httpx.Options{
		Timeout:   time.Duration(cfg.Scan.TimeoutSeconds) * time.Second,
		Proxy:     cfg.Scan.Proxy,
		UserAgent: cfg.Scan.UserAgent,
	})
	if err != nil {
		return nil, err
	}
	builtin, err := accounts.Builtin()
	if err != nil {
		return nil, err
	}
	s := &Server{
		Store: st, Config: cfg, Version: version, Frontend: frontend,
		Log:      slog.Default(),
		HTTP:     hc,
		Net:      &netintel.Client{HTTP: hc},
		Search:   &tools.Search{HTTP: hc},
		Telegram: &tools.Telegram{HTTP: hc},
		Wayback:  &tools.Wayback{HTTP: hc},
		TempMail: &tools.TempMail{HTTP: hc},
		builtin:  builtin,
		registry: builtin,
	}
	if dir, err := config.Dir(); err == nil {
		s.ServicesFile = filepath.Join(dir, "services.json")
	}
	s.loadCustomServices()
	return s, nil
}

// loadCustomServices merges the user's services.json into the registry.
func (s *Server) loadCustomServices() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.registry, s.customErr = s.builtin, ""
	if s.ServicesFile == "" {
		return
	}
	b, err := os.ReadFile(s.ServicesFile)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err != nil {
		s.customErr = err.Error()
		return
	}
	custom, err := accounts.Parse(b, true)
	if err != nil {
		s.customErr = err.Error()
		s.Log.Warn("ignoring invalid custom services", "file", s.ServicesFile, "err", err)
		return
	}
	s.registry = s.builtin.Merge(custom)
}

func (s *Server) services() *accounts.Registry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.registry
}

func (s *Server) scanner() *accounts.Scanner {
	return &accounts.Scanner{Client: s.HTTP, Workers: s.Config.Scan.Workers}
}

func (s *Server) githubToken(ctx context.Context) string {
	return s.Store.GetSetting(ctx, "github_token", "")
}

func (s *Server) emailLookup(ctx context.Context) *email.Lookup {
	return &email.Lookup{Client: s.HTTP, GitHubToken: s.githubToken(ctx)}
}

// Handler returns the root HTTP handler.
func (s *Server) Handler() http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.RealIP, middleware.Recoverer)
	r.Use(s.hostCheck)
	r.Use(securityHeaders)

	r.Route("/api", func(r chi.Router) {
		r.Use(middleware.NoCache)
		r.Use(s.csrfCheck)
		r.Use(s.logRequests)
		r.Get("/info", s.handleInfo)
		r.Post("/auth/login", s.handleLogin)
		r.Post("/auth/logout", s.handleLogout)
		r.Post("/auth/setup", s.handleSetup)

		r.Group(func(r chi.Router) {
			r.Use(s.requireAuth)
			s.routes(r)
		})
		r.NotFound(func(w http.ResponseWriter, r *http.Request) {
			writeError(w, http.StatusNotFound, "unknown API endpoint")
		})
	})
	r.Handle("/*", s.frontendHandler())
	return r
}

func (s *Server) routes(r chi.Router) {
	r.Get("/auth/users", s.handleListUsers)
	r.Post("/auth/users", s.handleCreateUser)
	r.Delete("/auth/users/{id}", s.handleDeleteUser)
	r.Post("/auth/password", s.handleChangePassword)

	r.Get("/people", s.handleListPeople)
	r.Post("/people", s.handleCreatePerson)
	r.Get("/people/{id}", s.handleGetPerson)
	r.Put("/people/{id}", s.handleUpdatePerson)
	r.Delete("/people/{id}", s.handleDeletePerson)
	r.Get("/people/{id}/markdown", s.handleMarkdown)
	r.Post("/people/{id}/items", s.handleCreateItem)
	r.Post("/people/{id}/accounts", s.handleCreateAccount)
	r.Post("/people/{id}/scan", s.handleScanPerson)
	r.Post("/people/{id}/relations", s.handleCreateRelation)
	r.Post("/people/{id}/media", s.handleUploadMedia)
	r.Get("/tags", s.handleTags)

	r.Put("/items/{id}", s.handleUpdateItem)
	r.Delete("/items/{id}", s.handleDeleteItem)
	r.Post("/items/{id}/lookup", s.handleItemLookup)

	r.Put("/accounts/{id}", s.handleUpdateAccount)
	r.Delete("/accounts/{id}", s.handleDeleteAccount)
	r.Post("/accounts/{id}/refresh", s.handleRefreshAccount)
	r.Get("/accounts/{id}/history", s.handleAccountHistory)
	r.Post("/accounts/{id}/save-avatar", s.handleSaveAccountAvatar)

	r.Put("/relations/{id}", s.handleUpdateRelation)
	r.Delete("/relations/{id}", s.handleDeleteRelation)

	r.Get("/organizations", s.handleListOrgs)
	r.Post("/organizations", s.handleCreateOrg)
	r.Get("/organizations/{id}", s.handleGetOrg)
	r.Put("/organizations/{id}", s.handleUpdateOrg)
	r.Delete("/organizations/{id}", s.handleDeleteOrg)
	r.Post("/memberships", s.handleCreateMembership)
	r.Put("/memberships/{id}", s.handleUpdateMembership)
	r.Delete("/memberships/{id}", s.handleDeleteMembership)

	r.Get("/media/{id}", s.handleGetMedia)
	r.Put("/media/{id}", s.handleUpdateMedia)
	r.Delete("/media/{id}", s.handleDeleteMedia)

	r.Get("/graph", s.handleGraph)
	r.Get("/map", s.handleMap)
	r.Get("/export", s.handleExport)
	r.Post("/import", s.handleImport)

	r.Get("/settings", s.handleGetSettings)
	r.Put("/settings", s.handlePutSettings)
	r.Get("/config", s.handleGetConfig)
	r.Put("/config", s.handlePutConfig)
	r.Get("/services", s.handleListServices)
	r.Get("/services/custom", s.handleGetCustomServices)
	r.Put("/services/custom", s.handlePutCustomServices)
	r.Get("/update", s.handleUpdateCheck)

	r.Route("/tools", func(r chi.Router) {
		r.Get("/username/{username}", s.handleToolUsername)
		r.Get("/email/{email}", s.handleToolEmail)
		r.Get("/phone/{number}", s.handleToolPhone)
		r.Get("/ip/{ip}", s.handleToolIP)
		r.Get("/domain/{domain}", s.handleToolDomain)
		r.Get("/whois/{query}", s.handleToolWhois)
		r.Get("/github/{username}/emails", s.handleToolGitHubEmails)
		r.Get("/search", s.handleToolSearch)
		r.Get("/telegram/{channel}", s.handleToolTelegram)
		r.Get("/wayback", s.handleToolWayback)
		r.Get("/identity", s.handleToolIdentity)
		r.Post("/tempmail", s.handleTempMailCreate)
		r.Get("/tempmail/messages", s.handleTempMailList)
		r.Get("/tempmail/messages/{id}", s.handleTempMailMessage)
	})
}

// --- middleware ------------------------------------------------------------

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "SAMEORIGIN")
		next.ServeHTTP(w, r)
	})
}

// hostCheck rejects requests whose Host header is not a loopback name when
// seekr listens on loopback. This blocks DNS-rebinding attacks from websites
// opened in the same browser.
func (s *Server) hostCheck(next http.Handler) http.Handler {
	listenHost, _, _ := net.SplitHostPort(s.Config.Server.Listen)
	// An empty host (":8569") listens on all interfaces.
	loopbackOnly := isLoopbackHost(listenHost)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if loopbackOnly {
			h := r.Host
			if hh, _, err := net.SplitHostPort(h); err == nil {
				h = hh
			}
			if !isLoopbackHost(h) {
				http.Error(w, "invalid Host header", http.StatusMisdirectedRequest)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func isLoopbackHost(h string) bool {
	h = strings.Trim(h, "[]")
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// csrfCheck requires a custom header on state-changing requests. Browsers
// do not send custom headers cross-origin without a CORS preflight, which
// seekr never grants.
func (s *Server) csrfCheck(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
		default:
			if r.Header.Get("X-Seekr") == "" {
				writeError(w, http.StatusForbidden, "missing X-Seekr header")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
		next.ServeHTTP(ww, r)
		if ww.Status() >= 500 {
			s.Log.Error("request failed", "method", r.Method, "path", r.URL.Path, "status", ww.Status(), "took", time.Since(start))
		} else {
			s.Log.Debug("request", "method", r.Method, "path", r.URL.Path, "status", ww.Status(), "took", time.Since(start))
		}
	})
}

// --- helpers ----------------------------------------------------------------

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// writeStoreError maps store errors to HTTP status codes.
func (s *Server) writeStoreError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "not found")
	case strings.Contains(err.Error(), "UNIQUE constraint"):
		writeError(w, http.StatusConflict, "already exists")
	case strings.Contains(err.Error(), "FOREIGN KEY constraint"):
		writeError(w, http.StatusBadRequest, "referenced record does not exist")
	case strings.Contains(err.Error(), "CHECK constraint"):
		writeError(w, http.StatusBadRequest, "invalid relation")
	default:
		s.Log.Error("store error", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
	}
}

const maxJSONBody = 32 << 20

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(io.LimitReader(r.Body, maxJSONBody))
	if err := dec.Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("invalid JSON body: %v", err))
		return false
	}
	return true
}

// frontendHandler serves the single-page app, falling back to index.html
// for client-side routes.
func (s *Server) frontendHandler() http.Handler {
	if s.Frontend == nil {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "web interface not built; run `make web` or use the API directly", http.StatusNotFound)
		})
	}
	files := http.FileServer(http.FS(s.Frontend))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(r.URL.Path, "/")
		if p != "" {
			if st, err := fs.Stat(s.Frontend, p); err == nil && !st.IsDir() {
				if strings.HasPrefix(p, "assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				files.ServeHTTP(w, r)
				return
			}
		}
		index, err := fs.ReadFile(s.Frontend, "index.html")
		if err != nil {
			http.Error(w, "web interface not built; run `make web`", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Write(index)
	})
}
