package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/seekr-osint/seekr/internal/store"
)

// maxSuggestedIdentifiers limits the identifiers of one suggested person.
const maxSuggestedIdentifiers = 10

// personSuggestions lists the people suggested for a person, without naming
// cases and people the actor may not see.
func (s *Server) personSuggestions(r *http.Request, personID, status string) ([]store.PersonSuggestion, error) {
	list, err := s.Store.ListPersonSuggestions(r.Context(), personID, status)
	acc := actorFrom(r.Context()).Access
	for i := range list {
		if !acc.CanSeeCase(list[i].CaseID) {
			list[i].CaseID = ""
		}
		list[i].Matches = slices.DeleteFunc(list[i].Matches, func(p store.PersonRef) bool { return !acc.CanSeePerson(p.ID) })
	}
	return list, err
}

// visibleCases returns the cases of a person that the actor may see.
func (s *Server) visibleCases(ctx context.Context, a *Actor, personID string) ([]store.Case, error) {
	cases, err := s.Store.PersonCases(ctx, personID)
	return slices.DeleteFunc(cases, func(c store.Case) bool { return !a.Access.CanSeeCase(c.ID) }), err
}

func (s *Server) handleListPersonSuggestions(w http.ResponseWriter, r *http.Request) {
	list, err := s.personSuggestions(r, urlParam(r, "id"), r.URL.Query().Get("status"))
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleCreatePersonSuggestion(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	person, err := s.Store.GetPerson(ctx, urlParam(r, "id"))
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	var body store.PersonSuggestion
	if !readJSON(w, r, &body) {
		return
	}
	g := store.PersonSuggestion{
		PersonID: person.ID, Name: strings.Join(strings.Fields(body.Name), " "), Summary: truncate(strings.TrimSpace(body.Summary), 300),
		Relation: truncate(strings.TrimSpace(body.Relation), 60), CaseID: strings.TrimSpace(body.CaseID), Reason: truncate(strings.TrimSpace(body.Reason), 1000),
		SourceURL: strings.TrimSpace(body.SourceURL), Confidence: min(max(body.Confidence, 1), 100), Source: writeSource(r),
	}
	bad := func(format string, a ...any) { writeError(w, http.StatusBadRequest, fmt.Sprintf(format, a...)) }
	switch {
	case g.Name == "" || len([]rune(g.Name)) > 200:
		bad("name is required, at most 200 characters")
		return
	case store.SameName(person, g.Name):
		bad("%s is the researched person; suggest other names with propose_profile_field (aliases)", g.Name)
		return
	case g.Relation == "" && g.CaseID == "":
		bad("say how the person is connected: relation, case_id, or both")
		return
	case g.Reason == "":
		bad("reason is required: say how they are connected and where you found it")
		return
	case len(body.Identifiers) > maxSuggestedIdentifiers:
		bad("at most %d identifiers", maxSuggestedIdentifiers)
		return
	}
	if g.SourceURL != "" {
		if u, err := url.Parse(g.SourceURL); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || len(g.SourceURL) > 2000 {
			bad("source_url must be an http(s) URL")
			return
		}
	}
	if g.CaseID != "" {
		cases, err := s.visibleCases(ctx, actorFrom(ctx), person.ID)
		if err != nil {
			s.writeStoreError(w, err)
			return
		}
		if !slices.ContainsFunc(cases, func(c store.Case) bool { return c.ID == g.CaseID }) {
			bad("case_id must be a case of the researched person")
			return
		}
	}
	for _, id := range body.Identifiers {
		it := store.Item{Kind: id.Kind, Value: id.Value}
		if msg := s.normalizeItem(ctx, &it); msg != "" {
			bad("identifier %q: %s", id.Kind, msg)
			return
		}
		g.Identifiers = append(g.Identifiers, store.SuggestedIdentifier{Kind: it.Kind, Value: it.Value})
	}
	// Someone already recorded as related needs no suggestion.
	rels, err := s.Store.ListRelations(ctx, person.ID)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	for _, rel := range rels {
		other := rel.OtherID
		if !rel.Outgoing {
			other = rel.PersonID
		}
		if p, err := s.Store.GetPerson(ctx, other); err == nil && s.canSeePerson(r, other) && store.SameName(p, g.Name) {
			writeJSON(w, http.StatusOK, map[string]any{"status": "unchanged", "message": "this person is already recorded and related", "person_id": other})
			return
		}
	}
	old, err := s.Store.CreatePersonSuggestion(ctx, &g)
	if errors.Is(err, store.ErrTooManySuggestions) {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	if old != nil {
		msg := "the investigator rejected this person before; do not suggest them again"
		if old.Status == store.SuggestionAccepted {
			msg = "this person was suggested and accepted before"
		}
		writeJSON(w, http.StatusOK, map[string]any{"status": "unchanged", "message": msg})
		return
	}
	// List it again for the people it may already be.
	if list, err := s.personSuggestions(r, person.ID, store.SuggestionPending); err == nil {
		for _, x := range list {
			if x.ID == g.ID {
				g = x
			}
		}
	}
	writeJSON(w, http.StatusCreated, g)
}

// handleAcceptPersonSuggestion creates the person. AI clients propose people,
// they do not accept their own ideas.
func (s *Server) handleAcceptPersonSuggestion(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-Seekr") == "mcp" {
		writeError(w, http.StatusForbidden, "AI clients cannot accept or reject suggested people")
		return
	}
	ctx := r.Context()
	personID := urlParam(r, "id")
	g, err := s.Store.GetPersonSuggestion(ctx, personID, urlParam(r, "sid"))
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	var body struct {
		Name       string   `json:"name"`
		Relation   string   `json:"relation"`
		CaseIDs    []string `json:"case_ids"`
		ExistingID string   `json:"existing_id"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	acc := actorFrom(ctx).Access
	d := store.PersonDecision{Name: strings.TrimSpace(body.Name), Relation: strings.TrimSpace(body.Relation), CaseIDs: body.CaseIDs, ExistingID: body.ExistingID, By: actorFrom(ctx).Name}
	if d.Name == "" {
		d.Name = g.Name
	}
	if d.Relation == "" && len(d.CaseIDs) == 0 {
		writeError(w, http.StatusBadRequest, "choose a relation or at least one case")
		return
	}
	for _, c := range d.CaseIDs {
		if _, err := s.Store.GetCase(ctx, c); err != nil || !acc.CanEditCase(c) {
			writeError(w, http.StatusBadRequest, "you cannot add people to one of these cases")
			return
		}
	}
	if d.ExistingID != "" {
		if _, err := s.Store.GetPerson(ctx, d.ExistingID); err != nil || d.ExistingID == personID || !acc.CanSeePerson(d.ExistingID) {
			writeError(w, http.StatusBadRequest, "existing_id must be another recorded person")
			return
		}
	}
	id, err := s.Store.AcceptPersonSuggestion(ctx, personID, g.ID, d)
	if errors.Is(err, store.ErrDecided) {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	p, err := s.Store.GetPerson(ctx, id)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) handleRejectPersonSuggestion(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-Seekr") == "mcp" {
		writeError(w, http.StatusForbidden, "AI clients cannot accept or reject suggested people")
		return
	}
	err := s.Store.RejectPersonSuggestion(r.Context(), urlParam(r, "id"), urlParam(r, "sid"), actorFrom(r.Context()).Name)
	if errors.Is(err, store.ErrDecided) {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// connection describes how a suggested person is connected.
func connection(g store.PersonSuggestion) string {
	switch {
	case g.Relation != "" && g.CaseID != "":
		return g.Relation + ", same case"
	case g.Relation != "":
		return g.Relation
	}
	return "same case"
}
