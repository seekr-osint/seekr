package store

import (
	"context"
	"database/sql"
	"errors"
)

// CaseTask is something to do for a case, optionally assigned to a user.
type CaseTask struct {
	ID         string `json:"id"`
	CaseID     string `json:"case_id"`
	Title      string `json:"title"`
	AssigneeID string `json:"assignee_id"`
	Assignee   string `json:"assignee"`
	Due        string `json:"due"`
	Done       bool   `json:"done"`
	DoneAt     string `json:"done_at"`
	CreatedBy  string `json:"created_by"`
	CreatedAt  string `json:"created_at"`
}

const caseTaskSelect = `SELECT t.id, t.case_id, t.title, t.assignee_id, COALESCE(u.username,''), t.due, t.done, t.done_at, t.created_by, t.created_at
	FROM case_tasks t LEFT JOIN users u ON u.id = t.assignee_id`

func scanCaseTask(r scanner) (CaseTask, error) {
	var t CaseTask
	var done int
	err := r.Scan(&t.ID, &t.CaseID, &t.Title, &t.AssigneeID, &t.Assignee, &t.Due, &done, &t.DoneAt, &t.CreatedBy, &t.CreatedAt)
	t.Done = done == 1
	if errors.Is(err, sql.ErrNoRows) {
		return t, ErrNotFound
	}
	return t, err
}

// ListCaseTasks returns the tasks of a case: open ones first, by due date.
func (s *Store) ListCaseTasks(ctx context.Context, caseID string) ([]CaseTask, error) {
	rows, err := s.db.QueryContext(ctx, caseTaskSelect+` WHERE t.case_id=? ORDER BY t.done, t.due = '', t.due, t.created_at`, caseID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CaseTask{}
	for rows.Next() {
		t, err := scanCaseTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// CreateCaseTask adds a task to a case.
func (s *Store) CreateCaseTask(ctx context.Context, t *CaseTask) error {
	t.ID = NewID()
	t.CreatedAt = now()
	_, err := s.db.ExecContext(ctx, `INSERT INTO case_tasks (id, case_id, title, assignee_id, due, done, done_at, created_by, created_at)
		VALUES (?,?,?,?,?,?,?,?,?)`, t.ID, t.CaseID, t.Title, t.AssigneeID, t.Due, boolInt(t.Done), t.DoneAt, t.CreatedBy, t.CreatedAt)
	return err
}

// UpdateCaseTask changes the title, assignee, due date and done state of a task.
func (s *Store) UpdateCaseTask(ctx context.Context, t *CaseTask) error {
	if t.Done && t.DoneAt == "" {
		t.DoneAt = now()
	}
	if !t.Done {
		t.DoneAt = ""
	}
	return affected(s.db.ExecContext(ctx, `UPDATE case_tasks SET title=?, assignee_id=?, due=?, done=?, done_at=? WHERE id=? AND case_id=?`,
		t.Title, t.AssigneeID, t.Due, boolInt(t.Done), t.DoneAt, t.ID, t.CaseID))
}

// GetCaseTask returns one task of a case.
func (s *Store) GetCaseTask(ctx context.Context, caseID, id string) (CaseTask, error) {
	return scanCaseTask(s.db.QueryRowContext(ctx, caseTaskSelect+` WHERE t.id=? AND t.case_id=?`, id, caseID))
}

// DeleteCaseTask removes a task of a case.
func (s *Store) DeleteCaseTask(ctx context.Context, caseID, id string) error {
	return affected(s.db.ExecContext(ctx, `DELETE FROM case_tasks WHERE id=? AND case_id=?`, id, caseID))
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
