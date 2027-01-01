package accounts

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/seekr-osint/seekr/internal/scan/httpx"
)

// missingUser is a name no service should know. It has to be valid on all of
// them (Snapchat allows at most 15 characters), or the check is skipped.
const missingUser = "zq8xkv3nonex77"

func TestUnexpectedStatusIsNotMissing(t *testing.T) {
	for code, want := range map[int]string{
		200: StatusFound, 202: StatusError, 302: StatusNotFound, 400: StatusNotFound, 401: StatusError, 403: StatusError,
		404: StatusNotFound, 406: StatusError, 410: StatusNotFound, 422: StatusNotFound, 429: StatusError, 451: StatusError,
		503: StatusError, 999: StatusError,
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(code) }))
		reg, err := Parse([]byte(`[{"name":"S","url":"`+srv.URL+`/{{.Username}}"}]`), true)
		if err != nil {
			t.Fatal(err)
		}
		if r := newScanner(t).Check(context.Background(), reg.Services()[0], "alice"); r.Status != want {
			t.Errorf("HTTP %d: %s %s, want %s", code, r.Status, r.Error, want)
		}
		srv.Close()
	}
}

// Answers the real sites gave, in short.
func TestBuiltinServicesReadAnswers(t *testing.T) {
	reg, err := Builtin()
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]*Service{}
	for _, s := range reg.Services() {
		byName[s.Name] = s
	}
	for _, c := range []struct {
		service string
		code    int
		body    string
		found   bool
		err     string
	}{
		{"Docker Hub", 200, `{"id":"51876f1a","username":"jess"}`, true, ""},
		{"Docker Hub", 200, `{"id":"d028386a","orgname":"bitnami"}`, true, ""}, // organizations have no username
		{"Docker Hub", 404, `{"errinfo":{"username":"x"},"message":"User not found"}`, false, ""},
		{"Instagram", 200, `{"data":{"user":{"username":"instagram"}}}`, true, ""},
		{"Instagram", 404, `<title> Page Not Found &bull; Instagram </title>`, false, "asks for a login"},
		{"Last.fm", 200, `<!doctype html><html lang="en"><head><title>RJ</title></head></html>`, true, ""},
		{"Last.fm", 200, `<!doctype html> <html lang="en"> <head> <meta http-equiv="Content-Security-Policy" content="default-src 'self'; img-src 'self' data:; media-src 'self' data:; object-src 'none'; style-src 'self' 'sha256-o4vzfmmUENEg4chMjjRP9EuW9ucGnGIGVdbl8d0SHQQ='; script-src 'self'">`, false, "browser check"},
		{"Last.fm", 406, `<title>Last.fm - Rate Limited</title>`, false, "rate limited"},
	} {
		found, err := byName[c.service].evaluate(&httpx.Response{StatusCode: c.code, Body: []byte(c.body)}, "x")
		if found != c.found || (err == nil) != (c.err == "") || (err != nil && !strings.Contains(err.Error(), c.err)) {
			t.Errorf("%s %d %s: found=%t err=%v", c.service, c.code, c.body, found, err)
		}
	}
}

func TestBuiltinServicesCompile(t *testing.T) {
	r, err := Builtin()
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Services()) < 30 {
		t.Fatalf("expected at least 30 builtin services, got %d", len(r.Services()))
	}
	for _, s := range r.Services() {
		if s.Test == "" {
			t.Errorf("%s: missing test username", s.Name)
		}
		if !s.Accepts(s.Test) {
			t.Errorf("%s: test username %q rejected by username_regex", s.Name, s.Test)
		}
		if !s.Accepts(missingUser) {
			t.Errorf("%s: %q rejected by username_regex, so the live test cannot check a missing user", s.Name, missingUser)
		}
		if u := s.ProfileURL("someone"); !strings.HasPrefix(u, "https://") {
			t.Errorf("%s: profile URL %q is not https", s.Name, u)
		}
	}
}

