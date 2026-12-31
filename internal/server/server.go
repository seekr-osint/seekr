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
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/seekr-osint/seekr/internal/config"
	"github.com/seekr-osint/seekr/internal/scan/accounts"
	"github.com/seekr-osint/seekr/internal/scan/email"
	"github.com/seekr-osint/seekr/internal/scan/facerec"
	"github.com/seekr-osint/seekr/internal/scan/httpx"
	"github.com/seekr-osint/seekr/internal/scan/netintel"
	"github.com/seekr-osint/seekr/internal/scan/phone"
	"github.com/seekr-osint/seekr/internal/scan/sitelists"
	"github.com/seekr-osint/seekr/internal/scan/tools"
	"github.com/seekr-osint/seekr/internal/store"
)

// Server holds the application state.
type Server struct {
	Store   *store.Store
	Config  config.Config
	Version string
	// challenges are sign-ins waiting for a second factor.
	challenges loginChallenges
	// oidc holds single sign-on attempts waiting for the provider.
	oidc oidcStates
	// monitorTick is the Unix time of the monitor scheduler's last tick.
	monitorTick atomic.Int64
	// Frontend is the built web interface (index.html at its root). May be nil.
	Frontend fs.FS
	// ServicesFile is the path of the user's custom services.json.
	ServicesFile string
	// SiteListsDir holds downloaded site lists (Sherlock, Maigret, ...).
	SiteListsDir string
	// BrowserProfilesDir keeps one browser profile per site login, so a
	// site sees the same device every time.
	BrowserProfilesDir string
	Log                *slog.Logger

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
	listState []sitelists.Status

	proxyClients  map[string]*clientSet
	searchQuotaMu sync.Mutex
	agents        agentRuns
	mcpLimiter    *rateLimiter
	mcpPages      *resultStore
	apiOnce       sync.Once
	sessionPace   sessionPacer
	pages         pageCache
	apiHandler    http.Handler
	monitorMu     sync.Mutex
	ext           *extRuns
	tiles         tileCache
	channels      channelRuns
	background    sync.WaitGroup // work that outlives its request

	// lifetime ends when the server shuts down; long downloads stop with it.
	lifetime context.Context

	// VideosDir holds the videos downloaded from channels.
	VideosDir string

	// Lazily-built face-embedding recognizer (opt-in "recognize" build).
	faceRecMu    sync.Mutex
	faceRecInst  facerec.Recognizer
	faceRecErr   error
	faceRecTried bool
}

// Finish waits for background work such as keeping profile pictures, but not
// longer than d. Call it before closing the store.
func (s *Server) Finish(d time.Duration) {
	done := make(chan struct{})
	go func() {
		s.background.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(d):
	}
}

// New builds a server from config.
func New(st *store.Store, cfg config.Config, version string, frontend fs.FS) (*Server, error) {
	// Credentials stored in plain text by older versions are sealed now.
	if err := st.EncryptLegacySecrets(context.Background()); err != nil {
		return nil, fmt.Errorf("seal stored credentials: %w", err)
	}
	hc, err := httpx.New(httpx.Options{
		Timeout:   time.Duration(cfg.Scan.TimeoutSeconds) * time.Second,
		Proxy:     cfg.Scan.Proxy,
		UserAgent: cfg.Scan.UserAgent,
		Jitter:    time.Duration(cfg.Scan.JitterMS) * time.Millisecond,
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
		Telegram: &tools.Telegram{HTTP: hc},
		Wayback:  &tools.Wayback{HTTP: hc},
		TempMail: &tools.TempMail{HTTP: hc},
		builtin:  builtin,
		registry: builtin,
		lifetime: context.Background(),
	}
	if dir, err := config.Dir(); err == nil {
		s.ServicesFile = filepath.Join(dir, "services.json")
		s.SiteListsDir = filepath.Join(dir, "sitelists")
		s.BrowserProfilesDir = filepath.Join(dir, "browser-profiles")
	}
	if dir, err := cfg.ResolvedDataDir(); err == nil {
		s.VideosDir = filepath.Join(dir, "videos")
	}
	s.Search = s.newSearch(hc)
	st.InterruptAgentRuns(context.Background())
	s.loadCustomServices()
	return s, nil
}

// loadCustomServices builds the service registry: built-in services, the
// user's services.json on top, then the enabled site lists for sites that
// are not covered yet.
func (s *Server) loadCustomServices() {
	reg, customErr := s.builtin, ""
	if s.ServicesFile != "" {
		b, err := os.ReadFile(s.ServicesFile)
		switch {
		case errors.Is(err, os.ErrNotExist):
		case err != nil:
			customErr = err.Error()
		default:
			custom, err := accounts.Parse(b, true)
			if err != nil {
				customErr = err.Error()
				s.Log.Warn("ignoring invalid custom services", "file", s.ServicesFile, "err", err)
			} else {
				reg = reg.Merge(custom)
			}
		}
	}
	var state []sitelists.Status
	if s.SiteListsDir != "" {
		reg, state = sitelists.Load(s.SiteListsDir, reg, s.siteListOptions(context.Background()))
	}
	s.mu.Lock()
	s.registry, s.customErr, s.listState = reg, customErr, state
	s.mu.Unlock()
}

func (s *Server) siteListOptions(ctx context.Context) sitelists.Options {
	o := sitelists.Options{
		Enabled:    map[string]bool{},
		NSFW:       s.Store.GetSetting(ctx, "sitelist_nsfw", "") == "true",
		Protected:  s.Store.GetSetting(ctx, "sitelist_protected", "") == "true",
		MaigretTop: 500,
	}
	if v := s.Store.GetSetting(ctx, "sitelist_maigret_top", ""); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			o.MaigretTop = n
		}
	}
	for _, l := range sitelists.Lists {
		o.Enabled[l.ID] = s.Store.GetSetting(ctx, "sitelist_"+l.ID, "") == "true"
	}
	return o
}

