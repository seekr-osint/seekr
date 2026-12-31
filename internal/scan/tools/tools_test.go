package tools

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/seekr-osint/seekr/internal/scan/httpx"
)

func client() *httpx.Client {
	c, _ := httpx.New(httpx.Options{})
	return c
}

func TestGitHubEmails(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/users/alice/repos", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-RateLimit-Remaining", "55")
		fmt.Fprint(w, `[{"name":"tool","full_name":"alice/tool","size":10},{"name":"fork","full_name":"alice/fork","fork":true,"size":5},{"name":"empty","full_name":"alice/empty","size":0}]`)
	})
	mux.HandleFunc("/repos/alice/tool/commits", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("author") != "alice" {
			t.Errorf("author filter missing")
		}
		fmt.Fprint(w, `[{"html_url":"u1","commit":{"author":{"name":"Alice","email":"Alice@Example.com"}}},
			{"html_url":"u2","commit":{"author":{"name":"alice","email":"alice@example.com"}}},
			{"html_url":"u3","commit":{"author":{"name":"Alice","email":"123+alice@users.noreply.github.com"}}}]`)
	})
	mux.HandleFunc("/repos/alice/fork/commits", func(w http.ResponseWriter, r *http.Request) { t.Error("forks must be skipped") })
	mux.HandleFunc("/users/alice/events/public", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[{"type":"PushEvent","repo":{"name":"bob/lib"},"payload":{"commits":[{"sha":"abc","author":{"name":"A","email":"work@corp.com"}}]}},{"type":"WatchEvent"}]`)
	})
	mux.HandleFunc("/users/ghost/repos", func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) })
	srv := httptest.NewServer(mux)
	defer srv.Close()

	g := &GitHub{HTTP: client(), API: srv.URL}
	res, err := g.Emails(context.Background(), "alice")
	if err != nil {
		t.Fatal(err)
	}
	if res.ReposScanned != 1 || len(res.Emails) != 3 || res.RateRemaining != "55" {
		t.Fatalf("unexpected: %+v", res)
	}
	if e := res.Emails[0]; e.Email != "alice@example.com" || e.Commits != 2 || len(e.Names) != 2 {
		t.Errorf("first email should be the most used non-noreply address: %+v", e)
	}
	if !res.Emails[2].Noreply {
		t.Errorf("noreply address should come last: %+v", res.Emails)
	}
	if _, err := g.Emails(context.Background(), "ghost"); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Errorf("expected not found error, got %v", err)
	}
}

func TestSearch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if r.Method != http.MethodPost || !strings.Contains(string(b), "q=seekr") {
			t.Errorf("bad request %s %s", r.Method, b)
		}
		io.WriteString(w, `<div class="result result--ad"><a class="result__a" href="https://ads">Ad</a></div>
			<div class="result"><a class="result__a" href="//duckduckgo.com/l/?uddg=https%3A%2F%2Fgithub.com%2Fseekr-osint%2Fseekr&rut=x">seekr</a>
			<a class="result__snippet">OSINT toolkit</a></div>`)
	}))
	defer srv.Close()
	out, err := (&Search{HTTP: client(), Endpoint: srv.URL}).Run(context.Background(), "seekr")
	if err != nil {
		t.Fatal(err)
	}
	res := out.Results
	if !out.Reliable || out.Fallback || len(res) != 1 || res[0].URL != "https://github.com/seekr-osint/seekr" || res[0].Snippet != "OSINT toolkit" {
		t.Fatalf("unexpected: %+v", res)
	}
}

func TestTelegram(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/s/news", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<div class="tgme_channel_info_header_title"><span>News Channel</span></div>
		<div class="tgme_channel_info_description">Line1<br/>Line2</div>
		<div class="tgme_channel_info_counter"><span class="counter_value">1.2K</span> <span class="counter_type">subscribers</span></div>
		<div class="tgme_widget_message" data-post="news/41"><div class="tgme_widget_message_text">older</div>
			<a class="tgme_widget_message_date"><time datetime="2024-01-01T10:00:00+00:00"></time></a></div>
		<div class="tgme_widget_message" data-post="news/42"><div class="tgme_widget_message_text">hello<br>world</div>
			<a class="tgme_widget_message_photo_wrap" style="width:1px;background-image:url('https://cdn/p.jpg')"></a>
			<span class="tgme_widget_message_views">99</span></div>`)
	})
	mux.HandleFunc("/private", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "user page") })
	mux.HandleFunc("/s/private", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/private", 302) })
	srv := httptest.NewServer(mux)
	defer srv.Close()

	tg := &Telegram{HTTP: client(), Base: srv.URL}
	ch, err := tg.Channel(context.Background(), "https://t.me/news", 0)
	if err != nil {
		t.Fatal(err)
	}
	if ch.Title != "News Channel" || ch.Description != "Line1\nLine2" || ch.Counters["subscribers"] != "1.2K" {
		t.Errorf("header: %+v", ch)
	}
	if len(ch.Messages) != 2 || ch.Messages[0].ID != 42 || ch.Messages[0].Text != "hello\nworld" ||
		ch.Messages[0].Photos[0] != "https://cdn/p.jpg" || ch.Before != 41 {
		t.Errorf("messages: %+v", ch)
	}
	if _, err := tg.Channel(context.Background(), "private", 0); err == nil {
		t.Error("expected error for channel without preview")
	}
	if _, ok := NormalizeChannel("@bad name"); ok {
		t.Error("invalid channel accepted")
	}
}

