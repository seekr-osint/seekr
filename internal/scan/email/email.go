// Package email gathers information about an email address without API keys.
package email

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/mail"
	"net/url"
	"sort"
	"strings"
	"sync"

	"github.com/seekr-osint/seekr/internal/scan/httpx"
)

// Hit is a service on which the address was found.
type Hit struct {
	Service  string `json:"service"`
	URL      string `json:"url,omitempty"`
	Username string `json:"username,omitempty"`
	Detail   string `json:"detail,omitempty"`
}

// Breach is a data breach the address appears in.
type Breach struct {
	Name string `json:"name"`
}

// Result of an email lookup.
type Result struct {
	Email       string            `json:"email"`
	Valid       bool              `json:"valid"`
	Local       string            `json:"local"`
	Domain      string            `json:"domain"`
	Provider    string            `json:"provider,omitempty"`
	Disposable  bool              `json:"disposable"`
	MX          []string          `json:"mx"`
	AcceptsMail bool              `json:"accepts_mail"`
	Gravatar    *Gravatar         `json:"gravatar,omitempty"`
	Hits        []Hit             `json:"hits"`
	Breaches    []Breach          `json:"breaches"`
	Errors      map[string]string `json:"errors,omitempty"`
}

// Gravatar profile information.
type Gravatar struct {
	AvatarURL   string `json:"avatar_url"`
	ProfileURL  string `json:"profile_url,omitempty"`
	DisplayName string `json:"display_name,omitempty"`
	Location    string `json:"location,omitempty"`
	Description string `json:"description,omitempty"`
}

// Lookup runs all checks.
type Lookup struct {
	Client *httpx.Client
	// Resolver is used for MX lookups (nil uses the default).
	Resolver *net.Resolver
	// GitHubToken, when set, raises GitHub API limits.
	GitHubToken string
	// Endpoints can be overridden in tests.
	Endpoints Endpoints
}

// Endpoints are the base URLs used by Lookup.
type Endpoints struct {
	Gravatar    string
	GitHubAPI   string
	OpenPGP     string
	Ubuntu      string
	XposedOrNot string
	Duolingo    string
	Spotify     string
}

// DefaultEndpoints are the production endpoints.
var DefaultEndpoints = Endpoints{
	Gravatar:    "https://gravatar.com",
	GitHubAPI:   "https://api.github.com",
	OpenPGP:     "https://keys.openpgp.org",
	Ubuntu:      "https://keyserver.ubuntu.com",
	XposedOrNot: "https://api.xposedornot.com",
	Duolingo:    "https://www.duolingo.com",
	Spotify:     "https://spclient.wg.spotify.com",
}

// Parse validates and normalizes an address.
func Parse(addr string) (local, domain string, ok bool) {
	addr = strings.TrimSpace(addr)
	a, err := mail.ParseAddress(addr)
	if err != nil || a.Address != addr && !strings.EqualFold(a.Address, addr) {
		return "", "", false
	}
	at := strings.LastIndex(a.Address, "@")
	if at <= 0 || at == len(a.Address)-1 {
		return "", "", false
	}
	domain = strings.ToLower(a.Address[at+1:])
	if !strings.Contains(domain, ".") {
		return "", "", false
	}
	return a.Address[:at], domain, true
}

