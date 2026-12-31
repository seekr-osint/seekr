package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/seekr-osint/seekr/internal/config"
	"github.com/seekr-osint/seekr/internal/store"
)

type testEnv struct {
	t      *testing.T
	srv    *httptest.Server
	server *Server
	client *http.Client
}

func newEnv(t *testing.T, mutate func(*config.Config)) *testEnv {
	t.Helper()
	t.Setenv("SEEKR_CONFIG_DIR", t.TempDir())
	st, err := store.Open(filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	cfg := config.Default()
	if mutate != nil {
		mutate(&cfg)
	}
	front := fstest.MapFS{"index.html": {Data: []byte("<html>seekr</html>")}, "assets/app.js": {Data: []byte("js")}}
	s, err := New(st, cfg, "1.0.0", front)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.background.Wait)
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	jar, _ := cookiejar.New(nil)
	// httptest listens on 127.0.0.1, which passes the Host check.
	return &testEnv{t: t, srv: ts, server: s, client: &http.Client{Jar: jar}}
}

func (e *testEnv) do(method, path string, body any, out any) int {
	e.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, e.srv.URL+path, rd)
	req.Header.Set("X-Seekr", "1")
	req.Header.Set("Content-Type", "application/json")
	resp, err := e.client.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			e.t.Fatalf("%s %s: decode %q: %v", method, path, raw, err)
		}
	}
	return resp.StatusCode
}

func TestCSRFAndHostProtection(t *testing.T) {
	e := newEnv(t, nil)
	resp, _ := http.Post(e.srv.URL+"/api/people", "application/json", strings.NewReader(`{"name":"x"}`))
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("POST without X-Seekr: %d", resp.StatusCode)
	}
	req, _ := http.NewRequest("GET", e.srv.URL+"/api/people", nil)
	req.Host = "attacker.example"
	resp, _ = http.DefaultClient.Do(req)
	if resp.StatusCode != http.StatusMisdirectedRequest {
		t.Errorf("foreign Host header: %d", resp.StatusCode)
	}
	resp, _ = http.Get(e.srv.URL + "/api/people")
	if resp.StatusCode != 200 || resp.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Errorf("GET: %d, CORS %q", resp.StatusCode, resp.Header.Get("Access-Control-Allow-Origin"))
	}
}

func TestFrontendFallback(t *testing.T) {
	e := newEnv(t, nil)
	for _, p := range []string{"/", "/people/abc", "/settings"} {
		resp, _ := http.Get(e.srv.URL + p)
		b, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != 200 || !strings.Contains(string(b), "seekr") {
			t.Errorf("%s: %d %s", p, resp.StatusCode, b)
		}
	}
	resp, _ := http.Get(e.srv.URL + "/assets/app.js")
	if resp.Header.Get("Cache-Control") == "" {
		t.Error("assets should be cacheable")
	}
	var out map[string]string
	if code := e.do("GET", "/api/nope", nil, &out); code != 404 || out["error"] == "" {
		t.Errorf("unknown API route: %d %v", code, out)
	}
}