func TestWayback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[["timestamp","original","statuscode"],["20200101000000","http://example.com/","200"],["20230101000000","http://example.com/","200"]]`)
	}))
	defer srv.Close()
	res, err := (&Wayback{HTTP: client(), Base: srv.URL}).Snapshots(context.Background(), "example.com", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Snapshots) != 2 || res.Snapshots[0].Timestamp != "20230101000000" || !strings.HasSuffix(res.SaveURL, "/save/example.com") {
		t.Fatalf("unexpected: %+v", res)
	}
}

func TestIdentity(t *testing.T) {
	for i := 0; i < 50; i++ {
		id := NewIdentity("de", "female")
		if id.Country != "Germany" || id.Gender != "Female" || id.Age < 20 || id.Age > 45 || len(id.Password) != 20 {
			t.Fatalf("bad identity: %+v", id)
		}
		for _, u := range id.Usernames {
			for _, r := range u {
				if r > 127 || r == ' ' {
					t.Fatalf("username %q must be ASCII without spaces", u)
				}
			}
		}
	}
	if asciiFold("Müller-Groß") != "mullergross" {
		t.Errorf("asciiFold: %s", asciiFold("Müller-Groß"))
	}
}

func TestTempMail(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/domains", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[{"domain":"old.tm","isActive":false},{"domain":"mail.test","isActive":true}]`)
	})
	mux.HandleFunc("/accounts", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(201); fmt.Fprint(w, `{}`) })
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"token":"tok"}`) })
	mux.HandleFunc("/messages", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(401)
			return
		}
		fmt.Fprint(w, `{"hydra:member":[{"id":"m1","from":{"address":"a@b.c","name":"A"},"subject":"Verify","intro":"code 123"}]}`)
	})
	mux.HandleFunc("/messages/m1", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"id":"m1","from":{"address":"a@b.c"},"to":[{"address":"me@mail.test"}],"subject":"Verify","text":"code 123","html":["<b>123</b>"]}`)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	tm := &TempMail{HTTP: client(), API: srv.URL}
	mb, err := tm.Create(context.Background())
	if err != nil || !strings.HasSuffix(mb.Address, "@mail.test") || mb.Token != "tok" {
		t.Fatalf("create: %+v %v", mb, err)
	}
	msgs, err := tm.Messages(context.Background(), mb.Token)
	if err != nil || len(msgs) != 1 || msgs[0].Subject != "Verify" {
		t.Fatalf("messages: %+v %v", msgs, err)
	}
	m, err := tm.Message(context.Background(), mb.Token, "m1")
	if err != nil || m.Text != "code 123" || m.To[0] != "me@mail.test" {
		t.Fatalf("message: %+v %v", m, err)
	}
	if _, err := tm.Messages(context.Background(), "bad"); err == nil {
		t.Error("expected auth error")
	}
}

