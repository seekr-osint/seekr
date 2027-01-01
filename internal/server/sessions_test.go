package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/seekr-osint/seekr/internal/store"
)

func TestParseCookies(t *testing.T) {
	cases := []struct {
		name, in, domain string
		want             []string
		err              string
	}{
		{"header", "Cookie: auth_token=abc; ct0=def; lang=en", "x.com", []string{"auth_token", "ct0", "lang"}, ""},
		{"cookie-editor", `[{"name":"sessionid","value":"s1","domain":".instagram.com","path":"/","secure":true,"httpOnly":true,"expirationDate":1999999999},
			{"name":"other","value":"x","domain":".google.com"}]`, "instagram.com", []string{"sessionid"}, ""},
		{"storage state", `{"cookies":[{"name":"li_at","value":"v","domain":".www.linkedin.com","expires":-1}]}`, "linkedin.com", []string{"li_at"}, ""},
		{"netscape", "# Netscape HTTP Cookie File\n#HttpOnly_.reddit.com\tTRUE\t/\tTRUE\t1999999999\treddit_session\tabc\n.example.org\tTRUE\t/\tFALSE\t0\tx\ty\n", "reddit.com", []string{"reddit_session"}, ""},
		{"alias domain", `[{"name":"auth_token","value":"a","domain":".twitter.com"},{"name":"ct0","value":"b","domain":"x.com"}]`, "x.com", []string{"auth_token", "ct0"}, ""},
		{"missing login cookie", "lang=en; guest_id=1", "x.com", nil, "auth_token, ct0"},
		{"foreign only", `[{"name":"sid","value":"1","domain":".evil.com"}]`, "example.org", nil, "no cookies"},
		{"empty", "  ", "x.com", nil, "paste"},
	}
	for _, c := range cases {
		got, err := parseCookies(c.in, c.domain)
		if c.err != "" {
			if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Errorf("%s: err = %v, want %q", c.name, err, c.err)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		var names []string
		for _, ck := range got {
			names = append(names, ck.Name)
			if !sessionCovers(c.domain, strings.TrimPrefix(ck.Domain, ".")) {
				t.Errorf("%s: cookie %s for %s kept", c.name, ck.Name, ck.Domain)
			}
		}
		if strings.Join(names, ",") != strings.Join(c.want, ",") {
			t.Errorf("%s: got %v, want %v", c.name, names, c.want)
		}
	}
	if sessionDomain("https://www.Twitter.com/home") != "x.com" || sessionDomain("www.instagram.com") != "instagram.com" {
		t.Error("sessionDomain")
	}
	if !loginWall("x.com", "https://x.com/i/flow/login?redirect_after_login=%2Fjack") || loginWall("x.com", "https://x.com/loginfan") ||
		!loginWall("linkedin.com", "https://www.linkedin.com/authwall?trk=x") {
		t.Error("loginWall")
	}
}

// loginSite is a site that shows a profile only with the cookie sid=s3cr3t-cookie.
func loginSite(t *testing.T) *httptest.Server {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/login" {
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte(`<html><head><title>Log in</title></head><body>Please log in</body></html>`))
			return
		}
		if c, err := r.Cookie("sid"); err != nil || c.Value != "s3cr3t-cookie" {
			http.Redirect(w, r, "/login", http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		// The posts are added by a script, as on X and Instagram.
		w.Write([]byte(`<html><head><title>Alice (@alice)</title></head><body><main id="m"><h1>Alice</h1></main>
<script>for (let i = 0; i < 5; i++) { const p = document.createElement("p"); p.textContent = "Post number " + i + " from Berlin, a long enough sentence to count as text."; document.getElementById("m").appendChild(p) }</script></body></html>`))
	}))
	t.Cleanup(ts.Close)
	return ts
}

