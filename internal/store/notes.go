package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// maxNoteVersions is how many versions of a person's notes are kept.
const maxNoteVersions = 100

type authorKey struct{}

// WithAuthor returns a context naming who makes changes; it is recorded in
// the notes history.
func WithAuthor(ctx context.Context, name string) context.Context {
	return context.WithValue(ctx, authorKey{}, name)
}

func authorFrom(ctx context.Context) string {
	n, _ := ctx.Value(authorKey{}).(string)
	return n
}

// NoteVersion is the text of a person's notes after one change.
type NoteVersion struct {
	ID       string `json:"id"`
	PersonID string `json:"person_id"`
	Notes    string `json:"notes"`
	// Author is who made the change ("" for notes older than the history).
	Author    string `json:"author"`
	CreatedAt string `json:"created_at"`
}

// recordNotes adds the current notes of a person to the history unless the
// newest version already has the same text. It runs after a change, in the
// same transaction.
func recordNotes(ctx context.Context, x execer, personID string) error {
	res, err := x.ExecContext(ctx, `INSERT INTO note_versions (id, person_id, notes, author, created_at)
		SELECT ?, id, notes, ?, ? FROM people WHERE id = ?
		AND notes IS NOT COALESCE((SELECT notes FROM note_versions WHERE person_id = people.id ORDER BY rowid DESC LIMIT 1), '')`,
		NewID(), authorFrom(ctx), now(), personID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil
	}
	_, err = x.ExecContext(ctx, `DELETE FROM note_versions WHERE person_id = ?1 AND rowid NOT IN
		(SELECT rowid FROM note_versions WHERE person_id = ?1 ORDER BY rowid DESC LIMIT ?2)`, personID, maxNoteVersions)
	return err
}

// ListNoteVersions returns the history of a person's notes, newest first.
func (s *Store) ListNoteVersions(ctx context.Context, personID string) ([]NoteVersion, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, person_id, notes, author, created_at FROM note_versions
		WHERE person_id = ? ORDER BY rowid DESC`, personID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []NoteVersion{}
	for rows.Next() {
		var v NoteVersion
		if err := rows.Scan(&v.ID, &v.PersonID, &v.Notes, &v.Author, &v.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// ClearNoteVersions deletes the history except for the current version.
func (s *Store) ClearNoteVersions(ctx context.Context, personID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM note_versions WHERE person_id = ?1 AND rowid <>
		(SELECT MAX(rowid) FROM note_versions WHERE person_id = ?1)`, personID)
	return err
}

// AppendNote adds a line to a person's notes in one statement, so it cannot
// overwrite notes that are being saved at the same time.
func (s *Store) AppendNote(ctx context.Context, personID, line string) error {
	return s.inTx(ctx, func(tx *sql.Tx) error { return appendNote(ctx, tx, personID, line) })
}

func appendNote(ctx context.Context, tx *sql.Tx, personID, line string) error {
	if err := affected(tx.ExecContext(ctx, `UPDATE people SET updated_at = ?1, notes = CASE
		WHEN trim(notes, ' ' || char(9, 10, 13)) = '' THEN ?2
		WHEN substr(notes, -1) = char(10) THEN notes || ?2
		ELSE notes || char(10) || ?2 END WHERE id = ?3`, now(), line, personID)); err != nil {
		return err
	}
	return recordNotes(ctx, tx, personID)
}

