package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
)

// maxPendingPeople limits the undecided suggestions of one person.
const maxPendingPeople = 50

// ErrTooManySuggestions is returned when maxPendingPeople is reached.
var ErrTooManySuggestions = errors.New("too many suggested people are waiting for review already")

// SuggestedIdentifier is an identifier of a suggested person.
type SuggestedIdentifier struct {
	Kind  string `json:"kind"`
	Value string `json:"value"`
}

// PersonRef names a person.
type PersonRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// PersonSuggestion proposes a new person connected to PersonID, through a
// relation, a shared case, or both. Nothing is created before it is accepted.
type PersonSuggestion struct {
	ID       string `json:"id"`
	PersonID string `json:"person_id"`
	Name     string `json:"name"`
	Summary  string `json:"summary"`
	// Relation is what the suggested person is to PersonID, e.g. "sibling".
	Relation    string                `json:"relation"`
	CaseID      string                `json:"case_id"`
	Identifiers []SuggestedIdentifier `json:"identifiers"`
	Reason      string                `json:"reason"`
	SourceURL   string                `json:"source_url"`
	Confidence  int                   `json:"confidence"`
	Source      string                `json:"source"`
	Status      string                `json:"status"`
	CreatedAt   string                `json:"created_at"`
	DecidedBy   string                `json:"decided_by"`
	DecidedAt   string                `json:"decided_at"`
	// CreatedID is the person an accepted suggestion led to.
	CreatedID string `json:"created_id"`
	// Matches are recorded people who may be the suggested one.
	Matches []PersonRef `json:"matches"`
}

const personSuggestionCols = `id, person_id, name, summary, relation, case_id, identifiers, reason, source_url, confidence, source, status,
	created_at, decided_by, decided_at, created_id`

func scanPersonSuggestion(r scanner) (PersonSuggestion, error) {
	var g PersonSuggestion
	var ids string
	err := r.Scan(&g.ID, &g.PersonID, &g.Name, &g.Summary, &g.Relation, &g.CaseID, &ids, &g.Reason, &g.SourceURL, &g.Confidence, &g.Source, &g.Status,
		&g.CreatedAt, &g.DecidedBy, &g.DecidedAt, &g.CreatedID)
	if errors.Is(err, sql.ErrNoRows) {
		return g, ErrNotFound
	}
	if err == nil {
		err = json.Unmarshal([]byte(ids), &g.Identifiers)
	}
	g.Matches = []PersonRef{}
	return g, err
}

// CreatePersonSuggestion stores a pending suggestion. When the same name was
// suggested for the person before, a pending suggestion is updated; one that
// was decided stays as it is, and old is returned with its status.
func (s *Store) CreatePersonSuggestion(ctx context.Context, g *PersonSuggestion) (old *PersonSuggestion, err error) {
	all, err := s.ListPersonSuggestions(ctx, g.PersonID, "")
	if err != nil {
		return nil, err
	}
	if g.Identifiers == nil {
		g.Identifiers = []SuggestedIdentifier{}
	}
	pending := 0
	for _, o := range all {
		m := nameMatch(o.Name, g.Name)
		if m == "exact" || m == "reordered" {
			if o.Status != SuggestionPending {
				return &o, nil
			}
			// Keep identifiers that an earlier run found.
			for _, id := range o.Identifiers {
				if !slices.ContainsFunc(g.Identifiers, func(x SuggestedIdentifier) bool { return x.Kind == id.Kind && strings.EqualFold(x.Value, id.Value) }) {
					g.Identifiers = append(g.Identifiers, id)
				}
			}
			g.ID, g.CreatedAt = o.ID, o.CreatedAt
			g.Relation, g.CaseID = firstNonEmpty(g.Relation, o.Relation), firstNonEmpty(g.CaseID, o.CaseID)
			g.Summary, g.SourceURL = firstNonEmpty(g.Summary, o.Summary), firstNonEmpty(g.SourceURL, o.SourceURL)
			break
		}
		if o.Status == SuggestionPending {
			pending++
		}
	}
	ids, err := json.Marshal(g.Identifiers)
	if err != nil {
		return nil, err
	}
	g.Status, g.Matches = SuggestionPending, []PersonRef{}
	if g.ID != "" {
		return nil, affected(s.db.ExecContext(ctx, `UPDATE person_suggestions SET name=?, summary=?, relation=?, case_id=?, identifiers=?, reason=?, source_url=?, confidence=?, source=?
			WHERE id=? AND status=?`, g.Name, g.Summary, g.Relation, g.CaseID, string(ids), g.Reason, g.SourceURL, g.Confidence, g.Source, g.ID, SuggestionPending))
	}
	if pending >= maxPendingPeople {
		return nil, ErrTooManySuggestions
	}
	g.ID, g.CreatedAt = NewID(), now()
	_, err = s.db.ExecContext(ctx, `INSERT INTO person_suggestions (`+personSuggestionCols+`) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,'','','')`,
		g.ID, g.PersonID, g.Name, g.Summary, g.Relation, g.CaseID, string(ids), g.Reason, g.SourceURL, g.Confidence, g.Source, g.Status, g.CreatedAt)
	return nil, err
}

