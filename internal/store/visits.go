package store

import (
	"context"
	"database/sql"
	"net/url"
	"strings"
)

// Visit statuses.
const (
	VisitPending   = "pending"
	VisitDone      = "done"
	VisitDismissed = "dismissed"
)

// Visit is a page an AI client (or a colleague) asks the investigator to
// open in their own logged-in browser and capture.
type Visit struct {
	ID          string `json:"id"`
	PersonID    string `json:"person_id"`
	PersonName  string `json:"person_name"`
	CaseID      string `json:"case_id"`
	URL         string `json:"url"`
	Reason      string `json:"reason"`
	RequestedBy string `json:"requested_by"`
	Status      string `json:"status"`
	EvidenceID  string `json:"evidence_id"`
	CreatedAt   string `json:"created_at"`
	DoneAt      string `json:"done_at"`
}

// VisitFilter selects visit requests; empty fields match everything.
type VisitFilter struct {
	PersonID, CaseID, Status string
}

const visitSelect = `SELECT v.id, COALESCE(v.person_id, ''), COALESCE(p.name, ''), COALESCE(v.case_id, ''), v.url, v.reason,
	v.requested_by, v.status, COALESCE(v.evidence_id, ''), v.created_at, v.done_at
	FROM visit_requests v LEFT JOIN people p ON p.id = v.person_id`

func scanVisit(r scanner) (Visit, error) {
	var v Visit
	err := r.Scan(&v.ID, &v.PersonID, &v.PersonName, &v.CaseID, &v.URL, &v.Reason, &v.RequestedBy, &v.Status, &v.EvidenceID, &v.CreatedAt, &v.DoneAt)
	if err == sql.ErrNoRows {
		return v, ErrNotFound
	}
	return v, err
}

// SameVisitURL normalizes a URL for matching a capture to a request:
// scheme, "www.", "m." and a trailing slash do not matter.
func SameVisitURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return strings.ToLower(strings.TrimSpace(raw))
	}
	host := strings.ToLower(u.Hostname())
	host = strings.TrimPrefix(strings.TrimPrefix(host, "www."), "m.")
	if host == "twitter.com" {
		host = "x.com"
	}
	path := strings.TrimSuffix(u.EscapedPath(), "/")
	out := host + strings.ToLower(path)
	if u.RawQuery != "" {
		out += "?" + u.RawQuery
	}
	return out
}

// CreateVisit adds a pending request, or returns the pending request for the
// same page and person.
func (s *Store) CreateVisit(ctx context.Context, v *Visit) error {
	existing, err := s.ListVisits(ctx, VisitFilter{PersonID: v.PersonID, CaseID: v.CaseID, Status: VisitPending})
	if err != nil {
		return err
	}
	for _, e := range existing {
		if SameVisitURL(e.URL) == SameVisitURL(v.URL) {
			*v = e
			return nil
		}
	}
	v.ID, v.Status, v.CreatedAt, v.DoneAt, v.EvidenceID = NewID(), VisitPending, now(), "", ""
	_, err = s.db.ExecContext(ctx, `INSERT INTO visit_requests (id, person_id, case_id, url, reason, requested_by, status, created_at)
		VALUES (?,?,?,?,?,?,?,?)`, v.ID, nullable(v.PersonID), nullable(v.CaseID), v.URL, v.Reason, v.RequestedBy, v.Status, v.CreatedAt)
	if err != nil {
		return err
	}
	*v, err = s.GetVisit(ctx, v.ID)
	return err
}

// ListVisits returns visit requests, pending ones first, newest first.
func (s *Store) ListVisits(ctx context.Context, f VisitFilter) ([]Visit, error) {
	var where []string
	var args []any
	if f.PersonID != "" {
		where, args = append(where, "v.person_id = ?"), append(args, f.PersonID)
	}
	if f.CaseID != "" {
		where, args = append(where, "v.case_id = ?"), append(args, f.CaseID)
	}
	if f.Status != "" {
		where, args = append(where, "v.status = ?"), append(args, f.Status)
	}
	q := visitSelect
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	rows, err := s.db.QueryContext(ctx, q+` ORDER BY v.status = 'pending' DESC, v.created_at DESC LIMIT 500`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Visit{}
	for rows.Next() {
		v, err := scanVisit(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// GetVisit returns one visit request.
func (s *Store) GetVisit(ctx context.Context, id string) (Visit, error) {
	return scanVisit(s.db.QueryRowContext(ctx, visitSelect+` WHERE v.id = ?`, id))
}

// SetVisitStatus changes a request's status; evidenceID links the capture
// that answered it.
func (s *Store) SetVisitStatus(ctx context.Context, id, status, evidenceID string) error {
	done := ""
	if status != VisitPending {
		done = now()
	}
	return affected(s.db.ExecContext(ctx, `UPDATE visit_requests SET status = ?, evidence_id = ?, done_at = ? WHERE id = ?`,
		status, nullable(evidenceID), done, id))
}

// CompleteVisits marks the pending requests for a page as done by a capture.
// personID limits it to one person's requests when set.
func (s *Store) CompleteVisits(ctx context.Context, pageURL, personID, evidenceID string) ([]Visit, error) {
	pending, err := s.ListVisits(ctx, VisitFilter{PersonID: personID, Status: VisitPending})
	if err != nil {
		return nil, err
	}
	var done []Visit
	key := SameVisitURL(pageURL)
	for _, v := range pending {
		if SameVisitURL(v.URL) != key {
			continue
		}
		if err := s.SetVisitStatus(ctx, v.ID, VisitDone, evidenceID); err != nil {
			return done, err
		}
		v.Status, v.EvidenceID = VisitDone, evidenceID
		done = append(done, v)
	}
	return done, nil
}