func TestPeopleFlow(t *testing.T) {
	e := newEnv(t, nil)
	var p store.Person
	if code := e.do("POST", "/api/people", map[string]any{"name": " "}, nil); code != 400 {
		t.Errorf("empty name: %d", code)
	}
	if code := e.do("POST", "/api/people", map[string]any{"name": "Jane", "tags": []string{"case"}}, &p); code != 201 {
		t.Fatalf("create: %d", code)
	}
	var q store.Person
	e.do("POST", "/api/people", map[string]any{"name": "Joe"}, &q)

	var it store.Item
	if code := e.do("POST", "/api/people/"+p.ID+"/items", map[string]any{"kind": "phone", "value": "004930901820"}, &it); code != 201 {
		t.Fatalf("item: %d", code)
	}
	if it.Value != "+49 30 901820" || it.Data["lookup"] == nil {
		t.Errorf("phone should be normalized and looked up: %+v", it)
	}
	if code := e.do("POST", "/api/people/"+p.ID+"/items", map[string]any{"kind": "nonsense", "value": "x"}, nil); code != 400 {
		t.Errorf("bad kind: %d", code)
	}
	e.do("POST", "/api/people/"+p.ID+"/items", map[string]any{"kind": "email", "value": "Shared@Mail.com"}, nil)
	e.do("POST", "/api/people/"+q.ID+"/items", map[string]any{"kind": "email", "value": "shared@mail.com"}, nil)

	var acc store.Account
	if code := e.do("POST", "/api/people/"+p.ID+"/accounts", map[string]any{"service": "github", "username": "jane"}, &acc); code != 201 {
		t.Fatalf("account: %d", code)
	}
	if acc.Service != "GitHub" || acc.URL != "https://github.com/jane" || acc.Status != store.AccountConfirmed {
		t.Errorf("manual account should resolve the known service: %+v", acc)
	}
	var updated store.Account
	e.do("PUT", "/api/accounts/"+acc.ID, map[string]any{"status": "rejected"}, &updated)
	if updated.Status != "rejected" || updated.Username != "jane" {
		t.Errorf("partial update: %+v", updated)
	}

	var rel store.Relation
	if code := e.do("POST", "/api/people/"+p.ID+"/relations", map[string]any{"other_id": q.ID, "type": "partner"}, &rel); code != 201 {
		t.Fatalf("relation: %d", code)
	}
	if code := e.do("POST", "/api/people/"+p.ID+"/relations", map[string]any{"other_id": p.ID, "type": "x"}, nil); code != 400 {
		t.Errorf("self relation: %d", code)
	}
	var org store.Organization
	e.do("POST", "/api/organizations", map[string]any{"name": "ACME"}, &org)
	if code := e.do("POST", "/api/memberships", map[string]any{"org_id": org.ID, "person_id": q.ID, "role": "CTO"}, nil); code != 201 {
		t.Errorf("membership: %d", code)
	}

	var detail store.PersonDetail
	e.do("GET", "/api/people/"+p.ID, nil, &detail)
	if len(detail.Items) != 2 || len(detail.Accounts) != 1 || len(detail.Relations) != 1 {
		t.Errorf("detail: %+v", detail)
	}

	var graph struct {
		Nodes []GraphNode `json:"nodes"`
		Edges []GraphEdge `json:"edges"`
	}
	e.do("GET", "/api/graph", nil, &graph)
	// 2 people + 1 org + 1 shared email; relation + membership + 2 identifier edges.
	if len(graph.Nodes) != 4 || len(graph.Edges) != 4 {
		t.Errorf("graph: %+v", graph)
	}

	resp, _ := e.client.Get(e.srv.URL + "/api/people/" + p.ID + "/markdown")
	md, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(md), "# Jane") || !strings.Contains(string(md), "partner: **Joe**") {
		t.Errorf("markdown:\n%s", md)
	}

	var list []store.PersonSummary
	e.do("GET", "/api/people?q=shared@", nil, &list)
	if len(list) != 2 {
		t.Errorf("search by identifier: %d", len(list))
	}

	if code := e.do("DELETE", "/api/people/"+p.ID, nil, nil); code != 204 {
		t.Errorf("delete: %d", code)
	}
	if code := e.do("GET", "/api/people/"+p.ID, nil, nil); code != 404 {
		t.Errorf("get deleted: %d", code)
	}
}

func TestExportImportAPI(t *testing.T) {
	e := newEnv(t, nil)
	var p store.Person
	e.do("POST", "/api/people", map[string]any{"name": "Exported"}, &p)
	resp, _ := e.client.Get(e.srv.URL + "/api/export")
	dump, _ := io.ReadAll(resp.Body)
	if !strings.Contains(resp.Header.Get("Content-Disposition"), "attachment") {
		t.Error("export should download")
	}
	e2 := newEnv(t, nil)
	var res store.ImportResult
	req, _ := http.NewRequest("POST", e2.srv.URL+"/api/import", bytes.NewReader(dump))
	req.Header.Set("X-Seekr", "1")
	r2, _ := http.DefaultClient.Do(req)
	json.NewDecoder(r2.Body).Decode(&res)
	if r2.StatusCode != 200 || res.People != 1 {
		t.Errorf("import: %d %+v", r2.StatusCode, res)
	}
}

