package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

const itemCols = `id, person_id, kind, value, label, start_date, end_date, source, confidence, status, data, created_at, updated_at`

func scanItem(r scanner) (Item, error) {
	var it Item
	err := r.Scan(&it.ID, &it.PersonID, &it.Kind, &it.Value, &it.Label, &it.StartDate, &it.EndDate,
		&it.Source, &it.Confidence, &it.Status, &it.Data, &it.CreatedAt, &it.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return it, ErrNotFound
	}
	if it.Data == nil {
		it.Data = JSONMap{}
	}
	return it, err
}

// ValidItemKind reports whether k is a known item kind.
func ValidItemKind(k string) bool {
	for _, v := range ItemKinds {
		if v == k {
			return true
		}
	}
	return false
}

// ListItems returns the items of a person.
func (s *Store) ListItems(ctx context.Context, personID string) ([]Item, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+itemCols+` FROM items WHERE person_id=? ORDER BY kind, created_at`, personID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Item{}
	for rows.Next() {
		it, err := scanItem(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// ListItemsByKind returns all items of a kind across all people.
func (s *Store) ListItemsByKind(ctx context.Context, kind string) ([]Item, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+itemCols+` FROM items WHERE kind=? ORDER BY value`, kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Item{}
	for rows.Next() {
		it, err := scanItem(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// GetItem returns one item.
func (s *Store) GetItem(ctx context.Context, id string) (Item, error) {
	return scanItem(s.db.QueryRowContext(ctx, `SELECT `+itemCols+` FROM items WHERE id=?`, id))
}

// CreateItem inserts an item.
func (s *Store) CreateItem(ctx context.Context, it *Item) error {
	return s.createItem(ctx, s.db, it)
}

func (s *Store) createItem(ctx context.Context, x execer, it *Item) error {
	err := s.insertItem(ctx, x, it)
	if err == nil {
		s.TouchPerson(ctx, it.PersonID)
	}
	return err
}

// insertItem adds the item only, so it can be used in a transaction.
func (s *Store) insertItem(ctx context.Context, x execer, it *Item) error {
	if it.ID == "" {
		it.ID = NewID()
	}
	it.Value = strings.TrimSpace(it.Value)
	if it.Status != ItemSuggested {
		it.Status = ItemConfirmed
	}
	if it.CreatedAt == "" {
		it.CreatedAt = now()
	}
	it.UpdatedAt = now()
	_, err := x.ExecContext(ctx, `INSERT INTO items (`+itemCols+`) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		it.ID, it.PersonID, it.Kind, it.Value, it.Label, it.StartDate, it.EndDate, it.Source,
		it.Confidence, it.Status, it.Data, it.CreatedAt, it.UpdatedAt)
	return err
}

// UpdateItem replaces the editable fields of an item.
func (s *Store) UpdateItem(ctx context.Context, it *Item) error {
	it.Value = strings.TrimSpace(it.Value)
	if it.Status != ItemSuggested {
		it.Status = ItemConfirmed
	}
	it.UpdatedAt = now()
	err := affected(s.db.ExecContext(ctx, `UPDATE items SET kind=?, value=?, label=?, start_date=?, end_date=?,
		source=?, confidence=?, status=?, data=?, updated_at=? WHERE id=?`,
		it.Kind, it.Value, it.Label, it.StartDate, it.EndDate, it.Source, it.Confidence, it.Status, it.Data, it.UpdatedAt, it.ID))
	if err == nil {
		s.TouchPerson(ctx, it.PersonID)
	}
	return err
}

// DeleteItem removes an item.
func (s *Store) DeleteItem(ctx context.Context, id string) error {
	return affected(s.db.ExecContext(ctx, `DELETE FROM items WHERE id=?`, id))
}

// SharedItem is a value that appears on more than one person.
type SharedItem struct {
	Kind      string   `json:"kind"`
	Value     string   `json:"value"`
	PersonIDs []string `json:"person_ids"`
}

// SharedItems finds identifiers (emails, phones, IPs...) shared between
// people, which the graph view draws as links.
func (s *Store) SharedItems(ctx context.Context) ([]SharedItem, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT kind, lower(value), json_group_array(DISTINCT person_id)
		FROM items
		WHERE kind IN ('email','phone','username','ip','address','domain','website','crypto','vehicle')
		GROUP BY kind, lower(value)
		HAVING COUNT(DISTINCT person_id) > 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SharedItem{}
	for rows.Next() {
		var si SharedItem
		var ids StringList
		if err := rows.Scan(&si.Kind, &si.Value, &ids); err != nil {
			return nil, err
		}
		si.PersonIDs = ids
		out = append(out, si)
	}
	return out, rows.Err()
}
