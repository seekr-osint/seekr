package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// ChannelOptions limit what is downloaded from a video channel.
type ChannelOptions struct {
	MaxVideos  int    `json:"max_videos"`   // the newest N videos are looked at
	MaxMB      int    `json:"max_mb"`       // per video
	MaxTotalMB int    `json:"max_total_mb"` // all kept videos of the account
	MaxMinutes int    `json:"max_minutes"`  // per video
	Quality    string `json:"quality"`      // "audio" or a height such as "720"
	Since      string `json:"since"`        // YYYY-MM-DD; older videos are left out
	Shorts     bool   `json:"shorts"`
	// EveryHours is the pause between automatic checks.
	EveryHours int `json:"every_hours"`
}

// ChannelJob is the download setup of an account.
type ChannelJob struct {
	AccountID string         `json:"account_id"`
	Options   ChannelOptions `json:"options"`
	Auto      bool           `json:"auto"`
	LastRun   string         `json:"last_run"`
	LastNote  string         `json:"last_note"`
	LastError string         `json:"last_error"`
}

// States of a channel video.
const (
	VideoSaved   = "saved"
	VideoSkipped = "skipped" // outside the limits
	VideoRemoved = "removed" // deleted by a user; not downloaded again
)

// ChannelVideo is one video of a channel.
type ChannelVideo struct {
	ID        string  `json:"id"`
	AccountID string  `json:"account_id"`
	VideoID   string  `json:"video_id"`
	Title     string  `json:"title"`
	URL       string  `json:"url"`
	Seconds   float64 `json:"duration_seconds"`
	Uploaded  string  `json:"uploaded"`
	Status    string  `json:"status"`
	Note      string  `json:"note"`
	File      string  `json:"-"`
	Size      int64   `json:"size"`
	SHA256    string  `json:"sha256"`
	CreatedAt string  `json:"created_at"`
}

func scanChannelJob(r scanner) (ChannelJob, error) {
	var j ChannelJob
	var opts string
	err := r.Scan(&j.AccountID, &opts, &j.Auto, &j.LastRun, &j.LastNote, &j.LastError)
	if errors.Is(err, sql.ErrNoRows) {
		return j, ErrNotFound
	}
	if err == nil {
		err = json.Unmarshal([]byte(opts), &j.Options)
	}
	return j, err
}

const channelJobCols = `account_id, options, auto, last_run, last_note, last_error`

// GetChannelJob returns the download setup of an account.
func (s *Store) GetChannelJob(ctx context.Context, accountID string) (ChannelJob, error) {
	return scanChannelJob(s.db.QueryRowContext(ctx, `SELECT `+channelJobCols+` FROM channel_jobs WHERE account_id=?`, accountID))
}

// SaveChannelJob stores the options of an account. Videos skipped under the
// old limits are forgotten, so the new ones apply to them.
func (s *Store) SaveChannelJob(ctx context.Context, accountID string, o ChannelOptions, auto bool) error {
	b, err := json.Marshal(o)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO channel_jobs (account_id, options, auto) VALUES (?,?,?)
		ON CONFLICT(account_id) DO UPDATE SET options=excluded.options, auto=excluded.auto`, accountID, string(b), auto); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM channel_videos WHERE account_id=? AND status=?`, accountID, VideoSkipped); err != nil {
		return err
	}
	return tx.Commit()
}

// FinishChannelJob records the outcome of a run.
func (s *Store) FinishChannelJob(ctx context.Context, accountID, note, errText string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE channel_jobs SET last_run=?, last_note=?, last_error=? WHERE account_id=?`, now(), note, errText, accountID)
	return err
}

// DueChannelJobs returns the automatic jobs whose pause is over.
func (s *Store) DueChannelJobs(ctx context.Context, at time.Time) ([]ChannelJob, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+channelJobCols+` FROM channel_jobs WHERE auto=1 ORDER BY last_run`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ChannelJob
	for rows.Next() {
		j, err := scanChannelJob(rows)
		if err != nil {
			return nil, err
		}
		if last, err := time.Parse(time.RFC3339, j.LastRun); err == nil && at.Before(last.Add(time.Duration(j.Options.EveryHours)*time.Hour)) {
			continue
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

const channelVideoCols = `id, account_id, video_id, title, url, seconds, uploaded, status, note, file, size, sha256, created_at`

func scanChannelVideo(r scanner) (ChannelVideo, error) {
	var v ChannelVideo
	err := r.Scan(&v.ID, &v.AccountID, &v.VideoID, &v.Title, &v.URL, &v.Seconds, &v.Uploaded, &v.Status, &v.Note, &v.File, &v.Size, &v.SHA256, &v.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return v, err
}

// ListChannelVideos returns the videos of an account, newest upload first.
func (s *Store) ListChannelVideos(ctx context.Context, accountID string) ([]ChannelVideo, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+channelVideoCols+` FROM channel_videos WHERE account_id=? ORDER BY uploaded DESC, created_at DESC, rowid DESC`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ChannelVideo{}
	for rows.Next() {
		v, err := scanChannelVideo(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// GetChannelVideo returns one video of an account.
func (s *Store) GetChannelVideo(ctx context.Context, accountID, id string) (ChannelVideo, error) {
	return scanChannelVideo(s.db.QueryRowContext(ctx, `SELECT `+channelVideoCols+` FROM channel_videos WHERE id=? AND account_id=?`, id, accountID))
}

// AddChannelVideo stores a downloaded or skipped video.
func (s *Store) AddChannelVideo(ctx context.Context, v *ChannelVideo) error {
	if v.ID == "" {
		v.ID = NewID()
	}
	v.CreatedAt = now()
	_, err := s.db.ExecContext(ctx, `INSERT INTO channel_videos (`+channelVideoCols+`) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		v.ID, v.AccountID, v.VideoID, v.Title, v.URL, v.Seconds, v.Uploaded, v.Status, v.Note, v.File, v.Size, v.SHA256, v.CreatedAt)
	return err
}

// RemoveChannelVideo drops the file of a video but remembers the video, so
// automatic checks do not download it again.
func (s *Store) RemoveChannelVideo(ctx context.Context, accountID, id string) error {
	return affected(s.db.ExecContext(ctx, `UPDATE channel_videos SET status=?, note='', file='', size=0 WHERE id=? AND account_id=?`, VideoRemoved, id, accountID))
}

// ChannelVideoBytes returns the size of the kept videos of an account, or of
// all accounts for "".
func (s *Store) ChannelVideoBytes(ctx context.Context, accountID string) (n int64, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(size),0) FROM channel_videos WHERE ?1 = '' OR account_id = ?1`, accountID).Scan(&n)
	return n, err
}

// DeletedVideoFiles lists files whose videos are gone from the database.
func (s *Store) DeletedVideoFiles(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT file FROM deleted_video_files`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var f string
		if err := rows.Scan(&f); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// ForgetVideoFile takes a file off the list once it is removed from disk.
func (s *Store) ForgetVideoFile(ctx context.Context, file string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM deleted_video_files WHERE file=?`, file)
	return err
}