func TestSearchFallback(t *testing.T) {
	var ddgCalls, bingCalls int
	mux := http.NewServeMux()
	mux.HandleFunc("/ddg", func(w http.ResponseWriter, r *http.Request) {
		ddgCalls++
		w.WriteHeader(http.StatusAccepted) // DuckDuckGo's bot check
		io.WriteString(w, `<form id="challenge-form"></form>`)
	})
	mux.HandleFunc("/google", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `<html>Our systems have detected unusual traffic</html>`)
	})
	mux.HandleFunc("/bing", func(w http.ResponseWriter, r *http.Request) {
		bingCalls++
		// Degraded results that ignore the quotes and site: filter.
		io.WriteString(w, `<ol><li class="b_algo"><h2><a href="https://de.wikipedia.org/wiki/Mathis">Mathis – Wikipedia</a></h2>
			<div class="b_caption"><p>Mathis ist ein Vorname</p></div></li></ol>`)
	})
	mux.HandleFunc("/brave", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("q") != `"Tenkhoff" site:linkedin.com/in` {
			t.Errorf("bad brave query %s", r.URL.RawQuery)
		}
		io.WriteString(w, `<div class="snippet" data-type="web"><a href="https://de.linkedin.com/in/mathis-tenkhoff-123"><div class="title">Mathis Tenkhoff – KIT | LinkedIn</div></a></div>
			<div class="snippet" data-type="web"><a href="https://www.wikipedia.de/"><div class="title">Wikipedia</div></a></div>`)
	})
	mux.HandleFunc("/empty", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, `<html></html>`) })
	srv := httptest.NewServer(mux)
	defer srv.Close()

	engines := DefaultSearchEngines()
	for _, e := range engines {
		switch e.Name {
		case "DuckDuckGo":
			e.Endpoint = srv.URL + "/ddg"
		case "Google":
			e.Endpoint = srv.URL + "/google"
		case "Bing":
			e.Endpoint = srv.URL + "/bing"
		case "Brave":
			e.Endpoint = srv.URL + "/brave"
		default:
			e.Endpoint = srv.URL + "/missing"
		}
	}
	s := &Search{HTTP: client(), Engines: engines}
	for i := 0; i < 2; i++ {
		out, err := s.Run(context.Background(), `"Tenkhoff" site:linkedin.com/in`)
		if err != nil {
			t.Fatal(err)
		}
		if !out.Reliable || !out.Fallback || out.Engine != "Brave" || len(out.Results) != 1 ||
			out.Results[0].URL != "https://de.linkedin.com/in/mathis-tenkhoff-123" {
			t.Fatalf("unexpected: %+v", out)
		}
		st := map[string]string{}
		for _, a := range out.Attempts {
			st[a.Engine] = a.Status
		}
		if st["Bing"] != AttemptIrrelevant || st["Mojeek"] != AttemptSkipped || st["DuckDuckGo"] == AttemptOK {
			t.Errorf("attempts: %+v", out.Attempts)
		}
		if i == 0 && (st["DuckDuckGo"] != AttemptBlocked || !strings.Contains(out.Attempts[0].Error, "bot detection")) {
			t.Errorf("first DuckDuckGo attempt should be reported as blocked: %+v", out.Attempts[0])
		}
		if i == 1 && st["DuckDuckGo"] != AttemptSkipped {
			t.Errorf("DuckDuckGo should be skipped while cooling down: %+v", out.Attempts)
		}
	}
	if ddgCalls != 1 || bingCalls != 2 {
		t.Errorf("blocked engine should be skipped during cooldown: ddg=%d bing=%d", ddgCalls, bingCalls)
	}

	// Only blocked and irrelevant engines: empty and marked unreliable.
	bad := &Search{HTTP: client(), Engines: []*SearchEngine{engines[0], engines[1], engines[2]}}
	out, err := bad.Run(context.Background(), `"Tenkhoff"`)
	if err != nil || out.Reliable || len(out.Results) != 0 || !strings.Contains(out.Note, "NOT mean") {
		t.Errorf("expected unreliable empty result, got %+v %v", out, err)
	}
	// An engine that answered with no hits is a trustworthy empty result.
	empty := DefaultSearchEngines()[4]
	empty.Endpoint = srv.URL + "/empty"
	out, err = (&Search{HTTP: client(), Engines: []*SearchEngine{engines[1], empty}}).Run(context.Background(), "x")
	if err != nil || !out.Reliable || len(out.Results) != 0 {
		t.Errorf("expected reliable empty result, got %+v %v", out, err)
	}
}

