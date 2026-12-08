package tools

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"

	"github.com/seekr-osint/seekr/internal/scan/httpx"
)

// SocialAccount is an account in a social graph.
type SocialAccount struct {
	Handle string `json:"handle"`
	Name   string `json:"name,omitempty"`
	URL    string `json:"url"`
	Avatar string `json:"avatar,omitempty"`
}

// SocialGraph is an account with the accounts it follows and that follow it.
type SocialGraph struct {
	Network        string          `json:"network"`
	Account        SocialAccount   `json:"account"`
	FollowersCount int             `json:"followers_count"`
	FollowingCount int             `json:"following_count"`
	Followers      []SocialAccount `json:"followers"`
	Following      []SocialAccount `json:"following"`
	// Mutuals follow the account and are followed by it.
	Mutuals []SocialAccount `json:"mutuals"`
	// Truncated is set when a list was cut at the page limit.
	Truncated bool `json:"truncated"`
}

// Social endpoints, replaceable in tests.
var (
	BlueskyAPI  = "https://public.api.bsky.app/xrpc/"
	MastodonFmt = "https://%s" // instance base URL
)

// SocialNetworks are the supported networks.
var SocialNetworks = []string{"mastodon", "bluesky", "github"}

// maxSocialPages limits the pages fetched per list.
const maxSocialPages = 5

// FetchSocialGraph loads followers and following of an account. handle is
// user@instance (or an instance profile URL) for Mastodon, a handle or DID
// for Bluesky and a login for GitHub.
func FetchSocialGraph(ctx context.Context, hc *httpx.Client, network, handle, githubToken string) (*SocialGraph, error) {
	handle = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(handle), "@"))
	if handle == "" {
		return nil, fmt.Errorf("handle is required")
	}
	var g *SocialGraph
	var err error
	switch network {
	case "mastodon":
		g, err = mastodonGraph(ctx, hc, handle)
	case "bluesky":
		g, err = blueskyGraph(ctx, hc, handle)
	case "github":
		g, err = githubGraph(ctx, hc, handle, githubToken)
	default:
		return nil, fmt.Errorf("unsupported network %q", network)
	}
	if err != nil {
		return nil, err
	}
	following := map[string]bool{}
	for _, a := range g.Following {
		following[strings.ToLower(a.Handle)] = true
	}
	g.Mutuals = []SocialAccount{}
	for _, a := range g.Followers {
		if following[strings.ToLower(a.Handle)] {
			g.Mutuals = append(g.Mutuals, a)
		}
	}
	sort.Slice(g.Mutuals, func(i, j int) bool {
		return strings.ToLower(g.Mutuals[i].Handle) < strings.ToLower(g.Mutuals[j].Handle)
	})
	return g, nil
}

// --- Mastodon --------------------------------------------------------------------------

var mastodonURLRe = regexp.MustCompile(`^https?://([^/]+)/@([^/?#]+)`)

type mastodonAccount struct {
	ID             string `json:"id"`
	Acct           string `json:"acct"`
	DisplayName    string `json:"display_name"`
	URL            string `json:"url"`
	Avatar         string `json:"avatar"`
	FollowersCount int    `json:"followers_count"`
	FollowingCount int    `json:"following_count"`
}

func mastodonGraph(ctx context.Context, hc *httpx.Client, handle string) (*SocialGraph, error) {
	var user, instance string
	if m := mastodonURLRe.FindStringSubmatch(handle); m != nil {
		instance, user = m[1], m[2]
		if i := strings.Index(user, "@"); i >= 0 { // remote account shown on another instance
			user, instance = user[:i], user[i+1:]
		}
	} else if i := strings.LastIndex(handle, "@"); i > 0 {
		user, instance = handle[:i], handle[i+1:]
	} else {
		return nil, fmt.Errorf("use user@instance, e.g. jane@mastodon.social")
	}
	if !regexp.MustCompile(`^[A-Za-z0-9.-]+(:\d+)?$`).MatchString(instance) {
		return nil, fmt.Errorf("invalid instance %q", instance)
	}
	base := fmt.Sprintf(MastodonFmt, instance)
	var acc mastodonAccount
	if _, err := hc.GetJSON(ctx, base+"/api/v1/accounts/lookup?acct="+url.QueryEscape(user), nil, &acc); err != nil {
		return nil, fmt.Errorf("account not found on %s: %w", instance, err)
	}
	conv := func(a mastodonAccount) SocialAccount {
		h := a.Acct
		if !strings.Contains(h, "@") {
			h += "@" + instance
		}
		return SocialAccount{Handle: h, Name: a.DisplayName, URL: a.URL, Avatar: a.Avatar}
	}
	g := &SocialGraph{Network: "mastodon", Account: conv(acc), FollowersCount: acc.FollowersCount, FollowingCount: acc.FollowingCount}
	list := func(kind string) ([]SocialAccount, bool, error) {
		out := []SocialAccount{}
		next := base + "/api/v1/accounts/" + url.PathEscape(acc.ID) + "/" + kind + "?limit=80"
		for page := 0; next != ""; page++ {
			if page == maxSocialPages {
				return out, true, nil
			}
			var batch []mastodonAccount
			resp, err := hc.GetJSON(ctx, next, nil, &batch)
			if err != nil {
				return out, false, err
			}
			for _, a := range batch {
				out = append(out, conv(a))
			}
			next = linkNext(resp.Header.Get("Link"))
		}
		return out, false, nil
	}
	var t1, t2 bool
	var err error
	if g.Followers, t1, err = list("followers"); err != nil {
		return nil, err
	}
	if g.Following, t2, err = list("following"); err != nil {
		return nil, err
	}
	g.Truncated = t1 || t2
	return g, nil
}

