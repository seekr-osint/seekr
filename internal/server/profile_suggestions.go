package server

import (
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/seekr-osint/seekr/internal/store"
)

var (
	partialDate = regexp.MustCompile(`^\d{4}(-\d{2}(-\d{2})?)?$`)
	yearRange   = regexp.MustCompile(`^\d{4}-\d{4}$`)
	// Separators people and AI clients write between two dates of a range.
	rangeSep = regexp.MustCompile(`\s*(?:/|\.\.|–|—|\s-\s|\s+to\s+|\s+and\s+)\s*`)
)

const birthdayFormat = "birthday must be YYYY-MM-DD, or YYYY-MM or YYYY when only that is known, or a range such as 1988/1991"

// birthdayBounds returns the first and last day a partial date covers.
func birthdayBounds(v string) (time.Time, time.Time, bool) {
	if !partialDate.MatchString(v) {
		return time.Time{}, time.Time{}, false
	}
	layout := map[int]string{4: "2006", 7: "2006-01", 10: "2006-01-02"}[len(v)]
	t, err := time.Parse(layout, v)
	if err != nil {
		return t, t, false
	}
	switch len(v) {
	case 4:
		return t, t.AddDate(1, 0, -1), true
	case 7:
		return t, t.AddDate(0, 1, -1), true
	}
	return t, t, true
}

// normalizeBirthday checks a birthday, a single (partial) date or a range
// of two, and writes a range as "start/end".
func normalizeBirthday(v string) (string, string) {
	v = strings.TrimSpace(v)
	if yearRange.MatchString(v) { // 1988-1991: a month has two digits, so this is a range
		v = v[:4] + "/" + v[5:]
	}
	parts := rangeSep.Split(v, -1)
	if len(parts) > 2 {
		return "", birthdayFormat
	}
	var first, last time.Time
	for i, p := range parts {
		lo, hi, ok := birthdayBounds(p)
		if !ok {
			return "", birthdayFormat
		}
		if i == 0 {
			first = lo
		}
		last = hi
	}
	if first.Year() < 1900 || first.After(time.Now()) {
		return "", "birthday is not a valid past date"
	}
	if last.Before(first) {
		return "", "the range must start before it ends"
	}
	if len(parts) == 2 && parts[0] != parts[1] {
		return parts[0] + "/" + parts[1], ""
	}
	return parts[0], ""
}

// Canonical values the person form offers; suggestions are mapped onto
// them so they match the form's choices.
var (
	genderValues      = map[string]string{"female": "Female", "woman": "Female", "f": "Female", "male": "Male", "man": "Male", "m": "Male", "other": "Other"}
	civilStatusValues = []string{"Single", "In a relationship", "Married", "Divorced", "Separated", "Widowed"}
)

// normalizeProfileValue checks a suggested value for a field and returns
// it in the form the person record uses.
func normalizeProfileValue(field, value string) (string, string) {
	value = strings.Join(strings.Fields(value), " ")
	if value == "" {
		return "", "value is required"
	}
	if len(value) > 200 {
		return "", "value is too long (200 characters at most)"
	}
	switch field {
	case "birthday":
		v, msg := normalizeBirthday(value)
		if msg != "" {
			return "", msg
		}
		value = v
	case "gender":
		v, ok := genderValues[strings.ToLower(value)]
		if !ok {
			return "", "gender must be Female, Male or Other"
		}
		value = v
	case "civil_status":
		for _, c := range civilStatusValues {
			if strings.EqualFold(c, value) {
				value = c
			}
		}
	}
	return value, ""
}

// writeSource names who sends a request: "ai:<client>" for AI clients, the
// user's name otherwise.
func writeSource(r *http.Request) string {
	if r.Header.Get("X-Seekr") == "mcp" {
		return "ai:" + firstNonEmpty(r.Header.Get("X-Seekr-Client"), "unknown")
	}
	return actorFrom(r.Context()).Name
}

func (s *Server) handleListProfileSuggestions(w http.ResponseWriter, r *http.Request) {
	status := r.URL.Query().Get("status")
	if status != "" && status != store.SuggestionPending && status != store.SuggestionAccepted && status != store.SuggestionRejected {
		writeError(w, http.StatusBadRequest, "status must be pending, accepted or rejected")
		return
	}
	out, err := s.Store.ListProfileSuggestions(r.Context(), urlParam(r, "id"), status)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleCreateProfileSuggestion(w http.ResponseWriter, r *http.Request) {
	var g store.ProfileSuggestion
	if !readJSON(w, r, &g) {
		return
	}
	g.Field = strings.TrimSpace(g.Field)
	if !slices.Contains(store.ProfileFields, g.Field) {
		writeError(w, http.StatusBadRequest, "field must be one of "+strings.Join(store.ProfileFields, ", "))
		return
	}
	var msg string
	if g.Value, msg = normalizeProfileValue(g.Field, g.Value); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	g.Reason = strings.TrimSpace(g.Reason)
	if g.Reason == "" {
		writeError(w, http.StatusBadRequest, "reason is required: say where you found it")
		return
	}
	g.Reason = truncate(g.Reason, 1000)
	g.Confidence = min(max(g.Confidence, 1), 100)
	g.PersonID = urlParam(r, "id")
	g.Source = writeSource(r)
	created, err := s.Store.CreateProfileSuggestion(r.Context(), &g)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	if !created {
		writeJSON(w, http.StatusOK, map[string]any{"status": "unchanged", "message": "the person already has this value"})
		return
	}
	writeJSON(w, http.StatusCreated, g)
}

// handleDecideProfileSuggestion accepts or rejects a suggestion. Only a
// person decides: AI clients propose, they do not accept their own ideas.
func (s *Server) handleDecideProfileSuggestion(accept bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Seekr") == "mcp" {
			writeError(w, http.StatusForbidden, "AI clients cannot accept or reject profile suggestions")
			return
		}
		ctx := r.Context()
		g, err := s.Store.GetProfileSuggestion(ctx, urlParam(r, "sid"))
		if err != nil || g.PersonID != urlParam(r, "id") {
			writeError(w, http.StatusNotFound, "not found")
			return
		}
		g, err = s.Store.DecideProfileSuggestion(ctx, g.ID, accept, actorFrom(ctx).Name)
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
