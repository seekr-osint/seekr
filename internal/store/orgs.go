package store

import (
	"context"
	"database/sql"
	"errors"
)

const orgCols = `o.id, o.name, o.kind, o.website, o.location, o.description, o.notes, o.tags, o.created_at, o.updated_at,
	(SELECT COUNT(DISTINCT m.person_id) FROM memberships m WHERE m.org_id = o.id)`

func scanOrg(r scanner) (Organization, error) {
	var o Organization
	err := r.Scan(&o.ID, &o.Name, &o.Kind, &o.Website, &o.Location, &o.Description, &o.Notes, &o.Tags,
		&o.CreatedAt, &o.UpdatedAt, &o.MemberCount)
	if errors.Is(err, sql.ErrNoRows) {
		return o, ErrNotFound
	}
	return o, err
}

// ListOrganizations returns all organizations, optionally filtered by name.
func (s *Store) ListOrganizations(ctx context.Context, query string) ([]Organization, error) {
	q := `SELECT ` + orgCols + ` FROM organizations o`
	var args []any
	if query != "" {
		q += ` WHERE o.name LIKE ? ESCAPE '\' OR o.description LIKE ? ESCAPE '\'`
		like := "%" + escapeLike(query) + "%"
		args = append(args, like, like)
	}
	q += ` ORDER BY o.name COLLATE NOCASE`
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Organization{}
	for rows.Next() {
		o, err := scanOrg(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// GetOrganization returns one organization.
func (s *Store) GetOrganization(ctx context.Context, id string) (Organization, error) {
	return scanOrg(s.db.QueryRowContext(ctx, `SELECT `+orgCols+` FROM organizations o WHERE o.id=?`, id))
}

// CreateOrganization inserts an organization.
func (s *Store) CreateOrganization(ctx context.Context, o *Organization) error {
	return s.createOrganization(ctx, s.db, o)
}

func (s *Store) createOrganization(ctx context.Context, x execer, o *Organization) error {
	if o.ID == "" {
		o.ID = NewID()
	}
	o.Tags = cleanList(o.Tags)
	o.CreatedAt, o.UpdatedAt = now(), now()
	_, err := x.ExecContext(ctx, `INSERT INTO organizations (id, name, kind, website, location, description, notes, tags, created_at, updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?)`, o.ID, o.Name, o.Kind, o.Website, o.Location, o.Description, o.Notes, o.Tags, o.CreatedAt, o.UpdatedAt)
	return err
}

// UpdateOrganization replaces the editable fields of an organization.
func (s *Store) UpdateOrganization(ctx context.Context, o *Organization) error {
	o.Tags = cleanList(o.Tags)
	o.UpdatedAt = now()
	return affected(s.db.ExecContext(ctx, `UPDATE organizations SET name=?, kind=?, website=?, location=?, description=?,
		notes=?, tags=?, updated_at=? WHERE id=?`, o.Name, o.Kind, o.Website, o.Location, o.Description, o.Notes, o.Tags, o.UpdatedAt, o.ID))
}

// DeleteOrganization removes an organization and its memberships.
func (s *Store) DeleteOrganization(ctx context.Context, id string) error {
	return affected(s.db.ExecContext(ctx, `DELETE FROM organizations WHERE id=?`, id))
}

const membershipView = `SELECT m.id, m.org_id, m.person_id, m.role, m.start_date, m.end_date, m.note, m.created_at, o.name, p.name
	FROM memberships m JOIN organizations o ON o.id = m.org_id JOIN people p ON p.id = m.person_id`

func (s *Store) listMemberships(ctx context.Context, where string, args ...any) ([]MembershipView, error) {
	rows, err := s.db.QueryContext(ctx, membershipView+` WHERE `+where+` ORDER BY o.name, p.name`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MembershipView{}
	for rows.Next() {
		var m MembershipView
		if err := rows.Scan(&m.ID, &m.OrgID, &m.PersonID, &m.Role, &m.StartDate, &m.EndDate, &m.Note, &m.CreatedAt,
			&m.OrgName, &m.PersonName); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// ListMembershipsByPerson returns the organizations a person belongs to.
func (s *Store) ListMembershipsByPerson(ctx context.Context, personID string) ([]MembershipView, error) {
	return s.listMemberships(ctx, `m.person_id = ?`, personID)
}

// ListMembershipsByOrg returns the members of an organization.
func (s *Store) ListMembershipsByOrg(ctx context.Context, orgID string) ([]MembershipView, error) {
	return s.listMemberships(ctx, `m.org_id = ?`, orgID)
}

// AllMemberships returns every membership (used by the graph).
func (s *Store) AllMemberships(ctx context.Context) ([]MembershipView, error) {
	return s.listMemberships(ctx, `1 = 1`)
}

// CreateMembership inserts a membership.
func (s *Store) CreateMembership(ctx context.Context, m *Membership) error {
	return s.createMembership(ctx, s.db, m)
}

func (s *Store) createMembership(ctx context.Context, x execer, m *Membership) error {
	if m.ID == "" {
		m.ID = NewID()
	}
	m.CreatedAt = now()
	_, err := x.ExecContext(ctx, `INSERT INTO memberships (id, org_id, person_id, role, start_date, end_date, note, created_at)
		VALUES (?,?,?,?,?,?,?,?)`, m.ID, m.OrgID, m.PersonID, m.Role, m.StartDate, m.EndDate, m.Note, m.CreatedAt)
	return err
}

// UpdateMembership changes role, dates and note of a membership.
func (s *Store) UpdateMembership(ctx context.Context, m *Membership) error {
	return affected(s.db.ExecContext(ctx, `UPDATE memberships SET role=?, start_date=?, end_date=?, note=? WHERE id=?`,
		m.Role, m.StartDate, m.EndDate, m.Note, m.ID))
}

// DeleteMembership removes a membership.
func (s *Store) DeleteMembership(ctx context.Context, id string) error {
	return affected(s.db.ExecContext(ctx, `DELETE FROM memberships WHERE id=?`, id))
}
