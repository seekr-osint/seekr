package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"

	"github.com/seekr-osint/seekr/internal/store"
)

// --- cases --------------------------------------------------------------------

func (s *Server) handleListCases(w http.ResponseWriter, r *http.Request) {
	cases, err := s.Store.ListCases(r.Context())
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	acc := actorFrom(r.Context()).Access
	status, assignee := s.caseFilterFromQuery(r)
	me := ""
	if u := currentUser(r.Context()); u != nil {
		me = u.ID
	}
	out := []store.Case{}
	for _, c := range cases {
		if acc.CanSeeCase(c.ID) && caseMatches(c, status, assignee, me) {
			out = append(out, c)
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func validateCase(c *store.Case) string {
	c.Name = strings.TrimSpace(c.Name)
	if c.Name == "" {
		return "name is required"
	}
	if c.Proxy != "" {
		u, err := url.Parse(c.Proxy)
		if err != nil || u.Host == "" || !strings.Contains("http https socks5 socks5h", u.Scheme) {
			return "proxy must look like socks5://127.0.0.1:9050 or http://host:port"
		}
	}
	if c.RetentionUntil != "" {
		if _, err := time.Parse("2006-01-02", c.RetentionUntil); err != nil {
			return "retention_until must be a date (YYYY-MM-DD)"
		}
	}
	return ""
}

func (s *Server) handleCreateCase(w http.ResponseWriter, r *http.Request) {
	var c store.Case
	if !readJSON(w, r, &c) {
		return
	}
	if msg := validateCase(&c); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	if msg := s.assigneeError(r, c.AssigneeID); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	c.CreatedBy = ""
	if u := currentUser(r.Context()); u != nil {
		c.CreatedBy = u.ID
	}
	if err := s.Store.CreateCase(r.Context(), &c); err != nil {
		s.writeStoreError(w, err)
		return
	}
	created, err := s.Store.GetCase(r.Context(), c.ID)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleGetCase(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := urlParam(r, "id")
	c, err := s.Store.GetCase(ctx, id)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	people, err := s.Store.CasePeople(ctx, id)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	members, _ := s.Store.CaseMembers(ctx, id)
	evidence, _ := s.Store.ListEvidence(ctx, id, "")
	evidence = filter(evidence, func(e store.Evidence) bool { return e.PersonID == "" || s.canSeePerson(r, e.PersonID) })
	a := actorFrom(ctx)
	writeJSON(w, http.StatusOK, map[string]any{
		"case": c, "people": visiblePeople(r, people), "members": members, "evidence": evidence,
		"can_edit":   a.Access.CanEditCase(id),
		"can_manage": a.Admin || (a.User != nil && a.User.ID == c.CreatedBy),
		"expired":    retentionExpired(c),
	})
}

// retentionExpired reports whether a case is past its retention date.
func retentionExpired(c store.Case) bool {
	if c.RetentionUntil == "" {
		return false
	}
	t, err := time.Parse("2006-01-02", c.RetentionUntil)
	return err == nil && time.Now().After(t.Add(24*time.Hour))
}

func (s *Server) handleUpdateCase(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	existing, err := s.Store.GetCase(ctx, urlParam(r, "id"))
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	c := existing
	if !readJSON(w, r, &c) {
		return
	}
	c.ID, c.CreatedBy = existing.ID, existing.CreatedBy
	if msg := validateCase(&c); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	if c.AssigneeID != existing.AssigneeID {
		if msg := s.assigneeError(r, c.AssigneeID); msg != "" {
			writeError(w, http.StatusBadRequest, msg)
			return
		}
	}
	// Only admins and the creator may change who can see a case.
	if c.Visibility != existing.Visibility && !s.canManageCase(r, existing) {
		writeError(w, http.StatusForbidden, "only the case creator or an admin can change its visibility")
		return
	}
	if err := s.Store.UpdateCase(ctx, &c); err != nil {
		s.writeStoreError(w, err)
		return
	}
	updated, _ := s.Store.GetCase(ctx, c.ID)
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) canManageCase(r *http.Request, c store.Case) bool {
	a := actorFrom(r.Context())
	return a.Admin || (a.User != nil && a.User.ID == c.CreatedBy)
}

func (s *Server) handleDeleteCase(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.DeleteCase(r.Context(), urlParam(r, "id")); err != nil {
		s.writeStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handlePurgeCase deletes a case with its evidence and every person only in
// this case: the "delete everything when the retention period ends" action.
func (s *Server) handlePurgeCase(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	c, err := s.Store.GetCase(ctx, urlParam(r, "id"))
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	if !s.canManageCase(r, c) {
		writeError(w, http.StatusForbidden, "only the case creator or an admin can purge a case")
		return
	}
	n, err := s.Store.PurgeCase(ctx, c.ID)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	s.removeDeletedVideos(ctx)
	writeJSON(w, http.StatusOK, map[string]any{"deleted_people": n})
}

func (s *Server) handleAddCasePerson(w http.ResponseWriter, r *http.Request) {
	pid := urlParam(r, "pid")
	if !s.canSeePerson(r, pid) {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if _, err := s.Store.GetPerson(r.Context(), pid); err != nil {
		s.writeStoreError(w, err)
		return
	}
	if err := s.Store.AddCasePerson(r.Context(), urlParam(r, "id"), pid); err != nil {
		s.writeStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleRemoveCasePerson(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.RemoveCasePerson(r.Context(), urlParam(r, "id"), urlParam(r, "pid")); err != nil {
		s.writeStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleSetCaseMembers(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	c, err := s.Store.GetCase(ctx, urlParam(r, "id"))
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	if !s.canManageCase(r, c) {
		writeError(w, http.StatusForbidden, "only the case creator or an admin can change members")
		return
	}
	var members []store.CaseMember
	if !readJSON(w, r, &members) {
		return
	}
	for i := range members {
		if members[i].Role != "viewer" {
			members[i].Role = "editor"
		}
	}
	if err := s.Store.SetCaseMembers(ctx, c.ID, members); err != nil {
		s.writeStoreError(w, err)
		return
	}
	out, _ := s.Store.CaseMembers(ctx, c.ID)
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleCaseTimeline(w http.ResponseWriter, r *http.Request) {
	tl, err := s.Store.CaseTimeline(r.Context(), urlParam(r, "id"))
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	out := []store.TimelineEntry{}
	for _, e := range tl {
		if e.PersonID == "" || s.canSeePerson(r, e.PersonID) {
			out = append(out, e)
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleCreateCaseEvent(w http.ResponseWriter, r *http.Request) {
	var e store.CaseEvent
	if !readJSON(w, r, &e) {
		return
	}
	e.CaseID = urlParam(r, "id")
	e.Title = strings.TrimSpace(e.Title)
	if e.Title == "" || strings.TrimSpace(e.Date) == "" {
		writeError(w, http.StatusBadRequest, "date and title are required")
		return
	}
	if e.PersonID != "" && !s.canSeePerson(r, e.PersonID) {
		writeError(w, http.StatusBadRequest, "referenced record does not exist")
		return
	}
	if err := s.Store.CreateCaseEvent(r.Context(), &e); err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, e)
}

func (s *Server) handleDeleteCaseEvent(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.DeleteCaseEvent(r.Context(), urlParam(r, "id"), urlParam(r, "eid")); err != nil {
		s.writeStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handlePersonCases(w http.ResponseWriter, r *http.Request) {
	cases, err := s.Store.PersonCases(r.Context(), urlParam(r, "id"))
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	acc := actorFrom(r.Context()).Access
	out := []store.Case{}
	for _, c := range cases {
		if acc.CanSeeCase(c.ID) {
			out = append(out, c)
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// --- evidence -----------------------------------------------------------------

func (s *Server) handlePersonEvidence(w http.ResponseWriter, r *http.Request) {
	ev, err := s.personEvidence(r.Context(), urlParam(r, "id"))
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ev)
}

// personEvidence lists a person's captures, without those of cases the
// actor cannot see.
func (s *Server) personEvidence(ctx context.Context, personID string) ([]store.Evidence, error) {
	ev, err := s.Store.ListEvidence(ctx, "", personID)
	if err != nil {
		return nil, err
	}
	acc := actorFrom(ctx).Access
	return filter(ev, func(e store.Evidence) bool { return e.CaseID == "" || acc.CanSeeCase(e.CaseID) }), nil
}

// evidenceAccess hides captures of hidden cases or people and blocks
// changes by case viewers.
func (s *Server) evidenceAccess(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e, err := s.Store.GetEvidence(r.Context(), urlParam(r, "id"))
		if err != nil {
			s.writeStoreError(w, err)
			return
		}
		acc := actorFrom(r.Context()).Access
		if (e.CaseID != "" && !acc.CanSeeCase(e.CaseID)) || (e.PersonID != "" && !acc.CanSeePerson(e.PersonID)) {
			writeError(w, http.StatusNotFound, "not found")
			return
		}
		if r.Method != http.MethodGet && e.CaseID != "" && !acc.CanEditCase(e.CaseID) {
			writeError(w, http.StatusForbidden, "you can only view this case")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// CaptureRequest asks to capture a web page as evidence.
type CaptureRequest struct {
	URL        string `json:"url"`
	CaseID     string `json:"case_id"`
	PersonID   string `json:"person_id"`
	Note       string `json:"note"`
	Screenshot bool   `json:"screenshot"`
}

func (s *Server) handleCaptureEvidence(w http.ResponseWriter, r *http.Request) {
	var req CaptureRequest
	if !readJSON(w, r, &req) {
		return
	}
	e, status, msg := s.captureEvidence(r.Context(), req)
	if msg != "" {
		writeError(w, status, msg)
		return
	}
	// A person capturing a page an AI asked for answers that request.
	if actorFrom(r.Context()).Via == "web" {
		s.Store.CompleteVisits(r.Context(), e.URL, e.PersonID, e.ID)
	}
	writeJSON(w, http.StatusCreated, e)
}

// evidenceTarget checks that the actor may add evidence to the case and
// person, and returns the proxy lookups for them use.
func (s *Server) evidenceTarget(ctx context.Context, caseID, personID string) (proxy string, status int, msg string) {
	a := actorFrom(ctx)
	if caseID == "" && personID == "" {
		return "", http.StatusBadRequest, "case_id or person_id is required"
	}
	if caseID != "" {
		c, err := s.Store.GetCase(ctx, caseID)
		if err != nil || !a.Access.CanSeeCase(c.ID) {
			return "", http.StatusBadRequest, "case does not exist"
		}
		if !a.Access.CanEditCase(c.ID) {
			return "", http.StatusForbidden, "you can only view this case"
		}
		proxy = c.Proxy
	}
	if personID != "" {
		if _, err := s.Store.GetPerson(ctx, personID); err != nil || !a.Access.CanSeePerson(personID) {
			return "", http.StatusBadRequest, "person does not exist"
		}
		if proxy == "" {
			proxy = s.Store.PersonProxy(ctx, personID)
		}
	}
	return proxy, 0, ""
}

// captureEvidence fetches a page, hashes it, optionally screenshots it with
// a headless browser and stores the capture.
func (s *Server) captureEvidence(ctx context.Context, req CaptureRequest) (store.Evidence, int, string) {
	a := actorFrom(ctx)
	req.URL = strings.TrimSpace(req.URL)
	u, err := url.Parse(req.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return store.Evidence{}, http.StatusBadRequest, "url must be an http(s) URL"
	}
	proxy, status, msg := s.evidenceTarget(ctx, req.CaseID, req.PersonID)
	if status != 0 {
		return store.Evidence{}, status, msg
	}
	// Captures requested by scripts and AI clients may not reach into the
	// local network; a person in the web interface may capture anything.
	if a.Via != "web" {
		if err := publicHost(ctx, u.Hostname()); err != nil {
			return store.Evidence{}, http.StatusBadRequest, err.Error()
		}
	}
	if sess := s.sessionFor(ctx, u.Hostname()); sess != nil && s.browserPath() != "" {
		return s.captureWithSession(ctx, req, proxy, sess)
	}
	cs := s.clientsForProxy(proxy)
	hc := cs.HTTP
	if a.Via != "web" {
		hc = publicOnly(hc)
	}
	resp, err := hc.Get(ctx, req.URL, map[string]string{"Accept": "text/html,application/xhtml+xml,*/*;q=0.8"})
	if err != nil {
		return store.Evidence{}, http.StatusBadGateway, "could not fetch the page: " + err.Error()
	}
	e := store.Evidence{
		CaseID: req.CaseID, PersonID: req.PersonID, URL: req.URL, FinalURL: resp.FinalURL,
		Note: strings.TrimSpace(req.Note), StatusCode: resp.StatusCode, Headers: map[string]string{},
		CapturedBy: a.Name, CapturedAt: time.Now().UTC().Format(time.RFC3339),
	}
	for _, h := range []string{"Content-Type", "Date", "Last-Modified", "Server", "ETag", "Content-Length"} {
		if v := resp.Header.Get(h); v != "" {
			e.Headers[h] = v
		}
	}
	if doc, err := goquery.NewDocumentFromReader(bytes.NewReader(resp.Body)); err == nil {
		e.Title = strings.TrimSpace(doc.Find("title").First().Text())
		if len(e.Title) > 300 {
			e.Title = e.Title[:300]
		}
	}
	sum := sha256.Sum256(resp.Body)
	e.HTMLSHA256 = hex.EncodeToString(sum[:])
	var shot []byte
	if req.Screenshot {
		if a.Via == "web" {
			shot, err = s.screenshot(ctx, req.URL, proxy)
		} else {
			// renderPage also keeps the page's own requests and redirects
			// out of the local network.
			var p *rendered
			if p, err = s.renderPage(ctx, req.URL, renderOptions{Proxy: proxy, Screenshot: true}); err == nil {
				if shot = p.Screenshot; len(shot) == 0 {
					err = errors.New("the browser returned no image")
				}
			}
		}
		if err != nil {
			e.Note = strings.TrimSpace(e.Note + "\n(screenshot failed: " + err.Error() + ")")
		} else {
			ss := sha256.Sum256(shot)
			e.ScreenshotSHA256 = hex.EncodeToString(ss[:])
		}
	}
	if err := s.Store.CreateEvidence(ctx, &e, resp.Body, shot); err != nil {
		return store.Evidence{}, http.StatusInternalServerError, "could not store the capture"
	}
	return e, 0, ""
}

// captureWithSession captures a page of a site with a saved login in the
// headless browser, so the evidence shows what the logged-in account sees.
func (s *Server) captureWithSession(ctx context.Context, req CaptureRequest, proxy string, sess *SiteSession) (store.Evidence, int, string) {
	a := actorFrom(ctx)
	if err := s.useSession(ctx, sess.Domain); err != nil {
		if sb, ok := err.(*sessionBlocked); ok {
			return store.Evidence{}, http.StatusTooManyRequests, sb.msg
		}
		return store.Evidence{}, http.StatusBadGateway, err.Error()
	}
	// The login's own connection, not the case's (see readPage).
	r, err := s.renderPage(ctx, req.URL, renderOptions{Proxy: sess.Proxy, Cookies: sess.Cookies, UserAgent: sess.UserAgent,
		Screenshot: req.Screenshot, Profile: sess.Domain})
	if err != nil {
		s.noteSessionUse(ctx, sess.Domain, "error: "+err.Error())
		return store.Evidence{}, http.StatusBadGateway, "could not load the page: " + err.Error()
	}
	note := strings.TrimSpace(req.Note + "\n(captured in a browser logged in to " + sessionName(sess) + ")")
	if reason, pause := detectChallenge(sess.Domain, r.Status, r.FinalURL, string(r.HTML), ""); reason != "" {
		s.sessionOutcome(ctx, sess.Domain, "paused", reason, pause)
		note += "\n(the site showed a security check or rate limit: " + reason + "; the login is paused for " + pause.String() + ")"
	} else if loginWall(sess.Domain, r.FinalURL) {
		s.noteSessionUse(ctx, sess.Domain, "login required")
		note += "\n(the site showed its login page: the saved login has probably expired)"
	} else {
		s.noteSessionUse(ctx, sess.Domain, "ok")
	}
	e := store.Evidence{
		CaseID: req.CaseID, PersonID: req.PersonID, URL: req.URL, FinalURL: r.FinalURL,
		Note: strings.TrimSpace(note), StatusCode: r.Status, Headers: map[string]string{"Content-Type": firstNonEmpty(r.MimeType, "text/html")},
		CapturedBy: a.Name, CapturedAt: time.Now().UTC().Format(time.RFC3339),
	}
	if doc, err := goquery.NewDocumentFromReader(bytes.NewReader(r.HTML)); err == nil {
		e.Title = strings.TrimSpace(doc.Find("title").First().Text())
		if len(e.Title) > 300 {
			e.Title = e.Title[:300]
		}
	}
	sum := sha256.Sum256(r.HTML)
	e.HTMLSHA256 = hex.EncodeToString(sum[:])
	if req.Screenshot {
		if len(r.Screenshot) == 0 {
			e.Note = strings.TrimSpace(e.Note + "\n(screenshot failed)")
		} else {
			ss := sha256.Sum256(r.Screenshot)
			e.ScreenshotSHA256 = hex.EncodeToString(ss[:])
		}
	}
	if err := s.Store.CreateEvidence(ctx, &e, r.HTML, r.Screenshot); err != nil {
		return store.Evidence{}, http.StatusInternalServerError, "could not store the capture"
	}
	return e, 0, ""
}

func (s *Server) handleGetEvidence(w http.ResponseWriter, r *http.Request) {
	e, err := s.Store.GetEvidence(r.Context(), urlParam(r, "id"))
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, e)
}

// handleEvidenceHTML serves the captured HTML as an inert download: it is
// sandboxed and never rendered with seekr's origin.
func (s *Server) handleEvidenceHTML(w http.ResponseWriter, r *http.Request) {
	id := urlParam(r, "id")
	b, err := s.Store.EvidenceContent(r.Context(), id, false)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	if r.URL.Query().Get("view") == "1" {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	} else {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", `attachment; filename="evidence-`+id+`.html"`)
	}
	w.Write(b)
}

func (s *Server) handleEvidenceScreenshot(w http.ResponseWriter, r *http.Request) {
	b, err := s.Store.EvidenceContent(r.Context(), urlParam(r, "id"), true)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.Write(b)
}

func (s *Server) handleUpdateEvidence(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Note string `json:"note"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if err := s.Store.UpdateEvidenceNote(r.Context(), urlParam(r, "id"), body.Note); err != nil {
		s.writeStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleDeleteEvidence(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.DeleteEvidence(r.Context(), urlParam(r, "id")); err != nil {
		s.writeStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- headless browser ---------------------------------------------------------

// browserPath finds a Chromium-based browser for screenshots and PDFs.
func (s *Server) browserPath() string {
	if p := s.Config.Capture.BrowserPath; p != "" {
		return p
	}
	if p := os.Getenv("SEEKR_BROWSER"); p != "" {
		return p
	}
	for _, name := range []string{"chromium", "chromium-browser", "google-chrome", "google-chrome-stable", "chrome", "microsoft-edge", "msedge"} {
		if p, err := exec.LookPath(name); err == nil {
			return p
		}
	}
	var candidates []string
	switch runtime.GOOS {
	case "darwin":
		candidates = []string{
			"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
			"/Applications/Chromium.app/Contents/MacOS/Chromium",
			"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
		}
	case "windows":
		for _, base := range []string{os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)"), os.Getenv("LOCALAPPDATA")} {
			if base != "" {
				candidates = append(candidates,
					filepath.Join(base, `Google\Chrome\Application\chrome.exe`),
					filepath.Join(base, `Microsoft\Edge\Application\msedge.exe`))
			}
		}
	default:
		matches, _ := filepath.Glob("/opt/pw-browsers/chromium*/chrome-linux/chrome")
		candidates = append([]string{"/opt/pw-browsers/chromium"}, matches...)
	}
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c
		}
	}
	return ""
}

// runBrowser runs the headless browser with args plus an output flag
// writing to a temporary file, and returns that file's bytes.
func (s *Server) runBrowser(ctx context.Context, outFlag, ext, target, proxy string, extra ...string) ([]byte, error) {
	bin := s.browserPath()
	if bin == "" {
		return nil, errNoBrowser
	}
	dir, err := os.MkdirTemp("", "seekr-browser-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	out := filepath.Join(dir, "out"+ext)
	args := []string{"--headless=new", "--disable-gpu", "--no-sandbox", "--hide-scrollbars", "--no-first-run",
		"--user-data-dir=" + filepath.Join(dir, "profile"), outFlag + "=" + out}
	if proxy == "" {
		proxy = s.Config.Scan.Proxy
	}
	if proxy != "" {
		args = append(args, "--proxy-server="+strings.Replace(proxy, "socks5h://", "socks5://", 1))
	}
	if s.Config.Scan.UserAgent != "" {
		args = append(args, "--user-agent="+s.Config.Scan.UserAgent)
	}
	args = append(append(args, extra...), target)
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	if outp, err := cmd.CombinedOutput(); err != nil {
		msg := strings.TrimSpace(string(outp))
		if len(msg) > 300 {
			msg = msg[len(msg)-300:]
		}
		return nil, &browserError{err: err, output: msg}
	}
	return os.ReadFile(out)
}

type browserError struct {
	err    error
	output string
}

func (e *browserError) Error() string {
	if e.output != "" {
		return e.err.Error() + ": " + e.output
	}
	return e.err.Error()
}

type constError string

func (e constError) Error() string { return string(e) }

const errNoBrowser = constError("no Chromium-based browser found; set capture.browser_path in config.toml")

func (s *Server) screenshot(ctx context.Context, target, proxy string) ([]byte, error) {
	return s.runBrowser(ctx, "--screenshot", ".png", target, proxy, "--window-size=1366,2400")
}
