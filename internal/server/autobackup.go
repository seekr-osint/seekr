package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/seekr-osint/seekr/internal/backup"
)

// Scheduled backups: the server writes an encrypted copy of the database every
// N hours into a folder and keeps only the newest K copies. The passphrase is
// stored sealed (see store/secrets.go), so the scheduler can run unattended.
// Keep the passphrase somewhere else too: without it the copies are useless.

const (
	autoBackupPrefix = "seekr-auto-"
	autoBackupSuffix = ".seekrenc"
	backupTick       = 10 * time.Minute
)

type backupSettings struct {
	Enabled       bool   `json:"enabled"`
	IntervalHours int    `json:"interval_hours"`
	Keep          int    `json:"keep"`
	Dir           string `json:"dir"`
	DirResolved   string `json:"dir_resolved"`
	PassphraseSet bool   `json:"passphrase_set"`
	LastRun       string `json:"last_run"`
	LastError     string `json:"last_error"`
	NextRun       string `json:"next_run"`
}

type backupFile struct {
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	Modified string `json:"modified"`
}

func (s *Server) loadBackupSettings(ctx context.Context) backupSettings {
	st := s.Store
	bs := backupSettings{
		Enabled:       st.GetSetting(ctx, "backup_enabled", "") == "1",
		IntervalHours: 24,
		Keep:          7,
		Dir:           st.GetSetting(ctx, "backup_dir", ""),
		PassphraseSet: st.GetSetting(ctx, "backup_passphrase", "") != "",
		LastRun:       st.GetSetting(ctx, "backup_last_run", ""),
		LastError:     st.GetSetting(ctx, "backup_last_error", ""),
	}
	if n, err := strconv.Atoi(st.GetSetting(ctx, "backup_interval_hours", "")); err == nil && n >= 1 {
		bs.IntervalHours = min(n, 8760)
	}
	if n, err := strconv.Atoi(st.GetSetting(ctx, "backup_keep", "")); err == nil && n >= 1 {
		bs.Keep = min(n, 365)
	}
	dir, err := s.backupFolder(ctx)
	if err == nil {
		bs.DirResolved = dir
	}
	if last, err := time.Parse(time.RFC3339, bs.LastRun); err == nil && bs.Enabled {
		bs.NextRun = last.Add(time.Duration(bs.IntervalHours) * time.Hour).UTC().Format(time.RFC3339)
	}
	return bs
}

// backupFolder is the configured folder, or backups/ inside the data directory.
func (s *Server) backupFolder(ctx context.Context) (string, error) {
	if d := s.Store.GetSetting(ctx, "backup_dir", ""); d != "" {
		return d, nil
	}
	data, err := s.Config.ResolvedDataDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(data, "backups"), nil
}

// runAutoBackup writes one encrypted copy and prunes old ones. It returns the
// file name.
func (s *Server) runAutoBackup(ctx context.Context) (string, error) {
	pass := s.Store.GetSetting(ctx, "backup_passphrase", "")
	if pass == "" {
		return "", errors.New("set a backup passphrase first")
	}
	dir, err := s.backupFolder(ctx)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("backup folder: %w", err)
	}
	data, err := s.backupBytes(ctx)
	if err != nil {
		return "", err
	}
	enc, err := backup.Encrypt(data, pass)
	if err != nil {
		return "", err
	}
	name := autoBackupPrefix + time.Now().UTC().Format("20060102-150405.000000000") + autoBackupSuffix
	final := filepath.Join(dir, name)
	tmp := final + ".part"
	if err := os.WriteFile(tmp, enc, 0o600); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, final); err != nil {
		os.Remove(tmp)
		return "", err
	}
	keep := s.loadBackupSettings(ctx).Keep
	if err := pruneBackups(dir, keep); err != nil {
		return name, fmt.Errorf("written, but pruning failed: %w", err)
	}
	return name, nil
}

