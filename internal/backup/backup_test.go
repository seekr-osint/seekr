package backup

import (
	"bytes"
	"testing"
)

func TestRoundTrip(t *testing.T) {
	data := []byte("SQLite format 3\x00 some data")
	enc, err := Encrypt(data, "correct horse")
	if err != nil {
		t.Fatal(err)
	}
	if !IsEncrypted(enc) || bytes.Contains(enc, []byte("some data")) {
		t.Fatal("output is not encrypted")
	}
	dec, err := Decrypt(enc, "correct horse")
	if err != nil || !bytes.Equal(dec, data) {
		t.Fatalf("decrypt: %v %q", err, dec)
	}
	if _, err := Decrypt(enc, "wrong passphrase"); err != ErrWrongPassphrase {
		t.Fatalf("wrong passphrase: %v", err)
	}
	enc[len(enc)-1] ^= 1
	if _, err := Decrypt(enc, "correct horse"); err == nil {
		t.Fatal("tampered data decrypted")
	}
	if _, err := Encrypt(data, "short"); err == nil {
		t.Fatal("short passphrase accepted")
	}
}
