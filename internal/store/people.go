package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

const personCols = `id, kind, name, aliases, gender, birthday, nationality, ethnicity,
	civil_status, religion, summary, notes, tags, avatar_id, browser_profile, created_at, updated_at`

type scanner interface{ Scan(dest ...any) error }

func scanPerson(r scanner) (Person, error) {
	var p Person
	err := r.Scan(&p.ID, &p.Kind, &p.Name, &p.Aliases, &p.Gender, &p.Birthday, &p.Nationality,
		&p.Ethnicity, &p.CivilStatus, &p.Religion, &p.Summary, &p.Notes, &p.Tags, &p.AvatarID,
		&p.BrowserProfile, &p.CreatedAt, &p.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	return p, err
}

// PeopleFilter narrows ListPeople.
type PeopleFilter struct {
	Query string // matches name, aliases, summary, notes, item values and account usernames
	Tag   string
	Kind  string
}

// ListPeople returns person summaries ordered by most recently updated.
func (s *Store) ListPeople(ctx context.Context, f PeopleFilter) ([]PersonSummary, error) {
	like := ""
	qs := strings.TrimSpace(f.Query)
	if qs != "" {
		like = "%" + escapeLike(qs) + "%"
	}
	// The last column holds the notes that contain the query, if any do.
	q := `SELECT p.id, p.kind, p.name, p.aliases, p.tags, p.avatar_id, p.summary, p.updated_at,
		(SELECT COUNT(*) FROM items i WHERE i.person_id = p.id),
		(SELECT COUNT(*) FROM accounts a WHERE a.person_id = p.id AND a.status <> 'rejected'),
		CASE WHEN ?1 = '' THEN '' WHEN p.notes LIKE ?1 ESCAPE '\' THEN p.notes
			ELSE COALESCE((SELECT n.text FROM note_suggestions n WHERE n.person_id = p.id AND n.status = 'pending' AND n.text LIKE ?1 ESCAPE '\' LIMIT 1), '') END
		FROM people p WHERE 1=1`
	args := []any{like}
	args = append(args, f.Kind, f.Tag)
	if f.Kind != "" {
		q += ` AND p.kind = ?2`
	}
	if f.Tag != "" {
		q += ` AND EXISTS (SELECT 1 FROM json_each(p.tags) t WHERE t.value = ?3 COLLATE NOCASE)`
	}
	if qs != "" {
		q += ` AND (p.name LIKE ?1 ESCAPE '\' OR p.aliases LIKE ?1 ESCAPE '\' OR p.summary LIKE ?1 ESCAPE '\' OR p.notes LIKE ?1 ESCAPE '\'
			OR EXISTS (SELECT 1 FROM items i WHERE i.person_id = p.id AND i.value LIKE ?1 ESCAPE '\')
			OR EXISTS (SELECT 1 FROM accounts a WHERE a.person_id = p.id AND a.username LIKE ?1 ESCAPE '\')
			OR EXISTS (SELECT 1 FROM note_suggestions n WHERE n.person_id = p.id AND n.status = 'pending' AND n.text LIKE ?1 ESCAPE '\'))`
	}
	q += ` ORDER BY p.updated_at DESC, p.name`
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PersonSummary{}
	for rows.Next() {
		var p PersonSummary
		var notes string
		if err := rows.Scan(&p.ID, &p.Kind, &p.Name, &p.Aliases, &p.Tags, &p.AvatarID, &p.Summary,
			&p.UpdatedAt, &p.ItemCount, &p.AccountCount, &notes); err != nil {
			return nil, err
		}
		if notes != "" {
			p.NoteMatch = noteMatch(notes, qs)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func escapeLike(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}

// AllTags returns every tag used by people or organizations.
func (s *Store) AllTags(ctx context.Context) ([]string, error) {
	return s.VisibleTags(ctx, nil)
}

// VisibleTags returns the tags of organizations and of the people acc may see.
func (s *Store) VisibleTags(ctx context.Context, acc *Access) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT DISTINCT t.value, p.id FROM people p, json_each(p.tags) t
		UNION SELECT DISTINCT t.value, '' FROM organizations o, json_each(o.tags) t
		ORDER BY 1 COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	seen := map[string]bool{}
	for rows.Next() {
		var t, personID string
		if err := rows.Scan(&t, &personID); err != nil {
			return nil, err
		}
		if seen[t] || (personID != "" && !acc.CanSeePerson(personID)) {
			continue
		}
		seen[t] = true
		out = append(out, t)
	}
	return out, rows.Err()
}

// CreatePerson inserts p, assigning an ID when empty.
func (s *Store) CreatePerson(ctx context.Context, p *Person) error {
	return s.createPerson(ctx, s.db, p)
}

func (s *Store) createPerson(ctx context.Context, x execer, p *Person) error {
	if p.ID == "" {
		p.ID = NewID()
	}
	if p.Kind == "" {
		p.Kind = KindTarget
	}
	p.Aliases = cleanList(p.Aliases)
	p.Tags = cleanList(p.Tags)
	if p.CreatedAt == "" {
		p.CreatedAt = now()
	}
	p.UpdatedAt = now()
	_, err := x.ExecContext(ctx, `INSERT INTO people (`+personCols+`) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		p.ID, p.Kind, p.Name, p.Aliases, p.Gender, p.Birthday, p.Nationality, p.Ethnicity,
		p.CivilStatus, p.Religion, p.Summary, p.Notes, p.Tags, p.AvatarID, p.BrowserProfile, p.CreatedAt, p.UpdatedAt)
	if err != nil || p.Notes == "" {
		return err
	}
	return recordNotes(ctx, x, p.ID)
}

// GetPerson returns a single person.
func (s *Store) GetPerson(ctx context.Context, id string) (Person, error) {
	return scanPerson(s.db.QueryRowContext(ctx, `SELECT `+personCols+` FROM people WHERE id = ?`, id))
}

// UpdatePerson replaces the editable fields of a person.
func (s *Store) UpdatePerson(ctx context.Context, p *Person) error {
	if p.Kind == "" {
		p.Kind = KindTarget
	}
	p.Aliases = cleanList(p.Aliases)
	p.Tags = cleanList(p.Tags)
	p.UpdatedAt = now()
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if err := affected(tx.ExecContext(ctx, `UPDATE people SET kind=?, name=?, aliases=?, gender=?, birthday=?,
		nationality=?, ethnicity=?, civil_status=?, religion=?, summary=?, notes=?, tags=?, avatar_id=?, browser_profile=?, updated_at=?
		WHERE id=?`,
			p.Kind, p.Name, p.Aliases, p.Gender, p.Birthday, p.Nationality, p.Ethnicity, p.CivilStatus,
			p.Religion, p.Summary, p.Notes, p.Tags, p.AvatarID, p.BrowserProfile, p.UpdatedAt, p.ID)); err != nil {
			return err
		}
		return recordNotes(ctx, tx, p.ID)
	})
}

// TouchPerson bumps updated_at.
func (s *Store) TouchPerson(ctx context.Context, id string) {
	s.db.ExecContext(ctx, `UPDATE people SET updated_at=? WHERE id=?`, now(), id)
}

// DeletePerson removes a person and everything attached to it.
func (s *Store) DeletePerson(ctx context.Context, id string) error {
	return affected(s.db.ExecContext(ctx, `DELETE FROM people WHERE id=?`, id))
}

// GetPersonDetail returns a person with items, accounts, relations,
// memberships and media metadata.
func (s *Store) GetPersonDetail(ctx context.Context, id string) (PersonDetail, error) {
	var d PersonDetail
	p, err := s.GetPerson(ctx, id)
	if err != nil {
		return d, err
	}
	d.Person = p
	if d.Items, err = s.ListItems(ctx, id); err != nil {
		return d, err
	}
	if d.Accounts, err = s.ListAccounts(ctx, id); err != nil {
		return d, err
	}
	if d.Relations, err = s.ListRelations(ctx, id); err != nil {
		return d, err
	}
	if d.Memberships, err = s.ListMembershipsByPerson(ctx, id); err != nil {
		return d, err
	}
	if d.Media, err = s.ListMedia(ctx, id); err != nil {
		return d, err
	}
	return d, nil
}

func cleanList(in []string) StringList {
	seen := map[string]bool{}
	out := StringList{}
	for _, v := range in {
		v = strings.TrimSpace(v)
		k := strings.ToLower(v)
		if v == "" || seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, v)
	}
	return out
}
