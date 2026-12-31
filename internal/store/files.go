package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
)

// FileInfo is an uploaded file attached to a person or a case.
// Exactly one of PersonID and CaseID is set.
type FileInfo struct {
	ID         string `json:"id"`
	PersonID   string `json:"person_id,omitempty"`
	CaseID     string `json:"case_id,omitempty"`
	Name       string `json:"name"`
	Mime       string `json:"mime"`
	Kind       string `json:"kind"`
	Size       int    `json:"size"`
	SHA256     string `json:"sha256"`
	Caption    string `json:"caption"`
	HasText    bool   `json:"has_text"`
	UploadedBy string `json:"uploaded_by"`
	CreatedAt  string `json:"created_at"`
}

const fileColumns = `id, COALESCE(person_id,''), COALESCE(case_id,''), name, mime, kind, size, sha256, caption, text <> '', uploaded_by, created_at`

func scanFile(sc interface{ Scan(...any) error }) (FileInfo, error) {
	var f FileInfo
	err := sc.Scan(&f.ID, &f.PersonID, &f.CaseID, &f.Name, &f.Mime, &f.Kind, &f.Size, &f.SHA256, &f.Caption, &f.HasText, &f.UploadedBy, &f.CreatedAt)
	return f, err
}

// ListFiles returns the files of a person (personID) or a case (caseID), newest first.
func (s *Store) ListFiles(ctx context.Context, personID, caseID string) ([]FileInfo, error) {
	col, id := "person_id", personID
	if caseID != "" {
		col, id = "case_id", caseID
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+fileColumns+` FROM files WHERE `+col+`=? ORDER BY created_at DESC, rowid DESC`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []FileInfo{}
	for rows.Next() {
		f, err := scanFile(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// FileData is a stored file with its bytes and extracted text.
type FileData struct {
	FileInfo
	Data []byte
	Text string
}

// GetFile returns a file with its bytes and extracted text.
func (s *Store) GetFile(ctx context.Context, id string) (FileData, error) {
	var d FileData
	err := s.db.QueryRowContext(ctx, `SELECT `+fileColumns+`, data, text FROM files WHERE id=?`, id).
		Scan(&d.ID, &d.PersonID, &d.CaseID, &d.Name, &d.Mime, &d.Kind, &d.Size, &d.SHA256, &d.Caption, &d.HasText, &d.UploadedBy, &d.CreatedAt, &d.Data, &d.Text)
	if errors.Is(err, sql.ErrNoRows) {
		return d, ErrNotFound
	}
	return d, err
}

// CreateFile stores a file for a person or a case. Uploading the same bytes
// again to the same owner returns the existing file.
func (s *Store) CreateFile(ctx context.Context, f *FileInfo, data []byte, text string) error {
	sum := sha256.Sum256(data)
	f.SHA256 = hex.EncodeToString(sum[:])
	f.Size = len(data)
	f.HasText = text != ""
	col, owner := "person_id", f.PersonID
	if f.CaseID != "" {
		col, owner = "case_id", f.CaseID
	}
	var existing string
	err := s.db.QueryRowContext(ctx, `SELECT id FROM files WHERE `+col+`=? AND sha256=? AND name=?`, owner, f.SHA256, f.Name).Scan(&existing)
	if err == nil {
		// The same bytes are already here: return the stored file.
		stored, err := scanFile(s.db.QueryRowContext(ctx, `SELECT `+fileColumns+` FROM files WHERE id=?`, existing))
		if err != nil {
			return err
		}
		*f = stored
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if f.ID == "" {
		f.ID = NewID()
	}
	f.CreatedAt = now()
	_, err = s.db.ExecContext(ctx, `INSERT INTO files (id, person_id, case_id, name, mime, kind, size, sha256, caption, text, data, uploaded_by, created_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		f.ID, nullIfEmpty(f.PersonID), nullIfEmpty(f.CaseID), f.Name, f.Mime, f.Kind, f.Size, f.SHA256, f.Caption, text, data, f.UploadedBy, f.CreatedAt)
	return err
}

// UpdateFileCaption changes the caption of a file.
func (s *Store) UpdateFileCaption(ctx context.Context, id, caption string) error {
	return affected(s.db.ExecContext(ctx, `UPDATE files SET caption=? WHERE id=?`, caption, id))
}

// DeleteFile removes a file.
func (s *Store) DeleteFile(ctx context.Context, id string) error {
	return affected(s.db.ExecContext(ctx, `DELETE FROM files WHERE id=?`, id))
}

func nullIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// FileOwner returns the person or case a file belongs to.
func (s *Store) FileOwner(ctx context.Context, id string) (personID, caseID string, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT COALESCE(person_id,''), COALESCE(case_id,'') FROM files WHERE id=?`, id).Scan(&personID, &caseID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", ErrNotFound
	}
	return personID, caseID, err
}
