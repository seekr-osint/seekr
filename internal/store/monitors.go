package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Monitor kinds.
const (
	MonitorAccount  = "account"  // target: account id; re-checks the profile
	MonitorUsername = "username" // target: username; rescans all services
	MonitorDomain   = "domain"   // target: domain; DNS + registration changes
	MonitorTelegram = "telegram" // target: channel; new posts
	MonitorWayback  = "wayback"  // target: URL; new archived snapshots
)

// MonitorKinds lists the valid monitor kinds.
var MonitorKinds = []string{MonitorAccount, MonitorUsername, MonitorDomain, MonitorTelegram, MonitorWayback}

// Monitor is a scheduled re-check of something that may change.
type Monitor struct {
	ID            string  `json:"id"`
	PersonID      string  `json:"person_id"`
	PersonName    string  `json:"person_name"`
	Kind          string  `json:"kind"`
	Target        string  `json:"target"`
	Label         string  `json:"label"`
	IntervalHours int     `json:"interval_hours"`
	Enabled       bool    `json:"enabled"`
	State         JSONMap `json:"state"`
	LastRun       string  `json:"last_run"`
	LastError     string  `json:"last_error"`
	CreatedAt     string  `json:"created_at"`
}

const monitorSelect = `SELECT m.id, COALESCE(m.person_id,''), COALESCE(p.name,''), m.kind, m.target, m.label,
	m.interval_hours, m.enabled, m.state, m.last_run, m.last_error, m.created_at
	FROM monitors m LEFT JOIN people p ON p.id = m.person_id`

func scanMonitor(r scanner) (Monitor, error) {
	var m Monitor
	err := r.Scan(&m.ID, &m.PersonID, &m.PersonName, &m.Kind, &m.Target, &m.Label, &m.IntervalHours,
		&m.Enabled, &m.State, &m.LastRun, &m.LastError, &m.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return m, ErrNotFound
	}
	if m.State == nil {
		m.State = JSONMap{}
	}
	return m, err
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// CreateMonitor inserts a monitor.
func (s *Store) CreateMonitor(ctx context.Context, m *Monitor) error {
	m.ID = NewID()
	m.CreatedAt = now()
	if m.IntervalHours <= 0 {
		m.IntervalHours = 24
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO monitors (id, person_id, kind, target, label, interval_hours, enabled, state, created_at)
		VALUES (?,?,?,?,?,?,?,?,?)`, m.ID, nullable(m.PersonID), m.Kind, m.Target, m.Label, m.IntervalHours, m.Enabled, m.State, m.CreatedAt)
	return err
}

// ListMonitors returns monitors; with personID set, only that person's.
func (s *Store) ListMonitors(ctx context.Context, personID string) ([]Monitor, error) {
	q := monitorSelect
	var args []any
	if personID != "" {
		q += ` WHERE m.person_id = ?`
		args = append(args, personID)
	}
	return s.queryMonitors(ctx, q+` ORDER BY m.created_at DESC`, args...)
}

func (s *Store) queryMonitors(ctx context.Context, q string, args ...any) ([]Monitor, error) {
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Monitor{}
	for rows.Next() {
		m, err := scanMonitor(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// DueMonitors returns enabled monitors whose interval has passed.
func (s *Store) DueMonitors(ctx context.Context, at time.Time) ([]Monitor, error) {
	all, err := s.queryMonitors(ctx, monitorSelect+` WHERE m.enabled = 1`)
	if err != nil {
		return nil, err
	}
	var due []Monitor
	for _, m := range all {
		last, err := time.Parse(time.RFC3339, m.LastRun)
		if err != nil || at.Sub(last) >= time.Duration(m.IntervalHours)*time.Hour {
			due = append(due, m)
		}
	}
	return due, nil
}

// GetMonitor returns one monitor.
func (s *Store) GetMonitor(ctx context.Context, id string) (Monitor, error) {
	return scanMonitor(s.db.QueryRowContext(ctx, monitorSelect+` WHERE m.id = ?`, id))
}

// UpdateMonitor changes label, interval and enabled.
func (s *Store) UpdateMonitor(ctx context.Context, m *Monitor) error {
	if m.IntervalHours <= 0 {
		m.IntervalHours = 24
	}
	return affected(s.db.ExecContext(ctx, `UPDATE monitors SET label=?, interval_hours=?, enabled=? WHERE id=?`,
		m.Label, m.IntervalHours, m.Enabled, m.ID))
}

// FinishMonitorRun stores the state after a run.
func (s *Store) FinishMonitorRun(ctx context.Context, id string, state JSONMap, runErr string) error {
	return affected(s.db.ExecContext(ctx, `UPDATE monitors SET state=?, last_run=?, last_error=? WHERE id=?`, state, now(), runErr, id))
}

// DeleteMonitor removes a monitor.
func (s *Store) DeleteMonitor(ctx context.Context, id string) error {
	return affected(s.db.ExecContext(ctx, `DELETE FROM monitors WHERE id=?`, id))
}

// Alert notifies about a change found by a monitor.
type Alert struct {
	ID         string `json:"id"`
	MonitorID  string `json:"monitor_id"`
	PersonID   string `json:"person_id"`
	PersonName string `json:"person_name"`
	Title      string `json:"title"`
	Detail     string `json:"detail"`
	URL        string `json:"url"`
	Read       bool   `json:"read"`
	CreatedAt  string `json:"created_at"`
}

// CreateAlert inserts an alert.
func (s *Store) CreateAlert(ctx context.Context, a *Alert) error {
	a.ID = NewID()
	a.CreatedAt = now()
	_, err := s.db.ExecContext(ctx, `INSERT INTO alerts (id, monitor_id, person_id, title, detail, url, created_at) VALUES (?,?,?,?,?,?,?)`,
		a.ID, nullable(a.MonitorID), nullable(a.PersonID), a.Title, a.Detail, a.URL, a.CreatedAt)
	return err
}

// ListAlerts returns the newest alerts.
func (s *Store) ListAlerts(ctx context.Context, unreadOnly bool, limit int) ([]Alert, error) {
	q := `SELECT a.id, COALESCE(a.monitor_id,''), COALESCE(a.person_id,''), COALESCE(p.name,''), a.title, a.detail, a.url, a.read, a.created_at
		FROM alerts a LEFT JOIN people p ON p.id = a.person_id`
	if unreadOnly {
		q += ` WHERE a.read = 0`
	}
	if limit <= 0 {
		limit = 200
	}
	rows, err := s.db.QueryContext(ctx, q+` ORDER BY a.created_at DESC, a.rowid DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Alert{}
	for rows.Next() {
		var a Alert
		if err := rows.Scan(&a.ID, &a.MonitorID, &a.PersonID, &a.PersonName, &a.Title, &a.Detail, &a.URL, &a.Read, &a.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// CountUnreadAlerts returns the number of unread alerts.
func (s *Store) CountUnreadAlerts(ctx context.Context) int {
	var n int
	s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM alerts WHERE read = 0`).Scan(&n)
	return n
}

// MarkAlertsRead marks the given alerts (or all when ids is empty) as read.
func (s *Store) MarkAlertsRead(ctx context.Context, ids []string) error {
	if len(ids) == 0 {
		_, err := s.db.ExecContext(ctx, `UPDATE alerts SET read = 1`)
		return err
	}
	for _, id := range ids {
		if _, err := s.db.ExecContext(ctx, `UPDATE alerts SET read = 1 WHERE id = ?`, id); err != nil {
			return err
		}
	}
	return nil
}
