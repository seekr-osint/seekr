package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
)

// ListMedia returns metadata of a person's images, newest first.
func (s *Store) ListMedia(ctx context.Context, personID string) ([]MediaInfo, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, person_id, mime, length(data), sha256, caption, source, created_at, meta, phash, review
		FROM media WHERE person_id=? ORDER BY created_at DESC, rowid DESC`, personID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MediaInfo{}
	for rows.Next() {
		var m MediaInfo
		if err := rows.Scan(&m.ID, &m.PersonID, &m.Mime, &m.Size, &m.SHA256, &m.Caption, &m.Source, &m.CreatedAt, &m.Meta, &m.PHash, &m.Review); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// CreateMedia stores an image. Uploading the same bytes twice for a person
// returns the existing record.
func (s *Store) CreateMedia(ctx context.Context, m *MediaInfo, data []byte) error {
	return s.createMedia(ctx, s.db, m, data)
}

func (s *Store) createMedia(ctx context.Context, x interface {
	execer
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}, m *MediaInfo, data []byte) error {
	sum := sha256.Sum256(data)
	m.SHA256 = hex.EncodeToString(sum[:])
	m.Size = len(data)
	var existing string
	err := x.QueryRowContext(ctx, `SELECT id FROM media WHERE person_id=? AND sha256=?`, m.PersonID, m.SHA256).Scan(&existing)
	if err == nil {
		m.ID = existing
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if m.ID == "" {
		m.ID = NewID()
	}
	m.CreatedAt = now()
	if m.Review == "" {
		m.Review = "confirmed"
	}
	_, err = x.ExecContext(ctx, `INSERT INTO media (id, person_id, mime, data, sha256, caption, source, created_at, meta, phash, review)
		VALUES (?,?,?,?,?,?,?,?,?,?,?)`, m.ID, m.PersonID, m.Mime, data, m.SHA256, m.Caption, m.Source, m.CreatedAt, m.Meta, m.PHash, m.Review)
	return err
}

// GetMedia returns an image and its metadata.
func (s *Store) GetMedia(ctx context.Context, id string) (MediaInfo, []byte, error) {
	var m MediaInfo
	var data []byte
	err := s.db.QueryRowContext(ctx, `SELECT id, person_id, mime, data, sha256, caption, source, created_at, meta, phash, review FROM media WHERE id=?`, id).
		Scan(&m.ID, &m.PersonID, &m.Mime, &data, &m.SHA256, &m.Caption, &m.Source, &m.CreatedAt, &m.Meta, &m.PHash, &m.Review)
	if errors.Is(err, sql.ErrNoRows) {
		return m, nil, ErrNotFound
	}
	m.Size = len(data)
	return m, data, err
}

// UpdateMediaCaption changes the caption of an image.
func (s *Store) UpdateMediaCaption(ctx context.Context, id, caption string) error {
	return affected(s.db.ExecContext(ctx, `UPDATE media SET caption=? WHERE id=?`, caption, id))
}

// DeleteMedia removes an image and clears it as avatar.
func (s *Store) DeleteMedia(ctx context.Context, id string) error {
	if err := affected(s.db.ExecContext(ctx, `DELETE FROM media WHERE id=?`, id)); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `UPDATE people SET avatar_id='' WHERE avatar_id=?`, id)
	return err
}

// SetMediaAnalysis stores extracted metadata and the perceptual hash.
func (s *Store) SetMediaAnalysis(ctx context.Context, id string, meta JSONMap, phash string) error {
	return affected(s.db.ExecContext(ctx, `UPDATE media SET meta=?, phash=? WHERE id=?`, meta, phash, id))
}

// MediaHash is a media id with its perceptual hash.
type MediaHash struct {
	ID       string
	PersonID string
	PHash    string
}

// AllMediaHashes returns the perceptual hashes of all images that have one.
func (s *Store) AllMediaHashes(ctx context.Context) ([]MediaHash, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, person_id, phash FROM media WHERE phash <> ''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MediaHash
	for rows.Next() {
		var h MediaHash
		if err := rows.Scan(&h.ID, &h.PersonID, &h.PHash); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// SetMediaFaces stores the face descriptors of an image as JSON. Pass "[]"
// to record that the image was scanned and no face was found; that is distinct
// from the column being NULL, which means it has not been scanned yet.
func (s *Store) SetMediaFaces(ctx context.Context, id, faces string) error {
	return affected(s.db.ExecContext(ctx, `UPDATE media SET faces=? WHERE id=?`, faces, id))
}

// MediaFaceRow is a media id with its stored face descriptors.
type MediaFaceRow struct {
	ID       string
	PersonID string
	Faces    string // raw JSON array of descriptors; meaningful only if Scanned
	Scanned  bool   // false when the image has not been scanned for faces yet
	Review   string // 'confirmed' or 'pending'
}

// AllMediaFaces returns every image's stored face descriptors. Rows that have
// not been scanned yet come back with Scanned false so the caller can decide
// whether to compute them.
func (s *Store) AllMediaFaces(ctx context.Context) ([]MediaFaceRow, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, person_id, faces, review FROM media`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MediaFaceRow
	for rows.Next() {
		var r MediaFaceRow
		var faces sql.NullString
		if err := rows.Scan(&r.ID, &r.PersonID, &faces, &r.Review); err != nil {
			return nil, err
		}
		r.Scanned, r.Faces = faces.Valid, faces.String
		out = append(out, r)
	}
	return out, rows.Err()
}

// GeotaggedMedia returns images whose analysis found a GPS position.
func (s *Store) GeotaggedMedia(ctx context.Context) ([]MediaInfo, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, person_id, mime, length(data), sha256, caption, source, created_at, meta, phash, review
		FROM media WHERE meta LIKE '%"gps"%' ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MediaInfo{}
	for rows.Next() {
		var m MediaInfo
		if err := rows.Scan(&m.ID, &m.PersonID, &m.Mime, &m.Size, &m.SHA256, &m.Caption, &m.Source, &m.CreatedAt, &m.Meta, &m.PHash, &m.Review); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// SetMediaReview sets an image's review status ('confirmed' or 'pending').
func (s *Store) SetMediaReview(ctx context.Context, id, status string) error {
	return affected(s.db.ExecContext(ctx, `UPDATE media SET review=? WHERE id=?`, status, id))
}

// PendingMedia returns a person's images awaiting review, newest first.
func (s *Store) PendingMedia(ctx context.Context, personID string) ([]MediaInfo, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, person_id, mime, length(data), sha256, caption, source, created_at, meta, phash, review
		FROM media WHERE person_id=? AND review='pending' ORDER BY created_at DESC, rowid DESC`, personID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MediaInfo{}
	for rows.Next() {
		var m MediaInfo
		if err := rows.Scan(&m.ID, &m.PersonID, &m.Mime, &m.Size, &m.SHA256, &m.Caption, &m.Source, &m.CreatedAt, &m.Meta, &m.PHash, &m.Review); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// ReplaceMediaData swaps an image's bytes for another version of the same
// picture (such as a larger copy), keeping its id, caption and links.
func (s *Store) ReplaceMediaData(ctx context.Context, id, mime string, data []byte) error {
	sum := sha256.Sum256(data)
	return affected(s.db.ExecContext(ctx, `UPDATE media SET data=?, mime=?, sha256=? WHERE id=?`, data, mime, hex.EncodeToString(sum[:]), id))
}

// SetMediaMeta replaces an image's metadata.
func (s *Store) SetMediaMeta(ctx context.Context, id string, meta JSONMap) error {
	return affected(s.db.ExecContext(ctx, `UPDATE media SET meta=? WHERE id=?`, meta, id))
}
