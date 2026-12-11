package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Token scopes. "read" allows reading data and running lookups; "write"
// additionally allows changing data.
const (
	ScopeRead  = "read"
	ScopeWrite = "write"
)

// APIToken is a long-lived credential for scripts and MCP clients. Only a
// hash of the secret is stored.
type APIToken struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Prefix     string `json:"prefix"`
	Scope      string `json:"scope"`
	UserID     string `json:"user_id"`
	Username   string `json:"username"`
	CreatedAt  string `json:"created_at"`
	LastUsedAt string `json:"last_used_at"`
}

// HashToken returns the stored form of a token secret.
func HashToken(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

// CreateAPIToken stores a token. secret is the full token shown once to the user.
func (s *Store) CreateAPIToken(ctx context.Context, t *APIToken, secret string) error {
	if t.Scope != ScopeWrite {
		t.Scope = ScopeRead
	}
	t.ID = NewID()
	t.CreatedAt = now()
	t.Prefix = secret
	if len(t.Prefix) > 12 {
		t.Prefix = t.Prefix[:12]
	}
	var uid any
	if t.UserID != "" {
		uid = t.UserID
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO api_tokens (id, name, token_hash, prefix, scope, user_id, created_at)
		VALUES (?,?,?,?,?,?,?)`, t.ID, t.Name, HashToken(secret), t.Prefix, t.Scope, uid, t.CreatedAt)
	return err
}

const tokenSelect = `SELECT t.id, t.name, t.prefix, t.scope, COALESCE(t.user_id,''), COALESCE(u.username,''),
	t.created_at, t.last_used_at FROM api_tokens t LEFT JOIN users u ON u.id = t.user_id`

func scanToken(r scanner) (APIToken, error) {
	var t APIToken
	err := r.Scan(&t.ID, &t.Name, &t.Prefix, &t.Scope, &t.UserID, &t.Username, &t.CreatedAt, &t.LastUsedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return t, ErrNotFound
	}
	return t, err
}

// ListAPITokens returns tokens; with userID set, only that user's tokens.
func (s *Store) ListAPITokens(ctx context.Context, userID string) ([]APIToken, error) {
	q := tokenSelect
	var args []any
	if userID != "" {
		q += ` WHERE t.user_id = ?`
		args = append(args, userID)
	}
	rows, err := s.db.QueryContext(ctx, q+` ORDER BY t.created_at DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []APIToken{}
	for rows.Next() {
		t, err := scanToken(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// TokenBySecret looks up a token by its secret and records its use.
func (s *Store) TokenBySecret(ctx context.Context, secret string) (APIToken, error) {
	t, err := scanToken(s.db.QueryRowContext(ctx, tokenSelect+` WHERE t.token_hash = ?`, HashToken(secret)))
	if err != nil {
		return t, err
	}
	// Record use at most once a minute to avoid a write per request.
	if t.LastUsedAt == "" || t.LastUsedAt < time.Now().UTC().Add(-time.Minute).Format(time.RFC3339) {
		s.db.ExecContext(ctx, `UPDATE api_tokens SET last_used_at=? WHERE id=?`, now(), t.ID)
	}
	return t, nil
}

// GetAPIToken returns one token.
func (s *Store) GetAPIToken(ctx context.Context, id string) (APIToken, error) {
	return scanToken(s.db.QueryRowContext(ctx, tokenSelect+` WHERE t.id = ?`, id))
}

// DeleteAPIToken revokes a token.
func (s *Store) DeleteAPIToken(ctx context.Context, id string) error {
	return affected(s.db.ExecContext(ctx, `DELETE FROM api_tokens WHERE id=?`, id))
}

// AuditEntry is one recorded action.
type AuditEntry struct {
	ID     int64  `json:"id"`
	At     string `json:"at"`
	Actor  string `json:"actor"`
	Via    string `json:"via"`
	Action string `json:"action"`
	Target string `json:"target"`
	Status int    `json:"status"`
	Detail string `json:"detail"`
}

// Audit appends an entry to the audit log. Errors are ignored: auditing
// must never break the action itself.
func (s *Store) Audit(ctx context.Context, e AuditEntry) {
	if e.At == "" {
		e.At = time.Now().UTC().Format(time.RFC3339Nano)
	}
	if len(e.Detail) > 2000 {
		e.Detail = e.Detail[:2000]
	}
	s.db.ExecContext(context.WithoutCancel(ctx), `INSERT INTO audit_log (at, actor, via, action, target, status, detail) VALUES (?,?,?,?,?,?,?)`,
		e.At, e.Actor, e.Via, e.Action, e.Target, e.Status, e.Detail)
}

// AuditFilter narrows ListAudit.
type AuditFilter struct {
	Query  string
	Via    string
	Before int64
	Limit  int
}

// ListAudit returns audit entries, newest first.
func (s *Store) ListAudit(ctx context.Context, f AuditFilter) ([]AuditEntry, error) {
	q := `SELECT id, at, actor, via, action, target, status, detail FROM audit_log WHERE 1=1`
	var args []any
	if f.Via != "" {
		q += ` AND via = ?`
		args = append(args, f.Via)
	}
	if f.Before > 0 {
		q += ` AND id < ?`
		args = append(args, f.Before)
	}
	if qs := strings.TrimSpace(f.Query); qs != "" {
		like := "%" + escapeLike(qs) + "%"
		q += ` AND (actor LIKE ? ESCAPE '\' OR action LIKE ? ESCAPE '\' OR target LIKE ? ESCAPE '\' OR detail LIKE ? ESCAPE '\')`
		args = append(args, like, like, like, like)
	}
	if f.Limit <= 0 || f.Limit > 500 {
		f.Limit = 100
	}
	q += ` ORDER BY id DESC LIMIT ?`
	args = append(args, f.Limit)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AuditEntry{}
	for rows.Next() {
		var e AuditEntry
		if err := rows.Scan(&e.ID, &e.At, &e.Actor, &e.Via, &e.Action, &e.Target, &e.Status, &e.Detail); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// ServiceHealth summarizes recent check outcomes of one account service.
type ServiceHealth struct {
	Service     string `json:"service"`
	LastStatus  string `json:"last_status"`
	LastError   string `json:"last_error"`
	LastChecked string `json:"last_checked"`
	LastOK      string `json:"last_ok"`
	ErrorStreak int    `json:"error_streak"`
	Checks      int    `json:"checks"`
	Errors      int    `json:"errors"`
}

// RecordServiceCheck updates the health of a service after a check.
// status is found, not_found, error or skipped; skipped checks are ignored.
func (s *Store) RecordServiceCheck(ctx context.Context, service, status, errMsg string) {
	if status == "skipped" {
		return
	}
	t := now()
	isErr := 0
	ok := t
	if status == "error" {
		isErr = 1
		ok = ""
	}
	s.db.ExecContext(context.WithoutCancel(ctx), `INSERT INTO service_health (service, last_status, last_error, last_checked, last_ok, error_streak, checks, errors)
		VALUES (?,?,?,?,?,?,1,?)
		ON CONFLICT(service) DO UPDATE SET
			last_status=excluded.last_status, last_error=excluded.last_error, last_checked=excluded.last_checked,
			last_ok=CASE WHEN excluded.last_ok <> '' THEN excluded.last_ok ELSE service_health.last_ok END,
			error_streak=CASE WHEN excluded.errors = 1 THEN service_health.error_streak + 1 ELSE 0 END,
			checks=service_health.checks + 1, errors=service_health.errors + excluded.errors`,
		service, status, errMsg, t, ok, isErr, isErr)
}

// ListServiceHealth returns the health of every service checked so far.
func (s *Store) ListServiceHealth(ctx context.Context) ([]ServiceHealth, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT service, last_status, last_error, last_checked, last_ok, error_streak, checks, errors
		FROM service_health ORDER BY service`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ServiceHealth{}
	for rows.Next() {
		var h ServiceHealth
		if err := rows.Scan(&h.Service, &h.LastStatus, &h.LastError, &h.LastChecked, &h.LastOK, &h.ErrorStreak, &h.Checks, &h.Errors); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// ownerTables maps record kinds to the table holding their person_id.
var ownerTables = map[string]string{
	"item": "items", "account": "accounts", "media": "media", "evidence": "evidence",
	"membership": "memberships", "monitor": "monitors", "relation": "relations", "agent_run": "agent_runs",
}

// OwnerPerson returns the person a record belongs to ("" when it has none).
func (s *Store) OwnerPerson(ctx context.Context, kind, id string) (string, error) {
	t, ok := ownerTables[kind]
	if !ok {
		return "", fmt.Errorf("unknown record kind %q", kind)
	}
	var pid sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT person_id FROM `+t+` WHERE id = ?`, id).Scan(&pid)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return pid.String, err
}

// PersonProxy returns the proxy configured on an open case of the person,
// or "" when none is set.
func (s *Store) PersonProxy(ctx context.Context, personID string) string {
	var p string
	s.db.QueryRowContext(ctx, `SELECT c.proxy FROM cases c JOIN case_people cp ON cp.case_id = c.id
		WHERE cp.person_id = ? AND c.proxy <> '' AND c.status = 'open' ORDER BY c.updated_at DESC LIMIT 1`, personID).Scan(&p)
	return p
}
