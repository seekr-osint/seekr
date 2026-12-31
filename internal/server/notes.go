package server

import (
	"context"
	"errors"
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
	// maxOpenQuestions caps the list handed to the next run.
	maxOpenQuestions = 20
)

// handleAppendNote takes a one-line fact about a person. From an AI client it
// becomes a suggested note that waits for review; from anyone else it is
// added to the notes, marked with who added it and when.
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
	unchanged := func(msg string) {
		writeJSON(w, http.StatusOK, map[string]any{"status": "unchanged", "message": msg})
	}
	if hasNote(p.Notes, text) {
		unchanged("the notes already say this")
		return
	}
	g := store.NoteSuggestion{PersonID: id, Text: text, SourceURL: src, Source: writeSource(r), CreatedAt: time.Now().UTC().Format(time.RFC3339)}
	if r.Header.Get("X-Seekr") != "mcp" {
		if err := s.Store.AppendNote(ctx, id, g.Line()); err != nil {
			s.writeStoreError(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"status": "added", "note": g.Line()})
		return
	}
	// AI clients suggest; a note that was decided once is not asked again.
	old, err := s.Store.ListNoteSuggestions(ctx, id, "")
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	for _, o := range old {
		if !hasNote(o.Text, text) {
			continue
		}
		switch o.Status {
		case store.SuggestionPending:
			unchanged("this note was already suggested and waits for review")
		case store.SuggestionRejected:
			unchanged("the investigator removed this note before; do not suggest it again")
		default:
			unchanged("the investigator already accepted this note")
		}
		return
	}
	if err := s.Store.CreateNoteSuggestion(ctx, &g); err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, g)
}

// handleDecideNoteSuggestion keeps a suggested note (adds it to the notes),
// removes it, or marks it as turned into an identifier.
func (s *Server) handleDecideNoteSuggestion(status string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Seekr") == "mcp" {
			writeError(w, http.StatusForbidden, "AI clients cannot review suggested notes")
			return
		}
		ctx := r.Context()
		g, err := s.Store.DecideNoteSuggestion(ctx, urlParam(r, "id"), urlParam(r, "nid"), status, actorFrom(ctx).Name)
		if errors.Is(err, store.ErrDecided) {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		if err != nil {
			s.writeStoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, g)
	}
}

func (s *Server) handleNoteHistory(w http.ResponseWriter, r *http.Request) {
	out, err := s.Store.ListNoteVersions(r.Context(), urlParam(r, "id"))
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleClearNoteHistory(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.ClearNoteVersions(r.Context(), urlParam(r, "id")); err != nil {
		s.writeStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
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
		Text          string    `json:"text"`
		OpenQuestions *[]string `json:"open_questions"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	e := store.AILogEntry{PersonID: urlParam(r, "id"), Source: writeSource(r), Text: truncate(body.Text, maxAILogChars)}
	if e.Text == "" {
		writeError(w, http.StatusBadRequest, "text is required")
		return
	}
	if body.OpenQuestions != nil {
		open := store.StringList{}
		for _, q := range *body.OpenQuestions {
			if q = truncate(mdLine(q), 300); q != "" && len(open) < maxOpenQuestions {
				open = append(open, q)
			}
		}
		e.OpenQuestions = &open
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

// renderPrompt renders an MCP prompt for an actor. The research prompt also
// lists the questions earlier runs left open, so they are worked on without
// relying on the model to look them up.
func (s *Server) renderPrompt(ctx context.Context, a *Actor, p mcpPrompt, args map[string]string) string {
	text := p.render(args)
	id := args["person_id"]
	if p.name != "research_person" || id == "" || !a.Access.CanSeePerson(id) {
		return text
	}
	if cases, _ := s.visibleCases(ctx, a, id); len(cases) > 0 {
		var b strings.Builder
		for _, c := range cases {
			fmt.Fprintf(&b, "- %s (case_id %s)", mdLine(c.Name), c.ID)
			if c.Purpose != "" {
				b.WriteString(": " + truncate(mdLine(c.Purpose), 300))
			}
			b.WriteString("\n")
		}
		text += "\n\nThe person is part of these cases; get_case shows who else is:\n" + wrapUntrustedText("cases", strings.TrimSpace(b.String()))
	}
	open, err := s.Store.OpenQuestions(ctx, id)
	if err != nil || len(open) == 0 {
		return text
	}
	return text + "\n\nEarlier runs left these questions open. Work on them first, unless the focus above says otherwise:\n" +
		wrapUntrustedText("AI log", "- "+strings.Join(open, "\n- "))
}
