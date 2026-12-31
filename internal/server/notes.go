package server

import (
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/seekr-osint/seekr/internal/store"
)

const (
	// maxNoteChars keeps appended notes to single facts; longer texts of AI
	// clients belong in the AI log.
	maxNoteChars  = 300
	maxAILogChars = 50000
)

// handleAppendNote adds a one-line fact to a person's notes, marked with
// who added it and when: "- Drives a brown car (ai:claude, 2026-12-31)".
func (s *Server) handleAppendNote(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Text      string `json:"text"`
		SourceURL string `json:"source_url"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	text := strings.TrimSpace(strings.TrimPrefix(mdLine(body.Text), "- "))
	if text == "" {
		writeError(w, http.StatusBadRequest, "the note is empty")
		return
	}
	if n := utf8.RuneCountInString(text); n > maxNoteChars {
		writeError(w, http.StatusBadRequest, fmt.Sprintf(
			"the note has %d characters, %d at most: notes are for single short facts. Write reports and summaries to the AI log (add_ai_log)", n, maxNoteChars))
		return
	}
	src := mdLine(body.SourceURL)
	if src != "" && !strings.HasPrefix(src, "https://") && !strings.HasPrefix(src, "http://") {
		writeError(w, http.StatusBadRequest, "source_url must be an http(s) URL")
		return
	}
	ctx, id := r.Context(), urlParam(r, "id")
	p, err := s.Store.GetPerson(ctx, id)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	if hasNote(p.Notes, text) {
		writeJSON(w, http.StatusOK, map[string]any{"status": "unchanged", "message": "the notes already say this"})
		return
	}
	marks := []string{writeSource(r), time.Now().UTC().Format("2006-01-02")}
	if src != "" {
		marks = append(marks, src)
	}
	line := fmt.Sprintf("- %s (%s)", text, strings.Join(marks, ", "))
	if err := s.Store.AppendNote(ctx, id, line); err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"status": "added", "note": line})
}

// hasNote reports whether a line of the notes already states text, with or
// without a "(source, date)" mark behind it.
func hasNote(notes, text string) bool {
	norm := func(s string) string { return strings.TrimRight(strings.ToLower(s), ". ") }
	want := norm(text)
	for _, l := range strings.Split(notes, "\n") {
		l = strings.TrimLeft(mdLine(l), "-* ")
		if norm(l) == want {
			return true
		}
		if i := strings.LastIndex(l, " ("); i > 0 && norm(l[:i]) == want {
			return true
		}
	}
	return false
}

func (s *Server) handleListAILog(w http.ResponseWriter, r *http.Request) {
	out, err := s.Store.ListAILog(r.Context(), urlParam(r, "id"))
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleAddAILog(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Text string `json:"text"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	e := store.AILogEntry{PersonID: urlParam(r, "id"), Source: writeSource(r), Text: truncate(body.Text, maxAILogChars)}
	if e.Text == "" {
		writeError(w, http.StatusBadRequest, "text is required")
		return
	}
	if err := s.Store.AddAILog(r.Context(), &e); err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, e)
}

func (s *Server) handleDeleteAILog(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.DeleteAILog(r.Context(), urlParam(r, "id"), urlParam(r, "lid")); err != nil {
		s.writeStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
