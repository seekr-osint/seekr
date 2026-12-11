package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"strings"
	"sync"

	"github.com/seekr-osint/seekr/internal/scan/httpx"
)

// CodeHit is a public file or paste that mentions the searched term.
type CodeHit struct {
	Source  string `json:"source"` // github, grep.app, psbdmp
	Title   string `json:"title"`
	URL     string `json:"url"`
	Repo    string `json:"repo,omitempty"`
	Path    string `json:"path,omitempty"`
	Snippet string `json:"snippet,omitempty"`
	Date    string `json:"date,omitempty"`
}

// CodeSearchResult combines the sources.
type CodeSearchResult struct {
	Query  string            `json:"query"`
	Hits   []CodeHit         `json:"hits"`
	Totals map[string]int    `json:"totals"`
	Errors map[string]string `json:"errors"`
	// Skipped sources were not searched, with the reason (e.g. no token).
	Skipped map[string]string `json:"skipped"`
}

// Endpoints, replaceable in tests.
var (
	GitHubAPI  = "https://api.github.com"
	GrepAppAPI = "https://grep.app/api/search"
	PsbdmpAPI  = "https://psbdmp.ws/api/v3/search/"
)

// CodeSearch looks for an exact term (email, username, domain, phone) in
// public code on GitHub (needs a token) and grep.app, and in Pastebin
// dumps indexed by psbdmp.
func CodeSearch(ctx context.Context, hc *httpx.Client, term, githubToken string) CodeSearchResult {
	res := CodeSearchResult{Query: term, Hits: []CodeHit{}, Totals: map[string]int{}, Errors: map[string]string{}, Skipped: map[string]string{}}
	var mu sync.Mutex
	var wg sync.WaitGroup
	run := func(name string, f func() ([]CodeHit, int, error)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			hits, total, err := f()
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				res.Errors[name] = httpx.Explain(err)
				return
			}
			res.Totals[name] = total
			res.Hits = append(res.Hits, hits...)
		}()
	}
	if githubToken != "" {
		run("github", func() ([]CodeHit, int, error) { return githubCode(ctx, hc, term, githubToken) })
	} else {
		res.Skipped["github"] = "GitHub code search needs a GitHub token (Settings → General)."
	}
	run("grep.app", func() ([]CodeHit, int, error) { return grepApp(ctx, hc, term) })
	run("psbdmp", func() ([]CodeHit, int, error) { return psbdmp(ctx, hc, term) })
	wg.Wait()
	return res
}

func githubCode(ctx context.Context, hc *httpx.Client, term, token string) ([]CodeHit, int, error) {
	var r struct {
		TotalCount int `json:"total_count"`
		Items      []struct {
			Name       string `json:"name"`
			Path       string `json:"path"`
			HTMLURL    string `json:"html_url"`
			Repository struct {
				FullName string `json:"full_name"`
			} `json:"repository"`
			TextMatches []struct {
				Fragment string `json:"fragment"`
			} `json:"text_matches"`
		} `json:"items"`
	}
	q := url.QueryEscape(`"` + strings.ReplaceAll(term, `"`, "") + `"`)
	_, err := hc.GetJSON(ctx, GitHubAPI+"/search/code?per_page=30&q="+q, map[string]string{
		"Accept": "application/vnd.github.text-match+json", "Authorization": "Bearer " + token, "X-GitHub-Api-Version": "2022-11-28",
	}, &r)
	if err != nil {
		return nil, 0, err
	}
	var hits []CodeHit
	for _, it := range r.Items {
		h := CodeHit{Source: "github", Title: it.Repository.FullName + "/" + it.Path, URL: it.HTMLURL, Repo: it.Repository.FullName, Path: it.Path}
		if len(it.TextMatches) > 0 {
			h.Snippet = trimSnippet(it.TextMatches[0].Fragment, term)
		}
		hits = append(hits, h)
	}
	return hits, r.TotalCount, nil
}

