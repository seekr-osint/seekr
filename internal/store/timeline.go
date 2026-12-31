package store

import (
	"context"
	"sort"
)

// TimelineEvent is one dated entry in a person's history: when seekr recorded
// something about them.
type TimelineEvent struct {
	At     string `json:"at"`
	Kind   string `json:"kind"` // person, identifier, account, relation, file, photo, note
	Title  string `json:"title"`
	Detail string `json:"detail,omitempty"`
	RefID  string `json:"ref_id,omitempty"`
}

// timelineSources each select (created_at, label, detail, id) for one table.
var timelineSources = []struct {
	q    string
	kind string
	fn   func(a, b string) (string, string)
}{
	{`SELECT created_at, name, '', id FROM people WHERE id = ?`, "person",
		func(a, _ string) (string, string) { return "Added to seekr", a }},
	{`SELECT created_at, kind, value, id FROM items WHERE person_id = ?`, "identifier",
		func(a, b string) (string, string) { return "Identifier " + a, b }},
	{`SELECT created_at, service, username, id FROM accounts WHERE person_id = ? AND status <> 'rejected'`, "account",
		func(a, b string) (string, string) { return "Account on " + a, b }},
	{`SELECT created_at, type, '', id FROM relations WHERE person_id = ?`, "relation",
		func(a, _ string) (string, string) { return "Relation: " + a, "" }},
	{`SELECT created_at, name, '', id FROM files WHERE person_id = ?`, "file",
		func(a, _ string) (string, string) { return "File added", a }},
	{`SELECT created_at, caption, '', id FROM media WHERE person_id = ?`, "photo",
		func(a, _ string) (string, string) { return "Photo added", a }},
	{`SELECT created_at, author, '', id FROM note_versions WHERE person_id = ?`, "note",
		func(a, _ string) (string, string) { return "Notes saved", a }},
}

// PersonTimeline returns the dated history of a person, newest first. Dates
// are when seekr recorded each fact, not when it happened.
func (s *Store) PersonTimeline(ctx context.Context, personID string) ([]TimelineEvent, error) {
	var out []TimelineEvent
	for _, src := range timelineSources {
		rows, err := s.db.QueryContext(ctx, src.q, personID)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var at, a, b, id string
			if err := rows.Scan(&at, &a, &b, &id); err != nil {
				rows.Close()
				return nil, err
			}
			title, detail := src.fn(a, b)
			out = append(out, TimelineEvent{At: at, Kind: src.kind, Title: title, Detail: detail, RefID: id})
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At > out[j].At })
	return out, nil
}
