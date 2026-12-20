package tools

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/PuerkitoBio/goquery"
	"github.com/seekr-osint/seekr/internal/scan/httpx"
)

// SearchResult is one web search hit.
type SearchResult struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Snippet string `json:"snippet"`
	Engine  string `json:"engine,omitempty"`
}

// Attempt statuses reported in SearchAttempt.Status.
const (
	AttemptOK         = "ok"         // relevant results returned
	AttemptNoResults  = "no_results" // the engine answered and found nothing
	AttemptIrrelevant = "irrelevant" // results, but none matched the query's phrases or site: filters
	AttemptBlocked    = "blocked"    // bot check, consent wall or rate limit
	AttemptError      = "error"      // network error, bad key, unexpected status
	AttemptSkipped    = "skipped"    // not tried: cooling down after a block, or an earlier engine answered
	AttemptQuota      = "quota"      // not tried: the engine's search limit for the period is used up
)

// SearchAttempt reports what one engine did for a query.
type SearchAttempt struct {
	Engine   string `json:"engine"`
	Status   string `json:"status"`
	Results  int    `json:"results,omitempty"`  // hits the engine returned
	Relevant int    `json:"relevant,omitempty"` // hits that passed the relevance check
	Error    string `json:"error,omitempty"`
}

// SearchResponse is the outcome of Search.Run.
type SearchResponse struct {
	Query   string         `json:"query"`
	Results []SearchResult `json:"results"`
	// Engine produced Results; empty when nothing relevant was found.
	Engine string `json:"engine,omitempty"`
	// Fallback is true when Engine is not the first engine in the chain.
	Fallback bool `json:"fallback"`
	// Reliable is false when no engine gave a trustworthy answer: every
	// engine was blocked, failed or returned only irrelevant hits. An empty,
	// unreliable result does not mean that nothing exists.
	Reliable bool            `json:"reliable"`
	Note     string          `json:"note,omitempty"`
	Attempts []SearchAttempt `json:"attempts"`
}

// ErrSearchBlocked is returned by an engine that answered with a bot check,
// a consent wall or a rate limit instead of results.
var ErrSearchBlocked = errors.New("refused (likely bot detection)")

// SearchKeys configures the optional API-based engines. Each one is used
// only when its fields are set.
type SearchKeys struct {
	SearXNG   string // base URL of a SearXNG instance with the JSON format enabled
	BraveKey  string // Brave Search API subscription token
	GoogleKey string // Google Programmable Search (Custom Search JSON API) key
	GoogleCX  string // Programmable Search engine ID
}

// SearchEngine is one search backend.
type SearchEngine struct {
	Name string
	// Endpoint overrides the engine's default URL (used by tests).
	Endpoint string
	// API engines use an official API, respect operators and are never
	// put in cooldown for a bad key.
	API     bool
	request func(ctx context.Context, endpoint, query string) (*http.Request, error)
	parse   func(body []byte) ([]SearchResult, error)
	base    string
}

func (e *SearchEngine) endpoint() string {
	if e.Endpoint != "" {
		return e.Endpoint
	}
	return e.base
}

// DefaultSearchEngines returns the scraped engines tried in order:
// DuckDuckGo, Google, Bing, Brave, Mojeek and DuckDuckGo Lite.
func DefaultSearchEngines() []*SearchEngine {
	return []*SearchEngine{
		{Name: "DuckDuckGo", base: "https://html.duckduckgo.com/html/", request: ddgRequest, parse: parseDDG},
		{Name: "Google", base: "https://www.google.com/search", request: getRequest("q", url.Values{"hl": {"en"}, "num": {"20"}, "gbv": {"1"}}, nil), parse: parseGoogle},
		{Name: "Bing", base: "https://www.bing.com/search", request: getRequest("q", url.Values{"setlang": {"en"}}, nil), parse: parseBing},
		{Name: "Brave", base: "https://search.brave.com/search", request: getRequest("q", url.Values{"source": {"web"}}, nil), parse: parseBrave},
		{Name: "Mojeek", base: "https://www.mojeek.com/search", request: getRequest("q", nil, nil), parse: parseMojeek},
		{Name: "DuckDuckGo Lite", base: "https://lite.duckduckgo.com/lite/", request: ddgRequest, parse: parseDDGLite},
	}
}