// listAutoBackups returns the scheduled copies in dir, newest first.
func listAutoBackups(dir string) ([]backupFile, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return []backupFile{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []backupFile{}
	for _, e := range entries {
		n := e.Name()
		if e.IsDir() || !strings.HasPrefix(n, autoBackupPrefix) || !strings.HasSuffix(n, autoBackupSuffix) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, backupFile{Name: n, Size: info.Size(), Modified: info.ModTime().UTC().Format(time.RFC3339)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name > out[j].Name })
	return out, nil
}

// pruneBackups deletes the scheduled copies in dir except the newest keep.
// Names carry a UTC timestamp, so sorting by name sorts by age.
func pruneBackups(dir string, keep int) error {
	files, err := listAutoBackups(dir)
	if err != nil {
		return err
	}
	for i := keep; i < len(files); i++ {
		if err := os.Remove(filepath.Join(dir, files[i].Name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// StartBackups runs the scheduled backup until ctx ends. It checks every few
// minutes whether a copy is due.
func (s *Server) StartBackups(ctx context.Context) {
	go func() {
		t := time.NewTicker(backupTick)
		defer t.Stop()
		for {
			s.backupIfDue(ctx)
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
}

func (s *Server) backupIfDue(ctx context.Context) {
	bs := s.loadBackupSettings(ctx)
	if !bs.Enabled {
		return
	}
	if bs.NextRun != "" {
		next, _ := time.Parse(time.RFC3339, bs.NextRun)
		if time.Now().Before(next) {
			return
		}
	}
	s.runBackupNow(ctx)
}

// runBackupNow runs a copy and records the outcome in the settings.
func (s *Server) runBackupNow(ctx context.Context) (string, error) {
	name, err := s.runAutoBackup(ctx)
	msg := ""
	if err != nil {
		msg = err.Error()
		if s.Log != nil {
			s.Log.Warn("scheduled backup failed", "err", err)
		}
	}
	_ = s.Store.SetSetting(ctx, "backup_last_error", msg)
	if err == nil || name != "" {
		// Count a run as done even when pruning failed, so it is not retried every tick.
		_ = s.Store.SetSetting(ctx, "backup_last_run", time.Now().UTC().Format(time.RFC3339))
	}
	return name, err
}

func (s *Server) handleGetBackups(w http.ResponseWriter, r *http.Request) {
	bs := s.loadBackupSettings(r.Context())
	files := []backupFile{}
	if bs.DirResolved != "" {
		if f, err := listAutoBackups(bs.DirResolved); err == nil {
			files = f
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"settings": bs, "files": files})
}

func (s *Server) handleSetBackups(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Enabled         *bool   `json:"enabled"`
		IntervalHours   *int    `json:"interval_hours"`
		Keep            *int    `json:"keep"`
		Dir             *string `json:"dir"`
		Passphrase      string  `json:"passphrase"`
		ClearPassphrase bool    `json:"clear_passphrase"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	ctx := r.Context()
	st := s.Store
	if body.Enabled != nil {
		v := "0"
		if *body.Enabled {
			v = "1"
		}
		_ = st.SetSetting(ctx, "backup_enabled", v)
	}
	if body.IntervalHours != nil {
		if *body.IntervalHours < 1 || *body.IntervalHours > 8760 {
			writeError(w, http.StatusBadRequest, "interval must be between 1 hour and a year")
			return
		}
		_ = st.SetSetting(ctx, "backup_interval_hours", strconv.Itoa(*body.IntervalHours))
	}
	if body.Keep != nil {
		if *body.Keep < 1 || *body.Keep > 365 {
			writeError(w, http.StatusBadRequest, "keep must be between 1 and 365")
			return
		}
		_ = st.SetSetting(ctx, "backup_keep", strconv.Itoa(*body.Keep))
	}
	if body.Dir != nil {
		d := strings.TrimSpace(*body.Dir)
		if d != "" {
			if !filepath.IsAbs(d) {
				writeError(w, http.StatusBadRequest, "the backup folder must be an absolute path")
				return
			}
			// The folder must already exist: this request only records the choice.
			// The scheduler creates the copies inside it.
			info, err := os.Stat(d)
			if err != nil || !info.IsDir() {
				writeError(w, http.StatusBadRequest, "the backup folder must exist and be a folder")
				return
			}
			d = filepath.Clean(d)
		}
		_ = st.SetSetting(ctx, "backup_dir", d)
	}
	if body.ClearPassphrase {
		_ = st.SetSetting(ctx, "backup_passphrase", "")
	}
	if body.Passphrase != "" {
		if len(body.Passphrase) < 8 {
			writeError(w, http.StatusBadRequest, "passphrase must have at least 8 characters")
			return
		}
		_ = st.SetSetting(ctx, "backup_passphrase", body.Passphrase)
	}
	s.handleGetBackups(w, r)
}

func (s *Server) handleRunBackup(w http.ResponseWriter, r *http.Request) {
	name, err := s.runBackupNow(r.Context())
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"name": name})
}
