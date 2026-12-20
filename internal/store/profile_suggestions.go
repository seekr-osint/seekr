package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
)

// ErrDecided is returned when a suggestion was already accepted or rejected.
var ErrDecided = errors.New("this suggestion was already decided")

// errUnknownField is returned for a field not in ProfileFields.
var errUnknownField = errors.New("unknown profile field")

// Profile suggestion statuses.
const (
	SuggestionPending  = "pending"
	SuggestionAccepted = "accepted"
	SuggestionRejected = "rejected"
)

// ProfileFields are the person fields a suggestion can fill. "aliases" adds
// an alias; the others replace the field's value.
var ProfileFields = []string{"aliases", "birthday", "gender", "nationality", "ethnicity", "civil_status", "religion"}

// ProfileSuggestion is a proposed value for a person's profile field.
type ProfileSuggestion struct {
	ID         string `json:"id"`
	PersonID   string `json:"person_id"`
	Field      string `json:"field"`
	Value      string `json:"value"`
	Reason     string `json:"reason"`
	Confidence int    `json:"confidence"`
	Source     string `json:"source"`
	Status     string `json:"status"`
	CreatedAt  string `json:"created_at"`
	DecidedBy  string `json:"decided_by"`
	DecidedAt  string `json:"decided_at"`
	// Current is the field's value when the suggestion was listed.
	Current string `json:"current"`
}

const suggestionSelect = `SELECT id, person_id, field, value, reason, confidence, source, status, created_at, decided_by, decided_at
	FROM profile_suggestions`

func scanSuggestion(r scanner) (ProfileSuggestion, error) {
	var g ProfileSuggestion
	err := r.Scan(&g.ID, &g.PersonID, &g.Field, &g.Value, &g.Reason, &g.Confidence, &g.Source, &g.Status, &g.CreatedAt, &g.DecidedBy, &g.DecidedAt)
	if err == sql.ErrNoRows {
		return g, ErrNotFound
	}
	return g, err
}

// ProfileFieldValue returns a person's current value of a profile field.
func ProfileFieldValue(p *Person, field string) string {
	switch field {
	case "aliases":
		return strings.Join(p.Aliases, ", ")
	case "birthday":
		return p.Birthday
	case "gender":
		return p.Gender
	case "nationality":
		return p.Nationality
	case "ethnicity":
		return p.Ethnicity
	case "civil_status":
		return p.CivilStatus
	case "religion":
		return p.Religion
	}
	return ""
}

// applyProfileField sets a profile field; it reports whether it changed.
func applyProfileField(p *Person, field, value string) bool {
	if field == "aliases" {
		for _, a := range p.Aliases {
			if strings.EqualFold(a, value) {
				return false
			}
		}
		p.Aliases = append(p.Aliases, value)
		return true
	}
	ptr := map[string]*string{"birthday": &p.Birthday, "gender": &p.Gender, "nationality": &p.Nationality,
		"ethnicity": &p.Ethnicity, "civil_status": &p.CivilStatus, "religion": &p.Religion}[field]
	if ptr == nil || *ptr == value {
		return false
	}
	*ptr = value
	return true
}

