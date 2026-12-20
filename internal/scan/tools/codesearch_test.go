package tools

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/seekr-osint/seekr/internal/scan/httpx"
)

func TestCodeSearch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/gh/search/code"):
			if r.Header.Get("Authorization") != "Bearer tok" || r.URL.Query().Get("q") != `"jane@example.com"` {
				w.WriteHeader(401)
				return
			}
			w.Write([]byte(`{"total_count": 1, "items": [{"name": "config", "path": ".gitconfig", "html_url": "https://github.com/jd/dotfiles/blob/x/.gitconfig",
				"repository": {"full_name": "jd/dotfiles"}, "text_matches": [{"fragment": "[user]\n  name = Jane Doe\n  email = jane@example.com\n"}]}]}`))
		case r.URL.Path == "/grep":
			w.Write([]byte(`{"hits": {"total": 2, "hits": [{"repo": {"raw": "acme/site"}, "branch": {"raw": "main"}, "path": {"raw": "AUTHORS"},
				"content": {"snippet": "<table><tr><td>1</td><td>Jane &lt;<mark>jane@example.com</mark>&gt;</td></tr></table>"}}]}}`))
		case strings.HasPrefix(r.URL.Path, "/psb/"):
			w.Write([]byte(`[{"id": "AbC123", "tags": "combo", "time": "2023-01-01", "length": 100}]`))
		}
	}))
	defer srv.Close()
	GitHubAPI, GrepAppAPI, PsbdmpAPI = srv.URL+"/gh", srv.URL+"/grep", srv.URL+"/psb/"
	hc, _ := httpx.New(httpx.Options{Timeout: 5 * time.Second})

	res := CodeSearch(context.Background(), hc, "jane@example.com", "tok")
	if len(res.Errors) != 0 || len(res.Hits) != 3 || res.Totals["grep.app"] != 2 {
		t.Fatalf("%+v", res)
	}
	bySrc := map[string]CodeHit{}
	for _, h := range res.Hits {
		bySrc[h.Source] = h
	}
	if h := bySrc["grep.app"]; h.URL != "https://github.com/acme/site/blob/main/AUTHORS" || h.Snippet != "1Jane <jane@example.com>" {
		t.Errorf("grep.app hit %+v", h)
	}
	if h := bySrc["github"]; !strings.Contains(h.Snippet, "email = jane@example.com") || h.Repo != "jd/dotfiles" {
		t.Errorf("github hit %+v", h)
	}
	if h := bySrc["psbdmp"]; h.URL != "https://pastebin.com/AbC123" {
		t.Errorf("psbdmp hit %+v", h)
	}

	res = CodeSearch(context.Background(), hc, "jane@example.com", "")
	if res.Skipped["github"] == "" || res.Errors["github"] != "" || len(res.Hits) != 2 {
		t.Errorf("without token: %+v", res)
	}
}
