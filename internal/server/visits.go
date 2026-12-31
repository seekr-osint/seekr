package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"

	"github.com/seekr-osint/seekr/internal/scan/tools"
	"github.com/seekr-osint/seekr/internal/store"
)

// Visit requests let an AI client ask the investigator to open a page in
// their own logged-in browser; the browser extension captures it as
// evidence, which answers the request.

func (s *Server) handleListVisits(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	status := q.Get("status")
	if status != "" && status != store.VisitPending && status != store.VisitDone && status != store.VisitDismissed {
		writeError(w, http.StatusBadRequest, "status must be pending, done or dismissed")
		return
	}
	vs, err := s.Store.ListVisits(r.Context(), store.VisitFilter{PersonID: q.Get("person_id"), CaseID: q.Get("case_id"), Status: status})
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	acc := actorFrom(r.Context()).Access
	out := []store.Visit{}
	for _, v := range vs {
		if (v.PersonID == "" || acc.CanSeePerson(v.PersonID)) && (v.CaseID == "" || acc.CanSeeCase(v.CaseID)) {
			out = append(out, v)
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleCreateVisit(w http.ResponseWriter, r *http.Request) {
	var body struct {
		URL      string `json:"url"`
		PersonID string `json:"person_id"`
		CaseID   string `json:"case_id"`
		Reason   string `json:"reason"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	u, err := url.Parse(strings.TrimSpace(body.URL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		writeError(w, http.StatusBadRequest, "url must be an http(s) URL")
		return
	}
	if _, status, msg := s.evidenceTarget(r.Context(), body.CaseID, body.PersonID); status != 0 {
		writeError(w, status, msg)
		return
	}
	reason := strings.TrimSpace(body.Reason)
	if len(reason) > 1000 {
		reason = reason[:1000]
	}
	a := actorFrom(r.Context())
	by := a.Name
	if mcp := r.Header.Get("X-Seekr-Client"); mcp != "" {
		by = "ai:" + mcp
	}
	v := &store.Visit{URL: u.String(), PersonID: body.PersonID, CaseID: body.CaseID, Reason: reason, RequestedBy: by}
	if err := s.Store.CreateVisit(r.Context(), v); err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, v)
}

func (s *Server) handleUpdateVisit(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Status string `json:"status"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if body.Status != store.VisitPending && body.Status != store.VisitDismissed {
		writeError(w, http.StatusBadRequest, "status must be pending or dismissed; a capture marks a request done")
		return
	}
	v, err := s.Store.GetVisit(r.Context(), urlParam(r, "id"))
	if err == nil && v.PersonID != "" && !actorFrom(r.Context()).Access.CanSeePerson(v.PersonID) {
		err = store.ErrNotFound
	}
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	if err := s.Store.SetVisitStatus(r.Context(), v.ID, body.Status, ""); err != nil {
		s.writeStoreError(w, err)
		return
	}
	v, _ = s.Store.GetVisit(r.Context(), v.ID)
	writeJSON(w, http.StatusOK, v)
}

// Limits of a capture sent from the investigator's browser.
const (
	maxBrowserHTML       = 15 << 20
	maxBrowserScreenshot = 10 << 20
)

// handleBrowserCapture stores a page the investigator captured in their own
// browser with the extension: the HTML as the page shows it after its
// scripts ran, and a screenshot of what was on screen.
func (s *Server) handleBrowserCapture(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var body struct {
		URL        string `json:"url"`
		Title      string `json:"title"`
		HTML       string `json:"html"`
		Screenshot string `json:"screenshot"` // PNG or JPEG, base64 or a data: URL
		PersonID   string `json:"person_id"`
		CaseID     string `json:"case_id"`
		VisitID    string `json:"visit_id"`
		Note       string `json:"note"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	u, err := url.Parse(strings.TrimSpace(body.URL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		writeError(w, http.StatusBadRequest, "url must be an http(s) URL")
		return
	}
	if len(body.HTML) == 0 || len(body.HTML) > maxBrowserHTML {
		writeError(w, http.StatusBadRequest, "the page must be between 1 byte and 15 MB")
		return
	}
	// A visit request names the person; so does a pending request for the
	// same page.
	if body.VisitID != "" {
		v, err := s.Store.GetVisit(ctx, body.VisitID)
		if err != nil {
			writeError(w, http.StatusBadRequest, "visit request does not exist")
			return
		}
		body.PersonID = firstNonEmpty(body.PersonID, v.PersonID)
		body.CaseID = firstNonEmpty(body.CaseID, v.CaseID)
	}
	if body.PersonID == "" && body.CaseID == "" {
		if vs, err := s.Store.ListVisits(ctx, store.VisitFilter{Status: store.VisitPending}); err == nil {
			for _, v := range vs {
				if store.SameVisitURL(v.URL) == store.SameVisitURL(u.String()) && actorFrom(ctx).Access.CanSeePerson(v.PersonID) {
					body.PersonID, body.CaseID = v.PersonID, v.CaseID
					break
				}
			}
		}
	}
	if _, status, msg := s.evidenceTarget(ctx, body.CaseID, body.PersonID); status != 0 {
		writeError(w, status, msg)
		return
	}
	var shot []byte
	if body.Screenshot != "" {
		b64 := body.Screenshot
		if i := strings.Index(b64, ";base64,"); strings.HasPrefix(b64, "data:") && i > 0 {
			b64 = b64[i+len(";base64,"):]
		}
		shot, err = base64.StdEncoding.DecodeString(b64)
		if err != nil || len(shot) > maxBrowserScreenshot || !(bytes.HasPrefix(shot, []byte("\x89PNG")) || bytes.HasPrefix(shot, []byte("\xff\xd8\xff"))) {
			writeError(w, http.StatusBadRequest, "the screenshot must be a PNG or JPEG image of at most 10 MB")
			return
		}
	}
	a := actorFrom(ctx)
	html := []byte(body.HTML)
	e := store.Evidence{
		CaseID: body.CaseID, PersonID: body.PersonID, URL: u.String(), FinalURL: u.String(),
		Title: strings.TrimSpace(body.Title), StatusCode: 200,
		Note:       strings.TrimSpace(strings.TrimSpace(body.Note) + "\n(captured by " + a.Name + " in their own browser)"),
		Headers:    map[string]string{"Content-Type": "text/html; charset=utf-8", "X-Seekr-Capture": "browser extension"},
		CapturedBy: a.Name, CapturedAt: time.Now().UTC().Format(time.RFC3339),
	}
	if e.Title == "" {
		if doc, err := goquery.NewDocumentFromReader(bytes.NewReader(html)); err == nil {
			e.Title = strings.TrimSpace(doc.Find("title").First().Text())
		}
	}
	if len(e.Title) > 300 {
		e.Title = e.Title[:300]
	}
	sum := sha256.Sum256(html)
	e.HTMLSHA256 = hex.EncodeToString(sum[:])
	if len(shot) > 0 {
		ss := sha256.Sum256(shot)
		e.ScreenshotSHA256 = hex.EncodeToString(ss[:])
	}
	if err := s.Store.CreateEvidence(ctx, &e, html, shot); err != nil {
		s.writeStoreError(w, err)
		return
	}
	if body.VisitID != "" {
		s.Store.SetVisitStatus(ctx, body.VisitID, store.VisitDone, e.ID)
	}
	done, _ := s.Store.CompleteVisits(ctx, e.URL, e.PersonID, e.ID)
	n := len(done)
	if body.VisitID != "" {
		n = max(n, 1)
	}
	writeJSON(w, http.StatusCreated, map[string]any{"evidence": e, "visits_completed": n})
}

// handleEvidenceText returns the readable text, metadata and links of a
// captured page, as the page tool does for a live one.
func (s *Server) handleEvidenceText(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	e, err := s.Store.GetEvidence(ctx, urlParam(r, "id"))
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	html, err := s.Store.EvidenceContent(ctx, e.ID, false)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	maxChars := 30000
	if v, err := strconv.Atoi(r.URL.Query().Get("max_chars")); err == nil {
		maxChars = min(max(v, 1000), 100000)
	}
	p, err := tools.ParsePage(e.URL, firstNonEmpty(e.FinalURL, e.URL), e.StatusCode, firstNonEmpty(e.Headers["Content-Type"], "text/html"), html, maxChars)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"evidence": e, "page": p})
}
