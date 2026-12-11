package server

import (
	"os"
	"path/filepath"
	"testing"
)

// removeProfile deletes one login's profile and never the profiles folder
// itself, even for a domain that resolves to it.
func TestRemoveProfileStaysInsideFolder(t *testing.T) {
	base := t.TempDir()
	s := &Server{BrowserProfilesDir: base}
	for _, d := range []string{"example.com", "other.org"} {
		if err := os.MkdirAll(filepath.Join(base, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}

	s.removeProfile(".") // passes validDomain, but joins to the base folder
	if _, err := os.Stat(filepath.Join(base, "other.org")); err != nil {
		t.Fatalf("profiles folder was wiped: %v", err)
	}

	s.removeProfile("example.com")
	if _, err := os.Stat(filepath.Join(base, "example.com")); !os.IsNotExist(err) {
		t.Fatalf("profile not removed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(base, "other.org")); err != nil {
		t.Fatalf("other profile removed: %v", err)
	}
}
