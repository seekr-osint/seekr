package tools

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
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

// ErrSearchBlocked is returned by an engine that answered with a bot check,
// a consent wall or a rate limit instead of results.
var ErrSearchBlocked = errors.New("search engine blocked the request")

// SearchEngine scrapes one search engine's HTML results (no API keys).
type SearchEngine struct {
	Name string
	// Endpoint overrides the engine's default URL (used by tests).
	Endpoint string
	request  func(ctx context.Context, endpoint, query string) (*http.Request, error)
	parse    func(body []byte) ([]SearchResult, error)
	base     string
}

func (e *SearchEngine) endpoint() string {
	if e.Endpoint != "" {
		return e.Endpoint
	}
	return e.base
}

// DefaultSearchEngines returns the engines tried in order: DuckDuckGo first,
// then Google, Bing, Brave, Mojeek and DuckDuckGo Lite.
func DefaultSearchEngines() []*SearchEngine {
	return []*SearchEngine{
		{Name: "DuckDuckGo", base: "https://html.duckduckgo.com/html/", request: ddgRequest, parse: parseDDG},
		{Name: "Google", base: "https://www.google.com/search", request: getRequest("q", url.Values{"hl": {"en"}, "num": {"20"}, "gbv": {"1"}}), parse: parseGoogle},
		{Name: "Bing", base: "https://www.bing.com/search", request: getRequest("q", url.Values{"setlang": {"en"}}), parse: parseBing},
		{Name: "Brave", base: "https://search.brave.com/search", request: getRequest("q", url.Values{"source": {"web"}}), parse: parseBrave},
		{Name: "Mojeek", base: "https://www.mojeek.com/search", request: getRequest("q", nil), parse: parseMojeek},
		{Name: "DuckDuckGo Lite", base: "https://lite.duckduckgo.com/lite/", request: ddgRequest, parse: parseDDGLite},
	}
}

// Search runs a web search, falling back to the next engine when one is
// blocked, fails or finds nothing. Engines that blocked a request are skipped
// for Cooldown.
type Search struct {
	HTTP *httpx.Client
	// Engines are tried in order; nil means DefaultSearchEngines.
	Engines []*SearchEngine
	// Endpoint, if set, replaces the first engine's URL (kept for tests).
	Endpoint string
	// Cooldown is how long a blocked engine is skipped (default 10 minutes).
	Cooldown time.Duration

	once    sync.Once
	mu      sync.Mutex
	blocked map[string]time.Time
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
		s.blocked = map[string]time.Time{}
	})
}

func (s *Search) isBlocked(name string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	until, ok := s.blocked[name]
	if ok && time.Now().After(until) {
		delete(s.blocked, name)
		return false
	}
	return ok
}

func (s *Search) markBlocked(name string) {
	s.mu.Lock()
	s.blocked[name] = time.Now().Add(s.Cooldown)
	s.mu.Unlock()
}

// Run performs a web search.
func (s *Search) Run(ctx context.Context, query string) ([]SearchResult, error) {
	s.init()
	engines := make([]*SearchEngine, 0, len(s.Engines))
	var cooling []*SearchEngine
	for _, e := range s.Engines {
		if s.isBlocked(e.Name) {
			cooling = append(cooling, e)
		} else {
			engines = append(engines, e)
		}
	}
	// Engines in cooldown are a last resort rather than never tried.
	engines = append(engines, cooling...)

	var errs []string
	answered := false
	for _, e := range engines {
		if ctx.Err() != nil {
			break
		}
		res, err := s.runEngine(ctx, e, query)
		if err != nil {
			if errors.Is(err, ErrSearchBlocked) {
				s.markBlocked(e.Name)
			}
			errs = append(errs, e.Name+": "+err.Error())
			continue
		}
		answered = true
		if len(res) > 0 {
			return res, nil
		}
	}
	if answered {
		return []SearchResult{}, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return nil, fmt.Errorf("all search engines failed (%s)", strings.Join(errs, "; "))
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
	case resp.StatusCode == 429 || resp.StatusCode == 403 || resp.StatusCode == 202:
		return nil, fmt.Errorf("%w (HTTP %d)", ErrSearchBlocked, resp.StatusCode)
	case resp.StatusCode != 200:
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	if u, err := url.Parse(resp.FinalURL); err == nil &&
		(strings.Contains(u.Path, "/sorry") || strings.HasPrefix(u.Host, "consent.")) {
		return nil, fmt.Errorf("%w (bot check)", ErrSearchBlocked)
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

func getRequest(param string, extra url.Values) func(context.Context, string, string) (*http.Request, error) {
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
		return nil, ErrSearchBlocked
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
		return nil, ErrSearchBlocked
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
		return nil, ErrSearchBlocked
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
		return nil, ErrSearchBlocked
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
		return nil, ErrSearchBlocked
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
		return nil, ErrSearchBlocked
	}
	return out, nil
}