// Run performs the lookup.
func (l *Lookup) Run(ctx context.Context, addr string) Result {
	ep := l.Endpoints
	if ep.Gravatar == "" {
		ep = DefaultEndpoints
	}
	res := Result{Email: strings.TrimSpace(addr), Hits: []Hit{}, Breaches: []Breach{}, MX: []string{}, Errors: map[string]string{}}
	local, domain, ok := Parse(addr)
	if !ok {
		return res
	}
	res.Valid = true
	res.Local, res.Domain = local, domain
	res.Email = local + "@" + domain
	res.Provider = providerFor(domain)
	res.Disposable = disposable[domain]

	var mu sync.Mutex
	var wg sync.WaitGroup
	run := func(name string, fn func() error) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := fn(); err != nil {
				mu.Lock()
				res.Errors[name] = httpx.Explain(err)
				mu.Unlock()
			}
		}()
	}
	addHits := func(h ...Hit) {
		mu.Lock()
		res.Hits = append(res.Hits, h...)
		mu.Unlock()
	}

	run("mx", func() error {
		r := l.Resolver
		if r == nil {
			r = net.DefaultResolver
		}
		mx, err := r.LookupMX(ctx, domain)
		if err != nil {
			if dnsErr, ok := err.(*net.DNSError); ok && dnsErr.IsNotFound {
				return nil
			}
			return err
		}
		mu.Lock()
		for _, m := range mx {
			res.MX = append(res.MX, strings.TrimSuffix(m.Host, "."))
		}
		res.AcceptsMail = len(mx) > 0
		if res.Provider == "" {
			res.Provider = providerForMX(res.MX)
		}
		mu.Unlock()
		return nil
	})
	run("gravatar", func() error {
		g, err := l.gravatar(ctx, ep, res.Email)
		if err != nil || g == nil {
			return err
		}
		mu.Lock()
		res.Gravatar = g
		mu.Unlock()
		addHits(Hit{Service: "Gravatar", URL: g.ProfileURL, Detail: g.DisplayName})
		return nil
	})
	run("github", func() error {
		h, err := l.github(ctx, ep, res.Email)
		addHits(h...)
		return err
	})
	run("pgp", func() error {
		h, err := l.pgp(ctx, ep, res.Email)
		addHits(h...)
		return err
	})
	run("duolingo", func() error {
		h, err := l.duolingo(ctx, ep, res.Email)
		addHits(h...)
		return err
	})
	run("spotify", func() error {
		h, err := l.spotify(ctx, ep, res.Email)
		addHits(h...)
		return err
	})
	run("breaches", func() error {
		b, err := l.breaches(ctx, ep, res.Email)
		mu.Lock()
		res.Breaches = append(res.Breaches, b...)
		mu.Unlock()
		return err
	})
	wg.Wait()
	sort.Slice(res.Hits, func(i, j int) bool { return res.Hits[i].Service < res.Hits[j].Service })
	if len(res.Errors) == 0 {
		res.Errors = nil
	}
	return res
}

func sha256hex(s string) string {
	h := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(s))))
	return hex.EncodeToString(h[:])
}

func (l *Lookup) gravatar(ctx context.Context, ep Endpoints, addr string) (*Gravatar, error) {
	hash := sha256hex(addr)
	avatar := ep.Gravatar + "/avatar/" + hash
	resp, err := l.Client.Get(ctx, avatar+"?d=404&s=200", nil)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == 404 {
		return nil, nil
	}
	if resp.StatusCode != 200 {
		return nil, &httpx.StatusError{Code: resp.StatusCode, URL: avatar}
	}
	g := &Gravatar{AvatarURL: avatar + "?s=400"}
	var prof struct {
		DisplayName string `json:"display_name"`
		ProfileURL  string `json:"profile_url"`
		Location    string `json:"location"`
		Description string `json:"description"`
	}
	api := strings.Replace(ep.Gravatar, "://gravatar.com", "://api.gravatar.com", 1) + "/v3/profiles/" + hash
	if _, err := l.Client.GetJSON(ctx, api, nil, &prof); err == nil {
		g.DisplayName, g.ProfileURL, g.Location, g.Description = prof.DisplayName, prof.ProfileURL, prof.Location, prof.Description
	}
	return g, nil
}

func (l *Lookup) githubHeaders() map[string]string {
	h := map[string]string{"Accept": "application/vnd.github+json"}
	if l.GitHubToken != "" {
		h["Authorization"] = "Bearer " + l.GitHubToken
	}
	return h
}