var tagRe = regexp.MustCompile(`<[^>]+>`)

func grepApp(ctx context.Context, hc *httpx.Client, term string) ([]CodeHit, int, error) {
	var r struct {
		Hits struct {
			Total int `json:"total"`
			Hits  []struct {
				Repo struct {
					Raw string `json:"raw"`
				} `json:"repo"`
				Branch struct {
					Raw string `json:"raw"`
				} `json:"branch"`
				Path struct {
					Raw string `json:"raw"`
				} `json:"path"`
				Content struct {
					Snippet string `json:"snippet"`
				} `json:"content"`
			} `json:"hits"`
		} `json:"hits"`
	}
	if _, err := hc.GetJSON(ctx, GrepAppAPI+"?q="+url.QueryEscape(term), nil, &r); err != nil {
		return nil, 0, err
	}
	var hits []CodeHit
	for _, h := range r.Hits.Hits {
		if h.Repo.Raw == "" || h.Path.Raw == "" {
			continue
		}
		branch := h.Branch.Raw
		if branch == "" {
			branch = "HEAD"
		}
		// Snippets are HTML tables with one row per line.
		text := strings.NewReplacer("</tr>", "\n", "<br>", "\n").Replace(h.Content.Snippet)
		text = html.UnescapeString(tagRe.ReplaceAllString(text, ""))
		hits = append(hits, CodeHit{
			Source: "grep.app", Title: h.Repo.Raw + "/" + h.Path.Raw, Repo: h.Repo.Raw, Path: h.Path.Raw,
			URL:     "https://github.com/" + h.Repo.Raw + "/blob/" + url.PathEscape(branch) + "/" + h.Path.Raw,
			Snippet: trimSnippet(text, term),
		})
	}
	return hits, r.Hits.Total, nil
}

func psbdmp(ctx context.Context, hc *httpx.Client, term string) ([]CodeHit, int, error) {
	resp, err := hc.Get(ctx, PsbdmpAPI+url.PathEscape(term), map[string]string{"Accept": "application/json"})
	if err != nil {
		return nil, 0, err
	}
	if resp.StatusCode != 200 {
		return nil, 0, &httpx.StatusError{Code: resp.StatusCode, URL: PsbdmpAPI}
	}
	var list []struct {
		ID   string `json:"id"`
		Tags string `json:"tags"`
		Time string `json:"time"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(resp.Body, &list); err != nil {
		// Some versions wrap the list: {"data": [...]}.
		var wrapped struct {
			Data json.RawMessage `json:"data"`
		}
		if json.Unmarshal(resp.Body, &wrapped) != nil || json.Unmarshal(wrapped.Data, &list) != nil {
			return nil, 0, fmt.Errorf("unexpected psbdmp response")
		}
	}
	var hits []CodeHit
	for _, p := range list {
		if p.ID == "" {
			continue
		}
		h := CodeHit{Source: "psbdmp", Title: "Pastebin " + p.ID, URL: "https://pastebin.com/" + url.PathEscape(p.ID), Date: p.Time}
		if p.Text != "" {
			h.Snippet = trimSnippet(p.Text, term)
		} else if p.Tags != "" {
			h.Snippet = "Tags: " + p.Tags
		}
		hits = append(hits, h)
		if len(hits) >= 50 {
			break
		}
	}
	return hits, len(list), nil
}

// trimSnippet keeps a few lines around the first mention of term.
func trimSnippet(s, term string) string {
	lines := strings.Split(strings.ReplaceAll(s, "\r", ""), "\n")
	at := 0
	lt := strings.ToLower(term)
	for i, l := range lines {
		if strings.Contains(strings.ToLower(l), lt) {
			at = i
			break
		}
	}
	from, to := max(0, at-2), min(len(lines), at+3)
	out := strings.TrimSpace(strings.Join(lines[from:to], "\n"))
	if len(out) > 600 {
		out = out[:600] + "…"
	}
	return out
}