func (s *Store) inTx(ctx context.Context, f func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := f(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// SuggestionConverted marks a suggested note that became an identifier.
const SuggestionConverted = "converted"

// NoteSuggestion is a short fact an AI client proposes for a person's
// notes. It waits for the investigator to keep it, remove it or turn it
// into an identifier.
type NoteSuggestion struct {
	ID        string `json:"id"`
	PersonID  string `json:"person_id"`
	Text      string `json:"text"`
	SourceURL string `json:"source_url"`
	Source    string `json:"source"`
	Status    string `json:"status"`
	CreatedAt string `json:"created_at"`
	DecidedBy string `json:"decided_by"`
	DecidedAt string `json:"decided_at"`
}

// Line is the suggestion as a line of the notes, marked with who found it,
// when and where: "- Drives a brown car (ai:claude, 2026-12-31, https://…)".
func (g NoteSuggestion) Line() string {
	marks := []string{g.Source, g.CreatedAt[:min(len(g.CreatedAt), 10)]}
	if g.SourceURL != "" {
		marks = append(marks, g.SourceURL)
	}
	return "- " + g.Text + " (" + strings.Join(marks, ", ") + ")"
}

const noteSuggestionSelect = `SELECT id, person_id, text, source_url, source, status, created_at, decided_by, decided_at FROM note_suggestions`

func scanNoteSuggestion(r scanner) (NoteSuggestion, error) {
	var g NoteSuggestion
	err := r.Scan(&g.ID, &g.PersonID, &g.Text, &g.SourceURL, &g.Source, &g.Status, &g.CreatedAt, &g.DecidedBy, &g.DecidedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return g, ErrNotFound
	}
	return g, err
}

// CreateNoteSuggestion stores a pending suggestion.
func (s *Store) CreateNoteSuggestion(ctx context.Context, g *NoteSuggestion) error {
	g.ID, g.Status, g.CreatedAt = NewID(), SuggestionPending, now()
	_, err := s.db.ExecContext(ctx, `INSERT INTO note_suggestions (id, person_id, text, source_url, source, status, created_at) VALUES (?,?,?,?,?,?,?)`,
		g.ID, g.PersonID, g.Text, g.SourceURL, g.Source, g.Status, g.CreatedAt)
	return err
}

// ListNoteSuggestions returns a person's suggested notes, oldest first. An
// empty status lists all of them.
func (s *Store) ListNoteSuggestions(ctx context.Context, personID, status string) ([]NoteSuggestion, error) {
	rows, err := s.db.QueryContext(ctx, noteSuggestionSelect+` WHERE person_id = ?1 AND (?2 = '' OR status = ?2) ORDER BY rowid`, personID, status)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []NoteSuggestion{}
	for rows.Next() {
		g, err := scanNoteSuggestion(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// DecideNoteSuggestion sets the status of a pending suggestion. An accepted
// one is added to the notes.
func (s *Store) DecideNoteSuggestion(ctx context.Context, personID, id, status, by string) (NoteSuggestion, error) {
	var g NoteSuggestion
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		var err error
		get := func() (NoteSuggestion, error) {
			return scanNoteSuggestion(tx.QueryRowContext(ctx, noteSuggestionSelect+` WHERE id = ? AND person_id = ?`, id, personID))
		}
		if g, err = get(); err != nil {
			return err
		}
		err = affected(tx.ExecContext(ctx, `UPDATE note_suggestions SET status = ?, decided_by = ?, decided_at = ? WHERE id = ? AND status = ?`,
			status, by, now(), id, SuggestionPending))
		if errors.Is(err, ErrNotFound) {
			return ErrDecided
		}
		if err != nil {
			return err
		}
		if status == SuggestionAccepted {
			if err := appendNote(ctx, tx, personID, g.Line()); err != nil {
				return err
			}
		}
		g, err = get()
		return err
	})
	return g, err
}

// noteMatch returns the line of text containing query, shortened around it,
// for search results.
func noteMatch(text, query string) string {
	q := []rune(strings.ToLower(query))
	for _, l := range strings.Split(text, "\n") {
		line := []rune(strings.TrimSpace(l))
		// Lowercase rune by rune, so positions in low match those in line.
		low := make([]rune, len(line))
		for i, r := range line {
			low[i] = []rune(strings.ToLower(string(r)))[0]
		}
		b := strings.Index(string(low), string(q))
		if b < 0 {
			continue
		}
		at := len([]rune(string(low)[:b]))
		start, end := max(0, at-60), min(len(line), at+len(q)+60)
		out := string(line[start:end])
		if start > 0 {
			out = "…" + out
		}
		if end < len(line) {
			out += "…"
		}
		return out
	}
	return ""
}
