package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
)

// SaveAccountAvatar keeps a copy of an account's current profile picture and
// links it to the newest snapshot. When the newest snapshot already has a
// different picture, a new snapshot is added, so a picture replaced behind
// an unchanged address shows up in the history too; changed reports that.
// same tells whether two different files show the same picture (sites often
// re-compress them); the older copy is then kept.
func (s *Store) SaveAccountAvatar(ctx context.Context, accountID, mime string, data []byte, same func(old, new []byte) bool) (changed bool, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	a, err := scanAccount(tx.QueryRowContext(ctx, `SELECT `+accountCols+` FROM accounts WHERE id=?`, accountID))
	if err != nil {
		return false, err
	}

	// The most recent picture kept for the account.
	var oldID, oldSum string
	var oldData []byte
	err = tx.QueryRowContext(ctx, `SELECT v.id, v.sha256, v.data FROM account_snapshots s JOIN account_avatars v ON v.id = s.avatar_id
		WHERE s.account_id=? ORDER BY s.taken_at DESC, s.rowid DESC LIMIT 1`, accountID).Scan(&oldID, &oldSum, &oldData)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	raw := sha256.Sum256(data)
	sum := hex.EncodeToString(raw[:])
	id := oldID
	if oldID == "" || (oldSum != sum && (same == nil || !same(oldData, data))) {
		changed = oldID != ""
		// An earlier picture may be back.
		err = tx.QueryRowContext(ctx, `SELECT id FROM account_avatars WHERE account_id=? AND sha256=?`, accountID, sum).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			id = NewID()
			_, err = tx.ExecContext(ctx, `INSERT INTO account_avatars (id, account_id, sha256, mime, data, created_at) VALUES (?,?,?,?,?,?)`,
				id, accountID, sum, mime, data, now())
		}
		if err != nil {
			return false, err
		}
	}

	var snapID, snapAvatar string
	err = tx.QueryRowContext(ctx, `SELECT id, avatar_id FROM account_snapshots WHERE account_id=? ORDER BY taken_at DESC, rowid DESC LIMIT 1`, accountID).
		Scan(&snapID, &snapAvatar)
	switch {
	case errors.Is(err, sql.ErrNoRows) || (err == nil && snapAvatar != "" && snapAvatar != id):
		_, err = tx.ExecContext(ctx, `INSERT INTO account_snapshots (id, account_id, display_name, bio, avatar_url, data, taken_at, avatar_id)
			VALUES (?,?,?,?,?,?,?,?)`, NewID(), a.ID, a.DisplayName, a.Bio, a.AvatarURL, a.Data, now(), id)
	case err == nil && snapAvatar == "":
		_, err = tx.ExecContext(ctx, `UPDATE account_snapshots SET avatar_id=? WHERE id=?`, id, snapID)
	}
	if err != nil {
		return false, err
	}
	return changed, tx.Commit()
}

// AccountAvatar returns a stored profile picture of an account.
func (s *Store) AccountAvatar(ctx context.Context, accountID, id string) (mime string, data []byte, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT mime, data FROM account_avatars WHERE id=? AND account_id=?`, id, accountID).Scan(&mime, &data)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return mime, data, err
}
