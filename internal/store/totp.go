package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

// TOTP is the second-factor state of a user.
type TOTP struct {
	// Secret is the sealed base32 secret ("" when none is set up).
	Secret   string
	Enabled  bool
	Recovery []string // hashes of unused recovery codes
	LastStep int64    // the last time step a code was accepted for
}

// GetTOTP returns the second-factor state of a user.
func (s *Store) GetTOTP(ctx context.Context, userID string) (TOTP, error) {
	var t TOTP
	var enabled int
	var recovery string
	err := s.db.QueryRowContext(ctx, `SELECT totp_secret, totp_enabled, totp_recovery, totp_last_step FROM users WHERE id=?`, userID).
		Scan(&t.Secret, &enabled, &recovery, &t.LastStep)
	if errors.Is(err, sql.ErrNoRows) {
		return t, ErrNotFound
	}
	if err != nil {
		return t, err
	}
	t.Enabled = enabled == 1
	json.Unmarshal([]byte(recovery), &t.Recovery)
	return t, nil
}

// SetTOTPSecret stores a new secret that is not active until EnableTOTP.
func (s *Store) SetTOTPSecret(ctx context.Context, userID, sealed string) error {
	return affected(s.db.ExecContext(ctx, `UPDATE users SET totp_secret=?, totp_enabled=0, totp_recovery='[]', totp_last_step=0 WHERE id=?`, sealed, userID))
}

// EnableTOTP turns on the second factor with the given recovery code hashes.
func (s *Store) EnableTOTP(ctx context.Context, userID string, recoveryHashes []string) error {
	b, _ := json.Marshal(recoveryHashes)
	return affected(s.db.ExecContext(ctx, `UPDATE users SET totp_enabled=1, totp_recovery=? WHERE id=?`, string(b), userID))
}

// DisableTOTP removes the second factor from a user.
func (s *Store) DisableTOTP(ctx context.Context, userID string) error {
	return affected(s.db.ExecContext(ctx, `UPDATE users SET totp_secret='', totp_enabled=0, totp_recovery='[]', totp_last_step=0 WHERE id=?`, userID))
}

// AcceptTOTPStep records that a code of this time step was used. It returns
// false when that step or a later one was already used, so a code cannot be
// replayed.
func (s *Store) AcceptTOTPStep(ctx context.Context, userID string, step int64) (bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE users SET totp_last_step=? WHERE id=? AND totp_last_step < ?`, step, userID, step)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// UseRecoveryCode removes a recovery code hash, returning false when it is not
// one of the user's unused codes.
func (s *Store) UseRecoveryCode(ctx context.Context, userID, hash string) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var raw string
	if err := tx.QueryRowContext(ctx, `SELECT totp_recovery FROM users WHERE id=?`, userID).Scan(&raw); err != nil {
		return false, err
	}
	var codes []string
	json.Unmarshal([]byte(raw), &codes)
	left := codes[:0]
	found := false
	for _, c := range codes {
		if c == hash && !found {
			found = true
			continue
		}
		left = append(left, c)
	}
	if !found {
		return false, nil
	}
	b, _ := json.Marshal(left)
	if _, err := tx.ExecContext(ctx, `UPDATE users SET totp_recovery=? WHERE id=?`, string(b), userID); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// TOTPUsers returns the ids of users with two-factor login on.
func (s *Store) TOTPUsers(ctx context.Context) (map[string]bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM users WHERE totp_enabled=1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}
