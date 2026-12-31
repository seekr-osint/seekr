package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/seekr-osint/seekr/internal/backup"
	"github.com/seekr-osint/seekr/internal/store"
)

func TestScheduledBackupsKeepNewest(t *testing.T) {
	e := newEnv(t, nil)
	dir := filepath.Join(t.TempDir(), "copies")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	pass := "correct horse battery"

	// Relative folders and short passphrases are refused.
	if code := e.do("PUT", "/api/backups", map[string]any{"dir": "relative/path"}, nil); code != 400 {
		t.Fatalf("relative dir: %d", code)
	}
	if code := e.do("PUT", "/api/backups", map[string]any{"passphrase": "short"}, nil); code != 400 {
		t.Fatalf("short passphrase: %d", code)
	}
	// Running without a passphrase fails with a clear message.
	if code := e.do("POST", "/api/backups/run", nil, nil); code != 400 {
		t.Fatalf("run without passphrase: %d", code)
	}

	var got struct {
		Settings backupSettings `json:"settings"`
	}
	code := e.do("PUT", "/api/backups", map[string]any{
		"enabled": true, "interval_hours": 12, "keep": 2, "dir": dir, "passphrase": pass,
	}, &got)
	if code != 200 || !got.Settings.Enabled || !got.Settings.PassphraseSet || got.Settings.IntervalHours != 12 {
		t.Fatalf("settings: %d %+v", code, got.Settings)
	}

	// Three runs with keep=2 leave the two newest.
	for i := 0; i < 3; i++ {
		if code := e.do("POST", "/api/backups/run", nil, nil); code != 201 {
			t.Fatalf("run %d: %d", i, code)
		}
	}
	var listed struct {
		Files []backupFile `json:"files"`
	}
	e.do("GET", "/api/backups", nil, &listed)
	if len(listed.Files) != 2 {
		t.Fatalf("kept %d copies, want 2: %+v", len(listed.Files), listed.Files)
	}

	// The copy decrypts with the passphrase and holds a SQLite database.
	raw, err := os.ReadFile(filepath.Join(dir, listed.Files[0].Name))
	if err != nil {
		t.Fatal(err)
	}
	if !backup.IsEncrypted(raw) {
		t.Fatal("copy is not encrypted")
	}
	plain, err := backup.Decrypt(raw, pass)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(plain[:min(len(plain), 16)]), "SQLite format 3") {
		t.Fatal("decrypted copy is not a SQLite database")
	}
	if _, err := backup.Decrypt(raw, "wrong passphrase"); err == nil {
		t.Fatal("wrong passphrase must not decrypt")
	}

	// The passphrase is a secret setting, sealed at rest.
	if !store.IsSecretSetting("backup_passphrase") {
		t.Fatal("backup_passphrase must be treated as a secret")
	}
}
