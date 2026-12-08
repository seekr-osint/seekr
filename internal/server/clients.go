package server

import (
	"context"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/seekr-osint/seekr/internal/scan/accounts"
	"github.com/seekr-osint/seekr/internal/scan/email"
	"github.com/seekr-osint/seekr/internal/scan/httpx"
	"github.com/seekr-osint/seekr/internal/scan/netintel"
	"github.com/seekr-osint/seekr/internal/scan/tools"
)

// clientSet bundles the lookup clients that share one HTTP client, so a case
// can route all lookups about its people through its own proxy.
type clientSet struct {
	HTTP     *httpx.Client
	Net      *netintel.Client
	Telegram *tools.Telegram
	Wayback  *tools.Wayback
	Search   *tools.Search
}

func (s *Server) defaultClients() *clientSet {
	return &clientSet{HTTP: s.HTTP, Net: s.Net, Telegram: s.Telegram, Wayback: s.Wayback, Search: s.Search}
}

// clientsForProxy returns clients using proxy, or the default clients when
// proxy is empty or invalid.
func (s *Server) clientsForProxy(proxy string) *clientSet {
	if proxy == "" || proxy == s.Config.Scan.Proxy {
		return s.defaultClients()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if cs, ok := s.proxyClients[proxy]; ok {
		return cs
	}
	hc, err := httpx.New(httpx.Options{
		Timeout:   time.Duration(s.Config.Scan.TimeoutSeconds) * time.Second,
		Proxy:     proxy,
		UserAgent: s.Config.Scan.UserAgent,
		Jitter:    time.Duration(s.Config.Scan.JitterMS) * time.Millisecond,
	})
	if err != nil {
		s.Log.Warn("invalid case proxy, using the default connection", "err", err)
		return s.defaultClients()
	}
	cs := &clientSet{
		HTTP: hc, Net: &netintel.Client{HTTP: hc},
		Telegram: &tools.Telegram{HTTP: hc}, Wayback: &tools.Wayback{HTTP: hc}, Search: &tools.Search{HTTP: hc},
	}
	if s.proxyClients == nil {
		s.proxyClients = map[string]*clientSet{}
	}
	s.proxyClients[proxy] = cs
	return cs
}

// clientsFor returns the clients for lookups about a person: those of the
// proxy of an open case the person belongs to, or the defaults.
func (s *Server) clientsFor(ctx context.Context, personID string) *clientSet {
	if personID == "" {
		return s.defaultClients()
	}
	return s.clientsForProxy(s.Store.PersonProxy(ctx, personID))
}

func (cs *clientSet) emailLookup(s *Server, ctx context.Context) *email.Lookup {
	return &email.Lookup{Client: cs.HTTP, GitHubToken: s.githubToken(ctx)}
}

// requireOwnerAccess checks a by-id record's person against the actor's
// access. It writes a 404 and returns false when the record is hidden.
func (s *Server) requireOwnerAccess(w http.ResponseWriter, r *http.Request, kind, id string) bool {
	acc := actorFrom(r.Context()).Access
	if acc == nil || len(acc.HiddenPeople) == 0 {
		return true
	}
	pid, err := s.Store.OwnerPerson(r.Context(), kind, id)
	if err != nil {
		s.writeStoreError(w, err)
		return false
	}
	if pid != "" && !acc.CanSeePerson(pid) {
		writeError(w, http.StatusNotFound, "not found")
		return false
	}
	return true
}

// ownerAccess is middleware form of requireOwnerAccess for routes with {id}.
func (s *Server) ownerAccess(kind string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if s.requireOwnerAccess(w, r, kind, urlID(r)) {
				next.ServeHTTP(w, r)
			}
		})
	}
}

// scannerWith returns an account scanner using hc that records service health.
func (s *Server) scannerWith(hc *httpx.Client) *accounts.Scanner {
	return &accounts.Scanner{Client: hc, Workers: s.Config.Scan.Workers, Observe: func(res accounts.Result) {
		s.Store.RecordServiceCheck(context.Background(), res.Service, res.Status, res.Error)
	}}
}

// scannerFor returns the scanner for lookups about a person.
func (s *Server) scannerFor(ctx context.Context, personID string) *accounts.Scanner {
	return s.scannerWith(s.clientsFor(ctx, personID).HTTP)
}

func urlID(r *http.Request) string { return chi.URLParam(r, "id") }
