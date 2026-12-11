package sitelists

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/seekr-osint/seekr/internal/scan/accounts"
	"github.com/seekr-osint/seekr/internal/scan/httpx"
)

// fakeSite answers like a typical site: /u/<name> exists only for "alice",
// /msg/<name> always answers 200 with a "not found" text for others,
// /redir/<name> redirects unknown users to the home page, and
// /api/<name> answers JSON.
func fakeSite() *httptest.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("/u/", func(w http.ResponseWriter, r *http.Request) {
		if strings.TrimPrefix(r.URL.Path, "/u/") != "alice" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, "<html>profile of alice</html>")
	})
	mux.HandleFunc("/msg/", func(w http.ResponseWriter, r *http.Request) {
		if strings.TrimPrefix(r.URL.Path, "/msg/") == "alice" {
			fmt.Fprint(w, `<div class="profile-card">alice</div>`)
			return
		}
		fmt.Fprint(w, "Sorry, that user does not exist")
	})
	mux.HandleFunc("/redir/", func(w http.ResponseWriter, r *http.Request) {
		if strings.TrimPrefix(r.URL.Path, "/redir/") == "alice" {
			fmt.Fprint(w, "alice")
			return
		}
		http.Redirect(w, r, "/", http.StatusFound)
	})
	mux.HandleFunc("/blocked/", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "<title>Login • Example</title>")
	})
	mux.HandleFunc("/api", func(w http.ResponseWriter, r *http.Request) {
		b := make([]byte, 200)
		n, _ := r.Body.Read(b)
		if strings.Contains(string(b[:n]), `"alice"`) {
			fmt.Fprint(w, `{"data":{"user":{"id":1}}}`)
			return
		}
		w.WriteHeader(404)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "home") })
	return httptest.NewServer(mux)
}

func check(t *testing.T, s *accounts.Service, user string) string {
	t.Helper()
	hc, _ := httpx.New(httpx.Options{Timeout: 5 * time.Second})
	return (&accounts.Scanner{Client: hc}).Check(context.Background(), s, user).Status
}

func expect(t *testing.T, reg *accounts.Registry, name string) {
	t.Helper()
	s := reg.Get(name)
	if s == nil {
		t.Fatalf("service %q missing", name)
	}
	if st := check(t, s, "alice"); st != accounts.StatusFound {
		t.Errorf("%s: alice = %s, want found", name, st)
	}
	if st := check(t, s, "nobody"); st != accounts.StatusNotFound {
		t.Errorf("%s: nobody = %s, want not_found", name, st)
	}
}

func load(t *testing.T, id, content string, opts Options) (*accounts.Registry, []Status) {
	t.Helper()
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, id+".json"), []byte(content), 0o600)
	if opts.Enabled == nil {
		opts.Enabled = map[string]bool{id: true}
	}
	return Load(dir, &accounts.Registry{}, opts)
}

func TestSherlock(t *testing.T) {
	srv := fakeSite()
	defer srv.Close()
	u := srv.URL
	data := `{
	  "$schema": "x",
	  "Status": {"errorType": "status_code", "url": "` + u + `/u/{}", "urlMain": "` + u + `", "username_claimed": "alice"},
	  "Message": {"errorType": "message", "errorMsg": ["does not exist", "{{weird"], "url": "` + u + `/msg/{}", "urlMain": "x", "username_claimed": "alice"},
	  "Redirect": {"errorType": "response_url", "errorUrl": "` + u + `/", "url": "` + u + `/redir/{}", "urlMain": "x", "username_claimed": "alice"},
	  "Post": {"errorType": "status_code", "request_method": "POST", "request_payload": {"q": "{}"}, "url": "` + u + `/u/{}", "urlProbe": "` + u + `/api", "urlMain": "x", "username_claimed": "alice"},
	  "Lookahead": {"errorType": "status_code", "regexCheck": "^(?=a)[a-z]+$", "url": "` + u + `/u/{}", "urlMain": "x", "username_claimed": "alice"},
	  "Adult": {"errorType": "status_code", "isNSFW": true, "url": "` + u + `/adult/{}", "urlMain": "x", "username_claimed": "alice"}
	}`
	reg, st := load(t, "sherlock", data, Options{})
	if st[1].Error != "" {
		t.Fatal(st[1].Error)
	}
	for _, n := range []string{"Status", "Message", "Redirect", "Post", "Lookahead"} {
		expect(t, reg, n)
	}
	if reg.Get("Adult") != nil {
		t.Error("NSFW site included by default")
	}
	if reg.Get("Status").Source != "sherlock" {
		t.Error("source not set")
	}
	reg, _ = load(t, "sherlock", data, Options{NSFW: true})
	if reg.Get("Adult") == nil || !reg.Get("Adult").NSFW {
		t.Error("NSFW site missing when enabled")
	}
}