// APISearchEngines returns the API-based engines that keys configures, in
// the order they are tried: SearXNG, Brave Search API, Google Programmable
// Search.
func APISearchEngines(k SearchKeys) []*SearchEngine {
	var out []*SearchEngine
	if base := strings.TrimRight(strings.TrimSpace(k.SearXNG), "/"); base != "" {
		out = append(out, &SearchEngine{Name: "SearXNG", API: true, base: base + "/search",
			request: getRequest("q", url.Values{"format": {"json"}}, map[string]string{"Accept": "application/json"}), parse: parseSearXNG})
	}
	if k.BraveKey != "" {
		out = append(out, &SearchEngine{Name: "Brave API", API: true, base: "https://api.search.brave.com/res/v1/web/search",
			request: getRequest("q", url.Values{"count": {"20"}}, map[string]string{"Accept": "application/json", "X-Subscription-Token": k.BraveKey}), parse: parseBraveAPI})
	}
	if k.GoogleKey != "" && k.GoogleCX != "" {
		out = append(out, &SearchEngine{Name: "Google API", API: true, base: "https://www.googleapis.com/customsearch/v1",
			request: getRequest("q", url.Values{"key": {k.GoogleKey}, "cx": {k.GoogleCX}, "num": {"10"}}, map[string]string{"Accept": "application/json"}), parse: parseGoogleAPI})
	}
	return out
}

// Search runs a web search. API engines (when configured) go first, then the
// scraped engines. It moves on when an engine is blocked, fails, finds
// nothing, or returns only hits that do not match the query's quoted phrases
// or site: filters. An engine that blocked a request is skipped for Cooldown,
// doubling on each further block up to MaxCooldown.
type Search struct {
	HTTP *httpx.Client
	// Engines are the scraped engines; nil means DefaultSearchEngines.
	Engines []*SearchEngine
	// Keys returns the API keys to use; may be nil.
	Keys func(ctx context.Context) SearchKeys
	// Quota, if set, is called before each request to an API engine. It
	// counts the request and returns an error when the engine's limit is
	// used up, in which case the engine is not called.
	Quota func(ctx context.Context, engine string) error
	// Endpoint, if set, replaces the first scraped engine's URL (for tests).
	Endpoint string
	// Cooldown after the first block (default 10 minutes); MaxCooldown caps
	// the doubling (default 2 hours).
	Cooldown    time.Duration
	MaxCooldown time.Duration

	once    sync.Once
	mu      sync.Mutex
	blocked map[string]cooldown
}

type cooldown struct {
	until   time.Time
	strikes int
}

func (s *Search) init() {
	s.once.Do(func() {
		if s.Engines == nil {
			s.Engines = DefaultSearchEngines()
		}
		if s.Endpoint != "" && len(s.Engines) > 0 {
			s.Engines[0].Endpoint = s.Endpoint
		}
		if s.Cooldown == 0 {
			s.Cooldown = 10 * time.Minute
		}
		if s.MaxCooldown == 0 {
			s.MaxCooldown = 2 * time.Hour
		}
		s.blocked = map[string]cooldown{}
	})
}

// coolingUntil returns when name's cooldown ends, or the zero time.
func (s *Search) coolingUntil(name string) time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c, ok := s.blocked[name]; ok && time.Now().Before(c.until) {
		return c.until
	}
	return time.Time{}
}

func (s *Search) markBlocked(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.blocked[name]
	d := s.Cooldown << min(c.strikes, 10)
	if d > s.MaxCooldown || d <= 0 {
		d = s.MaxCooldown
	}
	s.blocked[name] = cooldown{until: time.Now().Add(d), strikes: c.strikes + 1}
}

func (s *Search) markOK(name string) {
	s.mu.Lock()
	delete(s.blocked, name)
	s.mu.Unlock()
}

