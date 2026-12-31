package store

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/seekr-osint/seekr/internal/config"
)

// Credentials stored in the database (API keys, the SMTP password, site login
// cookies, a webhook URL) are sealed with AES-256-GCM before they are written.
// The key is a random file in the config directory (secret.key, mode 0600),
// so a copy of the database or a backup on its own does not reveal them.
// Copy secret.key with the database when you move seekr to another machine.
//
// This protects credentials, not the whole database: the rest of the data is
// stored as plain SQLite, as before.

const (
	sealedPrefix = "enc:v1:"
	keyFileName  = "secret.key"
)

// ErrNoSecretKey means credentials are stored but secret.key is missing.
var ErrNoSecretKey = errors.New("secret.key is missing: copy it from the machine seekr ran on before, or enter the credentials again")

// keyring caches the cipher for one store.
type keyring struct {
	mu   sync.Mutex
	aead cipher.AEAD
}

// IsSecretSetting reports whether a setting holds a credential.
func IsSecretSetting(key string) bool {
	switch {
	case key == "site_sessions", key == "webhook_url":
		return true
	case strings.HasSuffix(key, "_key"), strings.HasSuffix(key, "_secret"),
		strings.HasSuffix(key, "_password"), strings.HasSuffix(key, "_passphrase"), strings.HasSuffix(key, "_token"),
		strings.HasSuffix(key, "_session"):
		return true
	}
	return false
}

// keyFilePath is where the data key lives: next to config.toml.
func keyFilePath() (string, error) {
	dir, err := config.Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, keyFileName), nil
}

// cipherFor returns the AEAD for the data key. With create, a missing key is
// generated; without it, a missing key is ErrNoSecretKey.
func (s *Store) cipherFor(create bool) (cipher.AEAD, error) {
	s.ring.mu.Lock()
	defer s.ring.mu.Unlock()
	if s.ring.aead != nil {
		return s.ring.aead, nil
	}
	path, err := keyFilePath()
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if !create {
			return nil, ErrNoSecretKey
		}
		raw = make([]byte, 32)
		if _, err := rand.Read(raw); err != nil {
			return nil, err
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return nil, err
		}
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, fs.ErrExist) {
			// Another process created it first: use theirs.
			raw, err = os.ReadFile(path)
			if err != nil {
				return nil, err
			}
		} else if err != nil {
			return nil, err
		} else {
			_, werr := f.Write(raw)
			if cerr := f.Close(); werr == nil {
				werr = cerr
			}
			if werr != nil {
				return nil, werr
			}
		}
	case err != nil:
		return nil, err
	}
	if len(raw) != 32 {
		return nil, fmt.Errorf("%s is not a 32-byte key", path)
	}
	block, err := aes.NewCipher(raw)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	s.ring.aead = aead
	return aead, nil
}

// SealSecret encrypts a credential for storage.
func (s *Store) SealSecret(plain string) (string, error) {
	aead, err := s.cipherFor(true)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	sealed := aead.Seal(nonce, nonce, []byte(plain), nil)
	return sealedPrefix + base64.RawURLEncoding.EncodeToString(sealed), nil
}

// OpenSecret decrypts a stored credential. Values stored before sealing was
// introduced are returned as they are.
func (s *Store) OpenSecret(stored string) (string, error) {
	if !strings.HasPrefix(stored, sealedPrefix) {
		return stored, nil
	}
	aead, err := s.cipherFor(false)
	if err != nil {
		return "", err
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(stored, sealedPrefix))
	if err != nil || len(raw) < aead.NonceSize() {
		return "", errors.New("stored credential is damaged")
	}
	plain, err := aead.Open(nil, raw[:aead.NonceSize()], raw[aead.NonceSize():], nil)
	if err != nil {
		return "", errors.New("stored credential does not match secret.key")
	}
	return string(plain), nil
}

// EncryptLegacySecrets seals credentials that were stored in plain text
// before sealing existed. It does nothing when there are none.
func (s *Store) EncryptLegacySecrets(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `SELECT key, value FROM settings WHERE value <> '' AND substr(value, 1, 7) <> ?`, sealedPrefix)
	if err != nil {
		return err
	}
	type kv struct{ k, v string }
	var todo []kv
	for rows.Next() {
		var p kv
		if err := rows.Scan(&p.k, &p.v); err != nil {
			rows.Close()
			return err
		}
		if IsSecretSetting(p.k) {
			todo = append(todo, p)
		}
	}
	rows.Close()
	for _, p := range todo {
		sealed, err := s.SealSecret(p.v)
		if err != nil {
			return err
		}
		if _, err := s.db.ExecContext(ctx, `UPDATE settings SET value=? WHERE key=?`, sealed, p.k); err != nil {
			return err
		}
	}
	if len(todo) > 0 {
		log.Printf("seekr: sealed %d stored credential(s)", len(todo))
	}
	return nil
}

// settingValue decrypts a setting for reading. A credential that cannot be
// opened reads as empty, and the reason is logged.
func (s *Store) settingValue(key, stored string) string {
	if !IsSecretSetting(key) {
		return stored
	}
	v, err := s.OpenSecret(stored)
	if err != nil {
		log.Printf("seekr: setting %s: %v", key, err)
		return ""
	}
	return v
}