func TestSearchCooldownBackoff(t *testing.T) {
	s := &Search{HTTP: client(), Engines: []*SearchEngine{}, Cooldown: time.Minute, MaxCooldown: 3 * time.Minute}
	s.init()
	for _, want := range []time.Duration{time.Minute, 2 * time.Minute, 3 * time.Minute, 3 * time.Minute} {
		s.markBlocked("x")
		if got := time.Until(s.coolingUntil("x")); got > want || got < want-5*time.Second {
			t.Errorf("cooldown %v, want %v", got, want)
		}
	}
	s.markOK("x")
	if !s.coolingUntil("x").IsZero() {
		t.Error("success should clear the cooldown")
	}
}

func TestSearchAPIEngines(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/searx/search", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("format") != "json" {
			t.Errorf("format: %s", r.URL.RawQuery)
		}
		io.WriteString(w, `{"results":[{"title":"Jane Doe","url":"https://example.com/jane","content":"About Jane Doe"}]}`)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	keys := SearchKeys{SearXNG: srv.URL + "/searx/", BraveKey: "k", GoogleKey: "g", GoogleCX: "cx"}
	if n := len(APISearchEngines(keys)); n != 3 {
		t.Fatalf("expected 3 API engines, got %d", n)
	}
	blocked := DefaultSearchEngines()[0]
	blocked.Endpoint = srv.URL + "/missing"
	s := &Search{HTTP: client(), Engines: []*SearchEngine{blocked}, Keys: func(context.Context) SearchKeys { return SearchKeys{SearXNG: keys.SearXNG} }}
	out, err := s.Run(context.Background(), `"Jane Doe"`)
	if err != nil || out.Engine != "SearXNG" || out.Fallback || len(out.Results) != 1 || out.Attempts[1].Status != AttemptSkipped {
		t.Fatalf("unexpected: %+v %v", out, err)
	}
	b, err := parseBraveAPI([]byte(`{"web":{"results":[{"title":"<strong>Jane</strong> Doe","url":"https://x.com/jane","description":"Hi &amp; <strong>bye</strong>"}]}}`))
	if err != nil || len(b) != 1 || b[0].Title != "Jane Doe" || b[0].Snippet != "Hi & bye" {
		t.Errorf("brave api: %+v %v", b, err)
	}
	g, err := parseGoogleAPI([]byte(`{"items":[{"title":"Jane","link":"https://x.com/j","snippet":"s"}]}`))
	if err != nil || len(g) != 1 || g[0].URL != "https://x.com/j" {
		t.Errorf("google api: %+v %v", g, err)
	}
}

func TestSearchRelevance(t *testing.T) {
	hit := func(title, u, snippet string) SearchResult {
		return SearchResult{Title: title, URL: u, Snippet: snippet}
	}
	cases := []struct {
		query string
		r     SearchResult
		want  bool
	}{
		{`"Mathis Tenkhoff"`, hit("Mathis – Vorname", "https://www.vorname.com/name,Mathis.html", "Bedeutung des Namens Mathis"), false},
		{`"Mathis Tenkhoff"`, hit("Profile", "https://github.com/mathis-tenkhoff", ""), true},
		{`"Mathis Tenkhoff"`, hit("Profile", "https://x.com/mathistenkhoff", ""), true},
		{`"Tenkhoff" site:linkedin.com/in`, hit("Wikipedia", "https://www.wikipedia.de/", "Tenkhoff"), false},
		{`"Tenkhoff" site:linkedin.com/in`, hit("Mathis Tenkhoff", "https://de.linkedin.com/company/x", ""), false},
		{`"Tenkhoff" site:linkedin.com/in`, hit("Mathis Tenkhoff | LinkedIn", "https://de.linkedin.com/in/abc", ""), true},
		{`"Tenkhoff" site:instagram.com OR site:x.com OR site:facebook.com`, hit("E-Zigaretten kaufen", "https://shop.example/", ""), false},
		{`"Tenkhoff" site:instagram.com OR site:x.com OR site:facebook.com`, hit("Tenkhoff (@t)", "https://www.instagram.com/t/", ""), true},
		{`"Mathis Tenkhoff" OR "M. Tenkhoff" Schule OR Universität`, hit("M. Tenkhoff, Universität", "https://kit.edu/p", ""), true},
		{`Mathis Tenkhoff KIT Karlsruhe`, hit("Karlsruhe – Wikipedia", "https://de.wikipedia.org/wiki/Karlsruhe", ""), false},
		{`Mathis Tenkhoff KIT Karlsruhe`, hit("Mathis at KIT", "https://kit.edu/m", ""), true},
		{`"Jürgen Müller"`, hit("Jurgen Muller", "https://e.com", ""), true},
		{`"Straße"`, hit("Strasse 1", "https://e.com", ""), true},
		{`filetype:pdf`, hit("anything", "https://e.com/a.pdf", ""), true},
	}
	for _, c := range cases {
		if got := ParseSearchQuery(c.query).Relevant(c.r); got != c.want {
			t.Errorf("%s / %s: got %v, want %v", c.query, c.r.URL, got, c.want)
		}
	}
}