func TestSiteSessions(t *testing.T) {
	ts := loginSite(t)
	host := strings.TrimPrefix(ts.URL, "http://")
	domain, _, _ := strings.Cut(host, ":")
	AllowPrivatePages = true
	oldPacing := SessionPacing
	SessionPacing = 0
	t.Cleanup(func() { AllowPrivatePages = false; SessionPacing = oldPacing })
	e := newEnv(t, nil)

	cookies := `[{"name":"sid","value":"s3cr3t-cookie","domain":"` + domain + `","path":"/","secure":false}]`
	if code := e.do("PUT", "/api/site-sessions/"+domain, map[string]any{"cookies": cookies, "label": "@research_acct"}, nil); code != 200 {
		t.Fatalf("save: %d", code)
	}
	var list struct {
		Sessions []SiteSessionView `json:"sessions"`
	}
	e.do("GET", "/api/site-sessions", nil, &list)
	if len(list.Sessions) != 1 || list.Sessions[0].CookieNames[0] != "sid" || list.Sessions[0].Label != "@research_acct" {
		t.Fatalf("list: %+v", list)
	}
	var settings map[string]any
	e.do("GET", "/api/settings", nil, &settings)
	for _, raw := range []any{list, settings} {
		if b, _ := jsonString(raw); strings.Contains(b, "s3cr3t-cookie") {
			t.Fatalf("cookie value leaked: %s", b)
		}
	}

	// Without a browser run, the cookies go along with a plain request.
	var page struct {
		Title    string `json:"title"`
		Session  string `json:"session"`
		Warning  string `json:"warning"`
		Rendered bool   `json:"rendered"`
		Text     string `json:"text"`
	}
	if code := e.do("GET", "/api/tools/page?render=http&url="+url.QueryEscape(ts.URL+"/alice"), nil, &page); code != 200 {
		t.Fatalf("read: %d", code)
	}
	if page.Title != "Alice (@alice)" || !strings.Contains(page.Session, "@research_acct") || page.Warning != "" {
		t.Fatalf("logged-in read: %+v", page)
	}

	// Tokens (and so AI clients) can use the session but never manage it.
	var tok map[string]any
	e.do("POST", "/api/tokens", map[string]any{"name": "claude", "scope": "write"}, &tok)
	secret := tok["secret"].(string)
	req, _ := http.NewRequest("DELETE", e.srv.URL+"/api/site-sessions/"+domain, nil)
	req.Header.Set("Authorization", "Bearer "+secret)
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != 403 {
		t.Fatalf("token deleted a session: %v %v", resp.StatusCode, err)
	}
	r := e.mcp(secret, toolCall(1, "read_page", map[string]any{"url": ts.URL + "/alice"}))
	text := r["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(text, "Alice (@alice)") || strings.Contains(text, "s3cr3t-cookie") {
		t.Fatalf("mcp read_page: %s", text)
	}

	// In the browser, the script-built posts appear.
	if e.server.browserPath() != "" {
		e.do("GET", "/api/tools/page?url="+url.QueryEscape(ts.URL+"/alice"), nil, &page)
		if !page.Rendered || !strings.Contains(page.Text, "Post number 4 from Berlin") {
			t.Fatalf("rendered read: %+v", page)
		}
		// And a capture shows the logged-in page.
		var p store.Person
		e.do("POST", "/api/people", map[string]any{"name": "Alice"}, &p)
		var ev store.Evidence
		if code := e.do("POST", "/api/evidence", map[string]any{"url": ts.URL + "/alice", "person_id": p.ID}, &ev); code != 201 && code != 200 {
			t.Fatalf("capture: %d", code)
		}
		if ev.Title != "Alice (@alice)" || !strings.Contains(ev.Note, "logged in to") {
			t.Fatalf("capture: %+v", ev)
		}
	} else {
		t.Log("no browser: skipping the rendered read")
	}

	// A stale cookie lands on the login page: the result says so.
	stale := `[{"name":"sid","value":"old","domain":"` + domain + `","path":"/"}]`
	e.do("PUT", "/api/site-sessions/"+domain, map[string]any{"cookies": stale}, nil)
	e.do("GET", "/api/tools/page?render=http&url="+url.QueryEscape(ts.URL+"/alice"), nil, &page)
	if !strings.Contains(page.Warning, "not accepted") {
		t.Fatalf("stale session: %+v", page)
	}
	e.do("GET", "/api/site-sessions", nil, &list)
	if list.Sessions[0].LastStatus != "login required" {
		t.Fatalf("status: %+v", list.Sessions[0])
	}
	if code := e.do("DELETE", "/api/site-sessions/"+domain, nil, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
}

func init() {
	// The test pages need no time to settle.
	RenderSettle, RenderScrollWait = 300*time.Millisecond, 50*time.Millisecond
}

func TestRenderBlocksPrivateAddresses(t *testing.T) {
	e := newEnv(t, nil)
	if e.server.browserPath() == "" {
		t.Skip("no browser")
	}
	var hits atomic.Int32
	inner := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer inner.Close()
	outer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, inner.URL+"/admin", http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte(`<html><body><h1>Public page</h1><img src="` + inner.URL + `/img.png">
<script>fetch("` + inner.URL + `/api").catch(() => {})</script></body></html>`))
	}))
	defer outer.Close()
	// "public.test" stands for a site on the internet; 127.0.0.1 is local.
	_, port, _ := strings.Cut(strings.TrimPrefix(outer.URL, "http://"), ":")
	oldCheck := renderHostCheck
	publicTestHost(t, outer.URL)
	renderHostCheck = func(ctx context.Context, host string) error {
		if host == "public.test" || host == "localhost" { // localhost: a name that is rebound after the check
			return nil
		}
		return publicHost(ctx, host)
	}
	defer func() { renderHostCheck = oldCheck }()

	r, err := e.server.renderPage(context.Background(), "http://public.test:"+port+"/", renderOptions{Screenshot: true})
	if err != nil || !strings.Contains(string(r.HTML), "Public page") {
		t.Fatalf("public page: %v", err)
	}
	if _, err := e.server.renderPage(context.Background(), "http://public.test:"+port+"/redirect", renderOptions{}); err == nil || !strings.Contains(err.Error(), "local or private") {
		t.Fatalf("redirect to a private address: %v", err)
	}
	if r, err := e.server.renderPage(context.Background(), strings.Replace(inner.URL, "127.0.0.1", "localhost", 1), renderOptions{}); err == nil && r.Status == 200 {
		t.Fatal("a rebound name was loaded")
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("the browser reached the private server %d times", n)
	}
}

