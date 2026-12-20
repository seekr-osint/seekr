package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

// Agent run statuses.
const (
	AgentRunning     = "running"
	AgentDone        = "done"
	AgentFailed      = "failed"
	AgentStopped     = "stopped"
	AgentInterrupted = "interrupted" // seekr stopped while the run was going
)

// AgentEvent is one step of an agent run, shown as its progress.
type AgentEvent struct {
	At   string `json:"at"`
	Type string `json:"type"` // tool, message, error, info
	Tool string `json:"tool,omitempty"`
	// Args is the tool call's arguments (shortened).
	Args string `json:"args,omitempty"`
	// Text is the tool result (shortened), a message or an error.
	Text string `json:"text,omitempty"`
	OK   bool   `json:"ok,omitempty"`
}

// AgentRun is a research run of seekr's built-in AI agent.
type AgentRun struct {
	ID         string       `json:"id"`
	PersonID   string       `json:"person_id"`
	Prompt     string       `json:"prompt"`
	Focus      string       `json:"focus"`
	Model      string       `json:"model"`
	Status     string       `json:"status"`
	StartedBy  string       `json:"started_by"`
	Steps      int          `json:"steps"`
	TokensIn   int          `json:"tokens_in"`
	TokensOut  int          `json:"tokens_out"`
	Summary    string       `json:"summary"`
	Error      string       `json:"error"`
	Log        []AgentEvent `json:"log"`
	CreatedAt  string       `json:"created_at"`
	FinishedAt string       `json:"finished_at"`
	// Resumable is set when the run stopped early and its conversation was
	// saved, so it can be continued.
	Resumable bool `json:"resumable"`
	// Messages is the conversation with the model (JSON), saved by
	// SaveAgentRun when set and read by AgentRunMessages.
	Messages string `json:"-"`
}

const agentRunCols = `id, COALESCE(person_id, ''), prompt, focus, model, status, started_by, steps, tokens_in, tokens_out, summary, error, log, created_at, finished_at, messages != ''`

func scanAgentRun(r interface{ Scan(...any) error }) (AgentRun, error) {
	var a AgentRun
	var log string
	err := r.Scan(&a.ID, &a.PersonID, &a.Prompt, &a.Focus, &a.Model, &a.Status, &a.StartedBy, &a.Steps, &a.TokensIn, &a.TokensOut,
		&a.Summary, &a.Error, &log, &a.CreatedAt, &a.FinishedAt, &a.Resumable)
	if err == nil {
		json.Unmarshal([]byte(log), &a.Log)
		if a.Log == nil {
			a.Log = []AgentEvent{}
		}
		a.Resumable = a.Resumable && a.Status != AgentRunning && a.Status != AgentDone
	}
	return a, err
}

// CreateAgentRun stores a new run.
func (s *Store) CreateAgentRun(ctx context.Context, a *AgentRun) error {
	if a.ID == "" {
		a.ID = NewID()
	}
	a.CreatedAt = now()
	if a.Status == "" {
		a.Status = AgentRunning
	}
	if a.Log == nil {
		a.Log = []AgentEvent{}
	}
	var pid any = a.PersonID
	if a.PersonID == "" {
		pid = nil
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO agent_runs (id, person_id, prompt, focus, model, status, started_by, created_at, log)
		VALUES (?,?,?,?,?,?,?,?,?)`, a.ID, pid, a.Prompt, a.Focus, a.Model, a.Status, a.StartedBy, a.CreatedAt, "[]")
	return err
}

// SaveAgentRun writes a run's progress.
func (s *Store) SaveAgentRun(ctx context.Context, a *AgentRun) error {
	log, _ := json.Marshal(a.Log)
	if a.Messages != "" {
		return affected(s.db.ExecContext(ctx, `UPDATE agent_runs SET status=?, model=?, steps=?, tokens_in=?, tokens_out=?, summary=?, error=?, log=?, finished_at=?, messages=?
			WHERE id=?`, a.Status, a.Model, a.Steps, a.TokensIn, a.TokensOut, a.Summary, a.Error, string(log), a.FinishedAt, a.Messages, a.ID))
	}
	return affected(s.db.ExecContext(ctx, `UPDATE agent_runs SET status=?, model=?, steps=?, tokens_in=?, tokens_out=?, summary=?, error=?, log=?, finished_at=?
		WHERE id=?`, a.Status, a.Model, a.Steps, a.TokensIn, a.TokensOut, a.Summary, a.Error, string(log), a.FinishedAt, a.ID))
}

// AgentRunMessages returns the saved conversation of a run ("" if none).
func (s *Store) AgentRunMessages(ctx context.Context, id string) (string, error) {
	var m string
	err := s.db.QueryRowContext(ctx, `SELECT messages FROM agent_runs WHERE id=?`, id).Scan(&m)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return m, err
}

// GetAgentRun returns a run.
func (s *Store) GetAgentRun(ctx context.Context, id string) (AgentRun, error) {
	a, err := scanAgentRun(s.db.QueryRowContext(ctx, `SELECT `+agentRunCols+` FROM agent_runs WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return a, ErrNotFound
	}
	return a, err
}

// ListAgentRuns returns a person's runs, newest first.
func (s *Store) ListAgentRuns(ctx context.Context, personID string, limit int) ([]AgentRun, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+agentRunCols+` FROM agent_runs WHERE person_id=? ORDER BY created_at DESC, rowid DESC LIMIT ?`, personID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AgentRun{}
	for rows.Next() {
		a, err := scanAgentRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// InterruptAgentRuns marks runs left running by a previous seekr process.
func (s *Store) InterruptAgentRuns(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `UPDATE agent_runs SET status=?, error='seekr was restarted while the run was going. Resume it to continue where it stopped.', finished_at=?
		WHERE status=?`, AgentInterrupted, now(), AgentRunning)
	return err
}