// Run performs a web search. It returns an error only when ctx ends; engine
// failures are reported in the response's Attempts.
func (s *Search) Run(ctx context.Context, query string) (*SearchResponse, error) {
	s.init()
	var engines []*SearchEngine
	if s.Keys != nil {
		engines = APISearchEngines(s.Keys(ctx))
	}
	engines = append(engines, s.Engines...)
	pq := ParseSearchQuery(query)
	resp := &SearchResponse{Query: query, Results: []SearchResult{}}

	type slot struct {
		e     *SearchEngine
		until time.Time
	}
	ready, cooling := []slot{}, []slot{}
	for _, e := range engines {
		if until := s.coolingUntil(e.Name); !until.IsZero() {
			cooling = append(cooling, slot{e, until})
		} else {
			ready = append(ready, slot{e, time.Time{}})
		}
	}
	// Engines in cooldown are a last resort, tried only if nothing else answered.
	order := append(ready, cooling...)
	attempts := make([]SearchAttempt, len(order))
	answeredEmpty := false
	done := false
	for i, sl := range order {
		a := &attempts[i]
		a.Engine = sl.e.Name
		if done {
			a.Status = AttemptSkipped
			if !sl.until.IsZero() {
				a.Error = "cooling down after a block until " + sl.until.Format(time.RFC3339)
			}
			continue
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if sl.e.API && s.Quota != nil {
			if err := s.Quota(ctx, sl.e.Name); err != nil {
				a.Status, a.Error = AttemptQuota, err.Error()
				continue
			}
		}
		res, err := s.runEngine(ctx, sl.e, query)
		switch {
		case errors.Is(err, ErrSearchBlocked):
			s.markBlocked(sl.e.Name)
			a.Status, a.Error = AttemptBlocked, err.Error()
			continue
		case err != nil:
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			a.Status, a.Error = AttemptError, err.Error()
			continue
		}
		s.markOK(sl.e.Name)
		a.Results = len(res)
		if len(res) == 0 {
			a.Status = AttemptNoResults
			answeredEmpty = true
			continue
		}
		rel := pq.Filter(res)
		a.Relevant = len(rel)
		if len(rel) == 0 {
			a.Status = AttemptIrrelevant
			a.Error = "no hit contains " + pq.Describe()
			continue
		}
		a.Status = AttemptOK
		resp.Results, resp.Engine, resp.Reliable = rel, sl.e.Name, true
		resp.Fallback = sl.e != engines[0]
		if len(rel) < len(res) {
			resp.Note = fmt.Sprintf("%d of %d hits from %s were dropped because they do not contain %s.", len(res)-len(rel), len(res), sl.e.Name, pq.Describe())
		}
		done = true
	}
	resp.Attempts = attempts
	if !done {
		if answeredEmpty {
			// An engine answered with no hits at all: a real empty result.
			resp.Reliable = true
			resp.Note = "No results. Engines that answered found nothing; others are listed in attempts."
		} else {
			resp.Note = "No trustworthy answer: every engine was blocked, failed or returned only unrelated hits. " +
				"This does NOT mean that nothing exists; try again later, set a proxy, or configure an API engine (SearXNG, Brave Search API or Google Programmable Search) in Settings."
		}
	}
	return resp, nil
}

func (s *Search) runEngine(ctx context.Context, e *SearchEngine, query string) ([]SearchResult, error) {
	req, err := e.request(ctx, e.endpoint(), query)
	if err != nil {
		return nil, err
	}
	resp, err := s.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	switch {
	case e.API && (resp.StatusCode == 401 || resp.StatusCode == 403):
		return nil, fmt.Errorf("API key rejected (HTTP %d)", resp.StatusCode)
	case resp.StatusCode == 429:
		return nil, fmt.Errorf("%w: rate limited (HTTP 429)", ErrSearchBlocked)
	case !e.API && (resp.StatusCode == 202 || resp.StatusCode == 403 || resp.StatusCode == 503):
		return nil, fmt.Errorf("%w: HTTP %d", ErrSearchBlocked, resp.StatusCode)
	case resp.StatusCode != 200:
		return nil, fmt.Errorf("unexpected HTTP %d", resp.StatusCode)
	}
	if u, err := url.Parse(resp.FinalURL); err == nil &&
		(strings.Contains(u.Path, "/sorry") || strings.HasPrefix(u.Host, "consent.")) {
		return nil, fmt.Errorf("%w: redirected to a bot check", ErrSearchBlocked)
	}
	res, err := e.parse(resp.Body)
	if err != nil {
		return nil, err
	}
	res = dedupeResults(res)
	for i := range res {
		res[i].Engine = e.Name
	}
	return res, nil
}

func dedupeResults(in []SearchResult) []SearchResult {
	seen := map[string]bool{}
	out := in[:0]
	for _, r := range in {
		if r.URL == "" || seen[r.URL] {
			continue
		}
		u, err := url.Parse(r.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			continue
		}
		seen[r.URL] = true
		r.Title = collapseSpace(r.Title)
		r.Snippet = collapseSpace(r.Snippet)
		if r.Title == "" {
			r.Title = r.URL
		}
		out = append(out, r)
	}
	return out
}

func collapseSpace(s string) string { return strings.Join(strings.Fields(s), " ") }

func ddgRequest(ctx context.Context, ep, query string) (*http.Request, error) {
	form := url.Values{"q": {query}, "kl": {"wt-wt"}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ep, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return req, nil
}

func getRequest(param string, extra url.Values, headers map[string]string) func(context.Context, string, string) (*http.Request, error) {
	return func(ctx context.Context, ep, query string) (*http.Request, error) {
		u, err := url.Parse(ep)
		if err != nil {
			return nil, err
		}
		v := u.Query()
		for k, vs := range extra {
			v[k] = vs
		}
		v.Set(param, query)
		u.RawQuery = v.Encode()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "text/html,application/xhtml+xml")
		req.Header.Set("Accept-Language", "en-US,en;q=0.8")
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		return req, nil
	}
}

func parseDDG(body []byte) ([]SearchResult, error) {
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	out := []SearchResult{}
	doc.Find(".result").Each(func(_ int, s *goquery.Selection) {
		if s.HasClass("result--ad") {
			return
		}
		a := s.Find("a.result__a").First()
		out = append(out, SearchResult{
			Title:   a.Text(),
			URL:     unwrapDDG(a.AttrOr("href", "")),
			Snippet: s.Find(".result__snippet").Text(),
		})
	})
	if len(out) == 0 && (bytes.Contains(body, []byte("anomaly")) || bytes.Contains(body, []byte("challenge-form"))) {
		return nil, fmt.Errorf("%w: bot check page", ErrSearchBlocked)
	}
	return out, nil
}

func parseDDGLite(body []byte) ([]SearchResult, error) {
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	out := []SearchResult{}
	doc.Find("a.result-link").Each(func(_ int, a *goquery.Selection) {
		r := SearchResult{Title: a.Text(), URL: unwrapDDG(a.AttrOr("href", ""))}
		// The snippet is in a later table row of the same result.
		row := a.Closest("tr")
		for n := row.Next(); n.Length() > 0; n = n.Next() {
			if n.Find("a.result-link").Length() > 0 {
				break
			}
			if sn := n.Find(".result-snippet"); sn.Length() > 0 {
				r.Snippet = sn.Text()
				break
			}
		}
		out = append(out, r)
	})
	if len(out) == 0 && (bytes.Contains(body, []byte("anomaly")) || bytes.Contains(body, []byte("challenge-form"))) {
		return nil, fmt.Errorf("%w: bot check page", ErrSearchBlocked)
	}
	return out, nil
}

func unwrapDDG(href string) string {
	if u, err := url.Parse(href); err == nil {
		if real := u.Query().Get("uddg"); real != "" {
			return real
		}
	}
	if strings.HasPrefix(href, "//") {
		return "https:" + href
	}
	return href
}

func parseGoogle(body []byte) ([]SearchResult, error) {
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	out := []SearchResult{}
	doc.Find("a[href]").Each(func(_ int, a *goquery.Selection) {
		h3 := a.Find("h3")
		if h3.Length() == 0 {
			return
		}
		href := a.AttrOr("href", "")
		if strings.HasPrefix(href, "/url?") {
			if u, err := url.Parse(href); err == nil {
				href = u.Query().Get("q")
				if href == "" {
					href = u.Query().Get("url")
				}
			}
		}
		if strings.Contains(href, "google.com/") && !strings.Contains(href, "sites.google.com") &&
			!strings.Contains(href, "docs.google.com") {
			return
		}
		// The snippet sits in the result block a few levels up.
		var snippet string
		block := a.Parent()
		for i := 0; i < 4 && block.Length() > 0; i++ {
			if t := strings.TrimSpace(block.Text()); len(t) > len(h3.Text())+40 {
				snippet = strings.TrimSpace(strings.Replace(t, a.Text(), "", 1))
				break
			}
			block = block.Parent()
		}
		if len(snippet) > 400 {
			snippet = snippet[:400]
		}
		out = append(out, SearchResult{Title: h3.Text(), URL: href, Snippet: snippet})
	})
	if len(out) == 0 && (bytes.Contains(body, []byte("unusual traffic")) || bytes.Contains(body, []byte("captcha")) ||
		bytes.Contains(body, []byte("enablejs")) || bytes.Contains(body, []byte("consent.google"))) {
		return nil, fmt.Errorf("%w: bot check page", ErrSearchBlocked)
	}
	return out, nil
}

func parseBing(body []byte) ([]SearchResult, error) {
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	out := []SearchResult{}
	doc.Find("li.b_algo").Each(func(_ int, s *goquery.Selection) {
		a := s.Find("h2 a").First()
		snippet := s.Find(".b_caption p").First().Text()
		if snippet == "" {
			snippet = s.Find("p").First().Text()
		}
		out = append(out, SearchResult{Title: a.Text(), URL: unwrapBing(a.AttrOr("href", "")), Snippet: snippet})
	})
	if len(out) == 0 && (bytes.Contains(body, []byte("b_captcha")) || bytes.Contains(body, []byte("challenge"))) {
		return nil, fmt.Errorf("%w: bot check page", ErrSearchBlocked)
	}
	return out, nil
}

// unwrapBing decodes Bing's click-tracking links (/ck/a?...&u=a1<base64>).
func unwrapBing(href string) string {
	u, err := url.Parse(href)
	if err != nil || !strings.Contains(u.Path, "/ck/a") {
		return href
	}
	enc := u.Query().Get("u")
	if !strings.HasPrefix(enc, "a1") {
		return href
	}
	dec, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(enc[2:], "="))
	if err != nil {
		return href
	}
	return string(dec)
}