func (s *Server) services() *accounts.Registry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.registry
}

func (s *Server) scanner() *accounts.Scanner {
	return s.scannerWith(s.HTTP)
}

func (s *Server) githubToken(ctx context.Context) string {
	return s.Store.GetSetting(ctx, "github_token", "")
}

// newSearch returns a web search over hc that uses the API engines
// configured in the settings.
func (s *Server) newSearch(hc *httpx.Client) *tools.Search {
	return &tools.Search{HTTP: hc, Keys: s.searchKeys, Quota: s.searchQuota}
}

func (s *Server) searchKeys(ctx context.Context) tools.SearchKeys {
	get := func(k string) string { return strings.TrimSpace(s.Store.GetSetting(ctx, k, "")) }
	return tools.SearchKeys{SearXNG: get("searxng_url"), BraveKey: get("brave_search_key"),
		GoogleKey: get("google_search_key"), GoogleCX: get("google_search_cx")}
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

	r.Get("/healthz", s.handleHealthz)
	r.Get("/metrics", s.handleMetrics)
	r.Route("/api", func(r chi.Router) {
		r.Use(middleware.NoCache)
		r.Use(s.csrfCheck)
		r.Use(s.logRequests)
		r.Get("/info", s.handleInfo)
		r.Post("/auth/login", s.handleLogin)
		r.Post("/auth/logout", s.handleLogout)
		r.Post("/auth/setup", s.handleSetup)
		r.Post("/auth/login/2fa", s.handleLoginTwoFactor)
		r.Get("/auth/oidc/start", s.handleOIDCStart)
		r.Get("/auth/oidc/callback", s.handleOIDCCallback)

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
	r.Use(s.audit)

	// Admin-only: users, configuration, settings, audit log.
	r.Group(func(r chi.Router) {
		r.Use(requireAdmin)
		r.Get("/auth/oidc", s.handleGetOIDC)
		r.Put("/auth/oidc", s.handleSetOIDC)
		r.Get("/backups", s.handleGetBackups)
		r.Put("/backups", s.handleSetBackups)
		r.Post("/backups/run", s.handleRunBackup)
		r.Get("/auth/users", s.handleListUsers)
		r.Post("/auth/users", s.handleCreateUser)
		r.Delete("/auth/users/{id}", s.handleDeleteUser)
		r.Delete("/auth/users/{id}/2fa", s.handleAdminResetTwoFactor)
		r.Put("/auth/users/{id}/password", s.handleAdminSetPassword)
		r.Put("/auth/users/{id}/role", s.handleSetUserRole)
		r.Put("/settings", s.handlePutSettings)
		r.Get("/config", s.handleGetConfig)
		r.Put("/config", s.handlePutConfig)
		r.Put("/services/custom", s.handlePutCustomServices)
		r.Post("/services/lists/{id}/update", s.handleUpdateSiteList)
		r.Delete("/services/lists/{id}", s.handleDeleteSiteList)
		r.Get("/audit", s.handleAudit)
		r.Get("/site-sessions", s.handleListSiteSessions)
		r.Put("/site-sessions/{domain}", s.handlePutSiteSession)
		r.Delete("/site-sessions/{domain}", s.handleDeleteSiteSession)
		r.Post("/site-sessions/{domain}/test", s.handleTestSiteSession)
		r.Post("/site-sessions/{domain}/resume", s.handleResumeSiteSession)
	})
	r.Post("/auth/password", s.handleChangePassword)
	r.Get("/auth/2fa", s.handleTwoFactorStatus)
	r.Post("/auth/2fa/setup", s.handleTwoFactorSetup)
	r.Post("/auth/2fa/enable", s.handleTwoFactorEnable)
	r.Post("/auth/2fa/disable", s.handleTwoFactorDisable)
	r.Get("/tokens", s.handleListTokens)
	r.Post("/tokens", s.handleCreateToken)
	r.Delete("/tokens/{id}", s.handleDeleteToken)
	r.Post("/mcp", s.handleMCPHTTP)
	r.Get("/mcp", s.handleMCPGet)
	r.Get("/mcp/info", s.handleMCPInfo)
	r.Get("/mcp/prompts/{name}", s.handleMCPPrompt)
	r.Get("/ai/status", s.handleAIStatus)
	r.Post("/ai/test", s.handleAITest)
	r.Route("/ai-runs/{id}", func(r chi.Router) {
		r.Use(s.ownerAccess("agent_run"))
		r.Get("/", s.handleGetAgentRun)
		r.Post("/stop", s.handleStopAgentRun)
		r.Post("/resume", s.handleResumeAgentRun)
	})
	r.Get("/extension.zip", s.handleExtensionZip)

	r.Get("/people", s.handleListPeople)
	r.Post("/people", s.handleCreatePerson)
	r.Route("/people/{id}", func(r chi.Router) {
		r.Use(s.personAccess)
		r.Route("/files", func(r chi.Router) { s.fileRoutes(r, "person") })
		r.Get("/", s.handleGetPerson)
		r.Get("/timeline", s.handlePersonTimeline)
		r.Put("/", s.handleUpdatePerson)
		r.Delete("/", s.handleDeletePerson)
		r.Get("/markdown", s.handleMarkdown)
		r.Get("/report.html", s.handlePersonReport)
		r.Post("/items", s.handleCreateItem)
		r.Post("/items/review", s.handleReviewItems)
		r.Post("/accounts", s.handleCreateAccount)
		r.Post("/scan", s.handleScanPerson)
		r.Post("/expand", s.handleExpandPerson)
		r.Post("/relations", s.handleCreateRelation)
		r.Post("/media", s.handleUploadMedia)
		r.Get("/suggestions", s.handleSuggestions)
		r.Post("/merge", s.handleMerge)
		r.Get("/cases", s.handlePersonCases)
		r.Get("/evidence", s.handlePersonEvidence)
		r.Post("/import", s.handleImportResults)
		r.Post("/notes", s.handleAppendNote)
		r.Get("/notes/history", s.handleNoteHistory)
		r.Delete("/notes/history", s.handleClearNoteHistory)
		r.Post("/note-suggestions/{nid}/accept", s.handleDecideNoteSuggestion(store.SuggestionAccepted))
		r.Post("/note-suggestions/{nid}/reject", s.handleDecideNoteSuggestion(store.SuggestionRejected))
		r.Post("/note-suggestions/{nid}/converted", s.handleDecideNoteSuggestion(store.SuggestionConverted))
		r.Get("/ai-log", s.handleListAILog)
		r.Post("/ai-log", s.handleAddAILog)
		r.Delete("/ai-log/{lid}", s.handleDeleteAILog)
		r.Get("/ai-runs", s.handleListAgentRuns)
		r.Post("/ai-runs", s.handleStartAgentRun)
		r.Get("/profile-suggestions", s.handleListProfileSuggestions)
		r.Post("/profile-suggestions", s.handleCreateProfileSuggestion)
		r.Post("/profile-suggestions/{sid}/accept", s.handleDecideProfileSuggestion(true))
		r.Post("/profile-suggestions/{sid}/reject", s.handleDecideProfileSuggestion(false))
		r.Get("/person-suggestions", s.handleListPersonSuggestions)
		r.Post("/person-suggestions", s.handleCreatePersonSuggestion)
		r.Post("/person-suggestions/{sid}/accept", s.handleAcceptPersonSuggestion)
		r.Post("/person-suggestions/{sid}/reject", s.handleRejectPersonSuggestion)
	})
	r.Get("/tags", s.handleTags)
	r.Get("/users", s.handleListUserNames)
	r.Get("/guide", s.handleGuide)

	r.Route("/items/{id}", func(r chi.Router) {
		r.Use(s.ownerAccess("item"))
		r.Put("/", s.handleUpdateItem)
		r.Delete("/", s.handleDeleteItem)
		r.Post("/lookup", s.handleItemLookup)
	})
	r.Route("/accounts/{id}", func(r chi.Router) {
		r.Use(s.ownerAccess("account"))
		r.Put("/", s.handleUpdateAccount)
		r.Delete("/", s.handleDeleteAccount)
		r.Post("/refresh", s.handleRefreshAccount)
		r.Get("/history", s.handleAccountHistory)
		r.Post("/save-avatar", s.handleSaveAccountAvatar)
		r.Get("/avatars/{aid}", s.handleAccountAvatar)
		r.Route("/videos", func(r chi.Router) {
			r.Get("/", s.handleChannelVideos)
			r.Put("/", s.handleSaveChannelJob)
			r.Post("/run", s.handleRunChannelJob)
			r.Post("/stop", s.handleStopChannelJob)
			r.Get("/{vid}/file", s.handleChannelVideoFile)
			r.Delete("/{vid}", s.handleRemoveChannelVideo)
		})
	})
	r.Route("/relations/{id}", func(r chi.Router) {
		r.Use(s.ownerAccess("relation"))
		r.Put("/", s.handleUpdateRelation)
		r.Delete("/", s.handleDeleteRelation)
	})

	r.Get("/organizations", s.handleListOrgs)
	r.Post("/organizations", s.handleCreateOrg)
	r.Get("/organizations/{id}", s.handleGetOrg)
	r.Put("/organizations/{id}", s.handleUpdateOrg)
	r.Delete("/organizations/{id}", s.handleDeleteOrg)
	r.Post("/memberships", s.handleCreateMembership)
	r.With(s.ownerAccess("membership")).Put("/memberships/{id}", s.handleUpdateMembership)
	r.With(s.ownerAccess("membership")).Delete("/memberships/{id}", s.handleDeleteMembership)

	r.Route("/media/{id}", func(r chi.Router) {
		r.Use(s.ownerAccess("media"))
		r.Get("/", s.handleGetMedia)
		r.Put("/", s.handleUpdateMedia)
		r.Delete("/", s.handleDeleteMedia)
		r.Get("/similar", s.handleSimilarMedia)
		r.Post("/analyze", s.handleAnalyzeMedia)
		r.Post("/confirm", s.handleConfirmMedia)
	})

	r.Get("/monitors", s.handleListMonitors)
	r.Post("/monitors", s.handleCreateMonitor)
	r.Route("/monitors/{id}", func(r chi.Router) {
		r.Use(s.ownerAccess("monitor"))
		r.Put("/", s.handleUpdateMonitor)
		r.Delete("/", s.handleDeleteMonitor)
		r.Post("/run", s.handleRunMonitor)
	})
	r.Get("/alerts", s.handleListAlerts)
	r.Post("/alerts/read", s.handleReadAlerts)
	r.Post("/alerts/test", s.handleTestNotification)

	r.Get("/cases", s.handleListCases)
	r.Post("/cases", s.handleCreateCase)
	r.Route("/cases/{id}", func(r chi.Router) {
		r.Use(s.caseAccess)
		r.Route("/files", func(r chi.Router) { s.fileRoutes(r, "case") })
		r.Get("/", s.handleGetCase)
		r.Put("/", s.handleUpdateCase)
		r.Delete("/", s.handleDeleteCase)
		r.Post("/purge", s.handlePurgeCase)
		r.Put("/people/{pid}", s.handleAddCasePerson)
		r.Delete("/people/{pid}", s.handleRemoveCasePerson)
		r.Put("/members", s.handleSetCaseMembers)
		r.Get("/tasks", s.handleListCaseTasks)
		r.Post("/tasks", s.handleCreateCaseTask)
		r.Put("/tasks/{tid}", s.handleUpdateCaseTask)
		r.Delete("/tasks/{tid}", s.handleDeleteCaseTask)
		r.Get("/timeline", s.handleCaseTimeline)
		r.Post("/events", s.handleCreateCaseEvent)
		r.Delete("/events/{eid}", s.handleDeleteCaseEvent)
		r.Get("/report.html", s.handleCaseReport)
		r.Get("/report.pdf", s.handleCaseReportPDF)
	})
	r.Post("/evidence", s.handleCaptureEvidence)
	r.Post("/evidence/browser", s.handleBrowserCapture)
	r.Get("/visits", s.handleListVisits)
	r.Post("/visits", s.handleCreateVisit)
	r.Put("/visits/{id}", s.handleUpdateVisit)
	r.Route("/evidence/{id}", func(r chi.Router) {
		r.Use(s.evidenceAccess)
		r.Get("/", s.handleGetEvidence)
		r.Get("/text", s.handleEvidenceText)
		r.Get("/html", s.handleEvidenceHTML)
		r.Get("/screenshot", s.handleEvidenceScreenshot)
		r.Put("/", s.handleUpdateEvidence)
		r.Delete("/", s.handleDeleteEvidence)
	})

	r.Get("/graph", s.handleGraph)
	r.Get("/tiles/{z}/{x}/{y}", s.handleTile)
	r.Get("/map", s.handleMap)
	r.Get("/export", s.handleExport)
	r.Get("/export/csv", s.handleExportCSV)
	r.Get("/export/stix", s.handleExportSTIX)
	r.Post("/export/encrypted", s.handleExportEncrypted)
	r.Post("/import", s.handleImport)
	r.Post("/import/csv/preview", s.handleCSVPreview)
	r.Post("/import/csv", s.handleCSVImport)

	r.Get("/settings", s.handleGetSettings)
	r.Get("/search/usage", s.handleSearchUsage)
	r.Get("/services", s.handleListServices)
	r.Get("/services/health", s.handleServiceHealth)
	r.Get("/services/lists", s.handleSiteLists)
	r.Get("/external", s.handleListExternalTools)
	r.Post("/external/{tool}/run", s.handleRunExternal)
	r.Get("/external/runs", s.handleListExternalRuns)
	r.Get("/external/runs/{id}", s.handleGetExternalRun)
	r.Delete("/external/runs/{id}", s.handleCancelExternalRun)
	r.Post("/external/runs/{id}/save", s.handleSaveExternalRun)
	r.Get("/services/custom", s.handleGetCustomServices)
	r.Get("/transforms", s.handleListTransforms)
	r.Get("/update", s.handleUpdateCheck)

	r.Route("/tools", func(r chi.Router) {
		r.Get("/username/{username}", s.handleToolUsername)
		r.Get("/email/{email}", s.handleToolEmail)
		r.Get("/phone-regions", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, http.StatusOK, phone.Regions()) })
		r.Get("/phone/{number}", s.handleToolPhone)
		r.Get("/ip/{ip}", s.handleToolIP)
		r.Get("/domain/{domain}", s.handleToolDomain)
		r.Get("/whois/{query}", s.handleToolWhois)
		r.Get("/github/{username}/emails", s.handleToolGitHubEmails)
		r.Get("/github/{username}/dotfiles", s.handleToolGitHubDotfiles)
		r.Get("/search", s.handleToolSearch)
		r.Get("/telegram/{channel}", s.handleToolTelegram)
		r.Get("/wayback", s.handleToolWayback)
		r.Get("/identity", s.handleToolIdentity)
		r.Post("/tempmail", s.handleTempMailCreate)
		r.Get("/tempmail/messages", s.handleTempMailList)
		r.Get("/tempmail/messages/{id}", s.handleTempMailMessage)
		r.Get("/permutations", s.handleToolPermutations)
		r.Get("/crypto/{address}", s.handleToolCrypto)
		r.Get("/crypto/{address}/flows", s.handleToolCryptoFlows)
		r.Post("/crypto-owners", s.handleWalletOwners)
		r.Get("/company", s.handleToolCompany)
		r.Get("/leaks", s.handleToolLeaks)
		r.Post("/image", s.handleToolImage)
		r.Post("/reverse-image", s.handleToolReverseImage)
		r.Post("/face-match", s.handleToolFaceMatch)
		r.Get("/video", s.handleVideoStatus)
		r.Post("/video", s.handleToolVideo)
		r.Post("/document", s.handleToolDocument)
		r.Get("/code", s.handleToolCode)
		r.Get("/social/{network}", s.handleToolSocial)
		r.Get("/sun", s.handleToolSun)
		r.Get("/page", s.handleToolPage)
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
			// Bearer-token requests are not sent by browsers on their own,
			// so they need no CSRF header.
			// The MCP endpoint only accepts bearer tokens and answers
			// with 401 itself.
			if r.Header.Get("X-Seekr") == "" && bearerToken(r) == "" && r.URL.Path != "/api/mcp" {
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

// urlParam returns a decoded route parameter. chi matches on the escaped
// path when the request has one, so "a%40b.com" would otherwise arrive
// still encoded.
func urlParam(r *http.Request, key string) string {
	v := chi.URLParam(r, key)
	if u, err := url.PathUnescape(v); err == nil {
		return u
	}
	return v
}