// CreateProfileSuggestion stores a pending suggestion. A pending suggestion
// of the same value for the same field is updated instead of duplicated.
// It returns false when the person already has that value.
func (s *Store) CreateProfileSuggestion(ctx context.Context, g *ProfileSuggestion) (bool, error) {
	if !slices.Contains(ProfileFields, g.Field) {
		return false, errUnknownField
	}
	p, err := s.GetPerson(ctx, g.PersonID)
	if err != nil {
		return false, err
	}
	if cp := p; !applyProfileField(&cp, g.Field, g.Value) {
		return false, nil
	}
	var id string
	err = s.db.QueryRowContext(ctx, `SELECT id FROM profile_suggestions WHERE person_id = ? AND field = ? AND status = 'pending'
		AND lower(value) = lower(?)`, g.PersonID, g.Field, g.Value).Scan(&id)
	switch {
	case err == nil:
		if _, err := s.db.ExecContext(ctx, `UPDATE profile_suggestions SET reason = ?, confidence = ?, source = ? WHERE id = ?`,
			g.Reason, g.Confidence, g.Source, id); err != nil {
			return false, err
		}
	case err == sql.ErrNoRows:
		id = NewID()
		if _, err := s.db.ExecContext(ctx, `INSERT INTO profile_suggestions (id, person_id, field, value, reason, confidence, source, status, created_at)
			VALUES (?,?,?,?,?,?,?,?,?)`, id, g.PersonID, g.Field, g.Value, g.Reason, g.Confidence, g.Source, SuggestionPending, now()); err != nil {
			return false, err
		}
	default:
		return false, err
	}
	*g, err = s.GetProfileSuggestion(ctx, id)
	g.Current = ProfileFieldValue(&p, g.Field)
	return true, err
}

// GetProfileSuggestion returns one suggestion.
func (s *Store) GetProfileSuggestion(ctx context.Context, id string) (ProfileSuggestion, error) {
	return scanSuggestion(s.db.QueryRowContext(ctx, suggestionSelect+` WHERE id = ?`, id))
}

// ListProfileSuggestions returns a person's suggestions, pending first, with
// the field's current value. An empty status lists all of them.
func (s *Store) ListProfileSuggestions(ctx context.Context, personID, status string) ([]ProfileSuggestion, error) {
	p, err := s.GetPerson(ctx, personID)
	if err != nil {
		return nil, err
	}
	q, args := suggestionSelect+` WHERE person_id = ?`, []any{personID}
	if status != "" {
		q, args = q+` AND status = ?`, append(args, status)
	}
	rows, err := s.db.QueryContext(ctx, q+` ORDER BY status = 'pending' DESC, created_at DESC LIMIT 500`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ProfileSuggestion{}
	for rows.Next() {
		g, err := scanSuggestion(rows)
		if err != nil {
			return nil, err
		}
		g.Current = ProfileFieldValue(&p, g.Field)
		out = append(out, g)
	}
	return out, rows.Err()
}

// DecideProfileSuggestion accepts or rejects a pending suggestion. Accepting
// writes the value to the person; other pending suggestions for a
// single-value field are then rejected.
func (s *Store) DecideProfileSuggestion(ctx context.Context, id string, accept bool, by string) (ProfileSuggestion, error) {
	g, err := s.GetProfileSuggestion(ctx, id)
	if err != nil {
		return g, err
	}
	if g.Status != SuggestionPending {
		return g, ErrDecided
	}
	at := now()
	if !accept {
		_, err = s.db.ExecContext(ctx, `UPDATE profile_suggestions SET status = ?, decided_by = ?, decided_at = ? WHERE id = ?`,
			SuggestionRejected, by, at, id)
		if err != nil {
			return g, err
		}
		return s.GetProfileSuggestion(ctx, id)
	}
	p, err := s.GetPerson(ctx, g.PersonID)
	if err != nil {
		return g, err
	}
	if applyProfileField(&p, g.Field, g.Value) {
		if err := s.UpdatePerson(ctx, &p); err != nil {
			return g, err
		}
	}
	if _, err = s.db.ExecContext(ctx, `UPDATE profile_suggestions SET status = ?, decided_by = ?, decided_at = ? WHERE id = ?`,
		SuggestionAccepted, by, at, id); err != nil {
		return g, err
	}
	if g.Field != "aliases" {
		if _, err = s.db.ExecContext(ctx, `UPDATE profile_suggestions SET status = ?, decided_by = ?, decided_at = ?
			WHERE person_id = ? AND field = ? AND status = 'pending'`, SuggestionRejected, by, at, g.PersonID, g.Field); err != nil {
			return g, err
		}
	}
	return s.GetProfileSuggestion(ctx, id)
}
