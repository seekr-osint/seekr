package store

import (
	"context"
	"database/sql"
	"regexp"
	"strings"
)

// AILogEntry is one report an AI client wrote about its work on a person:
// what it searched, found and ruled out. The log is kept apart from the
// person's notes, which hold the investigator's own text and short facts.
type AILogEntry struct {
	ID       string `json:"id"`
	PersonID string `json:"person_id"`
	// Source names who wrote the entry, e.g. "ai:claude".
	Source string `json:"source"`
	Text   string `json:"text"`
	// CreatedAt is a timestamp, or only a date for entries that were moved
	// out of the notes of an older database.
	CreatedAt string `json:"created_at"`
}

// AddAILog appends an entry to a person's AI log.
func (s *Store) AddAILog(ctx context.Context, e *AILogEntry) error {
	if _, err := s.GetPerson(ctx, e.PersonID); err != nil {
		return err
	}
	return s.createAILog(ctx, s.db, e)
}

func (s *Store) createAILog(ctx context.Context, x execer, e *AILogEntry) error {
	e.ID, e.CreatedAt = orNewID(e.ID), orNow(e.CreatedAt)
	_, err := x.ExecContext(ctx, `INSERT OR IGNORE INTO ai_log (id, person_id, source, text, created_at) VALUES (?,?,?,?,?)`,
		e.ID, e.PersonID, e.Source, e.Text, e.CreatedAt)
	return err
}

// ListAILog returns a person's AI log, newest entry first.
func (s *Store) ListAILog(ctx context.Context, personID string) ([]AILogEntry, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, person_id, source, text, created_at FROM ai_log
		WHERE person_id = ? ORDER BY created_at DESC, rowid DESC`, personID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AILogEntry{}
	for rows.Next() {
		var e AILogEntry
		if err := rows.Scan(&e.ID, &e.PersonID, &e.Source, &e.Text, &e.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// DeleteAILog removes one entry of a person's AI log.
func (s *Store) DeleteAILog(ctx context.Context, personID, id string) error {
	return affected(s.db.ExecContext(ctx, `DELETE FROM ai_log WHERE person_id = ? AND id = ?`, personID, id))
}

// AppendNote adds a line to a person's notes in one statement, so it cannot
// overwrite notes that are being saved at the same time.
func (s *Store) AppendNote(ctx context.Context, personID, line string) error {
	return affected(s.db.ExecContext(ctx, `UPDATE people SET updated_at = ?1, notes = CASE
		WHEN trim(notes, ' ' || char(9, 10, 13)) = '' THEN ?2
		WHEN substr(notes, -1) = char(10) THEN notes || ?2
		ELSE notes || char(10) || ?2 END WHERE id = ?3`, now(), line, personID))
}

// Before the AI log existed, AI clients appended their reports to the notes
// as "[2026-12-20, ai:client] text", and people they created started with
// "Created by AI client …".
var (
	aiNoteMark  = regexp.MustCompile(`(?m)^\[(\d{4}-\d{2}-\d{2}), (ai:[a-z0-9._-]*)\] `)
	aiNoteEnd   = regexp.MustCompile(`\n\nMerged from [^\n]*:\n`)
	aiCreatedBy = regexp.MustCompile(`\ACreated by AI client ([a-z0-9._-]*)\.(?:\s*\n|\s*\z)`)
)

// splitAINotes separates the AI reports in old-style notes from the text
// people wrote. A report has no end marker: it reaches to the next report,
// the notes of a merged person, or the end.
func splitAINotes(notes, createdAt string) (string, []AILogEntry) {
	var log []AILogEntry
	rest := notes
	if m := aiCreatedBy.FindStringSubmatchIndex(rest); m != nil {
		client := rest[m[2]:m[3]]
		log = append(log, AILogEntry{Source: "ai:" + client, Text: "Created this person.", CreatedAt: createdAt})
		rest = rest[m[1]:]
	}
	var keep []string
	add := func(s string) {
		if s = strings.TrimSpace(s); s != "" {
			keep = append(keep, s)
		}
	}
	for {
		m := aiNoteMark.FindStringSubmatchIndex(rest)
		if m == nil {
			break
		}
		add(rest[:m[0]])
		e := AILogEntry{CreatedAt: rest[m[2]:m[3]], Source: rest[m[4]:m[5]]}
		rest = rest[m[1]:]
		end := len(rest)
		for _, re := range []*regexp.Regexp{aiNoteMark, aiNoteEnd} {
			if loc := re.FindStringIndex(rest); loc != nil && loc[0] < end {
				end = loc[0]
			}
		}
		e.Text = strings.TrimSpace(rest[:end])
		if e.Text != "" {
			log = append(log, e)
		}
		rest = rest[end:]
	}
	if len(log) == 0 && len(keep) == 0 {
		return notes, nil
	}
	add(rest)
	return strings.Join(keep, "\n\n"), log
}

// moveAINotes is the data part of migration 7: it moves the reports of AI
// clients from the notes to the AI log.
func (s *Store) moveAINotes(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, `SELECT id, notes, created_at FROM people WHERE notes LIKE '%, ai:%' OR notes LIKE 'Created by AI client %'`)
	if err != nil {
		return err
	}
	type person struct{ id, notes, created string }
	var people []person
	for rows.Next() {
		var p person
		if err := rows.Scan(&p.id, &p.notes, &p.created); err != nil {
			rows.Close()
			return err
		}
		people = append(people, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, p := range people {
		notes, log := splitAINotes(p.notes, p.created)
		if len(log) == 0 {
			continue
		}
		for i := range log {
			log[i].PersonID = p.id
			if err := s.createAILog(ctx, tx, &log[i]); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE people SET notes = ? WHERE id = ?`, notes, p.id); err != nil {
			return err
		}
	}
	return nil
}
