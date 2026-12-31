package tools

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/url"
	"path"
	"sort"
	"strings"
	"sync"

	"github.com/seekr-osint/seekr/internal/scan/httpx"
)

// DotfilesScanner looks through a GitHub user's public "dotfiles"
// repositories for things that should not be committed in the open:
// private keys, API tokens, cloud credentials and other secrets, plus
// personal data such as email addresses. It is the "scan dotfiles for
// stupidity" check from issue #94.
type DotfilesScanner struct {
	HTTP  *httpx.Client
	Token string
	API   string // defaults to https://api.github.com
	// MaxRepos limits how many dotfiles repositories are inspected.
	MaxRepos int
	// MaxFiles limits how many files are read across all repositories.
	MaxFiles int
	// MaxFileBytes skips files larger than this many bytes.
	MaxFileBytes int
}

// DotfileFinding is one risky thing found in one file.
type DotfileFinding struct {
	Repo     string `json:"repo"`
	Path     string `json:"path"`
	URL      string `json:"url"`
	Rule     string `json:"rule"`
	Severity string `json:"severity"` // high, medium, low
	Line     int    `json:"line"`
	Match    string `json:"match"` // redacted for secrets, for display
	Value    string `json:"value"` // raw matched text, for saving as evidence
}

// DotfilesResult is returned by Scan.
type DotfilesResult struct {
	Username      string           `json:"username"`
	Repos         []string         `json:"repos"` // dotfiles repos that were inspected
	ReposScanned  int              `json:"repos_scanned"`
	FilesScanned  int              `json:"files_scanned"`
	Findings      []DotfileFinding `json:"findings"`
	Counts        map[string]int   `json:"counts"` // findings by severity
	RateRemaining string           `json:"rate_remaining,omitempty"`
	Errors        []string         `json:"errors,omitempty"`
}

const (
	defaultDotfilesRepos = 10
	defaultDotfilesFiles = 60
	defaultDotfileBytes  = 512 << 10 // 512 KiB
	maxDotfileFindings   = 1000
)

func (d *DotfilesScanner) api() string {
	if d.API != "" {
		return d.API
	}
	return "https://api.github.com"
}

func (d *DotfilesScanner) headers() map[string]string {
	h := map[string]string{"Accept": "application/vnd.github+json", "X-GitHub-Api-Version": "2022-11-28"}
	if d.Token != "" {
		h["Authorization"] = "Bearer " + d.Token
	}
	return h
}

type dotfileRepo struct {
	Name          string   `json:"name"`
	FullName      string   `json:"full_name"`
	Fork          bool     `json:"fork"`
	Size          int      `json:"size"`
	Description   string   `json:"description"`
	Topics        []string `json:"topics"`
	DefaultBranch string   `json:"default_branch"`
}