// github finds accounts using the address publicly or in commits (#272).
func (l *Lookup) github(ctx context.Context, ep Endpoints, addr string) ([]Hit, error) {
	var hits []Hit
	seen := map[string]bool{}
	var users struct {
		Items []struct {
			Login   string `json:"login"`
			HTMLURL string `json:"html_url"`
		} `json:"items"`
	}
	q := url.QueryEscape(addr + " in:email")
	if _, err := l.Client.GetJSON(ctx, ep.GitHubAPI+"/search/users?q="+q, l.githubHeaders(), &users); err != nil {
		return nil, err
	}
	for _, u := range users.Items {
		seen[strings.ToLower(u.Login)] = true
		hits = append(hits, Hit{Service: "GitHub", URL: u.HTMLURL, Username: u.Login, Detail: "public profile email"})
	}
	var commits struct {
		Items []struct {
			HTMLURL string `json:"html_url"`
			Author  *struct {
				Login   string `json:"login"`
				HTMLURL string `json:"html_url"`
			} `json:"author"`
		} `json:"items"`
	}
	cq := url.QueryEscape("author-email:" + addr)
	if _, err := l.Client.GetJSON(ctx, ep.GitHubAPI+"/search/commits?per_page=20&q="+cq, l.githubHeaders(), &commits); err != nil {
		return hits, nil // commit search is best-effort
	}
	for _, c := range commits.Items {
		if c.Author == nil || seen[strings.ToLower(c.Author.Login)] {
			continue
		}
		seen[strings.ToLower(c.Author.Login)] = true
		hits = append(hits, Hit{Service: "GitHub", URL: c.Author.HTMLURL, Username: c.Author.Login, Detail: "commit author: " + c.HTMLURL})
	}
	return hits, nil
}

