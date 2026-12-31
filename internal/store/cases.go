package store

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"strings"
)

// Case visibilities.
const (
	VisibilityEveryone = "everyone" // every user sees the case
	VisibilityMembers  = "members"  // only members and admins see it and its people
)

// Case groups people and evidence for one investigation.
type Case struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Status         string `json:"status"` // open, closed
	Description    string `json:"description"`
	Purpose        string `json:"purpose"`
	LegalBasis     string `json:"legal_basis"`
	Visibility     string `json:"visibility"`
	Proxy          string `json:"proxy"`
	RetentionUntil string `json:"retention_until"`
	CreatedBy      string `json:"created_by"`
	CreatedAt      string `json:"created_at"`
	UpdatedAt      string `json:"updated_at"`
	PeopleCount    int    `json:"people_count"`
	EvidenceCount  int    `json:"evidence_count"`
	// AssigneeID is the user responsible for the case ("" for nobody);
	// Assignee is their name.
	AssigneeID string `json:"assignee_id"`
	Assignee   string `json:"assignee"`
}

// CaseMember gives a user access to a members-only case.
type CaseMember struct {
	UserID   string `json:"user_id"`
	Username string `json:"username"`
	Role     string `json:"role"` // viewer, editor
}

// CaseEvent is a manual timeline entry.
type CaseEvent struct {
	ID        string `json:"id"`
	CaseID    string `json:"case_id"`
	PersonID  string `json:"person_id"`
	Date      string `json:"date"`
	Title     string `json:"title"`
	Detail    string `json:"detail"`
	CreatedAt string `json:"created_at"`
}

// Evidence is a captured web page: its HTML and optionally a screenshot,
// each with a SHA-256 hash, so the capture can be verified later.
type Evidence struct {
	ID               string            `json:"id"`
	CaseID           string            `json:"case_id"`
	PersonID         string            `json:"person_id"`
	PersonName       string            `json:"person_name"`
	URL              string            `json:"url"`
	FinalURL         string            `json:"final_url"`
	Title            string            `json:"title"`
	Note             string            `json:"note"`
	StatusCode       int               `json:"status_code"`
	Headers          map[string]string `json:"headers"`
	HTMLSize         int               `json:"html_size"`
	HTMLSHA256       string            `json:"html_sha256"`
	HasScreenshot    bool              `json:"has_screenshot"`
	ScreenshotSHA256 string            `json:"screenshot_sha256"`
	CapturedBy       string            `json:"captured_by"`
	CapturedAt       string            `json:"captured_at"`
}

var caseSelect = `SELECT c.id, c.name, c.status, c.description, c.purpose, c.legal_basis, c.visibility, c.proxy,
	c.retention_until, c.created_by, c.created_at, c.updated_at,
	(SELECT COUNT(*) FROM case_people cp WHERE cp.case_id = c.id),
	(SELECT COUNT(*) FROM evidence e WHERE ` + caseEvidenceWhere("c.id") + `),
	c.assignee_id, COALESCE(u.username, '')
	FROM cases c LEFT JOIN users u ON u.id = c.assignee_id`

// caseEvidenceWhere matches the captures of a case: those filed under it,
// and those of its people that are filed under no case (for example pages
// captured in the browser extension for a person).
func caseEvidenceWhere(caseID string) string {
	return `(e.case_id = ` + caseID + ` OR (e.case_id IS NULL AND e.person_id IN
		(SELECT cp2.person_id FROM case_people cp2 WHERE cp2.case_id = ` + caseID + `)))`
}

func scanCase(r scanner) (Case, error) {
	var c Case
	err := r.Scan(&c.ID, &c.Name, &c.Status, &c.Description, &c.Purpose, &c.LegalBasis, &c.Visibility, &c.Proxy,
		&c.RetentionUntil, &c.CreatedBy, &c.CreatedAt, &c.UpdatedAt, &c.PeopleCount, &c.EvidenceCount, &c.AssigneeID, &c.Assignee)
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	return c, err
}

func normalizeCase(c *Case) {
	c.Name = strings.TrimSpace(c.Name)
	switch c.Status {
	case "closed", "on_hold":
	default:
		c.Status = "open"
	}
	if c.Visibility != VisibilityMembers {
		c.Visibility = VisibilityEveryone
	}
}