func TestMaigret(t *testing.T) {
	srv := fakeSite()
	defer srv.Close()
	u := srv.URL
	data := `{
	  "engines": {"Forum": {"name": "Forum", "site": {"checkType": "message", "absenceStrs": ["does not exist"], "presenseStrs": ["profile-card", "member-view"], "url": "{urlMain}{urlSubpath}/msg/{username}"}}},
	  "sites": {
	    "Popular": {"checkType": "status_code", "url": "` + u + `/u/{username}", "alexaRank": 5, "tags": ["social"], "usernameClaimed": "alice"},
	    "EngineSite": {"engine": "Forum", "urlMain": "` + u + `/", "urlSubpath": "", "alexaRank": 50, "tags": ["forum"], "usernameClaimed": "alice"},
	    "Redirect": {"checkType": "response_url", "url": "` + u + `/redir/{username}", "alexaRank": 60, "usernameClaimed": "alice"},
	    "Walled": {"checkType": "status_code", "url": "` + u + `/blocked/{username}", "errors": {"Login •": "Login required"}, "alexaRank": 70, "usernameClaimed": "alice"},
	    "Disabled": {"disabled": true, "checkType": "status_code", "url": "` + u + `/u/{username}", "alexaRank": 1},
	    "Protected": {"protection": ["cf_js_challenge"], "checkType": "status_code", "url": "` + u + `/u/{username}", "alexaRank": 2},
	    "Rare": {"checkType": "status_code", "url": "` + u + `/u/{username}", "alexaRank": 900000}
	  }
	}`
	reg, _ := load(t, "maigret", data, Options{MaigretTop: 4})
	for _, n := range []string{"Popular", "EngineSite", "Redirect"} {
		expect(t, reg, n)
	}
	if got := reg.Get("Popular").Category; got != "social" {
		t.Errorf("category %q", got)
	}
	if st := check(t, reg.Get("Walled"), "alice"); st != accounts.StatusError {
		t.Errorf("login wall = %s, want error", st)
	}
	for _, n := range []string{"Disabled", "Protected", "Rare"} {
		if reg.Get(n) != nil {
			t.Errorf("%s should be skipped", n)
		}
	}
}

func TestWhatsMyName(t *testing.T) {
	srv := fakeSite()
	defer srv.Close()
	u := srv.URL
	data := `{"license": ["CC BY-SA 4.0"], "sites": [
	  {"name": "Codes", "uri_check": "` + u + `/u/{account}", "e_code": 200, "e_string": "profile of", "m_code": 404, "m_string": "Not Found", "known": ["alice"], "cat": "social"},
	  {"name": "Strings", "uri_check": "` + u + `/msg/{account}", "uri_pretty": "` + u + `/pretty/{account}", "e_code": 200, "e_string": "profile-card", "m_code": 200, "m_string": "does not exist", "known": ["alice"], "cat": "hobby"},
	  {"name": "Post", "uri_check": "` + u + `/api", "post_body": "{\"name\":\"{account}\"}", "e_code": 200, "e_string": "\"id\"", "m_code": 404, "m_string": "", "known": ["alice"], "cat": "tech"},
	  {"name": "Invalid", "valid": false, "uri_check": "` + u + `/u/{account}", "e_code": 200, "e_string": "", "m_code": 404, "m_string": "", "known": [], "cat": "misc"}
	]}`
	reg, _ := load(t, "whatsmyname", data, Options{})
	for _, n := range []string{"Codes", "Strings"} {
		expect(t, reg, n)
	}
	// The POST site sends the username as JSON; the template check URL is
	// fixed, so only the found case can be told apart by status.
	if st := check(t, reg.Get("Post"), "alice"); st != accounts.StatusFound {
		t.Errorf("Post: %s", st)
	}
	if got := reg.Get("Strings").ProfileURL("bob"); got != u+"/pretty/bob" {
		t.Errorf("profile URL %q", got)
	}
	if reg.Get("Invalid") != nil {
		t.Error("invalid site included")
	}
}

func TestBuiltinWinsAndDisabled(t *testing.T) {
	base, err := accounts.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	data := `{"GitHub": {"errorType": "status_code", "url": "https://www.github.com/{}", "urlMain": "x", "username_claimed": "a"},
	  "Github2": {"errorType": "status_code", "url": "https://github.com/{}", "urlMain": "x", "username_claimed": "a"},
	  "Other": {"errorType": "status_code", "url": "https://other.example/{}", "urlMain": "x", "username_claimed": "a"}}`
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "sherlock.json"), []byte(data), 0o600)
	reg, st := Load(dir, base, Options{Enabled: map[string]bool{"sherlock": true}})
	if reg.Get("GitHub").Source != "" || reg.Get("Github2") != nil {
		t.Error("imported list replaced or duplicated a built-in service")
	}
	if reg.Get("Other") == nil || st[1].Used != 1 || st[1].Sites != 3 {
		t.Errorf("unexpected status %+v", st[1])
	}
	reg, st = Load(dir, base, Options{})
	if reg.Get("Other") != nil || !st[1].Downloaded || st[1].Enabled {
		t.Error("disabled list was used")
	}
}

func TestRemoveRejectsUnknownIDs(t *testing.T) {
	dir := t.TempDir()
	victim := filepath.Join(filepath.Dir(dir), "victim.json")
	if err := os.WriteFile(victim, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	defer os.Remove(victim)
	if err := Remove(dir, "../victim"); err == nil {
		t.Fatal("Remove accepted an unknown list id")
	}
	if _, err := os.Stat(victim); err != nil {
		t.Fatal("file outside the list directory was removed")
	}
	if err := Remove(dir, "sherlock"); err != nil {
		t.Fatalf("removing a list that is not downloaded: %v", err)
	}
}
