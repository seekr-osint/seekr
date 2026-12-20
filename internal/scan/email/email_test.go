package email

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/seekr-osint/seekr/internal/scan/httpx"
)

func TestParse(t *testing.T) {
	for in, want := range map[string]bool{
		"alice@example.com": true,
		" Bob@Example.COM ": true,
		"no-at-sign":        false,
		"a@b":               false,
		"Alice <a@b.com>":   false,
		"two@@example.com":  false,
		"":                  false,
	} {
		if _, _, ok := Parse(in); ok != want {
			t.Errorf("Parse(%q) = %v, want %v", in, ok, want)
		}
	}
	if l, d, _ := Parse("Bob@Example.COM"); l != "Bob" || d != "example.com" {
		t.Errorf("got %s %s", l, d)
	}
}

func TestRun(t *testing.T) {
	const addr = "alice@gmail.com"
	hash := sha256hex(addr)
	mux := http.NewServeMux()
	mux.HandleFunc("/avatar/"+hash, func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("png")) })
	mux.HandleFunc("/v3/profiles/"+hash, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"display_name":"Alice","profile_url":"https://gravatar.com/alice"}`)
	})
	mux.HandleFunc("/search/users", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"items":[{"login":"alice","html_url":"https://github.com/alice"}]}`)
	})
	mux.HandleFunc("/search/commits", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"items":[{"html_url":"c1","author":{"login":"alice","html_url":"x"}},{"html_url":"c2","author":{"login":"alice-work","html_url":"https://github.com/alice-work"}}]}`)
	})
	mux.HandleFunc("/vks/v1/by-email/", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("KEY")) })
	mux.HandleFunc("/pks/lookup", func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) })
	mux.HandleFunc("/2017-06-30/users", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"users":[{"username":"alice_learns","name":"Alice"}]}`)
	})
	mux.HandleFunc("/signup/public/v1/account", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"status":1}`) })
	mux.HandleFunc("/v1/check-email/", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"breaches":[["Zynga","Adobe"]]}`)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c, _ := httpx.New(httpx.Options{})
	l := &Lookup{
		Client: c,
		Resolver: &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
			return nil, errors.New("offline")
		}},
		Endpoints: Endpoints{Gravatar: srv.URL, GitHubAPI: srv.URL, OpenPGP: srv.URL, Ubuntu: srv.URL,
			XposedOrNot: srv.URL, Duolingo: srv.URL, Spotify: srv.URL},
	}
	res := l.Run(context.Background(), addr)
	if !res.Valid || res.Provider != "Google" || res.Domain != "gmail.com" {
		t.Fatalf("bad basics: %+v", res)
	}
	if res.Gravatar == nil || res.Gravatar.DisplayName != "Alice" {
		t.Errorf("gravatar: %+v", res.Gravatar)
	}
	var services []string
	for _, h := range res.Hits {
		services = append(services, h.Service+":"+h.Username)
	}
	got := strings.Join(services, ",")
	for _, want := range []string{"GitHub:alice", "GitHub:alice-work", "Duolingo:alice_learns", "keys.openpgp.org:", "Gravatar:"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing hit %q in %s", want, got)
		}
	}
	if strings.Contains(got, "Spotify") || strings.Count(got, "GitHub:alice,") > 1 {
		t.Errorf("unexpected hits %s", got)
	}
	if len(res.Breaches) != 2 || res.Breaches[0].Name != "Adobe" {
		t.Errorf("breaches: %+v", res.Breaches)
	}
	if res.Errors["mx"] == "" {
		t.Errorf("expected mx error with offline resolver")
	}

	if r := l.Run(context.Background(), "not an email"); r.Valid || len(r.Hits) != 0 {
		t.Errorf("invalid address should not be looked up: %+v", r)
	}
}
