// Package tools contains smaller investigation tools.
package tools

import (
	"context"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"sync"

	"github.com/seekr-osint/seekr/internal/scan/httpx"
)

// GitHub extracts email addresses a user committed with.
type GitHub struct {
	HTTP  *httpx.Client
	Token string
	API   string // defaults to https://api.github.com
	// MaxRepos limits how many repositories are inspected.
	MaxRepos int
}

// CommitEmail is an address found in commit metadata.
type CommitEmail struct {
	Email      string   `json:"email"`
	Names      []string `json:"names"`
	Commits    int      `json:"commits"`
	Repos      []string `json:"repos"`
	ExampleURL string   `json:"example_url"`
	// Noreply marks GitHub's privacy addresses (still useful: they contain
	// the numeric account ID).
	Noreply bool `json:"noreply"`
}

// GitHubEmailsResult is returned by Emails.
type GitHubEmailsResult struct {
	Username      string        `json:"username"`
	ReposScanned  int           `json:"repos_scanned"`
	Emails        []CommitEmail `json:"emails"`
	RateRemaining string        `json:"rate_remaining,omitempty"`
}

func (g *GitHub) api() string {
	if g.API != "" {
		return g.API
	}
	return "https://api.github.com"
}

func (g *GitHub) headers() map[string]string {
	h := map[string]string{"Accept": "application/vnd.github+json"}
	if g.Token != "" {
		h["Authorization"] = "Bearer " + g.Token
	}
	return h
}

// Emails inspects the user's own (non-fork) repositories and public events
// for commits authored by the user and collects the author email addresses.
func (g *GitHub) Emails(ctx context.Context, username string) (GitHubEmailsResult, error) {
	res := GitHubEmailsResult{Username: username, Emails: []CommitEmail{}}
	maxRepos := g.MaxRepos
	if maxRepos == 0 {
		maxRepos = 15
	}
	var repos []struct {
		Name     string `json:"name"`
		FullName string `json:"full_name"`
		Fork     bool   `json:"fork"`
		Size     int    `json:"size"`
	}
	u := fmt.Sprintf("%s/users/%s/repos?type=owner&sort=pushed&per_page=100", g.api(), url.PathEscape(username))
	resp, err := g.HTTP.GetJSON(ctx, u, g.headers(), &repos)
	if err != nil {
		if se, ok := err.(*httpx.StatusError); ok && se.Code == 404 {
			return res, fmt.Errorf("GitHub user %q not found", username)
		}
		if se, ok := err.(*httpx.StatusError); ok && (se.Code == 403 || se.Code == 429) {
			return res, fmt.Errorf("GitHub API rate limit reached; add a GitHub token in settings")
		}
		return res, err
	}
	res.RateRemaining = resp.Header.Get("X-RateLimit-Remaining")

	type found struct {
		names   map[string]bool
		commits int
		repos   map[string]bool
		example string
	}
	var mu sync.Mutex
	emails := map[string]*found{}
	add := func(email, name, repo, link string) {
		email = strings.ToLower(strings.TrimSpace(email))
		if email == "" || !strings.Contains(email, "@") {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		f := emails[email]
		if f == nil {
			f = &found{names: map[string]bool{}, repos: map[string]bool{}, example: link}
			emails[email] = f
		}
		f.commits++
		if name != "" {
			f.names[name] = true
		}
		if repo != "" {
			f.repos[repo] = true
		}
	}

	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for _, r := range repos {
		if r.Fork || r.Size == 0 {
			continue
		}
		if res.ReposScanned >= maxRepos {
			break
		}
		res.ReposScanned++
		wg.Add(1)
		go func(full string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			var commits []struct {
				HTMLURL string `json:"html_url"`
				Commit  struct {
					Author struct {
						Name  string `json:"name"`
						Email string `json:"email"`
					} `json:"author"`
				} `json:"commit"`
			}
			cu := fmt.Sprintf("%s/repos/%s/commits?per_page=100&author=%s", g.api(), full, url.QueryEscape(username))
			if _, err := g.HTTP.GetJSON(ctx, cu, g.headers(), &commits); err != nil {
				return
			}
			for _, c := range commits {
				add(c.Commit.Author.Email, c.Commit.Author.Name, full, c.HTMLURL)
			}
		}(r.FullName)
	}

	// Public push events also cover contributions to other people's repos.
	wg.Add(1)
	go func() {
		defer wg.Done()
		var events []struct {
			Type string `json:"type"`
			Repo struct {
				Name string `json:"name"`
			} `json:"repo"`
			Payload struct {
				Commits []struct {
					SHA    string `json:"sha"`
					Author struct {
						Name  string `json:"name"`
						Email string `json:"email"`
					} `json:"author"`
				} `json:"commits"`
			} `json:"payload"`
		}
		eu := fmt.Sprintf("%s/users/%s/events/public?per_page=100", g.api(), url.PathEscape(username))
		if _, err := g.HTTP.GetJSON(ctx, eu, g.headers(), &events); err != nil {
			return
		}
		for _, e := range events {
			if e.Type != "PushEvent" {
				continue
			}
			for _, c := range e.Payload.Commits {
				add(c.Author.Email, c.Author.Name, e.Repo.Name, "https://github.com/"+e.Repo.Name+"/commit/"+c.SHA)
			}
		}
	}()
	wg.Wait()

	for email, f := range emails {
		ce := CommitEmail{Email: email, Commits: f.commits, ExampleURL: f.example,
			Noreply: strings.HasSuffix(email, "@users.noreply.github.com"), Names: []string{}, Repos: []string{}}
		for n := range f.names {
			ce.Names = append(ce.Names, n)
		}
		for r := range f.repos {
			ce.Repos = append(ce.Repos, r)
		}
		sort.Strings(ce.Names)
		sort.Strings(ce.Repos)
		res.Emails = append(res.Emails, ce)
	}
	sort.Slice(res.Emails, func(i, j int) bool {
		if res.Emails[i].Noreply != res.Emails[j].Noreply {
			return !res.Emails[i].Noreply
		}
		return res.Emails[i].Commits > res.Emails[j].Commits
	})
	return res, nil
}
