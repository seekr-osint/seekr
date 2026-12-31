package server

import (
	"net/http"
	"strings"
	"time"

	"github.com/seekr-osint/seekr/internal/store"
)

// assigneeError checks that a case or task is assigned to an existing user.
func (s *Server) assigneeError(r *http.Request, id string) string {
	if id == "" {
		return ""
	}
	if _, err := s.Store.GetUser(r.Context(), id); err != nil {
		return "assigned user does not exist"
	}
	return ""
}

// handleListUserNames lists the users that work can be assigned to. It has no
// password data, so every signed-in user may read it.
func (s *Server) handleListUserNames(w http.ResponseWriter, r *http.Request) {
	us, err := s.Store.ListUsers(r.Context())
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	out := make([]map[string]string, 0, len(us))
	for _, u := range us {
		out = append(out, map[string]string{"id": u.ID, "username": u.Username, "role": u.Role})
	}
	writeJSON(w, http.StatusOK, out)
}

// caseMatches applies the status and assignee filters of the case list.
// status: open, on_hold, closed, or active (open and on hold). assignee: me,
// none, or a user id.
func caseMatches(c store.Case, status, assignee, me string) bool {
	switch status {
	case "":
	case "active":
		if c.Status == "closed" {
			return false
		}
	default:
		if c.Status != status {
			return false
		}
	}
	switch assignee {
	case "":
	case "none":
		return c.AssigneeID == ""
	case "me":
		return me != "" && c.AssigneeID == me
	default:
		return c.AssigneeID == assignee
	}
	return true
}

func (s *Server) caseFilterFromQuery(r *http.Request) (status, assignee string) {
	q := r.URL.Query()
	return q.Get("status"), q.Get("assignee")
}

// dateOK checks a YYYY-MM-DD date, or an empty string.
func dateOK(v string) bool {
	if v == "" {
		return true
	}
	_, err := time.Parse("2006-01-02", v)
	return err == nil
}

func (s *Server) handleListCaseTasks(w http.ResponseWriter, r *http.Request) {
	tasks, err := s.Store.ListCaseTasks(r.Context(), urlParam(r, "id"))
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, tasks)
}

func (s *Server) handleCreateCaseTask(w http.ResponseWriter, r *http.Request) {
	var body store.CaseTask
	if !readJSON(w, r, &body) {
		return
	}
	body.Title = strings.TrimSpace(body.Title)
	if body.Title == "" || len([]rune(body.Title)) > 300 {
		writeError(w, http.StatusBadRequest, "a task needs a title of up to 300 characters")
		return
	}
	if !dateOK(body.Due) {
		writeError(w, http.StatusBadRequest, "due must be a date (YYYY-MM-DD)")
		return
	}
	if msg := s.assigneeError(r, body.AssigneeID); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	body.CaseID = urlParam(r, "id")
	body.Done = false
	body.CreatedBy = ""
	if u := currentUser(r.Context()); u != nil {
		body.CreatedBy = u.ID
	}
	if err := s.Store.CreateCaseTask(r.Context(), &body); err != nil {
		s.writeStoreError(w, err)
		return
	}
	created, err := s.Store.GetCaseTask(r.Context(), body.CaseID, body.ID)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

// handleUpdateCaseTask changes a task. Fields left out of the request keep
// their value; done can be set to mark the task finished.
func (s *Server) handleUpdateCaseTask(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	caseID, tid := urlParam(r, "id"), urlParam(r, "tid")
	existing, err := s.Store.GetCaseTask(ctx, caseID, tid)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	t := existing
	if !readJSON(w, r, &t) {
		return
	}
	t.ID, t.CaseID, t.CreatedBy, t.CreatedAt = existing.ID, existing.CaseID, existing.CreatedBy, existing.CreatedAt
	t.Title = strings.TrimSpace(t.Title)
	if t.Title == "" || len([]rune(t.Title)) > 300 {
		writeError(w, http.StatusBadRequest, "a task needs a title of up to 300 characters")
		return
	}
	if !dateOK(t.Due) {
		writeError(w, http.StatusBadRequest, "due must be a date (YYYY-MM-DD)")
		return
	}
	if t.AssigneeID != existing.AssigneeID {
		if msg := s.assigneeError(r, t.AssigneeID); msg != "" {
			writeError(w, http.StatusBadRequest, msg)
			return
		}
	}
	if err := s.Store.UpdateCaseTask(ctx, &t); err != nil {
		s.writeStoreError(w, err)
		return
	}
	updated, err := s.Store.GetCaseTask(ctx, caseID, tid)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteCaseTask(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.DeleteCaseTask(r.Context(), urlParam(r, "id"), urlParam(r, "tid")); err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
