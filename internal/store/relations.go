package store

import (
	"context"
	"database/sql"
	"errors"
)

// RelationTypes are suggested relation types; any non-empty string is valid.
var RelationTypes = []string{
	"partner", "spouse", "ex-partner", "parent", "child", "sibling", "relative",
	"friend", "colleague", "acquaintance", "associate", "alias of", "other",
}

// ListRelations returns relations in which the person takes part on either side.
func (s *Store) ListRelations(ctx context.Context, personID string) ([]RelationView, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT r.id, r.person_id, r.other_id, r.type, r.note, r.created_at,
			CASE WHEN r.person_id = ?1 THEN o.name ELSE p.name END,
			r.person_id = ?1
		FROM relations r
		JOIN people p ON p.id = r.person_id
		JOIN people o ON o.id = r.other_id
		WHERE r.person_id = ?1 OR r.other_id = ?1
		ORDER BY r.created_at`, personID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RelationView{}
	for rows.Next() {
		var v RelationView
		if err := rows.Scan(&v.ID, &v.PersonID, &v.OtherID, &v.Type, &v.Note, &v.CreatedAt, &v.OtherName, &v.Outgoing); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// AllRelations returns every relation (used by the graph).
func (s *Store) AllRelations(ctx context.Context) ([]Relation, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, person_id, other_id, type, note, created_at FROM relations`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Relation{}
	for rows.Next() {
		var r Relation
		if err := rows.Scan(&r.ID, &r.PersonID, &r.OtherID, &r.Type, &r.Note, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// CreateRelation inserts a relation.
func (s *Store) CreateRelation(ctx context.Context, r *Relation) error {
	return s.createRelation(ctx, s.db, r)
}

func (s *Store) createRelation(ctx context.Context, x execer, r *Relation) error {
	if r.ID == "" {
		r.ID = NewID()
	}
	r.CreatedAt = now()
	_, err := x.ExecContext(ctx, `INSERT INTO relations (id, person_id, other_id, type, note, created_at) VALUES (?,?,?,?,?,?)`,
		r.ID, r.PersonID, r.OtherID, r.Type, r.Note, r.CreatedAt)
	return err
}

// GetRelation returns one relation.
func (s *Store) GetRelation(ctx context.Context, id string) (Relation, error) {
	var r Relation
	err := s.db.QueryRowContext(ctx, `SELECT id, person_id, other_id, type, note, created_at FROM relations WHERE id=?`, id).
		Scan(&r.ID, &r.PersonID, &r.OtherID, &r.Type, &r.Note, &r.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	return r, err
}

// UpdateRelation changes type and note of a relation.
func (s *Store) UpdateRelation(ctx context.Context, r *Relation) error {
	return affected(s.db.ExecContext(ctx, `UPDATE relations SET type=?, note=? WHERE id=?`, r.Type, r.Note, r.ID))
}

// DeleteRelation removes a relation.
func (s *Store) DeleteRelation(ctx context.Context, id string) error {
	return affected(s.db.ExecContext(ctx, `DELETE FROM relations WHERE id=?`, id))
}