// Scan finds the user's dotfiles repositories and reports the secrets and
// personal data committed in them.
func (d *DotfilesScanner) Scan(ctx context.Context, username string) (DotfilesResult, error) {
	username = strings.TrimPrefix(strings.TrimSpace(username), "@")
	res := DotfilesResult{Username: username, Repos: []string{}, Findings: []DotfileFinding{}, Counts: map[string]int{}}
	if username == "" {
		return res, fmt.Errorf("username is required")
	}

	maxRepos := d.MaxRepos
	if maxRepos <= 0 {
		maxRepos = defaultDotfilesRepos
	}
	maxFiles := d.MaxFiles
	if maxFiles <= 0 {
		maxFiles = defaultDotfilesFiles
	}
	maxBytes := d.MaxFileBytes
	if maxBytes <= 0 {
		maxBytes = defaultDotfileBytes
	}

	var repos []dotfileRepo
	u := fmt.Sprintf("%s/users/%s/repos?type=owner&sort=pushed&per_page=100", d.api(), url.PathEscape(username))
	resp, err := d.HTTP.GetJSON(ctx, u, d.headers(), &repos)
	if err != nil {
		if se, ok := err.(*httpx.StatusError); ok {
			switch se.Code {
			case 404:
				return res, fmt.Errorf("GitHub user %q not found", username)
			case 403, 429:
				return res, fmt.Errorf("GitHub API rate limit reached; add a GitHub token in settings")
			}
		}
		return res, err
	}
	res.RateRemaining = resp.Header.Get("X-RateLimit-Remaining")

	var selected []dotfileRepo
	for _, r := range repos {
		if r.Fork || r.Size == 0 {
			continue
		}
		if isDotfilesRepo(r.Name, r.Description, r.Topics) {
			selected = append(selected, r)
			res.Repos = append(res.Repos, r.FullName)
		}
		if len(selected) >= maxRepos {
			break
		}
	}
	if len(selected) == 0 {
		return res, nil
	}

	// Collect candidate files across all selected repositories, then read the
	// highest-signal ones up to the file budget.
	type candidate struct {
		repo   dotfileRepo
		path   string
		sha    string
		weight int
	}
	var candidates []candidate
	for _, r := range selected {
		branch := r.DefaultBranch
		if branch == "" {
			branch = "HEAD"
		}
		var tree struct {
			Truncated bool `json:"truncated"`
			Tree      []struct {
				Path string `json:"path"`
				Type string `json:"type"`
				SHA  string `json:"sha"`
				Size int    `json:"size"`
			} `json:"tree"`
		}
		tu := fmt.Sprintf("%s/repos/%s/git/trees/%s?recursive=1", d.api(), r.FullName, url.PathEscape(branch))
		if _, err := d.HTTP.GetJSON(ctx, tu, d.headers(), &tree); err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("%s: %s", r.FullName, httpx.Explain(err)))
			continue
		}
		for _, e := range tree.Tree {
			if e.Type != "blob" || e.Size == 0 || e.Size > maxBytes {
				continue
			}
			if w := fileWeight(e.Path); w > 0 {
				candidates = append(candidates, candidate{repo: r, path: e.Path, sha: e.SHA, weight: w})
			}
		}
	}

	sort.SliceStable(candidates, func(i, j int) bool { return candidates[i].weight > candidates[j].weight })
	if len(candidates) > maxFiles {
		candidates = candidates[:maxFiles]
	}

	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for _, c := range candidates {
		wg.Add(1)
		go func(c candidate) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			content, ok := d.blob(ctx, c.repo.FullName, c.sha)
			if !ok || strings.IndexByte(content, 0) >= 0 { // skip binary
				return
			}
			mu.Lock()
			res.FilesScanned++
			mu.Unlock()

			matches := ScanSecrets(content)
			if len(matches) == 0 {
				return
			}
			branch := c.repo.DefaultBranch
			if branch == "" {
				branch = "HEAD"
			}
			base := "https://github.com/" + c.repo.FullName + "/blob/" + url.PathEscape(branch) + "/" + c.path

			mu.Lock()
			for _, m := range matches {
				res.Findings = append(res.Findings, DotfileFinding{
					Repo: c.repo.FullName, Path: c.path, URL: fmt.Sprintf("%s#L%d", base, m.Line),
					Rule: m.Rule, Severity: m.Severity, Line: m.Line, Match: m.Match, Value: m.Value,
				})
			}
			mu.Unlock()
		}(c)
	}
	wg.Wait()

	severityRank := map[string]int{"high": 0, "medium": 1, "low": 2}
	sort.SliceStable(res.Findings, func(i, j int) bool {
		a, b := res.Findings[i], res.Findings[j]
		if severityRank[a.Severity] != severityRank[b.Severity] {
			return severityRank[a.Severity] < severityRank[b.Severity]
		}
		if a.Repo != b.Repo {
			return a.Repo < b.Repo
		}
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		return a.Line < b.Line
	})
	if len(res.Findings) > maxDotfileFindings {
		res.Findings = res.Findings[:maxDotfileFindings]
	}
	for _, f := range res.Findings {
		res.Counts[f.Severity]++
	}
	res.ReposScanned = len(selected)
	return res, nil
}

