package tools

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/seekr-osint/seekr/internal/scan/httpx"
)

func TestDotfilesScan(t *testing.T) {
	blobs := map[string]string{
		"sha-env": "AWS_SECRET_ACCESS_KEY=wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY\n" +
			"export GITHUB_TOKEN=ghp_0123456789abcdef0123456789abcdef0123\n" +
			"EMAIL=jane@realmail.net\n",
		"sha-bashrc": "alias ll='ls -la'\nexport PATH=$PATH:/usr/local/bin\n",
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-RateLimit-Remaining", "4999")
		switch {
		case r.URL.Path == "/users/jane/repos":
			json.NewEncoder(w).Encode([]map[string]any{
				{"name": "dotfiles", "full_name": "jane/dotfiles", "fork": false, "size": 20, "default_branch": "main"},
				{"name": "website", "full_name": "jane/website", "fork": false, "size": 5, "default_branch": "main"},
				{"name": "dotfiles", "full_name": "someone/dotfiles", "fork": true, "size": 9, "default_branch": "main"},
			})
		case r.URL.Path == "/repos/jane/dotfiles/git/trees/main":
			json.NewEncoder(w).Encode(map[string]any{"tree": []map[string]any{
				{"path": ".env", "type": "blob", "sha": "sha-env", "size": 120},
				{"path": ".bashrc", "type": "blob", "sha": "sha-bashrc", "size": 40},
				{"path": "wallpaper.png", "type": "blob", "sha": "sha-img", "size": 50000},
				{"path": "config", "type": "tree", "sha": "sha-dir", "size": 0},
			}})
		case strings.HasPrefix(r.URL.Path, "/repos/jane/dotfiles/git/blobs/"):
			sha := strings.TrimPrefix(r.URL.Path, "/repos/jane/dotfiles/git/blobs/")
			content, ok := blobs[sha]
			if !ok {
				w.WriteHeader(404)
				return
			}
			json.NewEncoder(w).Encode(map[string]string{
				"content": base64.StdEncoding.EncodeToString([]byte(content)), "encoding": "base64",
			})
		default:
			t.Errorf("unexpected request: %s", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()

	hc, _ := httpx.New(httpx.Options{Timeout: 5 * time.Second})
	d := &DotfilesScanner{HTTP: hc, API: srv.URL}
	res, err := d.Scan(context.Background(), "@jane")
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}

	if res.ReposScanned != 1 || len(res.Repos) != 1 || res.Repos[0] != "jane/dotfiles" {
		t.Fatalf("expected only jane/dotfiles inspected, got repos=%v scanned=%d", res.Repos, res.ReposScanned)
	}
	if res.FilesScanned != 2 { // .env and .bashrc; wallpaper.png is skipped
		t.Errorf("FilesScanned = %d, want 2", res.FilesScanned)
	}
	if res.RateRemaining != "4999" {
		t.Errorf("RateRemaining = %q", res.RateRemaining)
	}

	rules := map[string]DotfileFinding{}
	for _, f := range res.Findings {
		rules[f.Rule] = f
	}
	for _, want := range []string{"AWS secret access key", "GitHub token", "Email address"} {
		if _, ok := rules[want]; !ok {
			t.Errorf("missing finding %q in %+v", want, res.Findings)
		}
	}
	// High-severity findings sort first.
	if len(res.Findings) == 0 || res.Findings[0].Severity != "high" {
		t.Errorf("expected a high-severity finding first, got %+v", res.Findings)
	}
	if f := rules["AWS secret access key"]; f.Repo != "jane/dotfiles" || f.Path != ".env" ||
		!strings.HasSuffix(f.URL, "/blob/main/.env#L1") {
		t.Errorf("bad finding metadata: %+v", f)
	}
	if res.Counts["high"] < 2 {
		t.Errorf("expected at least 2 high findings, counts=%v", res.Counts)
	}
}

func TestDotfilesScanNoRepos(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/users/bob/repos" {
			json.NewEncoder(w).Encode([]map[string]any{
				{"name": "website", "full_name": "bob/website", "fork": false, "size": 5},
			})
			return
		}
		t.Errorf("should not fetch trees when there are no dotfiles repos: %s", r.URL.Path)
	}))
	defer srv.Close()
	hc, _ := httpx.New(httpx.Options{Timeout: 5 * time.Second})
	d := &DotfilesScanner{HTTP: hc, API: srv.URL}
	res, err := d.Scan(context.Background(), "bob")
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if len(res.Repos) != 0 || len(res.Findings) != 0 {
		t.Errorf("expected empty result, got %+v", res)
	}
}

func TestDotfilesScanUserNotFound(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(404)
	}))
	defer srv.Close()
	hc, _ := httpx.New(httpx.Options{Timeout: 5 * time.Second})
	d := &DotfilesScanner{HTTP: hc, API: srv.URL}
	if _, err := d.Scan(context.Background(), "ghost"); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("expected not-found error, got %v", err)
	}
}
