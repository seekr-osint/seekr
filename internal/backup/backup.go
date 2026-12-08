// Package backup encrypts database backups with a passphrase.
//
// Format: the 9-byte magic "SEEKRENC1", a 16-byte scrypt salt, a 12-byte
// AES-GCM nonce and the sealed data. The key is derived with scrypt
// (N=32768, r=8, p=1) and the magic is authenticated as additional data.
package backup

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"

	"golang.org/x/crypto/scrypt"
)

// Magic starts every encrypted backup.
const Magic = "SEEKRENC1"

const saltLen, nonceLen = 16, 12

// ErrWrongPassphrase is returned when decryption fails.
var ErrWrongPassphrase = errors.New("wrong passphrase or damaged file")

// IsEncrypted reports whether b is an encrypted backup.
func IsEncrypted(b []byte) bool { return bytes.HasPrefix(b, []byte(Magic)) }

func key(pass string, salt []byte) ([]byte, error) {
	return scrypt.Key([]byte(pass), salt, 1<<15, 8, 1, 32)
}

func aead(k []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(k)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// Encrypt seals data with a passphrase.
func Encrypt(data []byte, pass string) ([]byte, error) {
	if len(pass) < 8 {
		return nil, errors.New("passphrase must have at least 8 characters")
	}
	salt := make([]byte, saltLen)
	nonce := make([]byte, nonceLen)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	k, err := key(pass, salt)
	if err != nil {
		return nil, err
	}
	g, err := aead(k)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 0, len(Magic)+saltLen+nonceLen+len(data)+g.Overhead())
	out = append(out, Magic...)
	out = append(out, salt...)
	out = append(out, nonce...)
	return g.Seal(out, nonce, data, []byte(Magic)), nil
}

// Decrypt opens an encrypted backup.
func Decrypt(b []byte, pass string) ([]byte, error) {
	if !IsEncrypted(b) || len(b) < len(Magic)+saltLen+nonceLen+16 {
		return nil, errors.New("not an encrypted seekr backup")
	}
	rest := b[len(Magic):]
	salt, nonce, sealed := rest[:saltLen], rest[saltLen:saltLen+nonceLen], rest[saltLen+nonceLen:]
	k, err := key(pass, salt)
	if err != nil {
		return nil, err
	}
	g, err := aead(k)
	if err != nil {
		return nil, err
	}
	out, err := g.Open(nil, nonce, sealed, []byte(Magic))
	if err != nil {
		return nil, ErrWrongPassphrase
	}
	return out, nil
}
