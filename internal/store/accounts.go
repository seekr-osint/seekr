package store

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
)

const accountCols = `id, person_id, service, username, url, status, display_name, bio, avatar_url, data, created_at, checked_at`

func scanAccount(r scanner) (Account, error) {
	var a Account
	err := r.Scan(&a.ID, &a.PersonID, &a.Service, &a.Username, &a.URL, &a.Status, &a.DisplayName,
		&a.Bio, &a.AvatarURL, &a.Data, &a.CreatedAt, &a.CheckedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return a, ErrNotFound
	}
	if a.Data == nil {
		a.Data = JSONMap{}
	}
	return a, err
}

// ValidAccountStatus reports whether st is a known status.
func ValidAccountStatus(st string) bool {
	return st == AccountFound || st == AccountConfirmed || st == AccountRejected
}

// ListAccounts returns the accounts of a person.
func (s *Store) ListAccounts(ctx context.Context, personID string) ([]Account, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+accountCols+` FROM accounts WHERE person_id=?
		ORDER BY CASE status WHEN 'confirmed' THEN 0 WHEN 'found' THEN 1 ELSE 2 END, service COLLATE NOCASE`, personID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Account{}
	for rows.Next() {
		a, err := scanAccount(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// GetAccount returns one account.
func (s *Store) GetAccount(ctx context.Context, id string) (Account, error) {
	return scanAccount(s.db.QueryRowContext(ctx, `SELECT `+accountCols+` FROM accounts WHERE id=?`, id))
}

// UpsertAccount inserts an account, or refreshes the profile data of an
// existing one (same person, service and username) while keeping its review
// status. A snapshot is recorded whenever the profile changed, so profile
// pictures and bios keep a history.
func (s *Store) UpsertAccount(ctx context.Context, a *Account) error {
	if a.Data == nil {
		a.Data = JSONMap{}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	existing, err := scanAccount(tx.QueryRowContext(ctx, `SELECT `+accountCols+` FROM accounts
		WHERE person_id=? AND service=? AND username=? COLLATE NOCASE`, a.PersonID, a.Service, a.Username))
	ts := now()
	switch {
	case errors.Is(err, ErrNotFound):
		if a.ID == "" {
			a.ID = NewID()
		}
		if a.Status == "" {
			a.Status = AccountFound
		}
		a.CreatedAt, a.CheckedAt = ts, ts
		if _, err := tx.ExecContext(ctx, `INSERT INTO accounts (`+accountCols+`) VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`,
			a.ID, a.PersonID, a.Service, a.Username, a.URL, a.Status, a.DisplayName, a.Bio, a.AvatarURL,
			a.Data, a.CreatedAt, a.CheckedAt); err != nil {
			return err
		}
		if err := insertSnapshot(ctx, tx, *a); err != nil {
			return err
		}
	case err != nil:
		return err
	default:
		changed := existing.Bio != a.Bio || existing.AvatarURL != a.AvatarURL ||
			existing.DisplayName != a.DisplayName || !reflect.DeepEqual(existing.Data, a.Data)
		a.ID, a.CreatedAt, a.CheckedAt = existing.ID, existing.CreatedAt, ts
		if a.Status == "" {
			a.Status = existing.Status
		}
		if a.URL == "" {
			a.URL = existing.URL
		}
		if _, err := tx.ExecContext(ctx, `UPDATE accounts SET url=?, status=?, display_name=?, bio=?, avatar_url=?,
			data=?, checked_at=? WHERE id=?`, a.URL, a.Status, a.DisplayName, a.Bio, a.AvatarURL, a.Data, a.CheckedAt, a.ID); err != nil {
			return err
		}
		if changed {
			if err := insertSnapshot(ctx, tx, *a); err != nil {
				return err
			}
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE people SET updated_at=? WHERE id=?`, ts, a.PersonID); err != nil {
		return err
	}
	return tx.Commit()
}

func insertSnapshot(ctx context.Context, x execer, a Account) error {
	if a.Bio == "" && a.AvatarURL == "" && a.DisplayName == "" && len(a.Data) == 0 {
		return nil
	}
	_, err := x.ExecContext(ctx, `INSERT INTO account_snapshots (id, account_id, display_name, bio, avatar_url, data, taken_at)
		VALUES (?,?,?,?,?,?,?)`, NewID(), a.ID, a.DisplayName, a.Bio, a.AvatarURL, a.Data, now())
	return err
}

// UpdateAccount replaces the editable fields of an account (status, URL,
// profile fields). It does not record a snapshot.
func (s *Store) UpdateAccount(ctx context.Context, a *Account) error {
	return affected(s.db.ExecContext(ctx, `UPDATE accounts SET service=?, username=?, url=?, status=?, display_name=?,
		bio=?, avatar_url=?, data=? WHERE id=?`, a.Service, a.Username, a.URL, a.Status, a.DisplayName, a.Bio,
		a.AvatarURL, a.Data, a.ID))
}

// DeleteAccount removes an account.
func (s *Store) DeleteAccount(ctx context.Context, id string) error {
	return affected(s.db.ExecContext(ctx, `DELETE FROM accounts WHERE id=?`, id))
}

// AccountHistory returns the snapshots of an account, newest first.
func (s *Store) AccountHistory(ctx context.Context, accountID string) ([]AccountSnapshot, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT s.id, s.account_id, s.display_name, s.bio, s.avatar_url, s.data, s.taken_at,
		COALESCE(v.id,''), COALESCE(v.created_at,'')
		FROM account_snapshots s LEFT JOIN account_avatars v ON v.id = s.avatar_id
		WHERE s.account_id=? ORDER BY s.taken_at DESC, s.rowid DESC`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AccountSnapshot{}
	for rows.Next() {
		var sn AccountSnapshot
		if err := rows.Scan(&sn.ID, &sn.AccountID, &sn.DisplayName, &sn.Bio, &sn.AvatarURL, &sn.Data, &sn.TakenAt, &sn.AvatarID, &sn.AvatarSavedAt); err != nil {
			return nil, err
		}
		out = append(out, sn)
	}
	return out, rows.Err()
}

// AccountsOnService returns non-rejected accounts whose service name or
// profile URL contains one of the patterns (case-insensitive), e.g.
// "mastodon" or "bsky.app".
func (s *Store) AccountsOnService(ctx context.Context, patterns ...string) ([]Account, error) {
	if len(patterns) == 0 {
		return nil, nil
	}
	q := `SELECT ` + accountCols + ` FROM accounts WHERE status <> 'rejected' AND (`
	var args []any
	for i, p := range patterns {
		if i > 0 {
			q += " OR "
		}
		q += "lower(service) LIKE ? OR lower(url) LIKE ?"
		like := "%" + p + "%"
		args = append(args, like, like)
	}
	rows, err := s.db.QueryContext(ctx, q+")", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Account{}
	for rows.Next() {
		a, err := scanAccount(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