func TestAuth(t *testing.T) {
	e := newEnv(t, func(c *config.Config) { c.Auth.Enabled = true })
	var info map[string]any
	e.do("GET", "/api/info", nil, &info)
	if info["needs_setup"] != true {
		t.Fatalf("info: %v", info)
	}
	if code := e.do("GET", "/api/people", nil, nil); code != 401 {
		t.Errorf("unauthenticated: %d", code)
	}
	if code := e.do("POST", "/api/auth/setup", map[string]string{"username": "admin", "password": "short"}, nil); code != 400 {
		t.Errorf("short password: %d", code)
	}
	if code := e.do("POST", "/api/auth/setup", map[string]string{"username": "admin", "password": "correct horse"}, nil); code != 201 {
		t.Fatalf("setup: %d", code)
	}
	if code := e.do("GET", "/api/people", nil, nil); code != 200 {
		t.Errorf("after setup the session is active: %d", code)
	}
	if code := e.do("POST", "/api/auth/setup", map[string]string{"username": "x", "password": "another one"}, nil); code != 409 {
		t.Errorf("second setup: %d", code)
	}
	e.do("POST", "/api/auth/logout", nil, nil)
	if code := e.do("GET", "/api/people", nil, nil); code != 401 {
		t.Errorf("after logout: %d", code)
	}
	if code := e.do("POST", "/api/auth/login", map[string]string{"username": "admin", "password": "wrong password"}, nil); code != 401 {
		t.Errorf("wrong password: %d", code)
	}
	if code := e.do("POST", "/api/auth/login", map[string]string{"username": "ADMIN", "password": "correct horse"}, nil); code != 200 {
		t.Errorf("login: %d", code)
	}
	if code := e.do("GET", "/api/people", nil, nil); code != 200 {
		t.Errorf("after login: %d", code)
	}
}

func TestSettingsAndCustomServices(t *testing.T) {
	e := newEnv(t, nil)
	var settings map[string]any
	e.do("PUT", "/api/settings", map[string]any{"github_token": "ghp_x", "graph_physics": false}, &settings)
	if settings["github_token_set"] != true || settings["graph_physics"] != false || settings["github_token"] != nil {
		t.Errorf("settings must not leak the token: %v", settings)
	}
	if code := e.do("PUT", "/api/settings", map[string]any{"evil": "x"}, nil); code != 400 {
		t.Errorf("unknown setting: %d", code)
	}
	if code := e.do("PUT", "/api/services/custom", map[string]string{"content": `[{"name":"broken"}]`}, nil); code != 400 {
		t.Errorf("invalid services must be rejected: %d", code)
	}
	var svcs struct {
		Services []struct {
			Name   string `json:"name"`
			Custom bool   `json:"custom"`
		} `json:"services"`
	}
	if code := e.do("PUT", "/api/services/custom", map[string]string{"content": `[{"name":"MyForum","url":"https://forum.example/u/{{.Username}}"}]`}, &svcs); code != 200 {
		t.Fatalf("custom services: %d", code)
	}
	found := false
	for _, s := range svcs.Services {
		if s.Name == "MyForum" && s.Custom {
			found = true
		}
	}
	if !found {
		t.Error("custom service not registered")
	}
}

func TestNewerVersion(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{{"1.2.0", "1.1.9", true}, {"1.2", "1.2.0", false}, {"0.9.10", "0.9.9", true}, {"1.0.0", "1.0.0-rc1", false}}
	for _, c := range cases {
		if got := newerVersion(c.a, c.b); got != c.want {
			t.Errorf("newerVersion(%s,%s)=%v", c.a, c.b, got)
		}
	}
}