func TestSearchParsers(t *testing.T) {
	g, err := parseGoogle([]byte(`<div><div><a href="/url?q=https://example.com/a&amp;sa=U"><h3>Example A</h3></a></div>
		<div>This is the snippet text for the first Google result on the page.</div></div>
		<a href="https://maps.google.com/x"><h3>Maps</h3></a>`))
	if err != nil || len(g) != 1 || g[0].URL != "https://example.com/a" || !strings.Contains(g[0].Snippet, "snippet text") {
		t.Errorf("google: %+v %v", g, err)
	}
	b, err := parseBrave([]byte(`<div class="snippet" data-type="web"><a href="https://example.com/b"><div class="title">Example B</div></a>
		<div class="snippet-description">Brave snippet</div></div>`))
	if err != nil || len(b) != 1 || b[0].Title != "Example B" || b[0].Snippet != "Brave snippet" {
		t.Errorf("brave: %+v %v", b, err)
	}
	m, err := parseMojeek([]byte(`<ul class="results-standard"><li><a class="title" href="https://example.com/m">Example M</a><p class="s">Mojeek snippet</p></li></ul>`))
	if err != nil || len(m) != 1 || m[0].URL != "https://example.com/m" || m[0].Snippet != "Mojeek snippet" {
		t.Errorf("mojeek: %+v %v", m, err)
	}
	l, err := parseDDGLite([]byte(`<table><tr><td><a class="result-link" href="//duckduckgo.com/l/?uddg=https%3A%2F%2Fexample.com%2Fl">Example L</a></td></tr>
		<tr><td class="result-snippet">Lite snippet</td></tr></table>`))
	if err != nil || len(l) != 1 || l[0].URL != "https://example.com/l" || l[0].Snippet != "Lite snippet" {
		t.Errorf("ddg lite: %+v %v", l, err)
	}
}

func TestSearchQuotaHook(t *testing.T) {
	var apiCalls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/searx/search" {
			apiCalls++
			io.WriteString(w, `{"results":[{"title":"Jane Doe","url":"https://example.com/jane"}]}`)
			return
		}
		io.WriteString(w, `<div class="result"><a class="result__a" href="https://example.com/ddg">Jane Doe</a></div>`)
	}))
	defer srv.Close()
	ddg := DefaultSearchEngines()[0]
	ddg.Endpoint = srv.URL + "/ddg"
	s := &Search{HTTP: client(), Engines: []*SearchEngine{ddg},
		Keys:  func(context.Context) SearchKeys { return SearchKeys{SearXNG: srv.URL + "/searx"} },
		Quota: func(context.Context, string) error { return fmt.Errorf("search limit reached") }}
	out, err := s.Run(context.Background(), `"Jane Doe"`)
	if err != nil || apiCalls != 0 || out.Engine != "DuckDuckGo" || out.Attempts[0].Status != AttemptQuota {
		t.Fatalf("quota should skip the API engine: calls=%d %+v %v", apiCalls, out, err)
	}
}
