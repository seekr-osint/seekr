package tools

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/PuerkitoBio/goquery"
	"github.com/seekr-osint/seekr/internal/scan/httpx"
)

// SearchResult is one web search hit.
type SearchResult struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Snippet string `json:"snippet"`
}

// Search queries DuckDuckGo's HTML endpoint (no API key required).
type Search struct {
	HTTP     *httpx.Client
	Endpoint string // defaults to https://html.duckduckgo.com/html/
}

// Run performs a web search.
func (s *Search) Run(ctx context.Context, query string) ([]SearchResult, error) {
	ep := s.Endpoint
	if ep == "" {
		ep = "https://html.duckduckgo.com/html/"
	}
	form := url.Values{"q": {query}, "kl": {"wt-wt"}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ep, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := s.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("search engine returned HTTP %d", resp.StatusCode)
	}
	return parseDDG(resp.Body)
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
		href := a.AttrOr("href", "")
		if u, err := url.Parse(href); err == nil {
			if real := u.Query().Get("uddg"); real != "" {
				href = real
			} else if strings.HasPrefix(href, "//") {
				href = "https:" + href
			}
		}
		if href == "" {
			return
		}
		out = append(out, SearchResult{
			Title:   strings.TrimSpace(a.Text()),
			URL:     href,
			Snippet: strings.TrimSpace(s.Find(".result__snippet").Text()),
		})
	})
	if len(out) == 0 && bytes.Contains(body, []byte("anomaly")) {
		return nil, fmt.Errorf("search engine blocked the request; try again later")
	}
	return out, nil
}