// blob fetches and decodes the content of a git blob. ok is false on any
// error so one unreadable file does not fail the whole scan.
func (d *DotfilesScanner) blob(ctx context.Context, fullName, sha string) (string, bool) {
	var b struct {
		Content  string `json:"content"`
		Encoding string `json:"encoding"`
	}
	bu := fmt.Sprintf("%s/repos/%s/git/blobs/%s", d.api(), fullName, url.PathEscape(sha))
	if _, err := d.HTTP.GetJSON(ctx, bu, d.headers(), &b); err != nil {
		return "", false
	}
	if b.Encoding != "base64" {
		return b.Content, b.Content != ""
	}
	raw := strings.NewReplacer("\n", "", "\r", "", " ", "").Replace(b.Content)
	dec, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		return "", false
	}
	return string(dec), true
}

var dotfilesRepoNames = map[string]bool{
	"dotfiles": true, "dotfile": true, "dots": true, "dot": true,
	".dotfiles": true, ".files": true, "nixfiles": true,
	"nix-config": true, "nixos-config": true, "nixos-dotfiles": true,
}

// isDotfilesRepo decides whether a repository looks like a personal
// configuration ("dotfiles") repository, from its name, topics and
// description.
func isDotfilesRepo(name, description string, topics []string) bool {
	n := strings.ToLower(name)
	if dotfilesRepoNames[n] || dotfilesRepoNames[strings.TrimPrefix(n, ".")] {
		return true
	}
	if strings.Contains(n, "dotfile") {
		return true
	}
	for _, t := range topics {
		if strings.Contains(strings.ToLower(t), "dotfile") {
			return true
		}
	}
	return strings.Contains(strings.ToLower(description), "dotfile")
}

// fileWeight ranks how likely a file is to hold a committed secret. 0 means
// the file is skipped (binary or clearly uninteresting).
func fileWeight(p string) int {
	lp := strings.ToLower(p)
	base := strings.ToLower(path.Base(p))
	switch {
	case hasAnySuffix(base, ".png", ".jpg", ".jpeg", ".gif", ".webp", ".ico", ".svg",
		".pdf", ".zip", ".gz", ".tar", ".xz", ".bz2", ".7z", ".rar",
		".woff", ".woff2", ".ttf", ".otf", ".eot",
		".mp3", ".mp4", ".mov", ".wav", ".ogg", ".flac", ".webm",
		".bin", ".exe", ".dll", ".so", ".dylib", ".o", ".a", ".class", ".jar", ".wasm",
		".lock", ".min.js", ".map"):
		return 0
	case strings.Contains(lp, "/.ssh/") || strings.HasPrefix(lp, ".ssh/") ||
		base == "id_rsa" || base == "id_dsa" || base == "id_ecdsa" || base == "id_ed25519" ||
		hasAnySuffix(base, ".pem", ".key", ".ppk", ".pfx", ".p12"):
		return 100
	case base == ".env" || strings.HasPrefix(base, ".env.") || base == ".netrc" || base == "_netrc" ||
		base == ".npmrc" || base == ".pypirc" || base == ".git-credentials" || base == ".boto" ||
		base == ".pgpass" || base == "credentials" || base == "secrets" ||
		strings.Contains(lp, "/.aws/") || strings.Contains(lp, "/.config/gh/") ||
		strings.Contains(lp, "/.docker/") || strings.Contains(lp, "/.kube/"):
		return 90
	case base == ".bashrc" || base == ".zshrc" || base == ".bash_profile" || base == ".profile" ||
		base == ".bash_history" || base == ".zsh_history" || base == ".gitconfig" ||
		hasAnySuffix(base, ".sh", ".bash", ".zsh", ".fish") || strings.HasPrefix(base, "."):
		return 60
	case hasAnySuffix(base, ".toml", ".yaml", ".yml", ".json", ".ini", ".conf", ".cfg", ".config",
		".properties", ".env", ".vim", ".lua", ".py", ".rb", ".pl", ".ps1"):
		return 50
	default:
		return 10
	}
}

func hasAnySuffix(s string, suffixes ...string) bool {
	for _, suf := range suffixes {
		if strings.HasSuffix(s, suf) {
			return true
		}
	}
	return false
}