func TestCarefulSessions(t *testing.T) {
	var loads atomic.Int32
	var seenReturned atomic.Bool
	mode := atomic.Value{}
	mode.Store("ok")
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/favicon.ico" {
			http.NotFound(w, r)
			return
		}
		loads.Add(1)
		if c, err := r.Cookie("seen"); err == nil && c.Value == "1" {
			seenReturned.Store(true)
		}
		// The site sets a cookie of its own, as real sites do.
		http.SetCookie(w, &http.Cookie{Name: "seen", Value: "1", Path: "/", Expires: time.Now().Add(24 * time.Hour)})
		w.Header().Set("Content-Type", "text/html")
		switch mode.Load() {
		case "429":
			w.WriteHeader(http.StatusTooManyRequests)
			w.Write([]byte(`<html><body>Slow down</body></html>`))
		case "challenge":
			w.Write([]byte(`<html><body><h1>We noticed unusual activity on your account</h1></body></html>`))
		default:
			w.Write([]byte(`<html><head><title>Profile ` + r.URL.Path + `</title></head><body><main>` + strings.Repeat("A long post about Berlin. ", 20) + `</main></body></html>`))
		}
	}))
	defer ts.Close()
	domain, _, _ := strings.Cut(strings.TrimPrefix(ts.URL, "http://"), ":")
	AllowPrivatePages = true
	oldPacing := SessionPacing
	SessionPacing = 0
	t.Cleanup(func() { AllowPrivatePages = false; SessionPacing = oldPacing })
	e := newEnv(t, nil)
	if e.server.BrowserProfilesDir == "" {
		t.Fatal("no profiles dir")
	}
	cookies := `[{"name":"sid","value":"s3cr3t-cookie","domain":"` + domain + `","path":"/"}]`
	if code := e.do("PUT", "/api/site-sessions/"+domain, map[string]any{"cookies": cookies, "daily_cap": 3, "proxy": "ftp://nope"}, nil); code != 400 {
		t.Fatalf("bad proxy accepted: %d", code)
	}
	if code := e.do("PUT", "/api/site-sessions/"+domain, map[string]any{"cookies": cookies, "daily_cap": 3}, nil); code != 200 {
		t.Fatalf("save: %d", code)
	}
	type page struct {
		Title    string `json:"title"`
		Warning  string `json:"warning"`
		CachedAt string `json:"cached_at"`
	}
	read := func(path, extra string) (int, page) {
		var p page
		code := e.do("GET", "/api/tools/page?url="+url.QueryEscape(ts.URL+path)+extra, nil, &p)
		return code, p
	}

	// The second read of a page comes from the cache: no new load, no count.
	if code, p := read("/a", "&render=http"); code != 200 || p.CachedAt != "" {
		t.Fatalf("first read: %d %+v", code, p)
	}
	before := loads.Load()
	if _, p := read("/a", "&render=http"); p.CachedAt == "" || loads.Load() != before {
		t.Fatalf("not cached: %+v", p)
	}
	read("/a", "&render=http&fresh=true") // bypasses the cache: count 2
	read("/b", "&render=http")            // count 3 = cap
	code, _ := read("/c", "&render=http")
	if code != 429 {
		t.Fatalf("over the daily cap: %d", code)
	}
	var list struct {
		Sessions []SiteSessionView `json:"sessions"`
	}
	e.do("GET", "/api/site-sessions", nil, &list)
	if s := list.Sessions[0]; s.UsedToday != 3 || s.DailyCap != 3 || !s.CustomLimits {
		t.Fatalf("counts: %+v", s)
	}

	// A security check pauses the login; reads are refused until resumed.
	e.do("PUT", "/api/site-sessions/"+domain, map[string]any{"daily_cap": 100}, nil)
	mode.Store("challenge")
	if _, p := read("/d", "&render=http"); !strings.Contains(p.Warning, "paused") {
		t.Fatalf("challenge not detected: %+v", p)
	}
	mode.Store("ok")
	if code, _ := read("/e", "&render=http"); code != 429 {
		t.Fatalf("paused login used: %d", code)
	}
	e.do("GET", "/api/site-sessions", nil, &list)
	if s := list.Sessions[0]; s.PausedUntil == "" || !strings.Contains(s.PauseReason, "unusual activity") {
		t.Fatalf("pause: %+v", s)
	}
	if code := e.do("POST", "/api/site-sessions/"+domain+"/resume", map[string]any{}, nil); code != 200 {
		t.Fatalf("resume: %d", code)
	}
	if code, _ := read("/e", "&render=http"); code != 200 {
		t.Fatalf("after resume: %d", code)
	}
	mode.Store("429")
	read("/f", "&render=http")
	e.do("GET", "/api/site-sessions", nil, &list)
	if s := list.Sessions[0]; !strings.Contains(s.PauseReason, "429") {
		t.Fatalf("429: %+v", s)
	}
	e.do("POST", "/api/site-sessions/"+domain+"/resume", map[string]any{}, nil)
	mode.Store("ok")

	// In the browser, the login keeps its profile: the site's own cookie
	// comes back on the next visit.
	if e.server.browserPath() == "" {
		t.Skip("no browser")
	}
	seenReturned.Store(false)
	read("/g", "")
	read("/h", "")
	if !seenReturned.Load() {
		t.Fatal("the browser profile did not keep the site's cookie")
	}
	// Replacing the cookies starts a new profile.
	e.do("PUT", "/api/site-sessions/"+domain, map[string]any{"cookies": cookies}, nil)
	if _, err := os.Stat(filepath.Join(e.server.BrowserProfilesDir, domain)); err == nil {
		t.Fatal("the profile was not deleted")
	}
	seenReturned.Store(false)
	read("/i", "")
	if seenReturned.Load() {
		t.Fatal("the old profile was kept after replacing the login")
	}
}