func testServer(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/status/alice", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<html><head><meta property="og:description" content="Hello &amp; welcome"><meta name="og:image" content="//img.example/a.png"></head>
			<body><h1 class="name"> Alice  A. </h1><img class="avatar" src="/x.png"></body></html>`)
	})
	mux.HandleFunc("/status/", func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) })
	mux.HandleFunc("/api/users", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("u") == "alice" {
			fmt.Fprint(w, `{"users":[{"login":"alice","name":"Alice","bio":"<p>Pentester<br>OSINT</p>","followers":12}]}`)
			return
		}
		fmt.Fprint(w, `{"users":[]}`)
	})
	mux.HandleFunc("/page/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/alice") {
			fmt.Fprint(w, `<div class="profile" data-user="alice">profile of alice</div>`)
			return
		}
		fmt.Fprint(w, `<div class="error">User not found</div>`)
	})
	mux.HandleFunc("/limited/", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(429) })
	mux.HandleFunc("/post", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if r.Method == http.MethodPost && strings.Contains(string(b), `"alice"`) && r.Header.Get("X-Key") == "k-alice" {
			fmt.Fprint(w, `{"data":[{"id":7}]}`)
			return
		}
		fmt.Fprint(w, `{"data":[]}`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func registryFor(t *testing.T, base string) *Registry {
	t.Helper()
	js := strings.ReplaceAll(`[
	  {"name":"Status","url":"BASE/status/{{.Username}}","exists":{"status":[200]},
	   "info":{"display_name":"css:h1.name","bio":"meta:og:description","avatar":"meta:og:image","fields":{"img":"css:img.avatar@src"}}},
	  {"name":"JSON","url":"BASE/u/{{.Username}}","check_url":"BASE/api/users?u={{urlquery .Username}}",
	   "exists":{"json_path":"users.0.login"},
	   "info":{"display_name":"json:users.0.name","bio":"json:users.0.bio","fields":{"followers":"json:users.0.followers","missing":"json:users.0.nope"}}},
	  {"name":"Pattern","url":"BASE/page/{{.Username}}",
	   "exists":{"body_contains":["data-user=\"{{.Username}}\""],"body_absent":["User not found"]}},
	  {"name":"Limited","url":"BASE/limited/{{.Username}}"},
	  {"name":"Post","url":"BASE/p/{{.Username}}","check_url":"BASE/post","method":"post",
	   "headers":{"X-Key":"k-{{.Username}}"},"body":"{\"u\":\"{{json .Username}}\"}","exists":{"json_path":"data.0.id"}},
	  {"name":"Regex","url":"BASE/status/{{.Username}}","username_regex":"^[a-z]+$"}
	]`, "BASE", base)
	r, err := Parse([]byte(js), true)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func newScanner(t *testing.T) *Scanner {
	c, err := httpx.New(httpx.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return &Scanner{Client: c, Workers: 4}
}

func TestScan(t *testing.T) {
	srv := testServer(t)
	reg := registryFor(t, srv.URL)
	sc := newScanner(t)

	byName := func(rs []Result) map[string]Result {
		m := map[string]Result{}
		for _, r := range rs {
			m[r.Service] = r
		}
		return m
	}

	found := byName(sc.Scan(context.Background(), "alice", reg.Services()))
	cases := map[string]string{
		"Status": StatusFound, "JSON": StatusFound, "Pattern": StatusFound,
		"Limited": StatusError, "Post": StatusFound, "Regex": StatusFound,
	}
	for svc, want := range cases {
		if got := found[svc].Status; got != want {
			t.Errorf("alice@%s: status %q, want %q (err %q)", svc, got, want, found[svc].Error)
		}
	}
	st := found["Status"]
	if st.DisplayName != "Alice A." || st.Bio != "Hello & welcome" || st.AvatarURL != "https://img.example/a.png" || st.Fields["img"] != "/x.png" {
		t.Errorf("unexpected info: %+v", st)
	}
	js := found["JSON"]
	if js.DisplayName != "Alice" || js.Bio != "Pentester\nOSINT" || js.Fields["followers"] != "12" {
		t.Errorf("unexpected json info: %+v", js)
	}
	if _, ok := js.Fields["missing"]; ok {
		t.Errorf("empty field should be omitted")
	}
	if found["Limited"].Error == "" {
		t.Errorf("rate limit should report an error")
	}

	missing := byName(sc.Scan(context.Background(), "bob", reg.Services()))
	for _, svc := range []string{"Status", "JSON", "Pattern", "Post", "Regex"} {
		if got := missing[svc].Status; got != StatusNotFound {
			t.Errorf("bob@%s: status %q, want not_found", svc, got)
		}
	}
	skipped := byName(sc.Scan(context.Background(), "Bob", reg.Services()))
	if skipped["Regex"].Status != StatusSkipped {
		t.Errorf("Regex should skip usernames that do not match")
	}
}

func TestScanOrdersFoundFirst(t *testing.T) {
	srv := testServer(t)
	reg := registryFor(t, srv.URL)
	rs := newScanner(t).Scan(context.Background(), "alice", reg.Services())
	seenOther := false
	for _, r := range rs {
		if r.Status != StatusFound {
			seenOther = true
		} else if seenOther {
			t.Fatalf("found results must come first: %+v", rs)
		}
	}
}

func TestParseErrors(t *testing.T) {
	bad := []string{
		`[{"url":"https://x"}]`,
		`[{"name":"a"}]`,
		`[{"name":"a","url":"https://x/{{.Nope"}]`,
		`[{"name":"a","url":"https://x","username_regex":"("}]`,
		`[{"name":"a","url":"https://x"},{"name":"A","url":"https://y"}]`,
		`{}`,
	}
	for _, js := range bad {
		if _, err := Parse([]byte(js), true); err == nil {
			t.Errorf("expected error for %s", js)
		}
	}
}

func TestMergeOverrides(t *testing.T) {
	a, _ := Parse([]byte(`[{"name":"One","url":"https://a"},{"name":"Two","url":"https://b"}]`), false)
	b, _ := Parse([]byte(`[{"name":"two","url":"https://c"},{"name":"Three","url":"https://d"}]`), true)
	m := a.Merge(b)
	if len(m.Services()) != 3 {
		t.Fatalf("want 3 services, got %d", len(m.Services()))
	}
	if s := m.Get("TWO"); s == nil || s.ProfileURL("x") != "https://c" || !s.Custom {
		t.Fatalf("custom service should override builtin: %+v", s)
	}
}

func TestJSONPath(t *testing.T) {
	v := map[string]any{"a": []any{map[string]any{"b": "c"}}}
	if jsonPath(v, "a.0.b") != "c" || jsonPath(v, "a.1.b") != nil || jsonPath(v, "x.y") != nil {
		t.Fatal("jsonPath mismatch")
	}
}