var linkNextRe = regexp.MustCompile(`<([^>]+)>;\s*rel="next"`)

func linkNext(h string) string {
	if m := linkNextRe.FindStringSubmatch(h); m != nil {
		return m[1]
	}
	return ""
}

// --- Bluesky ----------------------------------------------------------------------------

type bskyProfile struct {
	DID            string `json:"did"`
	Handle         string `json:"handle"`
	DisplayName    string `json:"displayName"`
	Avatar         string `json:"avatar"`
	FollowersCount int    `json:"followersCount"`
	FollowsCount   int    `json:"followsCount"`
}

func (p bskyProfile) account() SocialAccount {
	return SocialAccount{Handle: p.Handle, Name: p.DisplayName, URL: "https://bsky.app/profile/" + p.Handle, Avatar: p.Avatar}
}

func blueskyGraph(ctx context.Context, hc *httpx.Client, handle string) (*SocialGraph, error) {
	if m := regexp.MustCompile(`bsky\.app/profile/([^/?#]+)`).FindStringSubmatch(handle); m != nil {
		handle = m[1]
	}
	var p bskyProfile
	if _, err := hc.GetJSON(ctx, BlueskyAPI+"app.bsky.actor.getProfile?actor="+url.QueryEscape(handle), nil, &p); err != nil {
		return nil, fmt.Errorf("profile not found: %w", err)
	}
	g := &SocialGraph{Network: "bluesky", Account: p.account(), FollowersCount: p.FollowersCount, FollowingCount: p.FollowsCount}
	list := func(method, field string) ([]SocialAccount, bool, error) {
		out := []SocialAccount{}
		cursor := ""
		for page := 0; ; page++ {
			if page == maxSocialPages {
				return out, true, nil
			}
			u := BlueskyAPI + method + "?limit=100&actor=" + url.QueryEscape(p.DID)
			if cursor != "" {
				u += "&cursor=" + url.QueryEscape(cursor)
			}
			var r map[string]any
			if _, err := hc.GetJSON(ctx, u, nil, &r); err != nil {
				return out, false, err
			}
			items, _ := r[field].([]any)
			for _, it := range items {
				m, _ := it.(map[string]any)
				h, _ := m["handle"].(string)
				if h == "" {
					continue
				}
				n, _ := m["displayName"].(string)
				av, _ := m["avatar"].(string)
				out = append(out, SocialAccount{Handle: h, Name: n, URL: "https://bsky.app/profile/" + h, Avatar: av})
			}
			cursor, _ = r["cursor"].(string)
			if cursor == "" || len(items) == 0 {
				return out, false, nil
			}
		}
	}
	var t1, t2 bool
	var err error
	if g.Followers, t1, err = list("app.bsky.graph.getFollowers", "followers"); err != nil {
		return nil, err
	}
	if g.Following, t2, err = list("app.bsky.graph.getFollows", "follows"); err != nil {
		return nil, err
	}
	g.Truncated = t1 || t2
	return g, nil
}

// --- GitHub -------------------------------------------------------------------------------

func githubGraph(ctx context.Context, hc *httpx.Client, login, token string) (*SocialGraph, error) {
	if m := regexp.MustCompile(`github\.com/([^/?#]+)`).FindStringSubmatch(login); m != nil {
		login = m[1]
	}
	h := map[string]string{"Accept": "application/vnd.github+json"}
	if token != "" {
		h["Authorization"] = "Bearer " + token
	}
	var u struct {
		Login     string `json:"login"`
		Name      string `json:"name"`
		HTMLURL   string `json:"html_url"`
		AvatarURL string `json:"avatar_url"`
		Followers int    `json:"followers"`
		Following int    `json:"following"`
	}
	if _, err := hc.GetJSON(ctx, GitHubAPI+"/users/"+url.PathEscape(login), h, &u); err != nil {
		return nil, fmt.Errorf("user not found: %w", err)
	}
	g := &SocialGraph{Network: "github", Account: SocialAccount{Handle: u.Login, Name: u.Name, URL: u.HTMLURL, Avatar: u.AvatarURL},
		FollowersCount: u.Followers, FollowingCount: u.Following}
	list := func(kind string) ([]SocialAccount, bool, error) {
		out := []SocialAccount{}
		for page := 1; ; page++ {
			if page > maxSocialPages {
				return out, true, nil
			}
			var batch []struct {
				Login     string `json:"login"`
				HTMLURL   string `json:"html_url"`
				AvatarURL string `json:"avatar_url"`
			}
			if _, err := hc.GetJSON(ctx, fmt.Sprintf("%s/users/%s/%s?per_page=100&page=%d", GitHubAPI, url.PathEscape(u.Login), kind, page), h, &batch); err != nil {
				return out, false, err
			}
			for _, b := range batch {
				out = append(out, SocialAccount{Handle: b.Login, URL: b.HTMLURL, Avatar: b.AvatarURL})
			}
			if len(batch) < 100 {
				return out, false, nil
			}
		}
	}
	var t1, t2 bool
	var err error
	if g.Followers, t1, err = list("followers"); err != nil {
		return nil, err
	}
	if g.Following, t2, err = list("following"); err != nil {
		return nil, err
	}
	g.Truncated = t1 || t2
	return g, nil
}