// CreateCase inserts a case.
func (s *Store) CreateCase(ctx context.Context, c *Case) error {
	normalizeCase(c)
	c.ID = NewID()
	c.CreatedAt, c.UpdatedAt = now(), now()
	_, err := s.db.ExecContext(ctx, `INSERT INTO cases (id, name, status, description, purpose, legal_basis, visibility, proxy,
		retention_until, created_by, created_at, updated_at, assignee_id) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		c.ID, c.Name, c.Status, c.Description, c.Purpose, c.LegalBasis, c.Visibility, c.Proxy, c.RetentionUntil,
		c.CreatedBy, c.CreatedAt, c.UpdatedAt, c.AssigneeID)
	return err
}

// UpdateCase replaces the editable fields of a case.
func (s *Store) UpdateCase(ctx context.Context, c *Case) error {
	normalizeCase(c)
	c.UpdatedAt = now()
	return affected(s.db.ExecContext(ctx, `UPDATE cases SET name=?, status=?, description=?, purpose=?, legal_basis=?,
		visibility=?, proxy=?, retention_until=?, updated_at=?, assignee_id=? WHERE id=?`,
		c.Name, c.Status, c.Description, c.Purpose, c.LegalBasis, c.Visibility, c.Proxy, c.RetentionUntil, c.UpdatedAt, c.AssigneeID, c.ID))
}

// GetCase returns one case.
func (s *Store) GetCase(ctx context.Context, id string) (Case, error) {
	return scanCase(s.db.QueryRowContext(ctx, caseSelect+` WHERE c.id = ?`, id))
}

// ListCases returns all cases, open ones first.
func (s *Store) ListCases(ctx context.Context) ([]Case, error) {
	rows, err := s.db.QueryContext(ctx, caseSelect+` ORDER BY c.status = 'closed', c.updated_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Case{}
	for rows.Next() {
		c, err := scanCase(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// DeleteCase removes a case, its events and evidence. People stay.
func (s *Store) DeleteCase(ctx context.Context, id string) error {
	return affected(s.db.ExecContext(ctx, `DELETE FROM cases WHERE id=?`, id))
}

// PurgeCase deletes a case together with its evidence and every person that
// belongs to no other case. It returns the number of people deleted.
func (s *Store) PurgeCase(ctx context.Context, id string) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `DELETE FROM people WHERE id IN (
		SELECT person_id FROM case_people WHERE case_id = ?
		AND person_id NOT IN (SELECT person_id FROM case_people WHERE case_id <> ?))`, id, id)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	if err := affected(tx.ExecContext(ctx, `DELETE FROM cases WHERE id=?`, id)); err != nil {
		return 0, err
	}
	return int(n), tx.Commit()
}

func (s *Store) touchCase(ctx context.Context, id string) {
	s.db.ExecContext(ctx, `UPDATE cases SET updated_at=? WHERE id=?`, now(), id)
}

// AddCasePerson links a person to a case.
func (s *Store) AddCasePerson(ctx context.Context, caseID, personID string) error {
	_, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO case_people (case_id, person_id, added_at) VALUES (?,?,?)`, caseID, personID, now())
	if err == nil {
		s.touchCase(ctx, caseID)
	}
	return err
}

// RemoveCasePerson unlinks a person from a case.
func (s *Store) RemoveCasePerson(ctx context.Context, caseID, personID string) error {
	return affected(s.db.ExecContext(ctx, `DELETE FROM case_people WHERE case_id=? AND person_id=?`, caseID, personID))
}

// CasePeople returns summaries of the people in a case.
func (s *Store) CasePeople(ctx context.Context, caseID string) ([]PersonSummary, error) {
	all, err := s.ListPeople(ctx, PeopleFilter{})
	if err != nil {
		return nil, err
	}
	ids, err := s.stringColumn(ctx, `SELECT person_id FROM case_people WHERE case_id=?`, caseID)
	if err != nil {
		return nil, err
	}
	in := map[string]bool{}
	for _, id := range ids {
		in[id] = true
	}
	out := []PersonSummary{}
	for _, p := range all {
		if in[p.ID] {
			out = append(out, p)
		}
	}
	return out, nil
}

// PersonCases returns the cases a person belongs to.
func (s *Store) PersonCases(ctx context.Context, personID string) ([]Case, error) {
	rows, err := s.db.QueryContext(ctx, caseSelect+` WHERE c.id IN (SELECT case_id FROM case_people WHERE person_id=?) ORDER BY c.name`, personID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Case{}
	for rows.Next() {
		c, err := scanCase(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) stringColumn(ctx context.Context, q string, args ...any) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// SetCaseMembers replaces the members of a case.
func (s *Store) SetCaseMembers(ctx context.Context, caseID string, members []CaseMember) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM case_members WHERE case_id=?`, caseID); err != nil {
		return err
	}
	for _, m := range members {
		role := m.Role
		if role != "viewer" {
			role = "editor"
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO case_members (case_id, user_id, role) VALUES (?,?,?)`, caseID, m.UserID, role); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// CaseMembers returns the members of a case.
func (s *Store) CaseMembers(ctx context.Context, caseID string) ([]CaseMember, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT m.user_id, u.username, m.role FROM case_members m JOIN users u ON u.id = m.user_id
		WHERE m.case_id=? ORDER BY u.username`, caseID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CaseMember{}
	for rows.Next() {
		var m CaseMember
		if err := rows.Scan(&m.UserID, &m.Username, &m.Role); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// Access describes what a user may see. A nil *Access means unrestricted
// (login disabled or an admin).
type Access struct {
	// HiddenCases are members-only cases the user is not a member of.
	HiddenCases map[string]bool
	// ViewerCases are cases where the user may only read.
	ViewerCases map[string]bool
	// HiddenPeople belong only to hidden cases.
	HiddenPeople map[string]bool
}

// CanSeeCase reports whether the case is visible.
func (a *Access) CanSeeCase(id string) bool { return a == nil || !a.HiddenCases[id] }

// CanEditCase reports whether the case may be changed.
func (a *Access) CanEditCase(id string) bool {
	return a == nil || (!a.HiddenCases[id] && !a.ViewerCases[id])
}

// CanSeePerson reports whether the person is visible.
func (a *Access) CanSeePerson(id string) bool { return a == nil || !a.HiddenPeople[id] }

// AccessFor computes the visibility rules for a non-admin user.
func (s *Store) AccessFor(ctx context.Context, userID string) (*Access, error) {
	a := &Access{HiddenCases: map[string]bool{}, ViewerCases: map[string]bool{}, HiddenPeople: map[string]bool{}}
	rows, err := s.db.QueryContext(ctx, `SELECT c.id, c.created_by, COALESCE(m.role, '') FROM cases c
		LEFT JOIN case_members m ON m.case_id = c.id AND m.user_id = ?
		WHERE c.visibility = 'members'`, userID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id, creator, role string
		if err := rows.Scan(&id, &creator, &role); err != nil {
			rows.Close()
			return nil, err
		}
		switch {
		case creator == userID:
		case role == "":
			a.HiddenCases[id] = true
		case role == "viewer":
			a.ViewerCases[id] = true
		}
	}
	rows.Close()
	if len(a.HiddenCases) == 0 {
		return a, nil
	}
	// A person is hidden when every case it belongs to is hidden.
	rows, err = s.db.QueryContext(ctx, `SELECT person_id, json_group_array(case_id) FROM case_people GROUP BY person_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var pid string
		var cases StringList
		if err := rows.Scan(&pid, &cases); err != nil {
			return nil, err
		}
		hidden := len(cases) > 0
		for _, c := range cases {
			if !a.HiddenCases[c] {
				hidden = false
				break
			}
		}
		if hidden {
			a.HiddenPeople[pid] = true
		}
	}
	return a, rows.Err()
}

// CreateCaseEvent adds a manual timeline entry.
func (s *Store) CreateCaseEvent(ctx context.Context, e *CaseEvent) error {
	e.ID = NewID()
	e.CreatedAt = now()
	_, err := s.db.ExecContext(ctx, `INSERT INTO case_events (id, case_id, person_id, date, title, detail, created_at) VALUES (?,?,?,?,?,?,?)`,
		e.ID, e.CaseID, nullable(e.PersonID), e.Date, e.Title, e.Detail, e.CreatedAt)
	return err
}

// AddCaseEventForPerson adds a timeline entry about a person to each of
// the person's open cases.
func (s *Store) AddCaseEventForPerson(ctx context.Context, personID, title string) {
	cases, err := s.PersonCases(ctx, personID)
	if err != nil {
		return
	}
	for _, c := range cases {
		if c.Status != "open" {
			continue
		}
		s.CreateCaseEvent(ctx, &CaseEvent{CaseID: c.ID, PersonID: personID, Date: now()[:10], Title: title})
	}
}

// DeleteCaseEvent removes a timeline entry.
func (s *Store) DeleteCaseEvent(ctx context.Context, caseID, id string) error {
	return affected(s.db.ExecContext(ctx, `DELETE FROM case_events WHERE id=? AND case_id=?`, id, caseID))
}

// TimelineEntry is one dated event, collected from several sources.
type TimelineEntry struct {
	Date       string `json:"date"`
	Kind       string `json:"kind"` // event, identifier, account, snapshot, membership, evidence
	Title      string `json:"title"`
	Detail     string `json:"detail"`
	PersonID   string `json:"person_id"`
	PersonName string `json:"person_name"`
	RefID      string `json:"ref_id"`
	URL        string `json:"url"`
}

// CaseTimeline gathers dated facts about the people of a case: manual
// events, identifiers with start/end dates, accounts, profile changes,
// memberships and evidence captures. Newest first.
func (s *Store) CaseTimeline(ctx context.Context, caseID string) ([]TimelineEntry, error) {
	var out []TimelineEntry
	add := func(q string, args []any, build func(r *sql.Rows) (TimelineEntry, error)) error {
		rows, err := s.db.QueryContext(ctx, q, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			e, err := build(rows)
			if err != nil {
				return err
			}
			if e.Date != "" {
				out = append(out, e)
			}
		}
		return rows.Err()
	}
	in := ` IN (SELECT person_id FROM case_people WHERE case_id = ?)`
	args := []any{caseID}
	steps := []struct {
		q string
		f func(r *sql.Rows) (TimelineEntry, error)
	}{
		{`SELECT e.id, e.date, e.title, e.detail, COALESCE(e.person_id,''), COALESCE(p.name,'') FROM case_events e
			LEFT JOIN people p ON p.id = e.person_id WHERE e.case_id = ?`, func(r *sql.Rows) (TimelineEntry, error) {
			e := TimelineEntry{Kind: "event"}
			return e, r.Scan(&e.RefID, &e.Date, &e.Title, &e.Detail, &e.PersonID, &e.PersonName)
		}},
		{`SELECT i.id, i.kind, i.value, i.start_date, i.end_date, i.person_id, p.name FROM items i JOIN people p ON p.id = i.person_id
			WHERE (i.start_date <> '' OR i.end_date <> '') AND i.person_id` + in, func(r *sql.Rows) (TimelineEntry, error) {
			var kind, value, start, end string
			e := TimelineEntry{Kind: "identifier"}
			if err := r.Scan(&e.RefID, &kind, &value, &start, &end, &e.PersonID, &e.PersonName); err != nil {
				return e, err
			}
			e.Date, e.Title = start, kind+": "+value
			if start == "" {
				e.Date, e.Title = end, kind+" ended: "+value
			} else if end != "" {
				e.Detail = "until " + end
			}
			return e, nil
		}},
		{`SELECT a.id, a.service, a.username, a.url, a.created_at, a.person_id, p.name FROM accounts a JOIN people p ON p.id = a.person_id
			WHERE a.status <> 'rejected' AND a.person_id` + in, func(r *sql.Rows) (TimelineEntry, error) {
			var svc, user string
			e := TimelineEntry{Kind: "account"}
			err := r.Scan(&e.RefID, &svc, &user, &e.URL, &e.Date, &e.PersonID, &e.PersonName)
			e.Title = "Account found: " + svc + " " + user
			return e, err
		}},
		{`SELECT s.id, a.service, a.username, s.display_name, s.taken_at, a.person_id, p.name FROM account_snapshots s
			JOIN accounts a ON a.id = s.account_id JOIN people p ON p.id = a.person_id WHERE a.person_id` + in, func(r *sql.Rows) (TimelineEntry, error) {
			var svc, user, dn string
			e := TimelineEntry{Kind: "snapshot"}
			err := r.Scan(&e.RefID, &svc, &user, &dn, &e.Date, &e.PersonID, &e.PersonName)
			e.Title = "Profile changed: " + svc + " " + user
			e.Detail = dn
			return e, err
		}},
		{`SELECT m.id, o.name, m.role, m.start_date, m.person_id, p.name FROM memberships m JOIN organizations o ON o.id = m.org_id
			JOIN people p ON p.id = m.person_id WHERE m.start_date <> '' AND m.person_id` + in, func(r *sql.Rows) (TimelineEntry, error) {
			var org, role string
			e := TimelineEntry{Kind: "membership"}
			err := r.Scan(&e.RefID, &org, &role, &e.Date, &e.PersonID, &e.PersonName)
			e.Title = "Joined " + org
			e.Detail = role
			return e, err
		}},
		{`SELECT e.id, e.url, e.title, e.captured_at, COALESCE(e.person_id,''), COALESCE(p.name,'') FROM evidence e
			LEFT JOIN people p ON p.id = e.person_id WHERE ` + caseEvidenceWhere("?1"), func(r *sql.Rows) (TimelineEntry, error) {
			var title string
			e := TimelineEntry{Kind: "evidence"}
			err := r.Scan(&e.RefID, &e.URL, &title, &e.Date, &e.PersonID, &e.PersonName)
			e.Title = "Captured " + firstNonEmpty(title, e.URL)
			return e, err
		}},
	}
	for _, st := range steps {
		if err := add(st.q, args, st.f); err != nil {
			return nil, err
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Date > out[j].Date })
	return out, nil
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

// --- evidence -----------------------------------------------------------------

const evidenceSelect = `SELECT e.id, COALESCE(e.case_id,''), COALESCE(e.person_id,''), COALESCE(p.name,''), e.url, e.final_url,
	e.title, e.note, e.status_code, e.headers, COALESCE(length(e.html),0), e.html_sha256, e.screenshot IS NOT NULL,
	e.screenshot_sha256, e.captured_by, e.captured_at FROM evidence e LEFT JOIN people p ON p.id = e.person_id`

func scanEvidence(r scanner) (Evidence, error) {
	var e Evidence
	var headers JSONMap
	err := r.Scan(&e.ID, &e.CaseID, &e.PersonID, &e.PersonName, &e.URL, &e.FinalURL, &e.Title, &e.Note, &e.StatusCode,
		&headers, &e.HTMLSize, &e.HTMLSHA256, &e.HasScreenshot, &e.ScreenshotSHA256, &e.CapturedBy, &e.CapturedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return e, ErrNotFound
	}
	e.Headers = map[string]string{}
	for k, v := range headers {
		if s, ok := v.(string); ok {
			e.Headers[k] = s
		}
	}
	return e, err
}

// CreateEvidence stores a capture. Hashes must be computed by the caller.
func (s *Store) CreateEvidence(ctx context.Context, e *Evidence, html, screenshot []byte) error {
	e.ID = NewID()
	if e.CapturedAt == "" {
		e.CapturedAt = now()
	}
	h := JSONMap{}
	for k, v := range e.Headers {
		h[k] = v
	}
	var shot any
	if len(screenshot) > 0 {
		shot = screenshot
		e.HasScreenshot = true
	}
	e.HTMLSize = len(html)
	_, err := s.db.ExecContext(ctx, `INSERT INTO evidence (id, case_id, person_id, url, final_url, title, note, status_code, headers,
		html, html_sha256, screenshot, screenshot_sha256, captured_by, captured_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		e.ID, nullable(e.CaseID), nullable(e.PersonID), e.URL, e.FinalURL, e.Title, e.Note, e.StatusCode, h,
		html, e.HTMLSHA256, shot, e.ScreenshotSHA256, e.CapturedBy, e.CapturedAt)
	if err == nil && e.CaseID != "" {
		s.touchCase(ctx, e.CaseID)
	}
	return err
}

// ListEvidence returns captures of a case or a person (one of them set).
// A case's captures include those of its people filed under no case.
func (s *Store) ListEvidence(ctx context.Context, caseID, personID string) ([]Evidence, error) {
	q, arg := evidenceSelect+` WHERE `+caseEvidenceWhere("?1"), caseID
	if caseID == "" {
		q, arg = evidenceSelect+` WHERE e.person_id = ?`, personID
	}
	rows, err := s.db.QueryContext(ctx, q+` ORDER BY e.captured_at DESC`, arg)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Evidence{}
	for rows.Next() {
		e, err := scanEvidence(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// GetEvidence returns a capture's metadata.
func (s *Store) GetEvidence(ctx context.Context, id string) (Evidence, error) {
	return scanEvidence(s.db.QueryRowContext(ctx, evidenceSelect+` WHERE e.id = ?`, id))
}

// EvidenceContent returns the stored HTML or screenshot bytes.
func (s *Store) EvidenceContent(ctx context.Context, id string, screenshot bool) ([]byte, error) {
	col := "html"
	if screenshot {
		col = "screenshot"
	}
	var b []byte
	err := s.db.QueryRowContext(ctx, `SELECT `+col+` FROM evidence WHERE id=?`, id).Scan(&b)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && b == nil) {
		return nil, ErrNotFound
	}
	return b, err
}

// UpdateEvidenceNote changes the note of a capture.
func (s *Store) UpdateEvidenceNote(ctx context.Context, id, note string) error {
	return affected(s.db.ExecContext(ctx, `UPDATE evidence SET note=? WHERE id=?`, note, id))
}

// DeleteEvidence removes a capture.
func (s *Store) DeleteEvidence(ctx context.Context, id string) error {
	return affected(s.db.ExecContext(ctx, `DELETE FROM evidence WHERE id=?`, id))
}