// ListPersonSuggestions returns the people suggested for a person, the most
// confident first. An empty status lists all of them. Pending ones name
// recorded people who may be the same.
func (s *Store) ListPersonSuggestions(ctx context.Context, personID, status string) ([]PersonSuggestion, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+personSuggestionCols+` FROM person_suggestions WHERE person_id = ?1 AND (?2 = '' OR status = ?2)
		ORDER BY status = 'pending' DESC, confidence DESC, created_at DESC`, personID, status)
	if err != nil {
		return nil, err
	}
	out := []PersonSuggestion{}
	pending := false
	for rows.Next() {
		g, err := scanPersonSuggestion(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		pending = pending || g.Status == SuggestionPending
		out = append(out, g)
	}
	rows.Close()
	if err := rows.Err(); err != nil || !pending {
		return out, err
	}
	people, err := s.ListPeople(ctx, PeopleFilter{})
	if err != nil {
		return nil, err
	}
	for i := range out {
		g := &out[i]
		if g.Status != SuggestionPending {
			continue
		}
		shared := map[string]bool{}
		for _, id := range g.Identifiers {
			owners, err := s.stringColumn(ctx, `SELECT DISTINCT person_id FROM items WHERE kind = ? AND lower(value) = lower(?)`, id.Kind, id.Value)
			if err != nil {
				return nil, err
			}
			for _, o := range owners {
				shared[o] = true
			}
		}
		for _, p := range people {
			if p.ID == personID {
				continue
			}
			if shared[p.ID] || slices.ContainsFunc(append([]string{p.Name}, p.Aliases...), func(n string) bool { return nameMatch(n, g.Name) != "" }) {
				g.Matches = append(g.Matches, PersonRef{ID: p.ID, Name: p.Name})
			}
		}
	}
	return out, nil
}

// SameName reports whether name is one of the person's names.
func SameName(p Person, name string) bool {
	return slices.ContainsFunc(append([]string{p.Name}, p.Aliases...), func(n string) bool {
		m := nameMatch(n, name)
		return m == "exact" || m == "reordered"
	})
}

// GetPersonSuggestion returns a suggestion of a person.
func (s *Store) GetPersonSuggestion(ctx context.Context, personID, id string) (PersonSuggestion, error) {
	return scanPersonSuggestion(s.db.QueryRowContext(ctx, `SELECT `+personSuggestionCols+` FROM person_suggestions WHERE id = ? AND person_id = ?`, id, personID))
}

// RejectPersonSuggestion rejects a pending suggestion.
func (s *Store) RejectPersonSuggestion(ctx context.Context, personID, id, by string) error {
	if _, err := s.GetPersonSuggestion(ctx, personID, id); err != nil {
		return err
	}
	err := affected(s.db.ExecContext(ctx, `UPDATE person_suggestions SET status=?, decided_by=?, decided_at=? WHERE id=? AND status=?`,
		SuggestionRejected, by, now(), id, SuggestionPending))
	if errors.Is(err, ErrNotFound) {
		return ErrDecided
	}
	return err
}

// PersonDecision says how a suggested person is accepted.
type PersonDecision struct {
	Name     string
	Relation string
	CaseIDs  []string
	// ExistingID links a recorded person instead of creating one.
	ExistingID string
	By         string
}

// AcceptPersonSuggestion creates the suggested person, or links an existing
// one, with the relation, the cases and the identifiers (as suggestions, for
// their own review). It returns the person's ID.
func (s *Store) AcceptPersonSuggestion(ctx context.Context, personID, id string, d PersonDecision) (string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	// Claiming it first keeps a double click from creating two people.
	res, err := tx.ExecContext(ctx, `UPDATE person_suggestions SET status=?, decided_by=?, decided_at=? WHERE id=? AND person_id=? AND status=?`,
		SuggestionAccepted, d.By, now(), id, personID, SuggestionPending)
	if err != nil {
		return "", err
	}
	g, err := scanPersonSuggestion(tx.QueryRowContext(ctx, `SELECT `+personSuggestionCols+` FROM person_suggestions WHERE id = ? AND person_id = ?`, id, personID))
	if err != nil {
		return "", err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return "", ErrDecided
	}
	newID := d.ExistingID
	if newID == "" {
		p := Person{Name: d.Name, Summary: g.Summary, Tags: StringList{"ai-suggested"}}
		if err := s.createPerson(ctx, tx, &p); err != nil {
			return "", err
		}
		newID = p.ID
	}
	note := g.Reason
	if g.SourceURL != "" {
		note += " (" + g.SourceURL + ")"
	}
	if d.Relation != "" {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM relations WHERE lower(type) = lower(?3)
			AND ((person_id = ?1 AND other_id = ?2) OR (person_id = ?2 AND other_id = ?1))`, newID, personID, d.Relation).Scan(&n); err != nil {
			return "", err
		}
		if n == 0 {
			if err := s.createRelation(ctx, tx, &Relation{PersonID: newID, OtherID: personID, Type: d.Relation, Note: "Suggested by " + g.Source + ": " + note}); err != nil {
				return "", err
			}
		}
	}
	for _, c := range d.CaseIDs {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO case_people (case_id, person_id, added_at) VALUES (?,?,?)`, c, newID, now()); err != nil {
			return "", err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE cases SET updated_at=? WHERE id=?`, now(), c); err != nil {
			return "", err
		}
	}
	for _, i := range g.Identifiers {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM items WHERE person_id=? AND kind=? AND lower(value)=lower(?)`, newID, i.Kind, i.Value).Scan(&n); err != nil {
			return "", err
		}
		if n > 0 {
			continue
		}
		it := Item{PersonID: newID, Kind: i.Kind, Value: i.Value, Label: g.Reason, Source: g.Source, Confidence: g.Confidence, Status: ItemSuggested, Data: JSONMap{}}
		if g.SourceURL != "" {
			it.Data["url"] = g.SourceURL
		}
		if err := s.insertItem(ctx, tx, &it); err != nil {
			return "", err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE person_suggestions SET created_id=? WHERE id=?`, newID, id); err != nil {
		return "", err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE people SET updated_at=? WHERE id IN (?,?)`, now(), newID, personID); err != nil {
		return "", err
	}
	return newID, tx.Commit()
}