func parseBrave(body []byte) ([]SearchResult, error) {
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	out := []SearchResult{}
	doc.Find(`div.snippet[data-type="web"]`).Each(func(_ int, s *goquery.Selection) {
		a := s.Find("a[href]").First()
		title := s.Find(".title, .snippet-title").First().Text()
		if title == "" {
			title = a.Text()
		}
		snippet := s.Find(".snippet-description, .generic-snippet .content, .description").First().Text()
		out = append(out, SearchResult{Title: title, URL: a.AttrOr("href", ""), Snippet: snippet})
	})
	if len(out) == 0 && (bytes.Contains(body, []byte("captcha")) || bytes.Contains(body, []byte("rate limit"))) {
		return nil, fmt.Errorf("%w: bot check page", ErrSearchBlocked)
	}
	return out, nil
}

func parseMojeek(body []byte) ([]SearchResult, error) {
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	out := []SearchResult{}
	doc.Find("ul.results-standard > li").Each(func(_ int, s *goquery.Selection) {
		a := s.Find("a.title").First()
		if a.Length() == 0 {
			a = s.Find("h2 a").First()
		}
		out = append(out, SearchResult{Title: a.Text(), URL: a.AttrOr("href", ""), Snippet: s.Find("p.s").First().Text()})
	})
	if len(out) == 0 && (bytes.Contains(body, []byte("automated queries")) || bytes.Contains(body, []byte("captcha"))) {
		return nil, fmt.Errorf("%w: bot check page", ErrSearchBlocked)
	}
	return out, nil
}

