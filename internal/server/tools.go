package server

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/seekr-osint/seekr/internal/scan/phone"
	"github.com/seekr-osint/seekr/internal/scan/tools"
)

func (s *Server) handleToolUsername(w http.ResponseWriter, r *http.Request) {
	u := strings.TrimPrefix(strings.TrimSpace(urlParam(r, "username")), "@")
	if u == "" {
		writeError(w, http.StatusBadRequest, "username is required")
		return
	}
	var names, sources []string
	if v := r.URL.Query().Get("services"); v != "" {
		names = strings.Split(v, ",")
	}
	if v := r.URL.Query().Get("sources"); v != "" {
		sources = strings.Split(v, ",")
	}
	writeJSON(w, http.StatusOK, s.scanner().Scan(r.Context(), u, s.selectServicesFrom(names, sources)))
}

func (s *Server) handleToolEmail(w http.ResponseWriter, r *http.Request) {
	res := s.emailLookup(r.Context()).Run(r.Context(), urlParam(r, "email"))
	if !res.Valid {
		writeError(w, http.StatusBadRequest, "invalid email address")
		return
	}
	writeJSON(w, http.StatusOK, s.enrichEmail(r.Context(), res))
}

func (s *Server) handleToolPhone(w http.ResponseWriter, r *http.Request) {
	region := r.URL.Query().Get("region")
	if region == "" {
		region = s.Store.GetSetting(r.Context(), "phone_region", "")
	}
	writeJSON(w, http.StatusOK, phone.Lookup(urlParam(r, "number"), region))
}

func (s *Server) handleToolIP(w http.ResponseWriter, r *http.Request) {
	res := s.Net.LookupIP(r.Context(), urlParam(r, "ip"))
	if !res.Valid {
		writeError(w, http.StatusBadRequest, "invalid IP address")
		return
	}
	writeJSON(w, http.StatusOK, s.enrichIP(r.Context(), res))
}

func (s *Server) handleToolDomain(w http.ResponseWriter, r *http.Request) {
	res := s.Net.LookupDomain(r.Context(), urlParam(r, "domain"), r.URL.Query().Get("subdomains") != "0")
	if !res.Valid {
		writeError(w, http.StatusBadRequest, "invalid domain")
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleToolWhois(w http.ResponseWriter, r *http.Request) {
	raw, err := s.Net.Whois(r.Context(), urlParam(r, "query"))
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"raw": raw})
}

func (s *Server) handleToolGitHubEmails(w http.ResponseWriter, r *http.Request) {
	g := &tools.GitHub{HTTP: s.HTTP, Token: s.githubToken(r.Context())}
	res, err := g.Emails(r.Context(), urlParam(r, "username"))
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleToolGitHubDotfiles(w http.ResponseWriter, r *http.Request) {
	d := &tools.DotfilesScanner{HTTP: s.HTTP, Token: s.githubToken(r.Context())}
	res, err := d.Scan(r.Context(), urlParam(r, "username"))
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleToolSearch(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeError(w, http.StatusBadRequest, "q is required")
		return
	}
	res, err := s.clientsFor(r.Context(), r.URL.Query().Get("person_id")).Search.Run(r.Context(), q)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleToolTelegram(w http.ResponseWriter, r *http.Request) {
	before, _ := strconv.Atoi(r.URL.Query().Get("before"))
	res, err := s.Telegram.Channel(r.Context(), urlParam(r, "channel"), before)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleToolWayback(w http.ResponseWriter, r *http.Request) {
	res, err := s.Wayback.Snapshots(r.Context(), r.URL.Query().Get("url"), 100)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleToolIdentity(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	writeJSON(w, http.StatusOK, map[string]any{
		"identity": tools.NewIdentity(q.Get("locale"), q.Get("gender")),
		"locales":  tools.Locales(),
	})
}

func (s *Server) handleTempMailCreate(w http.ResponseWriter, r *http.Request) {
	mb, err := s.TempMail.Create(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, mb)
}

func mailToken(r *http.Request) string {
	return r.Header.Get("X-Mail-Token")
}

func (s *Server) handleTempMailList(w http.ResponseWriter, r *http.Request) {
	msgs, err := s.TempMail.Messages(r.Context(), mailToken(r))
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, msgs)
}

func (s *Server) handleTempMailMessage(w http.ResponseWriter, r *http.Request) {
	m, err := s.TempMail.Message(r.Context(), mailToken(r), urlParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, m)
}
