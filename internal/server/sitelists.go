package server

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/seekr-osint/seekr/internal/scan/sitelists"
)

// handleSiteLists reports the imported site lists and their state.
func (s *Server) handleSiteLists(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	st := s.listState
	s.mu.RUnlock()
	if st == nil {
		st = []sitelists.Status{}
	}
	o := s.siteListOptions(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"lists": st, "nsfw": o.NSFW, "protected": o.Protected, "maigret_top": o.MaigretTop,
		"total": s.services().Len(), "available": s.SiteListsDir != "",
	})
}

// handleUpdateSiteList downloads the newest version of a list and enables it.
func (s *Server) handleUpdateSiteList(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if _, ok := sitelists.Get(id); !ok {
		writeError(w, http.StatusNotFound, "unknown site list")
		return
	}
	if s.SiteListsDir == "" {
		writeError(w, http.StatusInternalServerError, "no config directory available")
		return
	}
	if err := sitelists.Update(r.Context(), s.HTTP, s.SiteListsDir, id); err != nil {
		writeError(w, http.StatusBadGateway, "updating the list failed: "+err.Error())
		return
	}
	if err := s.Store.SetSetting(r.Context(), "sitelist_"+id, "true"); err != nil {
		s.writeStoreError(w, err)
		return
	}
	s.loadCustomServices()
	s.handleSiteLists(w, r)
}

// handleDeleteSiteList removes a downloaded list and disables it.
func (s *Server) handleDeleteSiteList(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if _, ok := sitelists.Get(id); !ok || s.SiteListsDir == "" {
		writeError(w, http.StatusNotFound, "unknown site list")
		return
	}
	if err := sitelists.Remove(s.SiteListsDir, id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.Store.SetSetting(r.Context(), "sitelist_"+id, "false")
	s.loadCustomServices()
	s.handleSiteLists(w, r)
}