func parseSearXNG(body []byte) ([]SearchResult, error) {
	var r struct {
		Results []struct{ Title, URL, Content string } `json:"results"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, fmt.Errorf("not JSON; enable the json format in the instance's settings.yml (%v)", err)
	}
	out := make([]SearchResult, 0, len(r.Results))
	for _, x := range r.Results {
		out = append(out, SearchResult{Title: x.Title, URL: x.URL, Snippet: x.Content})
	}
	return out, nil
}

func parseBraveAPI(body []byte) ([]SearchResult, error) {
	var r struct {
		Web struct {
			Results []struct{ Title, URL, Description string } `json:"results"`
		} `json:"web"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, err
	}
	out := make([]SearchResult, 0, len(r.Web.Results))
	for _, x := range r.Web.Results {
		out = append(out, SearchResult{Title: stripTags(x.Title), URL: x.URL, Snippet: stripTags(x.Description)})
	}
	return out, nil
}

func parseGoogleAPI(body []byte) ([]SearchResult, error) {
	var r struct {
		Items []struct{ Title, Link, Snippet string } `json:"items"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, err
	}
	out := make([]SearchResult, 0, len(r.Items))
	for _, x := range r.Items {
		out = append(out, SearchResult{Title: x.Title, URL: x.Link, Snippet: x.Snippet})
	}
	return out, nil
}

func stripTags(s string) string {
	if !strings.Contains(s, "<") {
		return html.UnescapeString(s)
	}
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(s))
	if err != nil {
		return s
	}
	return doc.Text()
}
