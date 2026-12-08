package server

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/seekr-osint/seekr/internal/store"
)

// audited reports whether a request is recorded in the audit log: every
// change, every lookup and every export.
func audited(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		// The MCP endpoint audits each tool call itself.
		return !strings.HasSuffix(r.URL.Path, "/mcp")
	}
	p := strings.TrimPrefix(r.URL.Path, "/api")
	return strings.HasPrefix(p, "/tools/") || strings.HasPrefix(p, "/export") ||
		strings.HasSuffix(p, "/report.html") || strings.HasSuffix(p, "/report.pdf") || strings.HasSuffix(p, "/markdown")
}

// audit records requests in the audit log after they ran.
func (s *Server) audit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !audited(r) {
			next.ServeHTTP(w, r)
			return
		}
		ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
		next.ServeHTTP(ww, r)
		a := actorFrom(r.Context())
		action := r.Method + " " + r.URL.Path
		if rc := chi.RouteContext(r.Context()); rc != nil && rc.RoutePattern() != "" {
			action = r.Method + " " + rc.RoutePattern()
		}
		target := r.URL.Path
		if r.URL.RawQuery != "" {
			target += "?" + r.URL.RawQuery
		}
		s.Store.Audit(r.Context(), store.AuditEntry{Actor: a.Name, Via: a.Via, Action: action, Target: target, Status: ww.Status()})
	})
}

func (s *Server) handleAudit(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	before, _ := strconv.ParseInt(q.Get("before"), 10, 64)
	limit, _ := strconv.Atoi(q.Get("limit"))
	es, err := s.Store.ListAudit(r.Context(), store.AuditFilter{Query: q.Get("q"), Via: q.Get("via"), Before: before, Limit: limit})
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, es)
}

// personAccess hides people of members-only cases from non-members.
func (s *Server) personAccess(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !actorFrom(r.Context()).Access.CanSeePerson(chi.URLParam(r, "id")) {
			writeError(w, http.StatusNotFound, "not found")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// caseAccess enforces case visibility and the viewer role.
func (s *Server) caseAccess(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		acc := actorFrom(r.Context()).Access
		id := chi.URLParam(r, "id")
		if !acc.CanSeeCase(id) {
			writeError(w, http.StatusNotFound, "not found")
			return
		}
		if r.Method != http.MethodGet && !acc.CanEditCase(id) {
			writeError(w, http.StatusForbidden, "you can only view this case")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// canSeePerson is the check for handlers that reach a person indirectly.
func (s *Server) canSeePerson(r *http.Request, personID string) bool {
	return actorFrom(r.Context()).Access.CanSeePerson(personID)
}

// visiblePeople filters a list of people for the current actor.
func visiblePeople(r *http.Request, in []store.PersonSummary) []store.PersonSummary {
	acc := actorFrom(r.Context()).Access
	if acc == nil || len(acc.HiddenPeople) == 0 {
		return in
	}
	out := make([]store.PersonSummary, 0, len(in))
	for _, p := range in {
		if acc.CanSeePerson(p.ID) {
			out = append(out, p)
		}
	}
	return out
}