func (l *Lookup) pgp(ctx context.Context, ep Endpoints, addr string) ([]Hit, error) {
	var hits []Hit
	var firstErr error
	vks := ep.OpenPGP + "/vks/v1/by-email/" + url.PathEscape(addr)
	if resp, err := l.Client.Get(ctx, vks, nil); err != nil {
		firstErr = err
	} else if resp.StatusCode == 200 {
		hits = append(hits, Hit{Service: "keys.openpgp.org", URL: ep.OpenPGP + "/search?q=" + url.QueryEscape(addr), Detail: "verified PGP key"})
	}
	ub := ep.Ubuntu + "/pks/lookup?op=index&options=mr&search=" + url.QueryEscape(addr)
	if resp, err := l.Client.Get(ctx, ub, nil); err != nil {
		if firstErr == nil {
			firstErr = err
		}
	} else if resp.StatusCode == 200 && strings.Contains(string(resp.Body), "pub:") {
		n := strings.Count(string(resp.Body), "\npub:") + boolInt(strings.HasPrefix(string(resp.Body), "pub:"))
		hits = append(hits, Hit{Service: "Ubuntu keyserver", URL: ep.Ubuntu + "/pks/lookup?op=index&search=" + url.QueryEscape(addr),
			Detail: fmt.Sprintf("%d PGP key(s)", max(n, 1))})
	}
	if len(hits) > 0 {
		return hits, nil
	}
	return hits, firstErr
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (l *Lookup) duolingo(ctx context.Context, ep Endpoints, addr string) ([]Hit, error) {
	var r struct {
		Users []struct {
			Username string `json:"username"`
			Name     string `json:"name"`
		} `json:"users"`
	}
	if _, err := l.Client.GetJSON(ctx, ep.Duolingo+"/2017-06-30/users?email="+url.QueryEscape(addr), nil, &r); err != nil {
		return nil, err
	}
	var hits []Hit
	for _, u := range r.Users {
		hits = append(hits, Hit{Service: "Duolingo", Username: u.Username, URL: ep.Duolingo + "/profile/" + url.PathEscape(u.Username), Detail: u.Name})
	}
	return hits, nil
}

func (l *Lookup) spotify(ctx context.Context, ep Endpoints, addr string) ([]Hit, error) {
	var r struct {
		Status int `json:"status"`
	}
	u := ep.Spotify + "/signup/public/v1/account?validate=1&email=" + url.QueryEscape(addr)
	if _, err := l.Client.GetJSON(ctx, u, nil, &r); err != nil {
		return nil, err
	}
	// Status 20 means "email already registered".
	if r.Status == 20 {
		return []Hit{{Service: "Spotify", Detail: "registered"}}, nil
	}
	return nil, nil
}

func (l *Lookup) breaches(ctx context.Context, ep Endpoints, addr string) ([]Breach, error) {
	u := ep.XposedOrNot + "/v1/check-email/" + url.PathEscape(addr)
	resp, err := l.Client.Get(ctx, u, map[string]string{"Accept": "application/json"})
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == 404 {
		return nil, nil
	}
	if resp.StatusCode != 200 {
		return nil, &httpx.StatusError{Code: resp.StatusCode, URL: u}
	}
	var r struct {
		Breaches [][]string `json:"breaches"`
	}
	if err := json.Unmarshal(resp.Body, &r); err != nil {
		return nil, err
	}
	var out []Breach
	for _, group := range r.Breaches {
		for _, name := range group {
			out = append(out, Breach{Name: name})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

var providers = map[string]string{
	"gmail.com": "Google", "googlemail.com": "Google",
	"outlook.com": "Microsoft", "hotmail.com": "Microsoft", "live.com": "Microsoft", "msn.com": "Microsoft",
	"yahoo.com": "Yahoo", "ymail.com": "Yahoo", "aol.com": "AOL",
	"icloud.com": "Apple", "me.com": "Apple", "mac.com": "Apple",
	"proton.me": "Proton", "protonmail.com": "Proton", "protonmail.ch": "Proton", "pm.me": "Proton",
	"tutanota.com": "Tuta", "tuta.io": "Tuta", "tutanota.de": "Tuta", "tuta.com": "Tuta",
	"gmx.de": "GMX", "gmx.net": "GMX", "gmx.com": "GMX", "web.de": "WEB.DE",
	"yandex.ru": "Yandex", "yandex.com": "Yandex", "mail.ru": "Mail.ru",
	"zoho.com": "Zoho", "fastmail.com": "Fastmail", "posteo.de": "Posteo", "mailbox.org": "mailbox.org",
	"t-online.de": "Telekom", "qq.com": "Tencent", "163.com": "NetEase",
}

func providerFor(domain string) string { return providers[domain] }

func providerForMX(mx []string) string {
	for _, h := range mx {
		h = strings.ToLower(h)
		switch {
		case strings.HasSuffix(h, "google.com") || strings.HasSuffix(h, "googlemail.com"):
			return "Google Workspace"
		case strings.HasSuffix(h, "outlook.com"):
			return "Microsoft 365"
		case strings.HasSuffix(h, "protonmail.ch"):
			return "Proton"
		case strings.HasSuffix(h, "zoho.com") || strings.HasSuffix(h, "zoho.eu"):
			return "Zoho"
		case strings.HasSuffix(h, "messagingengine.com"):
			return "Fastmail"
		case strings.HasSuffix(h, "yandex.net"):
			return "Yandex"
		case strings.HasSuffix(h, "mimecast.com"):
			return "Mimecast"
		}
	}
	return ""
}

var disposable = map[string]bool{
	"mailinator.com": true, "guerrillamail.com": true, "10minutemail.com": true, "tempmail.com": true,
	"temp-mail.org": true, "yopmail.com": true, "trashmail.com": true, "sharklasers.com": true,
	"getnada.com": true, "dispostable.com": true, "maildrop.cc": true, "mail.tm": true, "mail.gw": true,
	"throwawaymail.com": true, "fakeinbox.com": true, "emailondeck.com": true, "mohmal.com": true,
	"tempail.com": true, "burnermail.io": true, "mintemail.com": true, "spamgourmet.com": true,
}
