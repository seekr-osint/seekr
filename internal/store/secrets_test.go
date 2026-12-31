package store

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestSecretSettingsAreSealedAtRest(t *testing.T) {
	t.Setenv("SEEKR_CONFIG_DIR", t.TempDir())
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	if err := s.SetSetting(ctx, "hibp_key", "hunter2-secret"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSetting(ctx, "smtp_host", "mail.example.org"); err != nil {
		t.Fatal(err)
	}
	var raw string
	s.db.QueryRow(`SELECT value FROM settings WHERE key='hibp_key'`).Scan(&raw)
	if !strings.HasPrefix(raw, sealedPrefix) || strings.Contains(raw, "hunter2") {
		t.Fatalf("credential stored as %q", raw)
	}
	if got := s.GetSetting(ctx, "hibp_key", ""); got != "hunter2-secret" {
		t.Fatalf("read back %q", got)
	}
	all, _ := s.AllSettings(ctx)
	if all["hibp_key"] != "hunter2-secret" || all["smtp_host"] != "mail.example.org" {
		t.Fatalf("all settings: %v", all)
	}
	var host string
	s.db.QueryRow(`SELECT value FROM settings WHERE key='smtp_host'`).Scan(&host)
	if host != "mail.example.org" {
		t.Fatalf("ordinary setting was changed on disk: %q", host)
	}

	// A token limit is a number, not a credential.
	if IsSecretSetting("ai_token_limit") || !IsSecretSetting("ai_api_key") || !IsSecretSetting("site_sessions") {
		t.Fatal("secret detection is wrong")
	}
	if runtime.GOOS != "windows" {
		fi, err := os.Stat(filepath.Join(os.Getenv("SEEKR_CONFIG_DIR"), keyFileName))
		if err != nil || fi.Mode().Perm() != 0o600 {
			t.Fatalf("key file: %v %v", fi, err)
		}
	}
}

func TestLegacyPlainCredentialsAreSealed(t *testing.T) {
	t.Setenv("SEEKR_CONFIG_DIR", t.TempDir())
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.db.Exec(`INSERT INTO settings (key, value) VALUES ('shodan_key', 'old-plain'), ('smtp_host', 'plain.host')`)
	if err := s.EncryptLegacySecrets(ctx); err != nil {
		t.Fatal(err)
	}
	var raw string
	s.db.QueryRow(`SELECT value FROM settings WHERE key='shodan_key'`).Scan(&raw)
	if !strings.HasPrefix(raw, sealedPrefix) {
		t.Fatalf("legacy credential not sealed: %q", raw)
	}
	if got := s.GetSetting(ctx, "shodan_key", ""); got != "old-plain" {
		t.Fatalf("after sealing: %q", got)
	}
	// Running it again changes nothing.
	s.db.QueryRow(`SELECT value FROM settings WHERE key='shodan_key'`).Scan(&raw)
	s.EncryptLegacySecrets(ctx)
	var again string
	s.db.QueryRow(`SELECT value FROM settings WHERE key='shodan_key'`).Scan(&again)
	if again != raw {
		t.Fatal("sealing again changed a sealed value")
	}
}

func TestMissingKeyReadsAsEmpty(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv("SEEKR_CONFIG_DIR", cfg)
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "db.sqlite")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetSetting(ctx, "github_token", "ghp_x"); err != nil {
		t.Fatal(err)
	}
	s.Close()

	// The database is copied to a machine without the key.
	os.Remove(filepath.Join(cfg, keyFileName))
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got := s.GetSetting(ctx, "github_token", "fallback"); got != "" {
		t.Fatalf("unreadable credential returned %q", got)
	}
	if _, err := s.OpenSecret(s.rawSetting(t, "github_token")); err != ErrNoSecretKey {
		t.Fatalf("want ErrNoSecretKey, got %v", err)
	}
}

func (s *Store) rawSetting(t *testing.T, key string) string {
	t.Helper()
	var v string
	if err := s.db.QueryRow(`SELECT value FROM settings WHERE key=?`, key).Scan(&v); err != nil {
		t.Fatal(err)
	}
	return v
}
